package httpdispatcher

import (
	"context"
	"fmt"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestJSONStringWarnsAboutOversizedValuesAndNamesTheCaller keeps the operator
// signal the original emitted: a value that encodes to 10 KiB or more is logged
// as a warning that names the function that asked for it.
func TestJSONStringWarnsAboutOversizedValuesAndNamesTheCaller(t *testing.T) {
	prev := lg
	t.Cleanup(func() { lg = prev })
	var warned []string
	SetLogger(Logger{Warnc: func(_ context.Context, format string, args ...any) {
		warned = append(warned, fmt.Sprintf(format, args...))
	}})

	small := jsonString(dxPoint{X: 1})
	require.NotEmpty(t, small)
	require.Empty(t, warned, "a small value is silent")

	big := jsonString(dxBig())
	require.GreaterOrEqual(t, len(big), jsonSizeWarningBytes)
	require.Len(t, warned, 1)
	require.Contains(t, warned[0], "ToJSON too big ")
	// the name of this function as the runtime spells it, import path included, wherever the
	// package is built
	pc, _, _, _ := runtime.Caller(0)
	require.Contains(t, warned[0], "caller="+runtime.FuncForPC(pc).Name(),
		"the warning names the function that asked for the encoding, as utils.ToJSON does")

	warned = nil
	require.Equal(t, "", jsonString(make(chan int)), "an unencodable value yields an empty string")
}
