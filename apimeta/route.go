package apimeta

import "strings"

// SmartResolveApiPath is the router's own copy of docgen's route convention
// (route.Resolve of github.com/Danceiny/docgen). The router must not import docgen, so the rule is
// written twice and held together by the conformance tests in build/docgen.
func SmartResolveApiPath(serviceName, methodName, docPath, prefix string) (out string) {
	if strings.HasPrefix(docPath, prefix) {
		return docPath
	}
	methodPath := func() string {
		if v := docPath; v != "" {
			return v
		}
		return methodName
	}()
	methodPath = strings.TrimPrefix(methodPath, "/")
	srvN := strings.Split(serviceName, "/")
	for _, srv := range srvN {
		if strings.HasPrefix(methodPath, srv) { // user, user/tenant
			methodPath = strings.TrimPrefix(methodPath, srv)
			methodPath = strings.TrimPrefix(methodPath, "/")
		}
	}
	methodPath = lowerFirst(methodPath)
	return prefix + "/" + serviceName + "/" + methodPath
}

func lowerFirst(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToLower(s[0:1]) + s[1:]
}
