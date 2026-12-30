package httpdispatcher

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// goldenRecorder stands in for *testing.T so a test can observe that a helper
// failed instead of failing itself.
type goldenRecorder struct {
	failed bool
	msgs   []string
}

type goldenAbort struct{}

func (r *goldenRecorder) Errorf(format string, args ...any) {
	r.failed = true
	r.msgs = append(r.msgs, format)
}
func (r *goldenRecorder) FailNow()            { r.failed = true; panic(goldenAbort{}) }
func (r *goldenRecorder) Helper()             {}
func (r *goldenRecorder) Logf(string, ...any) {}
func runGoldenRecorded(fn func(t goldenTB)) *goldenRecorder {
	r := &goldenRecorder{}
	func() {
		defer func() {
			if p := recover(); p != nil {
				if _, ok := p.(goldenAbort); !ok {
					panic(p)
				}
			}
		}()
		fn(r)
	}()
	return r
}

// TestGoldenHelperFailsOnDrift is the can-fail proof for every golden built on
// the helper: a match passes, a changed byte fails, a missing file fails, and
// only the explicit update switch writes.
func TestGoldenHelperFailsOnDrift(t *testing.T) {
	dir := t.TempDir()
	want := goldenRender(t, map[string]int{"a": 1})
	require.NoError(t, os.WriteFile(filepath.Join(dir, "x.golden.json"), want, 0o644))

	t.Run("match passes", func(t *testing.T) {
		r := runGoldenRecorded(func(g goldenTB) { assertGoldenFileIn(g, dir, "x.golden.json", want) })
		require.False(t, r.failed, "identical bytes must pass")
	})
	t.Run("changed value fails", func(t *testing.T) {
		got := goldenRender(t, map[string]int{"a": 2})
		r := runGoldenRecorded(func(g goldenTB) { assertGoldenFileIn(g, dir, "x.golden.json", got) })
		require.True(t, r.failed, "a changed value must fail")
	})
	t.Run("whitespace-only change fails", func(t *testing.T) {
		got := append(append([]byte{}, want...), '\n')
		r := runGoldenRecorded(func(g goldenTB) { assertGoldenFileIn(g, dir, "x.golden.json", got) })
		require.True(t, r.failed, "the comparison is byte-exact, not semantic")
	})
	t.Run("missing file fails", func(t *testing.T) {
		r := runGoldenRecorded(func(g goldenTB) { assertGoldenFileIn(g, dir, "absent.golden.json", want) })
		require.True(t, r.failed, "a missing golden must fail, not match an empty value")
		_, err := os.Stat(filepath.Join(dir, "absent.golden.json"))
		require.True(t, os.IsNotExist(err), "verifying must never create the file")
	})
	t.Run("update switch writes and then matches", func(t *testing.T) {
		t.Setenv(dispatcherGoldenUpdate, "1")
		r := runGoldenRecorded(func(g goldenTB) { assertGoldenFileIn(g, dir, "new.golden.json", want) })
		require.False(t, r.failed)
		written, err := os.ReadFile(filepath.Join(dir, "new.golden.json"))
		require.NoError(t, err)
		require.Equal(t, string(want), string(written))
	})
}
