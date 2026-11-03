package httpdispatcher

import "fmt"

// SessionOps is what the session layer needs to know about the principal a session
// carries, handed over as functions so that the layer never names the host's user
// type. P is the principal (hotel: *domain.User) and ID is what identifies one
// (hotel: types.ID). The host builds one value and gives it to the plugin and to
// the token store; every field is required, and the constructors refuse a value
// with a hole in it rather than let a request find the nil.
type SessionOps[P any, ID comparable] struct {
	// ID is the principal's identity.
	ID func(P) ID
	// ValidID reports whether an identity names a principal (hotel: it is positive).
	// A session whose principal has no valid ID is not indexed by user, so it can be
	// neither marked for refresh nor revoked with the user's other sessions.
	ValidID func(ID) bool
	// FormatID writes an identity as text: the token's jti claim, the end of the
	// per-user token set's Redis key, and the user in log lines. It is part of the
	// key format, so changing it orphans every user's token set.
	FormatID func(ID) string
	// Key is the principal's login name, for log lines.
	Key func(P) string
	// Present reports whether a claim carries a principal at all (hotel: not nil).
	Present func(P) bool
	// IsAPI reports a machine principal: its token lives long and the sliding
	// window, not the token, decides when it is idle.
	IsAPI func(P) bool
	// ForClaims is the principal as a claim carries it (hotel: ForAuthClaims, which
	// leaves out what must not travel in a cookie or a Redis record).
	ForClaims func(P) P
	// Redact removes the secrets a principal holds before a token is built from it,
	// on a copy: the caller's value is not touched.
	Redact func(P) P
}

// validate names the first function that is missing.
func (o SessionOps[P, ID]) validate() error {
	for _, f := range []struct {
		name string
		ok   bool
	}{
		{"ID", o.ID != nil},
		{"ValidID", o.ValidID != nil},
		{"FormatID", o.FormatID != nil},
		{"Key", o.Key != nil},
		{"Present", o.Present != nil},
		{"IsAPI", o.IsAPI != nil},
		{"ForClaims", o.ForClaims != nil},
		{"Redact", o.Redact != nil},
	} {
		if !f.ok {
			return fmt.Errorf("session ops: %s is required", f.name)
		}
	}
	return nil
}

// userIDForLog is the principal as a per-request log line names it: the identity
// FormatID writes, or "-" when the claim carries nobody. It stands where Key, the
// login name (an email for a person), used to be, so a line that is written on every
// request keeps the user to follow without carrying their address. A log argument is
// evaluated whether or not the line is written, so it must not read an absent principal.
func (o SessionOps[P, ID]) userIDForLog(user P) string {
	if !o.Present(user) {
		return "-"
	}
	return o.FormatID(o.ID(user))
}

// mustValidate is validate for constructors that have no error to return: an
// incomplete value is a wiring mistake, and it should stop the process at start-up
// rather than a request later.
func (o SessionOps[P, ID]) mustValidate() {
	if err := o.validate(); err != nil {
		panic(err)
	}
}
