package apimeta

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ExtractMethodComments is the version of the extractor for a caller that must know
// when it found nothing because it could not look. It reads the same comments as
// ExtractMethodCommentsByFineAndLine and says why when it cannot.
func TestExtractMethodCommentsSaysWhyItFoundNothing(t *testing.T) {
	dir := t.TempDir()

	t.Run("a file that cannot be read", func(t *testing.T) {
		missing := filepath.Join(dir, "does_not_exist.go")
		got, err := ExtractMethodComments(missing, 3)
		var se *SourceError
		if !errors.As(err, &se) {
			t.Fatalf("want a *SourceError, got %v", err)
		}
		if got != nil || se.File != missing || se.Line != 3 || se.Total != 0 {
			t.Fatalf("got comments=%v error=%+v", got, se)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the read error is the cause: %v", err)
		}
		if !strings.Contains(err.Error(), "source file unreadable") || !strings.Contains(err.Error(), missing) {
			t.Fatalf("message %q", err)
		}
	})

	t.Run("a line past the end of the file, and line zero", func(t *testing.T) {
		short := filepath.Join(dir, "short.go")
		if err := os.WriteFile(short, []byte("package short\n\n// doc\nfunc F() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, line := range []int{99, 0, -1} {
			got, err := ExtractMethodComments(short, line)
			var se *SourceError
			if !errors.As(err, &se) {
				t.Fatalf("line %d: want a *SourceError, got %v", line, err)
			}
			if got != nil || se.Total != 5 || se.Err != nil {
				t.Fatalf("line %d: comments=%v error=%+v (the file has 4 lines and a trailing newline, 5 entries)", line, got, se)
			}
			if !strings.Contains(err.Error(), "line out of range") {
				t.Fatalf("message %q", err)
			}
		}
	})

	t.Run("the same comments as the lenient extractor, and no comments is not an error", func(t *testing.T) {
		src := filepath.Join(dir, "layouts.go")
		body := "package layouts\n" + // 1
			"\n" + // 2
			"// First\n" + // 3
			"// @permission: manage_x\n" + // 4
			"func (s *S) Guarded() {}\n" + // 5
			"\n" + // 6
			"func (s *S) Bare() {}\n" + // 7
			"\n" + // 8
			"/* @auth: false */\n" + // 9
			"func (s *S) Open() {}\n" // 10
		if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		for line := 1; line <= 10; line++ {
			want := ExtractMethodCommentsByFineAndLine(src, line)
			got, err := ExtractMethodComments(src, line)
			if err != nil {
				t.Fatalf("line %d: %v", line, err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("line %d: lenient=%v strict=%v", line, want, got)
			}
		}
		bare := filepath.Join(dir, "bare.go")
		if err := os.WriteFile(bare, []byte("package bare\n\nfunc F() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := ExtractMethodComments(bare, 3)
		if err != nil || len(got) != 0 {
			t.Fatalf("a method with no comments: %v, %v", got, err)
		}
		got, _ = ExtractMethodComments(src, 5)
		if !reflect.DeepEqual(got, []string{"First", "@permission: manage_x"}) {
			t.Fatalf("got %v", got)
		}
	})
}

// The lenient extractor still warns, with the same two texts, and answers nil: the
// two diagnostics are what an operator greps for.
func TestLenientExtractorKeepsItsWarnings(t *testing.T) {
	var warned []string
	SetWarnf(func(format string, args ...any) { warned = append(warned, fmt.Sprintf(format, args...)) })
	t.Cleanup(func() { SetWarnf(nil) })

	dir := t.TempDir()
	missing := filepath.Join(dir, "gone.go")
	if got := ExtractMethodCommentsByFineAndLine(missing, 2); got != nil {
		t.Fatalf("got %v", got)
	}
	short := filepath.Join(dir, "short.go")
	if err := os.WriteFile(short, []byte("package short\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ExtractMethodCommentsByFineAndLine(short, 50); got != nil {
		t.Fatalf("got %v", got)
	}
	if len(warned) != 2 ||
		!strings.HasPrefix(warned[0], "ExtractMethodCommentsByFineAndLine: source file unreadable, file="+missing+", line=2, err=") ||
		warned[1] != "ExtractMethodCommentsByFineAndLine: line out of range (likely source/binary drift), file="+short+", line=50, total=2" {
		t.Fatalf("warnings: %q", warned)
	}

	warned = nil
	if _, err := ExtractMethodComments(missing, 2); err == nil || len(warned) != 0 {
		t.Fatalf("the strict extractor returns the error and does not warn: %v %q", err, warned)
	}
}
