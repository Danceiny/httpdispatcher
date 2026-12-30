package apimeta

import (
	"fmt"
	"testing"
)

// The path of a route is the text of its @path line, as written. A path with
// parameters in braces is accepted as it stands: nothing is reported for it and
// parsing goes on. The code used to look for the braces in a branch with nothing in
// it; deleting that branch (staticcheck SA9003) changed no result, and this test is
// what says so from inside the package, whose own tests did not reach the @path case.
func TestParseMethodCommentKeepsThePathAsWritten(t *testing.T) {
	var warned []string
	SetWarnf(func(format string, args ...any) { warned = append(warned, fmt.Sprintf(format, args...)) })
	t.Cleanup(func() { SetWarnf(nil) })

	cases := []struct {
		name     string
		comments []string
		want     string
	}{
		{"a plain path", []string{"// @path: /v1/hotels/list"}, "/v1/hotels/list"},
		{"parameters in braces stay as written", []string{"// @path: /v1/hotels/{id}/rates"}, "/v1/hotels/{id}/rates"},
		{"a lone closing brace stays as well", []string{"// @path: /v1/x}"}, "/v1/x}"},
		{"space around the path goes", []string{"//   @path:   /v1/a   "}, "/v1/a"},
		{"a block comment line reads the same way", []string{"/* @path: /v1/b */"}, "/v1/b"},
		{"the last @path line wins", []string{"// @path: /first", "// @path: /second"}, "/second"},
		{"no @path line leaves it empty", []string{"// @permission: a.b"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ParseMethodComment(c.comments).Path; got != c.want {
				t.Fatalf("Path = %q, want %q", got, c.want)
			}
		})
	}
	if len(warned) != 0 {
		t.Fatalf("parsing @path lines reported %q, and nothing is meant to be reported", warned)
	}
}
