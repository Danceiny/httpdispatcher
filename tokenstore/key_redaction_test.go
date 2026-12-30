package tokenstore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// HB-HARDEN-007 (#30901), secret_and_redaction_handling: session store keys end
// with the bearer token id itself (family + opaque id; the client presents the
// same id behind its own prefix), so a raw key in a log line persists a usable
// credential. The log stream proved it: one day's PROD shard held 90 lines
// carrying the same session id. Masking is family-agnostic — it keeps the family
// prefix and a correlatable head/tail of the trailing segment.
func TestLogSafeKey_NeverLogsCredentialMaterial(t *testing.T) {
	id := redactionSampleID
	key := sampleKeyFamily + id

	got := logSafeKey(key)

	if strings.Contains(got, id) {
		t.Fatalf("the full id must never appear in a log line, got %q", got)
	}
	if !strings.HasPrefix(got, sampleKeyFamily) {
		t.Fatalf("the key family must stay readable for operators, got %q", got)
	}
	// Head and tail keep the value correlatable against a client-reported id
	// without reconstructing it.
	for _, part := range []string{id[:6], id[len(id)-4:]} {
		if !strings.Contains(got, part) {
			t.Fatalf("expected %q to remain for correlation, got %q", part, got)
		}
	}
}

// The errors a store returns name the key they failed on, and callers log those
// errors verbatim: failover.go's own lines print the error right next to a masked
// key=, so a raw key inside the error text put the credential back on the very
// line that masks it (hotel-be#34978). Every such error names its key the way
// logSafeKey renders it, and still matches its sentinel.
func TestStoreErrorsNameTheirKeyMasked(t *testing.T) {
	ctx := context.Background()
	missing := sampleKeyFamily + redactionSampleID
	expired := sampleKeyFamily + "id-" + strings.Repeat("z", 32)

	client, _ := newMiniClient(t, true)
	redisStore := NewRedisStore(client)
	// A plain go-redis client reports a missing key as red.Nil, go-zero's as an empty string.
	nilClient, _ := newMiniClient(t, false)

	memory := NewMemoryStore()
	// The first write starts the store's cleanup clock. An entry that is already past
	// its ttl then stays in the map, where Get, Refresh and Update find it expired
	// (each of them removes it, so it is put back before every call).
	if err := memory.Set(ctx, sampleKeyFamily+"clock", []byte("v"), time.Hour); err != nil {
		t.Fatalf("start the cleanup clock: %v", err)
	}
	seedExpired := func() {
		t.Helper()
		if err := memory.Set(ctx, expired, []byte("v"), -time.Minute); err != nil {
			t.Fatalf("seed an expired entry: %v", err)
		}
	}

	cases := []struct {
		name     string
		run      func() error
		sentinel error
		key      string
	}{
		{"memory get, missing", func() error { _, _, err := memory.GetWithMeta(ctx, missing); return err }, ErrNotFound, missing},
		{"memory get, expired", func() error { seedExpired(); _, _, err := memory.GetWithMeta(ctx, expired); return err }, ErrExpired, expired},
		{"memory refresh, missing", func() error { return memory.Refresh(ctx, missing, time.Hour) }, ErrNotFound, missing},
		{"memory refresh, expired", func() error { seedExpired(); return memory.Refresh(ctx, expired, time.Hour) }, ErrExpired, expired},
		{"memory update, missing", func() error { return memory.Update(ctx, missing, []byte("v")) }, ErrNotFound, missing},
		{"memory update, expired", func() error { seedExpired(); return memory.Update(ctx, expired, []byte("v")) }, ErrExpired, expired},
		{"redis get, empty string", func() error { _, err := redisStore.Get(ctx, missing); return err }, ErrNotFound, missing},
		{"redis get, red.Nil", func() error { _, err := NewRedisStore(nilClient).Get(ctx, missing); return err }, ErrNotFound, missing},
		{"redis refresh", func() error { return redisStore.Refresh(ctx, missing, time.Hour) }, ErrNotFound, missing},
		{"redis update", func() error { return redisStore.Update(ctx, missing, []byte("v")) }, ErrNotFound, missing},
	}
	for _, c := range cases {
		err := c.run()
		if !errors.Is(err, c.sentinel) {
			t.Fatalf("%s: err = %v, want it to match %v", c.name, err, c.sentinel)
		}
		got := err.Error()
		if strings.Contains(got, c.key) {
			t.Fatalf("%s: the error text carries the raw key: %q", c.name, got)
		}
		if want := logSafeKey(c.key); !strings.Contains(got, want) {
			t.Fatalf("%s: the error should still name its key, masked as %q: %q", c.name, want, got)
		}
	}
}

