package httpdispatcher

import "testing"

// withHooks installs h for the duration of the test.
func withHooks(t *testing.T, h Hooks) {
	t.Helper()
	prev := SetHooks(h)
	t.Cleanup(func() { SetHooks(prev) })
}

// withHook changes one of the installed hooks for the duration of the test,
// leaving the rest installed.
func withHook(t *testing.T, change func(*Hooks)) {
	t.Helper()
	orig := SetHooks(Hooks{})
	h := orig
	change(&h)
	SetHooks(h)
	t.Cleanup(func() { SetHooks(orig) })
}
