package tokenstore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsMissing(t *testing.T) {
	assert.True(t, IsMissing(ErrNotFound))
	assert.True(t, IsMissing(ErrExpired))
	assert.True(t, IsMissing(fmt.Errorf("wrapped: %w", ErrExpired)))
	assert.False(t, IsMissing(ErrUnavailable))
}

func TestMemoryStore_DistinguishNotFoundAndExpired(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()

	_, _, err := store.GetWithMeta(ctx, "missing")
	require.Error(t, err)
	assert.True(t, IsNotFound(err))
	assert.False(t, IsExpired(err))

	require.NoError(t, store.Set(ctx, "k1", []byte("v1"), time.Minute))
	expireMemoryKeyForTest(store, "k1")

	_, _, err = store.GetWithMeta(ctx, "k1")
	require.Error(t, err)
	assert.True(t, IsExpired(err))
	assert.False(t, IsNotFound(err))
}

func TestMemoryStore_RefreshAndUpdate_DistinguishNotFoundAndExpired(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()

	err := store.Refresh(ctx, "missing", time.Minute)
	require.Error(t, err)
	assert.True(t, IsNotFound(err))

	err = store.Update(ctx, "missing", []byte("v2"))
	require.Error(t, err)
	assert.True(t, IsNotFound(err))

	require.NoError(t, store.Set(ctx, "k2", []byte("v2"), time.Minute))
	expireMemoryKeyForTest(store, "k2")

	err = store.Refresh(ctx, "k2", time.Minute)
	require.Error(t, err)
	assert.True(t, IsExpired(err))

	require.NoError(t, store.Set(ctx, "k3", []byte("v3"), time.Minute))
	expireMemoryKeyForTest(store, "k3")

	err = store.Update(ctx, "k3", []byte("new-v3"))
	require.Error(t, err)
	assert.True(t, IsExpired(err))
}

func TestFailoverStore_PreservesMissingErrorType(t *testing.T) {
	ctx := context.Background()
	key := "k4"

	cases := []struct {
		name   string
		err    error
		assert func(t *testing.T, err error)
	}{
		{
			name: "not_found",
			err:  fmt.Errorf("%w: %s", ErrNotFound, key),
			assert: func(t *testing.T, err error) {
				assert.True(t, IsNotFound(err))
				assert.False(t, IsExpired(err))
			},
		},
		{
			name: "expired",
			err:  fmt.Errorf("%w: %s", ErrExpired, key),
			assert: func(t *testing.T, err error) {
				assert.True(t, IsExpired(err))
				assert.False(t, IsNotFound(err))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			primary := &stubStore{
				getErr:     tc.err,
				deleteErr:  tc.err,
				refreshErr: tc.err,
				updateErr:  tc.err,
			}
			store := NewFailoverStore(primary, NewMemoryStore(), nil)

			_, err := store.Get(ctx, key)
			require.Error(t, err)
			tc.assert(t, err)

			err = store.Delete(ctx, key)
			require.Error(t, err)
			tc.assert(t, err)

			err = store.Refresh(ctx, key, time.Minute)
			require.Error(t, err)
			tc.assert(t, err)

			err = store.Update(ctx, key, []byte("v4"))
			require.Error(t, err)
			tc.assert(t, err)
		})
	}
}

func expireMemoryKeyForTest(store *MemoryStore, key string) {
	store.mu.Lock()
	entry := store.data[key]
	entry.expiresAt = time.Now().Add(-time.Second)
	store.data[key] = entry
	store.mu.Unlock()
}

type stubStore struct {
	getErr     error
	deleteErr  error
	refreshErr error
	updateErr  error
}

func (s *stubStore) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return nil
}

func (s *stubStore) Get(ctx context.Context, key string) ([]byte, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return []byte("ok"), nil
}

func (s *stubStore) Delete(ctx context.Context, key string) error {
	return s.deleteErr
}

func (s *stubStore) Refresh(ctx context.Context, key string, ttl time.Duration) error {
	return s.refreshErr
}

func (s *stubStore) Update(ctx context.Context, key string, value []byte) error {
	return s.updateErr
}

var _ Store = (*stubStore)(nil)
