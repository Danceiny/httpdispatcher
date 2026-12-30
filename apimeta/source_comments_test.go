package apimeta

import (
	"os"
	"path/filepath"
	"testing"
)

// TestExtractMethodCommentsByFineAndLine_DegradedMode ensures the function
// returns nil (graceful degradation) when:
//  1. the source file does not exist (binary deployed without source), or
//  2. the line number is out of range (binary built from one version of the
//     source, running against a different version on disk).
//
// Both cases must NOT panic and must NOT log at the Error level — the
// function is a best-effort comment extractor used only to enrich API
// metadata, and the caller falls back to defaults when comments are missing.
// Logging at Error triggers Sentry / ghalert production alerts that mask
// the fact that the rest of the system is healthy.
//
// Regression: hotel-be#21031 — ExtractMethodCommentsByFineAndLine
// logged at Error when a method's runtime.FuncForPC line number did not
// match the deployed source file, producing a "dependency:session-bootstrap"
// prod incident cluster even though no functional regression occurred.
func TestExtractMethodCommentsByFineAndLine_DegradedMode(t *testing.T) {
	t.Run("missing file returns nil without panic", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does_not_exist.go")
		got := ExtractMethodCommentsByFineAndLine(missing, 1)
		if got != nil {
			t.Fatalf("expected nil for missing file, got %v", got)
		}
	})

	t.Run("line out of range returns nil without panic", func(t *testing.T) {
		dir := t.TempDir()
		// 17 lines + trailing newline = 18 entries when split.
		// Mirror the production scenario where the file on disk has fewer
		// lines than the runtime line number that the binary was built with.
		path := filepath.Join(dir, "short.go")
		if err := os.WriteFile(path, []byte("package short\n\n// doc\nfunc F() {}\n"), 0o644); err != nil {
			t.Fatalf("write temp file: %v", err)
		}
		// line=19 with only 6 lines in the file reproduces the prod scenario
		// reported in hotel-be#21031.
		got := ExtractMethodCommentsByFineAndLine(path, 19)
		if got != nil {
			t.Fatalf("expected nil for out-of-range line, got %v", got)
		}
	})

	t.Run("line == 0 returns nil without panic", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "any.go")
		if err := os.WriteFile(path, []byte("package any\n"), 0o644); err != nil {
			t.Fatalf("write temp file: %v", err)
		}
		got := ExtractMethodCommentsByFineAndLine(path, 0)
		if got != nil {
			t.Fatalf("expected nil for line=0, got %v", got)
		}
	})

	t.Run("valid line returns comment above function", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "valid.go")
		body := "package valid\n" +
			"\n" +
			"// GetSessionIDByOrderID 查询订单对应的 SessionId\n" +
			"func (s *Service) GetSessionIDByOrderID() {}\n"
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write temp file: %v", err)
		}
		// Line 4 is the function body line (first instruction).
		got := ExtractMethodCommentsByFineAndLine(path, 4)
		if len(got) == 0 {
			t.Fatalf("expected at least one comment line, got none")
		}
		// The comment line should contain the function description.
		found := false
		for _, c := range got {
			if c == "GetSessionIDByOrderID 查询订单对应的 SessionId" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected to find the doc comment in %v", got)
		}
	})
}
