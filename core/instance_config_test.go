package core

import (
	"errors"
	"reflect"
	"testing"
)

// newTestInstanceConfig plays TestApp\Config\TestInstanceConfig: a type
// whose defaults are a string and a nested array.
func newTestInstanceConfig() *InstanceConfig {
	return NewInstanceConfig(map[string]any{
		"some": "string",
		"a":    map[string]any{"nested": "value", "other": "value"},
	})
}

func assertConfig(t *testing.T, c *InstanceConfig, want map[string]any) {
	t.Helper()
	if got := c.Config(); !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %#v, want %#v", got, want)
	}
}

func mustNil(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Ports: Core/InstanceConfigTraitTest::testDefaultsAreSet, Core/InstanceConfigTraitTest::testGetSimple, Core/InstanceConfigTraitTest::testGetDot, Core/InstanceConfigTraitTest::testGetDefault
//
// An object starts from its type's defaults, and reads take dotted paths
// with a fallback, so components read nested settings without checks.
func TestInstanceConfigGet(t *testing.T) {
	c := newTestInstanceConfig()
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"nested": "value", "other": "value"},
	})
	if got := c.GetConfig("some"); got != "string" {
		t.Errorf("some = %v", got)
	}
	if got := c.GetConfig("a"); !reflect.DeepEqual(got, map[string]any{"nested": "value", "other": "value"}) {
		t.Errorf("a = %v", got)
	}
	if got := c.GetConfig("a.nested"); got != "value" {
		t.Errorf("a.nested = %v", got)
	}
	if got := c.GetConfigOr("nonexistent", "default"); got != "default" {
		t.Errorf("nonexistent = %v", got)
	}
	if got := c.GetConfigOr("nested.nonexistent", "my-default"); got != "my-default" {
		t.Errorf("nested.nonexistent = %v", got)
	}
	// A path through a scalar ends the lookup instead of failing.
	if got := c.GetConfig("some.thing"); got != nil {
		t.Errorf("some.thing = %v", got)
	}
}

// Ports: Core/InstanceConfigTraitTest::testSetSimple, Core/InstanceConfigTraitTest::testSetNested, Core/InstanceConfigTraitTest::testMergeDotKey
//
// Setting one key merges it into the defaults instead of replacing them;
// a dotted key creates or updates the nested value only.
func TestInstanceConfigSet(t *testing.T) {
	c := newTestInstanceConfig()
	mustNil(t, c.SetConfig("foo", "bar"))
	mustNil(t, c.SetConfig("some", "zum"))
	assertConfig(t, c, map[string]any{
		"some": "zum",
		"a":    map[string]any{"nested": "value", "other": "value"},
		"foo":  "bar",
	})

	c = newTestInstanceConfig()
	mustNil(t, c.SetConfig("new.foo", "bar"))
	mustNil(t, c.SetConfig("a.nested", "zum"))
	if got := c.GetConfig("new.foo"); got != "bar" {
		t.Errorf("new.foo = %v", got)
	}
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"nested": "zum", "other": "value"},
		"new":  map[string]any{"foo": "bar"},
	})

	c = newTestInstanceConfig()
	mustNil(t, c.SetConfig("a.nother", "value"))
	mustNil(t, c.MergeConfig(map[string]any{"a.nextra": "value"}))
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"nested": "value", "other": "value", "nother": "value", "nextra": "value"},
	})
}

