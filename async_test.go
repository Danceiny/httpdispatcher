package httpdispatcher

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type asyncCtxKey struct{}

// TestWorkerQueueRunsCallbacksInOrderAndDrainsOnClose covers the default Async.
func TestWorkerQueueRunsCallbacksInOrderAndDrainsOnClose(t *testing.T) {
	q := newWorkerQueue("t", 1, 16)
	var mu sync.Mutex
	var got []int
	for i := 0; i < 10; i++ {
		i := i
		require.NoError(t, q.Do(context.Background(), func(context.Context) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, i)
		}))
	}
	require.NoError(t, q.Close(), "Close returns once the queue has drained")
	require.Equal(t, []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, got)

	require.ErrorIs(t, q.Do(context.Background(), func(context.Context) {}), ErrAsyncClosed)
	require.ErrorIs(t, q.SyncDo(context.Background(), func(context.Context) {}), ErrAsyncClosed)
	require.ErrorIs(t, q.Close(), ErrAsyncClosed, "closing twice is reported")
}

func TestWorkerQueueDoDropsWhenFullAndSyncDoWaits(t *testing.T) {
	q := newWorkerQueue("t", 1, 1)
	release := make(chan struct{})
	started := make(chan struct{})
	require.NoError(t, q.Do(context.Background(), func(context.Context) { close(started); <-release }))
	<-started // the worker is now busy and the buffer is empty
	require.NoError(t, q.Do(context.Background(), func(context.Context) {}), "one callback fits in the buffer")
	require.ErrorIs(t, q.Do(context.Background(), func(context.Context) {}), ErrAsyncFull, "Do never waits")

	t.Run("SyncDo gives up when its context ends", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		require.ErrorIs(t, q.SyncDo(ctx, func(context.Context) {}), context.DeadlineExceeded)
	})
	t.Run("SyncDo waits for room", func(t *testing.T) {
		done := make(chan error, 1)
		ran := make(chan struct{})
		go func() { done <- q.SyncDo(context.Background(), func(context.Context) { close(ran) }) }()
		select {
		case <-done:
			t.Fatal("SyncDo returned while the queue was full")
		case <-time.After(30 * time.Millisecond):
		}
		close(release)
		require.NoError(t, <-done)
		<-ran
	})
	require.NoError(t, q.Close())
}

func TestWorkerQueueKeepsValuesButDropsCancellation(t *testing.T) {
	q := newWorkerQueue("t", 1, 4)
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), asyncCtxKey{}, "kept"))
	type seen struct {
		val string
		err error
	}
	out := make(chan seen, 1)
	gate := make(chan struct{})
	require.NoError(t, q.Do(context.Background(), func(context.Context) { <-gate })) // hold the worker
	require.NoError(t, q.Do(ctx, func(c context.Context) {
		v, _ := c.Value(asyncCtxKey{}).(string)
		out <- seen{val: v, err: c.Err()}
	}))
	cancel() // the request that queued the callback is gone before it runs
	close(gate)
	got := <-out
	require.Equal(t, "kept", got.val, "request values survive")
	require.NoError(t, got.err, "the caller's cancellation does not")
	require.NoError(t, q.Close())
}

func TestWorkerQueueSurvivesAPanickingCallbackAndReportsIt(t *testing.T) {
	prev, prevHost := lg, hostFns
	t.Cleanup(func() { lg = prev; hostFns = prevHost })
	var mu sync.Mutex
	var reported []any
	var tags map[string]string
	SetHost(Host{ReportPanic: func(_ context.Context, recovered any, tg map[string]string, _ map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		reported = append(reported, recovered)
		tags = tg
	}})

	q := newWorkerQueue("t", 1, 4)
	after := make(chan struct{})
	require.NoError(t, q.Do(context.Background(), func(context.Context) { panic("callback blew up") }))
	require.NoError(t, q.Do(context.Background(), func(context.Context) { close(after) }))
	<-after // the worker kept going
	require.NoError(t, q.Close())

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []any{"callback blew up"}, reported)
	require.Equal(t, "httpdispatcher-async", tags["component"])
}

func TestWorkerQueueIgnoresANilCallback(t *testing.T) {
	q := newWorkerQueue("t", 1, 1)
	require.NoError(t, q.Do(context.Background(), nil))
	require.NoError(t, q.SyncDo(context.Background(), nil))
	require.NoError(t, q.Close())
}
