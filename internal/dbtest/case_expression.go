package dbtest

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// Bound is one expected binding: its value and its type.
type Bound struct {
	Value any
	Typ   string
}

// CheckBindings checks that b holds exactly want, bound to :c0, :c1, ...
func CheckBindings(t *testing.T, b *database.ValueBinder, want ...Bound) {
	t.Helper()
	got := b.Bindings()
	if len(got) != len(want) {
		t.Fatalf("bindings = %+v, want %d", got, len(want))
	}
	for i, w := range want {
		placeholder := "c" + string(rune('0'+i))
		g := got[i]
		if g.Param != ":"+placeholder || g.Placeholder != placeholder || g.Type != w.Typ || !reflect.DeepEqual(g.Value, w.Value) {
			t.Errorf("binding %d = %+v, want %s %#v %q", i, g, placeholder, w.Value, w.Typ)
		}
	}
}
