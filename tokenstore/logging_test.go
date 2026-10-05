package tokenstore

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type loggedLine struct{ level, msg string }

// recorded is what a recording Logger saw, in order.
type recorded struct{ all []loggedLine }

// levels returns the messages logged at level.
func (r *recorded) levels(level string) []string {
	var out []string
	for _, l := range r.all {
		if l.level == level {
			out = append(out, l.msg)
		}
	}
	return out
}

// recordLogs installs a Logger that records instead of writing, and restores the
// defaults when the test ends.
func recordLogs(t *testing.T) *recorded {
	t.Helper()
	rec := &recorded{}
	SetLogger(Logger{
		Infoc: func(_ context.Context, format string, args ...any) {
			rec.all = append(rec.all, loggedLine{"info", fmt.Sprintf(format, args...)})
		},
		Warnc: func(_ context.Context, format string, args ...any) {
			rec.all = append(rec.all, loggedLine{"warn", fmt.Sprintf(format, args...)})
		},
	})
	t.Cleanup(func() { SetLogger(Logger{}) })
	return rec
}

// TestDefaultLoggerWritesThroughSlog covers a binary that never installs a
// Logger: every line still appears, at the level it was logged.
func TestDefaultLoggerWritesThroughSlog(t *testing.T) {
	prevSlog := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prevSlog) })

	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	SetLogger(Logger{})

	ctx := context.Background()
	lg.Infoc(ctx, "info %s", "i")
	lg.Warnc(ctx, "warn %s", "w")

	out := buf.String()
	require.Contains(t, out, `level=INFO msg="info i"`)
	require.Contains(t, out, `level=WARN msg="warn w"`)
}

// TestSetLoggerReplacesOnlyWhatItIsGiven: a host that supplies one function keeps
// the default for the other, and SetLogger(Logger{}) restores both.
func TestSetLoggerReplacesOnlyWhatItIsGiven(t *testing.T) {
	prevSlog := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prevSlog); SetLogger(Logger{}) })

	var warned []string
	SetLogger(Logger{Warnc: func(_ context.Context, format string, args ...any) {
		warned = append(warned, fmt.Sprintf(format, args...))
	}})
	lg.Warnc(context.Background(), "custom %d", 7)
	require.Equal(t, []string{"custom 7"}, warned)

	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	lg.Infoc(context.Background(), "still default %s", "ok")
	require.Contains(t, buf.String(), `msg="still default ok"`)
	require.Len(t, warned, 1, "Infoc must not reach the custom Warnc")

	SetLogger(Logger{})
	lg.Warnc(context.Background(), "back to default")
	require.Len(t, warned, 1, "SetLogger(Logger{}) restores the default Warnc")
}

// TestLoggerCallSitesMatchTheirFormats stands in for go vet's printf check, which
// cannot follow a call through a function-typed field. For every lg.Infoc and
// lg.Warnc call in the package whose format is a string literal, the number of
// conversions must equal the number of arguments.
func TestLoggerCallSitesMatchTheirFormats(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	checked := 0
	var problems []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		require.NoError(t, err)
		n, found := loggerFormatProblems(fset, file)
		checked += n
		problems = append(problems, found...)
	}
	require.GreaterOrEqual(t, checked, 9, "failover.go logs through lg nine times; if the logger was renamed, update this test")
	require.Empty(t, problems, "format and arguments disagree")
}

// TestLoggerFormatCheckCanFail proves the check above is not vacuous.
func TestLoggerFormatCheckCanFail(t *testing.T) {
	check := func(body string) []string {
		t.Helper()
		src := "package p\nfunc f(ctx context.Context, err error) {\n" + body + "\n}\n"
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
		require.NoError(t, err)
		_, problems := loggerFormatProblems(fset, file)
		return problems
	}
	require.Empty(t, check(`lg.Warnc(ctx, "a=%v b=%d", err, 1)`))
	require.Empty(t, check(`lg.Infoc(ctx, "100%% done")`))
	require.Empty(t, check(`lg.Warnc(ctx, format, err)`), "a non-literal format cannot be checked")
	require.Len(t, check(`lg.Warnc(ctx, "missing arg %v and %v", err)`), 1)
	require.Len(t, check(`lg.Infoc(ctx, "extra arg", err)`), 1)
}

// loggerFormatProblems returns how many lg.Infoc and lg.Warnc calls with a
// literal format file holds and the ones whose conversions and arguments disagree.
func loggerFormatProblems(fset *token.FileSet, file *ast.File) (checked int, problems []string) {
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		recv, ok := sel.X.(*ast.Ident)
		if !ok || recv.Name != "lg" || (sel.Sel.Name != "Infoc" && sel.Sel.Name != "Warnc") {
			return true
		}
		const formatAt = 1
		if len(call.Args) <= formatAt || call.Ellipsis.IsValid() {
			return true
		}
		lit, ok := call.Args[formatAt].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		format, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		checked++
		if got, want := len(call.Args)-formatAt-1, countVerbs(format); got != want {
			problems = append(problems, fmt.Sprintf("%s: lg.%s has %d conversion(s) in %q but %d argument(s)",
				fset.Position(call.Pos()), sel.Sel.Name, want, format, got))
		}
		return true
	})
	return checked, problems
}

// countVerbs counts the conversions in a Printf-style format. The stores' own
// formats use plain verbs only (%v, %s), so width, precision and argument
// indexes are not modelled.
func countVerbs(format string) int {
	n := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		if i < len(format) && format[i] != '%' {
			n++
		}
	}
	return n
}
