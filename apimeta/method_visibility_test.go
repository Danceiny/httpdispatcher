package apimeta

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseMethodCommentAPIDocHidden(t *testing.T) {
	meta := ParseMethodComment([]string{
		"// Internal helper",
		"// @apidoc: -",
	})

	require.Equal(t, "-", meta.APIDoc)
	require.True(t, ShouldSkipHTTPRegistration(meta))
}

func TestShouldSkipHTTPRegistrationOnlyForExplicitDash(t *testing.T) {
	require.False(t, ShouldSkipHTTPRegistration(nil))
	require.False(t, ShouldSkipHTTPRegistration(&MethodMeta{}))
	require.False(t, ShouldSkipHTTPRegistration(&MethodMeta{APIDoc: "internal"}))
	require.True(t, ShouldSkipHTTPRegistration(&MethodMeta{APIDoc: " - "}))
}
