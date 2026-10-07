package httpdispatcher

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
)

// Async runs short background callbacks, in order, off the request path. The
// dispatcher uses it to invalidate cached responses after a write without making
// the writer wait. A host that wants queue metrics or its own recovery installs
// its own (Host.NewAsync); the default below is a single in-process worker.
type Async interface {
	// Do queues f without waiting. It returns ErrAsyncFull when the queue is full
	// and ErrAsyncClosed after Close; the callback is then not run.
	Do(ctx context.Context, f func(context.Context)) error
	// SyncDo queues f, waiting for room if the queue is full. It returns ctx's
	// error if ctx ends first and ErrAsyncClosed after Close.
	SyncDo(ctx context.Context, f func(context.Context)) error
	// Close stops accepting work and returns once everything already queued has
	// run. It returns ErrAsyncClosed if called twice.
	Close() error
}

var (
	// ErrAsyncFull is returned by Async.Do when the queue has no room.
	ErrAsyncFull = errors.New("httpdispatcher: async queue full")
	// ErrAsyncClosed is returned by an Async that has been closed.
	ErrAsyncClosed = errors.New("httpdispatcher: async closed")
)

// workerQueue is the default Async: a buffered channel drained by workers.
type workerQueue struct {
	mu     sync.RWMutex
	closed bool
	ch     chan workerItem
	wg     sync.WaitGroup
}

type workerItem struct {
	ctx context.Context
	f   func(context.Context)
}

func newWorkerQueue(_ string, workers, buffer int) Async {
	if workers <= 0 {
		workers = 1
	}
	if buffer <= 0 {
		buffer = 1
	}
	q := &workerQueue{ch: make(chan workerItem, buffer)}
	q.wg.Add(workers)
	for i := 0; i < workers; i++ {
		go q.run()
	}
	return q
}

func (q *workerQueue) run() {
	defer q.wg.Done()
	for it := range q.ch {
		runRecovered(it.ctx, it.f)
	}
}

// reportAsyncPanic reports a worker's recovered panic to the host. It is a
// variable assigned in init, not a direct call to hostFns: hostFns' defaults
// construct this queue, and a direct reference would make the package's variable
// initialisation cyclic.
var reportAsyncPanic func(ctx context.Context, recovered any, tags map[string]string, extra map[string]any)

func init() {
	reportAsyncPanic = func(ctx context.Context, recovered any, tags map[string]string, extra map[string]any) {
		hostFns.ReportPanic(ctx, recovered, tags, extra)
	}
}

// runRecovered runs f and turns a panic into a log line and a host report, so
// one bad callback cannot stop the worker.
func runRecovered(ctx context.Context, f func(context.Context)) {
	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 64*1024)
			buf = buf[:runtime.Stack(buf, false)]
			lg.Errorc(ctx, "panic in async worker, err: %v, stack: %s", r, buf)
			reportAsyncPanic(ctx, r,
				map[string]string{"component": "httpdispatcher-async"},
				map[string]interface{}{"stack_trace": string(buf), "panic_value": r, "timestamp": time.Now().Format(time.RFC3339)})
		}
	}()
	f(ctx)
}

func (q *workerQueue) Do(ctx context.Context, f func(context.Context)) error {
	if f == nil {
		return nil
	}
	q.mu.RLock()
	defer q.mu.RUnlock()
	if q.closed {
		return ErrAsyncClosed
	}
	select {
	case q.ch <- workerItem{ctx: context.WithoutCancel(ctx), f: f}:
		return nil
	default:
		return ErrAsyncFull
	}
}

func (q *workerQueue) SyncDo(ctx context.Context, f func(context.Context)) error {
	if f == nil {
		return nil
	}
	q.mu.RLock()
	defer q.mu.RUnlock()
	if q.closed {
		return ErrAsyncClosed
	}
	select {
	case q.ch <- workerItem{ctx: context.WithoutCancel(ctx), f: f}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (q *workerQueue) Close() error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return ErrAsyncClosed
	}
	q.closed = true
	close(q.ch)
	q.mu.Unlock()
	q.wg.Wait()
	return nil
}
