package httpdispatcher

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// With is how a host's options join the builder chain. Each option is applied to the
// dispatcher itself, in the order it is given, because a later option may build on or
// replace what an earlier one did; and the chain goes on with that same dispatcher.
func TestWithAppliesTheOptionsInOrderToTheDispatcherItself(t *testing.T) {
	s := NewServiceDispatcherBuilder()
	var applied []string
	option := func(name string) Option {
		return func(got *ServiceDispatcher) {
			assert.Same(t, s, got, "option %s is applied to the dispatcher With was called on", name)
			applied = append(applied, name)
		}
	}

	assert.Same(t, s, s.With(option("first"), option("second"), option("third")))
	assert.Equal(t, []string{"first", "second", "third"}, applied)

	applied = nil
	assert.Same(t, s, s.With(), "no option leaves the dispatcher as it was")
	assert.Empty(t, applied)

	assert.Same(t, s, s.With(option("a")).With(option("b"), option("c")))
	assert.Equal(t, []string{"a", "b", "c"}, applied, "calls chained one after the other apply in the order written")
}