// Ports: Core/InstanceConfigTraitTest::testSetArray, Core/InstanceConfigTraitTest::testGetConfigOrFail, Core/InstanceConfigTraitTest::testMerge, Core/InstanceConfigTraitTest::testSetDefaultsMerge, Core/InstanceConfigTraitTest::testSetMergeNoClobber
//
// Merging an array keeps the untouched nested values of the defaults; a
// scalar in the way of a dotted key is replaced by an array.
func TestInstanceConfigMerge(t *testing.T) {
	c := newTestInstanceConfig()
	mustNil(t, c.MergeConfig(map[string]any{"foo": "bar"}))
	if got, err := c.GetConfigOrFail("foo"); err != nil || got != "bar" {
		t.Errorf("GetConfigOrFail(foo) = %v, %v", got, err)
	}
	mustNil(t, c.MergeConfig(map[string]any{"new.foo": "bar"}))
	mustNil(t, c.MergeConfig(map[string]any{"multiple": "different", "a.values.to": "set"}))
	assertConfig(t, c, map[string]any{
		"some":     "string",
		"a":        map[string]any{"nested": "value", "other": "value", "values": map[string]any{"to": "set"}},
		"foo":      "bar",
		"new":      map[string]any{"foo": "bar"},
		"multiple": "different",
	})

	c = newTestInstanceConfig()
	mustNil(t, c.MergeConfig(map[string]any{"a": map[string]any{"nother": "value"}}))
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"nested": "value", "other": "value", "nother": "value"},
	})

	c = newTestInstanceConfig()
	mustNil(t, c.MergeConfig(map[string]any{"a.nested.value": "it is possible"}))
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"nested": map[string]any{"value": "it is possible"}, "other": "value"},
	})
}

// Ports: Core/InstanceConfigTraitTest::testGetConfigOrFailException
//
// A required setting that is missing is an error naming the key, not a
// nil that fails later.
func TestInstanceConfigGetOrFailMissing(t *testing.T) {
	_, err := newTestInstanceConfig().GetConfigOrFail("foo")
	if !errors.Is(err, ErrConfigKeyNotFound) || err.Error() != "configuration key not found: expected configuration `foo` not found" {
		t.Fatalf("err = %v", err)
	}
}

// Ports: Core/InstanceConfigTraitTest::testConfigShallow, Core/InstanceConfigTraitTest::testSetDefaultsNoMerge
//
// A shallow or non-merging write replaces a nested array whole, which is
// how a caller drops defaults it does not want.
func TestInstanceConfigShallowAndReplace(t *testing.T) {
	c := newTestInstanceConfig()
	mustNil(t, c.ConfigShallow(map[string]any{"a": map[string]any{"new_nested": true}, "new": "bar"}))
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"new_nested": true},
		"new":  "bar",
	})

	c = newTestInstanceConfig()
	mustNil(t, c.ReplaceConfig(map[string]any{"a": map[string]any{"nother": "value"}}))
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"nother": "value"},
	})
}

// Ports: Core/InstanceConfigTraitTest::testSetClobber
//
// A non-merging write cannot descend through a scalar: it is an error
// instead of silently losing the scalar.
func TestInstanceConfigReplaceClobber(t *testing.T) {
	c := newTestInstanceConfig()
	err := c.ReplaceConfig(map[string]any{"a.nested.value": "not possible"})
	if !errors.Is(err, ErrConfigPath) || err.Error() != "configuration path runs into a value that is not an array: cannot set `a.nested.value` value" {
		t.Fatalf("err = %v", err)
	}
	if got := c.GetConfig("a.nested"); got != "value" {
		t.Errorf("a.nested = %v, want it unchanged", got)
	}
}

// Ports: Core/InstanceConfigTraitTest::testReadOnlyConfig
//
// A frozen configuration still reads its defaults but refuses writes, so
// a type can keep its settings fixed at run time.
func TestInstanceConfigReadOnly(t *testing.T) {
	c := newTestInstanceConfig()
	c.Freeze()
	assertConfig(t, c, map[string]any{
		"some": "string",
		"a":    map[string]any{"nested": "value", "other": "value"},
	})
	for name, err := range map[string]error{
		"SetConfig":     c.SetConfig("throw.me", "an exception"),
		"MergeConfig":   c.MergeConfig(map[string]any{"x": 1}),
		"ConfigShallow": c.ConfigShallow(map[string]any{"x": 1}),
		"ReplaceConfig": c.ReplaceConfig(map[string]any{"x": 1}),
		"DeleteConfig":  c.DeleteConfig("some"),
	} {
		if !errors.Is(err, ErrConfigReadOnly) {
			t.Errorf("%s: err = %v, want ErrConfigReadOnly", name, err)
		}
	}
	if got := c.GetConfig("some"); got != "string" {
		t.Errorf("some = %v", got)
	}
}

