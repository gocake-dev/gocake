package core

import (
	"errors"
	"reflect"
	"testing"
)

// Ports: Core/StaticConfigTraitTest::testSetConfigValues, Core/StaticConfigTraitTest::testGetConfigOrFail
//
// A registry stores any configuration value under a name and hands it
// back unchanged, scalars as well as arrays.
func TestRegistrySetGet(t *testing.T) {
	var r Registry[any]
	mustNil(t, r.Set("foo", true))
	if got, err := r.GetOrFail("foo"); err != nil || got != true {
		t.Errorf("foo = %v, %v", got, err)
	}
	mustNil(t, r.Set("bar", "value"))
	if got, err := r.GetOrFail("bar"); err != nil || got != "value" {
		t.Errorf("bar = %v, %v", got, err)
	}
	mustNil(t, r.Set("foo2", map[string]any{"bar": true}))
	if got, err := r.GetOrFail("foo2"); err != nil || !reflect.DeepEqual(got, map[string]any{"bar": true}) {
		t.Errorf("foo2 = %v, %v", got, err)
	}
	if got := r.Configured(); !reflect.DeepEqual(got, []string{"bar", "foo", "foo2"}) {
		t.Errorf("Configured = %v", got)
	}
}

// Ports: Core/StaticConfigTraitTest::testGetConfigOrFailException
//
// Asking for a configuration nobody set is an error naming it.
func TestRegistryGetOrFailMissing(t *testing.T) {
	var r Registry[map[string]any]
	_, err := r.GetOrFail("unknown")
	if !errors.Is(err, ErrConfigKeyNotFound) || err.Error() != "configuration key not found: expected configuration `unknown` not found" {
		t.Fatalf("err = %v", err)
	}
	if _, ok := r.Get("unknown"); ok {
		t.Error("Get reported a configuration")
	}
}

// A configuration cannot be replaced by setting it again, only dropped
// and set, so a running connection or cache is never reconfigured behind
// its users' backs.
func TestRegistryReconfigureAndDrop(t *testing.T) {
	var r Registry[string]
	mustNil(t, r.SetAll(map[string]string{"a": "1", "b": "2"}))
	err := r.Set("a", "3")
	if !errors.Is(err, ErrConfigExists) || err.Error() != "cannot reconfigure existing key `a`" {
		t.Fatalf("err = %v", err)
	}
	if got, _ := r.Get("a"); got != "1" {
		t.Errorf("a = %q after a failed Set", got)
	}
	if !r.Drop("a") || r.Drop("a") {
		t.Error("Drop should report true once, then false")
	}
	mustNil(t, r.Set("a", "3"))
	if got, _ := r.Get("a"); got != "3" {
		t.Errorf("a = %q", got)
	}
}
