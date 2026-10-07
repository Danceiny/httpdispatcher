package httpdispatcher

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

// The dispatcher logs through lg, a Logger of plain functions that
// hotel_infra.go fills with hotel/common/log's own functions. That shape is what
// keeps every line attributed to the dispatcher line that logged it:
// hotel/common/log names the caller by walking a fixed number of stack frames,
// and the name feeds alert rules (common/ghalert keys on
// common/httpdispatcher/unified_auth.go), Sentry filters and the per-caller log
// counter. These tests pin that, and pin the one thing the function-value shape
// gives up: go vet's printf check no longer sees the call sites.

// TestDefaultLoggerWritesThroughSlog covers a binary that never installs a
// Logger: every line still appears, at the level it was logged.
func TestDefaultLoggerWritesThroughSlog(t *testing.T) {
	prevLogger, prevSlog := lg, slog.Default()
	t.Cleanup(func() { lg = prevLogger; slog.SetDefault(prevSlog) })

	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	SetLogger(Logger{})

	ctx := context.Background()
	lg.Debug("plain %d", 1)
	lg.Debugc(ctx, "debug %s", "d")
	lg.Infoc(ctx, "info %s", "i")
	lg.Warnc(ctx, "warn %s", "w")
	lg.Errorc(ctx, "error %s", "e")

	out := buf.String()
	for _, want := range []string{
		`level=DEBUG msg="plain 1"`,
		`level=DEBUG msg="debug d"`,
		`level=INFO msg="info i"`,
		`level=WARN msg="warn w"`,
		`level=ERROR msg="error e"`,
	} {
		require.Contains(t, out, want)
	}
}

// TestSetLoggerReplacesOnlyWhatItIsGiven: a host that supplies one function keeps
// the default for the rest, and SetLogger(Logger{}) restores every default.
func TestSetLoggerReplacesOnlyWhatItIsGiven(t *testing.T) {
	prev := lg
	t.Cleanup(func() { lg = prev })

	var warned []string
	SetLogger(Logger{Warnc: func(_ context.Context, format string, args ...any) {
		warned = append(warned, fmt.Sprintf(format, args...))
	}})
	lg.Warnc(context.Background(), "custom %d", 7)
	require.Equal(t, []string{"custom 7"}, warned)

	var buf bytes.Buffer
	prevSlog := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prevSlog) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	lg.Errorc(context.Background(), "still default %s", "ok")
	require.Contains(t, buf.String(), `msg="still default ok"`)
	require.Len(t, warned, 1, "Errorc must not reach the custom Warnc")

	SetLogger(Logger{})
	lg.Warnc(context.Background(), "back to default")
	require.Len(t, warned, 1, "SetLogger(Logger{}) restores the default Warnc")
}

// ---- printf arity -----------------------------------------------------------

// TestLoggerCallSitesMatchTheirFormats stands in for go vet's printf check,
// which cannot follow a call through a function-typed field. For every
// lg.Debug/Debugc/Infoc/Warnc/Errorc call in the package whose format is a string
// literal, the number of conversions must equal the number of arguments.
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
	require.Greater(t, checked, 80, "the scan should see the dispatcher's log calls; if the logger was renamed, update this test")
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
	require.Empty(t, check(`lg.Debug("registered %d APIs:\n%s", 1, "x")`))
	require.Empty(t, check(`lg.Infoc(ctx, "100%% done")`))
	require.Empty(t, check(`lg.Infoc(ctx, "width %*d", 4, 1)`))
	require.Empty(t, check(`lg.Errorc(ctx, "variadic %v %v", args...)`), "a spread call cannot be counted")
	require.Empty(t, check(`lg.Warnc(ctx, format, err)`), "a non-literal format cannot be checked")
	require.Len(t, check(`lg.Warnc(ctx, "missing arg %v and %v", err)`), 1)
	require.Len(t, check(`lg.Errorc(ctx, "extra arg", err)`), 1)
	require.Len(t, check(`lg.Debug("no verb", 1)`), 1)
	require.Len(t, check(`lg.Infoc(ctx, "width %*d", 1)`), 1)
}

// loggerFormatProblems returns how many lg.* calls with a literal format file
// holds and the ones whose conversions and arguments disagree.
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
		if !ok || recv.Name != "lg" {
			return true
		}
		formatAt := 1
		switch sel.Sel.Name {
		case "Debug":
			formatAt = 0
		case "Debugc", "Infoc", "Warnc", "Errorc":
		default:
			return true
		}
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
		conversions, countable := countConversions(format)
		if !countable {
			return true
		}
		checked++
		if got := len(call.Args) - formatAt - 1; got != conversions {
			problems = append(problems, fmt.Sprintf("%s: lg.%s has %d conversion(s) in %q but %d argument(s)",
				fset.Position(call.Pos()), sel.Sel.Name, conversions, format, got))
		}
		return true
	})
	return checked, problems
}

// countConversions counts the arguments a Printf-style format consumes: one per
// verb plus one per '*' width or precision. It reports countable=false for
// explicit argument indexes ("%[2]d"), which it does not model.
func countConversions(format string) (n int, countable bool) {
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		if i >= len(format) {
			return n, true
		}
		if format[i] == '%' {
			continue
		}
		for i < len(format) && strings.ContainsRune("+-# 0", rune(format[i])) {
			i++
		}
		for i < len(format) && (format[i] == '*' || format[i] == '.' || (format[i] >= '0' && format[i] <= '9') || format[i] == '[') {
			switch format[i] {
			case '[':
				return 0, false
			case '*':
				n++
			}
			i++
		}
		if i < len(format) {
			n++ // the verb
		}
	}
	return n, true
}
