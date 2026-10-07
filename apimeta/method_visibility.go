package apimeta

import "strings"

// ShouldSkipHTTPRegistration reports whether a method is explicitly marked as
// documentation/API hidden and should not be exposed through the HTTP dispatcher.
func ShouldSkipHTTPRegistration(meta *MethodMeta) bool {
	if meta == nil {
		return false
	}
	return strings.TrimSpace(meta.APIDoc) == "-"
}
