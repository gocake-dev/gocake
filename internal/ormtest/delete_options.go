package ormtest

import (
	"maps"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/orm"
)

// OptionsCatcher returns a pointer that holds a copy of the options of
// the last event recorded with record.
func OptionsCatcher() (*orm.Options, func(ev *event.Event)) {
	var got orm.Options
	return &got, func(ev *event.Event) { got = maps.Clone(orm.OptionsOf(ev)) }
}

// WantOptions compares the options a listener saw with want.
func WantOptions(t *testing.T, what string, got, want orm.Options) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Errorf("%s options = %v, want %v", what, got, want)
	}
}