func TestLogSafeKey_LeavesShortAndShapeLessKeysAlone(t *testing.T) {
	// A short key carries no credential material to leak, and mangling it would
	// only make logs harder to read.
	for _, key := range []string{"", "k4", sampleKeyFamily, "session", "a:b"} {
		if got := logSafeKey(key); got != key {
			t.Fatalf("logSafeKey(%q) = %q, want it unchanged", key, got)
		}
	}
}

// The two ownership classes stay distinguishable in logs at the *level* that
// drives alerting: an ordinary unknown token (authoritative miss) is no longer
// emitted at WARN, while a genuine store outage still is. The host's log counter
// fires for Warn and above, so the level is what separates a bad client token
// from a store incident.
func TestFailoverStore_AuthoritativeMissIsNotWarnLevel(t *testing.T) {
	ctx := context.Background()
	lines := recordLogs(t)

	missing := fmt.Errorf("%w: primary-miss", ErrNotFound)
	store := NewFailoverStore(&keyRedactionPrimary{getErr: missing}, NewMemoryStore(), nil)
	if _, err := store.Get(ctx, sampleKeyFamily+redactionSampleID); !IsNotFound(err) {
		t.Fatalf("expected an authoritative miss, got %v", err)
	}
	if got := lines.levels("warn"); len(got) != 0 {
		t.Fatalf("an unknown token must not warn (it would look like a store outage), got %v", got)
	}
	if got := lines.levels("info"); len(got) != 1 {
		t.Fatalf("the miss is still recorded, at info level, got %v", lines.all)
	}

	// Positive control: a real outage that is served from the memory fallback
	// still warns, so the assertion above cannot pass by the recorder being
	// broken. (An outage with nothing to serve returns ErrUnavailable instead of
	// logging here; the caller turns that into an ERROR, which is what alerting
	// keys on.)
	fallback := NewMemoryStore()
	if err := fallback.SetWithOrigin(ctx, sampleKeyFamily+redactionSampleID, []byte("claims"), time.Minute, true); err != nil {
		t.Fatalf("seed fallback: %v", err)
	}
	outage := NewFailoverStore(&keyRedactionPrimary{getErr: fmt.Errorf("%w: redis down", ErrUnavailable)}, fallback, nil)
	value, err := outage.Get(ctx, sampleKeyFamily+redactionSampleID)
	if err != nil {
		t.Fatalf("the outage must be served from the memory fallback, got %v", err)
	}
	if string(value) != "claims" {
		t.Fatalf("value = %q, want the seeded claims", value)
	}
	if got := lines.levels("warn"); len(got) != 1 {
		t.Fatalf("a store outage must still warn, got %v", lines.all)
	}
}

// Synthetic sample id, assembled at runtime so it can never be mistaken for (or
// scanned as) a real one: the point is the shape — a long opaque id after the
// key family prefix.
const sampleKeyFamily = "cache:sample:"

var redactionSampleID = "id-" + strings.Repeat("y", 32)

type keyRedactionPrimary struct {
	getErr error
}

func (p *keyRedactionPrimary) Set(context.Context, string, []byte, time.Duration) error { return nil }

func (p *keyRedactionPrimary) Get(context.Context, string) ([]byte, error) { return nil, p.getErr }

func (p *keyRedactionPrimary) Delete(context.Context, string) error { return nil }

func (p *keyRedactionPrimary) Refresh(context.Context, string, time.Duration) error { return nil }

func (p *keyRedactionPrimary) Update(context.Context, string, []byte) error { return nil }
