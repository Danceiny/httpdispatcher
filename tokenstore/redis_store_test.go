package tokenstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	red "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// miniClient lets a go-redis client on miniredis stand in for the Client a
// RedisStore takes, so the Lua scripts really run. It records the calls made, and
// nilAsEmpty picks how it reports a missing key: the way go-zero does (an empty
// string and a nil error) or as go-redis's Nil error.
type miniClient struct {
	c          *red.Client
	nilAsEmpty bool
	calls      []string
}

var _ Client = (*miniClient)(nil)

func newMiniClient(t *testing.T, nilAsEmpty bool) (*miniClient, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	c := red.NewClient(&red.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = c.Close() })
	return &miniClient{c: c, nilAsEmpty: nilAsEmpty}, mr
}

func (m *miniClient) GetCtx(ctx context.Context, key string) (string, error) {
	m.calls = append(m.calls, "get")
	val, err := m.c.Get(ctx, key).Result()
	if m.nilAsEmpty && errors.Is(err, red.Nil) {
		return "", nil
	}
	return val, err
}

func (m *miniClient) SetexCtx(ctx context.Context, key, value string, seconds int) error {
	m.calls = append(m.calls, "setex")
	return m.c.Set(ctx, key, value, time.Duration(seconds)*time.Second).Err()
}

func (m *miniClient) DelCtx(ctx context.Context, keys ...string) (int, error) {
	m.calls = append(m.calls, "del")
	n, err := m.c.Del(ctx, keys...).Result()
	return int(n), err
}

func (m *miniClient) EvalCtx(ctx context.Context, script string, keys []string, args ...any) (any, error) {
	m.calls = append(m.calls, "eval")
	return m.c.Eval(ctx, script, keys, args...).Result()
}

// brokenClient fails every call, as a client does when Redis is down or its
// breaker is open.
type brokenClient struct{ err error }

func (b brokenClient) GetCtx(context.Context, string) (string, error)       { return "", b.err }
func (b brokenClient) SetexCtx(context.Context, string, string, int) error  { return b.err }
func (b brokenClient) DelCtx(context.Context, ...string) (int, error)       { return 0, b.err }
func (b brokenClient) EvalCtx(context.Context, string, []string, ...any) (any, error) {
	return nil, b.err
}

func TestRedisStore_RoundTrip(t *testing.T) {
	client, mr := newMiniClient(t, true)
	store := NewRedisStore(client)
	ctx := context.Background()

	require.NoError(t, store.Set(ctx, "token:key", []byte("claims"), time.Hour))
	assert.Equal(t, time.Hour, mr.TTL("token:key"), "Set stores the value with the ttl in one SETEX")

	got, err := store.Get(ctx, "token:key")
	require.NoError(t, err)
	assert.Equal(t, []byte("claims"), got)

	require.NoError(t, store.Delete(ctx, "token:key"))
	_, err = store.Get(ctx, "token:key")
	assert.True(t, IsNotFound(err), "a deleted key is not found, got %v", err)
}

// A missing key is "not found" whichever way the client reports it. go-zero's
// GetCtx returns an empty string and a nil error; a plain go-redis client returns
// its Nil error. Either must classify as ErrNotFound, never as an outage.
func TestRedisStore_GetMissingKeyIsNotFound(t *testing.T) {
	for name, nilAsEmpty := range map[string]bool{"go-zero style, empty string": true, "go-redis style, Nil error": false} {
		t.Run(name, func(t *testing.T) {
			client, _ := newMiniClient(t, nilAsEmpty)
			_, err := NewRedisStore(client).Get(context.Background(), "token:absent")
			require.Error(t, err)
			assert.True(t, IsNotFound(err), "got %v", err)
			assert.False(t, IsUnavailable(err), "a missing key is not an outage: %v", err)
		})
	}
}

// Any other client error is an outage, whatever the cause, and keeps the cause
// in its text for operators.
func TestRedisStore_ClientErrorsAreUnavailable(t *testing.T) {
	cause := errors.New("circuit breaker is open")
	store := NewRedisStore(brokenClient{err: cause})
	ctx := context.Background()

	for name, err := range map[string]error{
		"set":     store.Set(ctx, "k", []byte("v"), time.Minute),
		"delete":  store.Delete(ctx, "k"),
		"refresh": store.Refresh(ctx, "k", time.Minute),
		"update":  store.Update(ctx, "k", []byte("v")),
		"get":     func() error { _, err := store.Get(ctx, "k"); return err }(),
	} {
		require.Error(t, err, name)
		assert.True(t, IsUnavailable(err), "%s: got %v", name, err)
		assert.False(t, IsMissing(err), "%s must not look like a missing token: %v", name, err)
		assert.Contains(t, err.Error(), cause.Error(), "%s keeps the cause", name)
	}
}

// Refresh goes through one Lua script that reads the remaining ttl and extends it
// atomically; it never makes separate TTL and EXPIRE round trips that a
// concurrent refresh could interleave with.
func TestRedisStore_Refresh_UsesEvalInsteadOfTTLandExpire(t *testing.T) {
	client, mr := newMiniClient(t, true)
	ctx := context.Background()
	require.NoError(t, client.c.Set(ctx, "token:key", "value", time.Hour).Err())
	client.calls = nil

	store := NewRedisStore(client)
	require.NoError(t, store.Refresh(ctx, "token:key", 2*time.Hour))

	assert.Equal(t, []string{"eval"}, client.calls, "Refresh is a single script call")
	assert.Equal(t, 2*time.Hour, mr.TTL("token:key"))

	require.NoError(t, store.Refresh(ctx, "token:key", time.Minute))
	assert.Equal(t, 2*time.Hour, mr.TTL("token:key"), "a shorter requested ttl never shortens the key")
}

func TestRedisStore_RefreshAndUpdateOnAMissingKeyAreNotFound(t *testing.T) {
	client, mr := newMiniClient(t, true)
	store := NewRedisStore(client)
	ctx := context.Background()

	err := store.Refresh(ctx, "token:absent", time.Hour)
	assert.True(t, IsNotFound(err), "got %v", err)
	err = store.Update(ctx, "token:absent", []byte("v"))
	assert.True(t, IsNotFound(err), "got %v", err)
	assert.False(t, mr.Exists("token:absent"), "neither call creates the key")
}

// Update replaces the value and keeps the ttl the key had.
func TestRedisStore_UpdateKeepsTheTTL(t *testing.T) {
	client, mr := newMiniClient(t, true)
	ctx := context.Background()
	require.NoError(t, client.c.Set(ctx, "token:key", "old", 90*time.Minute).Err())

	require.NoError(t, NewRedisStore(client).Update(ctx, "token:key", []byte("new")))

	got, err := mr.Get("token:key")
	require.NoError(t, err)
	assert.Equal(t, "new", got)
	assert.Equal(t, 90*time.Minute, mr.TTL("token:key"))
}