// Ports: Core/InstanceConfigTraitTest::testDeleteUsingSetConfig, Core/InstanceConfigTraitTest::testDeleteSimple, Core/InstanceConfigTraitTest::testDeleteNested, Core/InstanceConfigTraitTest::testDeleteArray
//
// Deleting (or setting nil) removes only the key named; deleting what is
// not there is no error.
func TestInstanceConfigDelete(t *testing.T) {
	c := newTestInstanceConfig()
	mustNil(t, c.SetConfig("some", nil))
	mustNil(t, c.SetConfig("a.nested", nil))
	assertConfig(t, c, map[string]any{"a": map[string]any{"other": "value"}})

	c = newTestInstanceConfig()
	mustNil(t, c.DeleteConfig("foo"))
	mustNil(t, c.DeleteConfig("some"))
	assertConfig(t, c, map[string]any{"a": map[string]any{"nested": "value", "other": "value"}})

	c = newTestInstanceConfig()
	mustNil(t, c.DeleteConfig("new.foo"))
	mustNil(t, c.DeleteConfig("a.nested"))
	assertConfig(t, c, map[string]any{"some": "string", "a": map[string]any{"other": "value"}})
	mustNil(t, c.DeleteConfig("a.other"))
	assertConfig(t, c, map[string]any{"some": "string", "a": map[string]any{}})

	c = newTestInstanceConfig()
	mustNil(t, c.DeleteConfig("a"))
	if got := c.GetConfig("a"); got != nil {
		t.Errorf("a = %v", got)
	}
	assertConfig(t, c, map[string]any{"some": "string"})
}

// Ports: Core/InstanceConfigTraitTest::testDeleteClobber
//
// A delete whose path runs through a scalar is an error, as a set is.
func TestInstanceConfigDeleteClobber(t *testing.T) {
	err := newTestInstanceConfig().DeleteConfig("a.nested.value.whoops")
	if !errors.Is(err, ErrConfigPath) || err.Error() != "configuration path runs into a value that is not an array: cannot unset `a.nested.value.whoops` value" {
		t.Fatalf("err = %v", err)
	}
}

// Instances never share state: the defaults are copied, and a write never
// changes a map handed out earlier or passed in.
func TestInstanceConfigCopies(t *testing.T) {
	defaults := map[string]any{"a": map[string]any{"b": 1}}
	one, two := NewInstanceConfig(defaults), NewInstanceConfig(defaults)
	before := one.GetConfig("a")
	mustNil(t, one.ReplaceConfig(map[string]any{"a.b": 2}))
	mustNil(t, one.DeleteConfig("a.b"))
	if !reflect.DeepEqual(defaults, map[string]any{"a": map[string]any{"b": 1}}) {
		t.Errorf("defaults changed: %v", defaults)
	}
	if !reflect.DeepEqual(before, map[string]any{"b": 1}) {
		t.Errorf("value handed out changed: %v", before)
	}
	if got := two.GetConfig("a.b"); got != 1 {
		t.Errorf("other instance a.b = %v", got)
	}
	in := map[string]any{"x": map[string]any{"y": 1}}
	mustNil(t, one.SetConfig("in", in))
	mustNil(t, one.ReplaceConfig(map[string]any{"in.x.y": 2}))
	if in["x"].(map[string]any)["y"] != 1 {
		t.Errorf("map passed in changed: %v", in)
	}
	// Lists are indexed by number in paths, as PHP's integer keys.
	mustNil(t, one.SetConfig("list", []any{"p", "q"}))
	if got := one.GetConfig("list.1"); got != "q" {
		t.Errorf("list.1 = %v", got)
	}
	mustNil(t, one.ReplaceConfig(map[string]any{"list.0": "r"}))
	if got := one.GetConfig("list"); !reflect.DeepEqual(got, []any{"r", "q"}) {
		t.Errorf("list = %v", got)
	}
}
