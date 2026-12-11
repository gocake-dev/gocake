package orm

import (
	"reflect"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/validation"
)

type dcNode struct {
	Entity
	Name   string
	When   time.Time
	Next   *dcNode
	Extra  any
	Labels map[string][]string
	Bytes  []byte
}

// The query cache's copy shares nothing mutable with its source: a
// cycle stays a cycle (of the copies), a pointer met twice is copied
// once, and the Entity state maps (dirty, errors, original, invalid,
// access) are the copy's own, so patching one never touches the other.
func TestDeepCopySharesNothing(t *testing.T) {
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a := &dcNode{Name: "a", When: when, Labels: map[string][]string{"k": {"v"}}, Bytes: []byte("xy")}
	a.Next = a
	a.Extra = map[string]any{"self": a, "list": []any{1, "two"}}
	a.SetDirty("name", true)
	a.original = map[string]any{"name": []any{"old"}}
	a.invalid = map[string]any{"name": map[string]any{"x": 1}}
	a.access = map[string]bool{"name": true}
	a.SetFieldErrors("name", validation.FieldErrors{{Rule: "r", Message: "m"}}, true)

	c := deepCopy(a)
	if c == a || c.Next != c {
		t.Fatalf("cycle: copy %p next %p, source %p", c, c.Next, a)
	}
	if c.Extra.(map[string]any)["self"] != c {
		t.Error("the pointer met again inside an interface is not the copy")
	}
	if c.Name != "a" || !c.When.Equal(when) || !c.IsDirty("name") || c.FieldErrors("name")[0].Message != "m" {
		t.Fatalf("copy %+v lost values", c)
	}

	c.Labels["k"][0] = "changed"
	c.Bytes[0] = 'z'
	c.Extra.(map[string]any)["list"].([]any)[0] = 9
	c.SetDirty("other", true)
	c.errors["name"][0].Message = "changed"
	c.original["name"].([]any)[0] = "changed"
	c.invalid["name"].(map[string]any)["x"] = 2
	c.access["name"] = false
	if a.Labels["k"][0] != "v" || string(a.Bytes) != "xy" || a.Extra.(map[string]any)["list"].([]any)[0] != 1 {
		t.Error("the source's maps or slices changed with the copy's")
	}
	if a.IsDirty("other") || a.FieldErrors("name")[0].Message != "m" || a.original["name"].([]any)[0] != "old" ||
		a.invalid["name"].(map[string]any)["x"] != 1 || !a.access["name"] {
		t.Error("the source's entity state changed with the copy's")
	}

	var nilSlice []dcNode
	if deepCopy(nilSlice) != nil {
		t.Error("a nil slice copied to a non-nil one")
	}
}

// Every part of an entity's state survives the cache's copy: a field
// added to Entity that copyState forgets (as unloaded once was, REV-136)
// makes a cache hit behave differently from the read it copies.
func TestCopyStateKeepsEveryField(t *testing.T) {
	e := Entity{
		errors:       validation.Errors{"a": {{Rule: "r", Message: "m"}}},
		dirty:        map[string]bool{"a": true},
		tracked:      true,
		original:     map[string]any{"a": 1},
		snapshot:     map[string]any{"a": 3},
		invalid:      map[string]any{"a": 2},
		access:       map[string]bool{"a": false},
		unloaded:     map[string]bool{"b": true},
		locale:       "eng",
		translations: map[string]any{"deu": "Titel"},
	}
	v := reflect.ValueOf(e)
	for i := range v.NumField() {
		if v.Field(i).IsZero() {
			t.Fatalf("test entity leaves Entity.%s unset: set it here", v.Type().Field(i).Name)
		}
	}
	if got := e.copyState(&copier{seen: map[visit]reflect.Value{}}); !reflect.DeepEqual(got, e) {
		t.Errorf("copyState = %+v, want %+v", got, e)
	}
}
