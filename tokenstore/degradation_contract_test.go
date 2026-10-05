package tokenstore

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// errBreakerOpen has the text of go-zero's breaker.ErrServiceUnavailable, the
// error a Redis client returns while its circuit breaker is open. Only the shape
// matters here: an outage cause wrapped inside ErrUnavailable.
var errBreakerOpen = errors.New("circuit breaker is open")

// fakePrimary is a Store whose behaviour is scripted per call, so the failover
// policy can be pinned without a live Redis. It also records writes so the
// "written during the outage" branch can be exercised.
type fakePrimary struct {
	getErr error
	value  []byte

	setErr    error
	refreshed int
	updated   int
	deleted   int
}

func (f *fakePrimary) Set(context.Context, string, []byte, time.Duration) error { return f.setErr }

func (f *fakePrimary) Get(context.Context, string) ([]byte, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.value == nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, "primary-miss")
	}
	return f.value, nil
}

func (f *fakePrimary) Delete(context.Context, string) error { f.deleted++; return nil }

func (f *fakePrimary) Refresh(context.Context, string, time.Duration) error {
	f.refreshed++
	return nil
}

func (f *fakePrimary) Update(context.Context, string, []byte) error { f.updated++; return nil }

// HB-HARDEN-005 (#30899): the degradation policy of the session token store is
// an operational contract, not an implementation detail. It decides whether a
// Redis breaker trip looks like a dependency incident (DependencyErr / 1004) or
// like a user with a bad token (AuthenticationErr / 401). It is implemented in
// FailoverStore and was previously unexercised by tests.
func TestFailoverStore_DegradationOwnershipContract(t *testing.T) {
	ctx := context.Background()
	breakerOpen := fmt.Errorf("%w: get failed: %v", ErrUnavailable, errBreakerOpen)

	t.Run("outage_with_memory_hit_serves_the_session", func(t *testing.T) {
		fallback := NewMemoryStore()
		if err := fallback.SetWithOrigin(ctx, "k", []byte("claims"), time.Minute, true); err != nil {
			t.Fatalf("seed fallback: %v", err)
		}

		store := NewFailoverStore(&fakePrimary{getErr: breakerOpen}, fallback, nil)
		value, err := store.Get(ctx, "k")
		if err != nil {
			t.Fatalf("expected degraded read to succeed during the outage, got %v", err)
		}
		if string(value) != "claims" {
			t.Fatalf("value = %q, want %q", value, "claims")
		}
	})

	t.Run("outage_with_memory_miss_stays_a_dependency_failure", func(t *testing.T) {
		store := NewFailoverStore(&fakePrimary{getErr: breakerOpen}, NewMemoryStore(), nil)
		_, err := store.Get(ctx, "k")

		if !IsUnavailable(err) {
			t.Fatalf("double miss during an outage must report ErrUnavailable, got %v", err)
		}
		// The dangerous alternative: reporting "not found" turns a cache outage
		// into a 401 and sends ops chasing the wrong tier.
		if IsMissing(err) {
			t.Fatalf("an unavailable store must never be reported as a missing token: %v", err)
		}
	})

	t.Run("token_minted_during_the_outage_survives_recovery", func(t *testing.T) {
		fallback := NewMemoryStore()
		// Written while the primary was unavailable (primaryStored=false): the
		// primary genuinely never saw this token, so serving it is correct.
		if err := fallback.SetWithOrigin(ctx, "k", []byte("minted-offline"), time.Minute, false); err != nil {
			t.Fatalf("seed fallback: %v", err)
		}

		primaryMissing := fmt.Errorf("%w: primary-miss", ErrNotFound)
		store := NewFailoverStore(&fakePrimary{getErr: primaryMissing}, fallback, nil)
		value, err := store.Get(ctx, "k")
		if err != nil {
			t.Fatalf("offline-minted token must survive recovery, got %v", err)
		}
		if string(value) != "minted-offline" {
			t.Fatalf("value = %q, want %q", value, "minted-offline")
		}
	})

	t.Run("primary_invalidation_is_not_resurrected_from_memory", func(t *testing.T) {
		fallback := NewMemoryStore()
		// primaryStored=true means the primary did hold this key, so a primary
		// "not found" is an authoritative invalidation (logout / single-device
		// eviction) and the local copy must not revive it.
		if err := fallback.SetWithOrigin(ctx, "k", []byte("stale"), time.Minute, true); err != nil {
			t.Fatalf("seed fallback: %v", err)
		}

		primaryMissing := fmt.Errorf("%w: primary-miss", ErrNotFound)
		store := NewFailoverStore(&fakePrimary{getErr: primaryMissing}, fallback, nil)
		if _, err := store.Get(ctx, "k"); !IsNotFound(err) {
			t.Fatalf("authoritative primary miss must stay ErrNotFound, got %v", err)
		}
	})

	t.Run("expired_primary_stays_expired", func(t *testing.T) {
		fallback := NewMemoryStore()
		if err := fallback.SetWithOrigin(ctx, "k", []byte("stale"), time.Minute, true); err != nil {
			t.Fatalf("seed fallback: %v", err)
		}

		primaryExpired := fmt.Errorf("%w: primary-expired", ErrExpired)
		store := NewFailoverStore(&fakePrimary{getErr: primaryExpired}, fallback, nil)
		if _, err := store.Get(ctx, "k"); !IsExpired(err) {
			t.Fatalf("expired primary must stay ErrExpired, got %v", err)
		}
	})

	t.Run("primary_hit_serves_and_mirrors_to_memory", func(t *testing.T) {
		fallback := NewMemoryStore()
		store := NewFailoverStore(&fakePrimary{value: []byte("fresh")}, fallback,
			func([]byte) time.Duration { return time.Minute })

		value, err := store.Get(ctx, "k")
		if err != nil || string(value) != "fresh" {
			t.Fatalf("primary hit must serve, got value=%q err=%v", value, err)
		}
		if _, _, memErr := fallback.GetWithMeta(ctx, "k"); memErr != nil {
			t.Fatalf("primary hit should mirror into the fallback, got %v", memErr)
		}
	})
}

// The store layer is the source of truth for the error classes the auth layer
// switches on, so they must stay distinguishable under wrapping.
func TestTokenStoreErrorClasses_StayDisjoint(t *testing.T) {
	wrappedUnavailable := fmt.Errorf("%w: get failed: %v", ErrUnavailable, errBreakerOpen)
	wrappedNotFound := fmt.Errorf("%w: auth:token:k", ErrNotFound)

	if !IsUnavailable(wrappedUnavailable) || IsMissing(wrappedUnavailable) {
		t.Fatalf("breaker-shaped unavailability must classify only as ErrUnavailable: %v", wrappedUnavailable)
	}
	if !IsMissing(wrappedNotFound) || IsUnavailable(wrappedNotFound) {
		t.Fatalf("a missing token must classify only as missing: %v", wrappedNotFound)
	}
	if !errors.Is(wrappedUnavailable, ErrUnavailable) {
		t.Fatal("the sentinel must survive wrapping for callers using errors.Is")
	}
}
