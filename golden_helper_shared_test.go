package httpdispatcher

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/stretchr/testify/require"
)

// The golden corpus under testdata/golden pins the byte-level surface of the
// dispatcher that outlives a deploy: the claims inside live JWT cookies and
// Redis token records, cache keys, error envelopes, header parsing and field
// filtering. The package is being split into a hotel-free engine and a hotel
// facade; every step of that split must leave these files untouched, because
// old and new pods share Redis and cookies stay valid across a rolling deploy.
//
// Regenerate with UPDATE_DISPATCHER_GOLDEN=1 only for an intentional behaviour
// change, never for a refactor. A refactor commit that needs a golden diff is
// not behaviour-neutral and must not land as one.
//
// Rules for a golden test:
//   - nothing time-dependent or random reaches the file: build inputs from
//     goldenFixedTime and replace generated IDs with placeholders;
//   - a golden that cannot fail proves nothing: break the code under test once
//     and watch the test go red before committing it.
const (
	dispatcherGoldenDir    = "testdata/golden"
	dispatcherGoldenUpdate = "UPDATE_DISPATCHER_GOLDEN"
)

// goldenFixedTime is the one instant golden inputs are built from.
var goldenFixedTime = time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)

// goldenTB is the slice of testing.TB the golden helpers need. It is an
// interface so the helpers themselves can be run against a recorder and shown
// to fail.
type goldenTB interface {
	require.TestingT
	Helper()
	Logf(format string, args ...any)
}

// goldenRender renders v as indented JSON with HTML escaping off, so tables of
// cases read the way the values are written. Struct fields keep declaration
// order and map keys are sorted, which makes the output deterministic.
func goldenRender(t goldenTB, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	require.NoError(t, enc.Encode(v))
	return buf.Bytes()
}

func assertGoldenFileIn(t goldenTB, dir, file string, got []byte) {
	t.Helper()
	path := filepath.Join(dir, file)
	if os.Getenv(dispatcherGoldenUpdate) == "1" {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, got, 0o644))
		t.Logf("updated %s", path)
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing golden %s; run with %s=1 only for an intentional behaviour change", path, dispatcherGoldenUpdate)
	require.Equal(t, string(want), string(got),
		"%s changed: a refactor must leave it byte-identical; regenerate with %s=1 only for an intentional behaviour change",
		path, dispatcherGoldenUpdate)
}
