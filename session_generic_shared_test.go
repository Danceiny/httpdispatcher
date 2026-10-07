package httpdispatcher

import "strings"

type toyUser struct {
	Name    string `json:"name"`
	Machine bool   `json:"machine,omitempty"`
	Secret  string `json:"secret,omitempty"`
	Echo    string `json:"echo,omitempty"`  // what ForClaims saw of Secret
	Scope   string `json:"scope,omitempty"` // set by ForClaims
}

// toyOps is deliberately unlike the hotel's: a user with no name is "absent", a name
// that starts with an underscore is a principal without a valid ID, the ID text
// carries a prefix, and ForClaims records what Redact left of the secret, so the
// order of the two is observable.
var toyOps = SessionOps[toyUser, string]{
	ID:       func(u toyUser) string { return u.Name },
	ValidID:  func(id string) bool { return id != "" && !strings.HasPrefix(id, "_") },
	FormatID: func(id string) string { return "u:" + id },
	Key:      func(u toyUser) string { return u.Name + "@toy" },
	Present:  func(u toyUser) bool { return u.Name != "" },
	IsAPI:    func(u toyUser) bool { return u.Machine },
	ForClaims: func(u toyUser) toyUser {
		u.Echo = u.Secret
		u.Scope = "session"
		return u
	},
	Redact: func(u toyUser) toyUser {
		u.Secret = ""
		return u
	},
}
