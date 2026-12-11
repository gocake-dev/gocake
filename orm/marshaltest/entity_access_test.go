package marshaltest

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
)

// Gate is an entity whose type opens every field (no Accessible), so
// the access cases start from CakePHP's default ['*' => true].
type Gate struct {
	orm.Entity
	ID    int
	Foo   int
	Bar   int
	Baz   int
	Title string
	Body  string
}

// Ports: ORM/EntityTest::testAccessibleAsArray, ORM/EntityTest::testAccessibleWildcard
// One entity can be opened or closed field by field and all at once, so
// a controller can let an administrator set what a user may not without
// a second entity type.
func TestEntitySetAccess(t *testing.T) {
	e := &Gate{}
	check := func(stage string, want map[string]bool) {
		t.Helper()
		for f, w := range want {
			if got := orm.IsAccessible(e, f); got != w {
				t.Errorf("%s: IsAccessible(%q) = %v; want %v", stage, f, got, w)
			}
		}
	}
	e.SetAccess(true, "foo", "bar", "baz")
	check("opened", map[string]bool{"foo": true, "bar": true, "baz": true})
	e.SetAccess(false, "foo")
	check("foo closed", map[string]bool{"foo": false, "bar": true, "baz": true})
	e.SetAccess(false, "foo", "bar", "baz")
	check("all three closed", map[string]bool{"foo": false, "bar": false, "baz": false})

	e = &Gate{}
	e.SetAccess(true, "foo", "bar", "baz")
	e.SetAccess(false, "*")
	check("wildcard closed", map[string]bool{"foo": false, "bar": false, "baz": false, "newOne": false})
	e.SetAccess(true, "*")
	check("wildcard opened", map[string]bool{"foo": true, "bar": true, "baz": true, "newOne2": true})
}

// Ports: ORM/EntityTest::testIsAccessible, ORM/EntityTest::testGetAccessible
// The rules read back are the ones that decide, so code can ask before
// patching and show which fields a form may send.
func TestEntityIsAccessible(t *testing.T) {
	e := &Gate{}
	e.SetAccess(false, "*")
	steps := []struct {
		set      bool
		field    string
		foo, bar bool
	}{
		{true, "foo", true, false},
		{true, "bar", true, true},
		{false, "foo", false, true},
		{false, "bar", false, false},
	}
	if orm.IsAccessible(e, "foo") || orm.IsAccessible(e, "bar") {
		t.Error("closed entity: foo or bar accessible")
	}
	for _, s := range steps {
		e.SetAccess(s.set, s.field)
		if orm.IsAccessible(e, "foo") != s.foo || orm.IsAccessible(e, "bar") != s.bar {
			t.Errorf("after SetAccess(%v, %q): foo %v, bar %v; want %v, %v", s.set, s.field,
				orm.IsAccessible(e, "foo"), orm.IsAccessible(e, "bar"), s.foo, s.bar)
		}
	}

	e = &Gate{}
	e.SetAccess(false, "*")
	e.SetAccess(true, "bar")
	if got, want := orm.AccessRules(e), map[string]bool{"*": false, "bar": true}; !maps.Equal(got, want) {
		t.Errorf("AccessRules = %v; want %v", got, want)
	}
}

// ClosedGate's type opens title and body only.
type ClosedGate struct{ Gate }

func (ClosedGate) Accessible() map[string]bool {
	return map[string]bool{"*": false, "title": true, "body": true}
}

// SetAccess on one entity lays its own rules over its type's, and they
// stay with the entity when it is cleaned (read or saved).
func TestEntitySetAccessOverType(t *testing.T) {
	e := &ClosedGate{}
	if got, want := orm.AccessRules(e), (ClosedGate{}).Accessible(); !maps.Equal(got, want) {
		t.Errorf("AccessRules = %v; want the type's %v", got, want)
	}
	e.SetAccess(true, "id")
	if !orm.IsAccessible(e, "id") || !orm.IsAccessible(e, "title") {
		t.Errorf("after opening id: %v", orm.AccessRules(e))
	}
	e.SetAccess(false, "*")
	for f, open := range orm.AccessRules(e) {
		if open {
			t.Errorf("after closing *: %q still open (%v)", f, orm.AccessRules(e))
		}
	}
	e.Clean()
	if orm.IsAccessible(e, "title") {
		t.Error("Clean dropped the entity's access rules")
	}
}

// Ports: ORM/EntityTest::testSetWithAccessible, ORM/EntityTest::testSetWithAccessibleWithArray
// PatchEntity is the guarded set: a field the entity closes keeps its
// value, and opening it later lets the next patch through.
func TestPatchEntityHonoursSetAccess(t *testing.T) {
	table := gateTable()
	// set('bar', 3, guard) and set('foo', 4, guard) one at a time.
	e := &Gate{Foo: 1, Bar: 2}
	e.SetAccess(false, "*")
	e.SetAccess(true, "foo")
	ormtest.MustPatchEntity(t, table, e, map[string]any{"bar": 3})
	ormtest.MustPatchEntity(t, table, e, map[string]any{"foo": 4})
	if e.Bar != 2 || e.Foo != 4 {
		t.Errorf("guarded single sets: bar %d, foo %d; want 2, 4", e.Bar, e.Foo)
	}
	e.SetAccess(true, "bar")
	ormtest.MustPatchEntity(t, table, e, map[string]any{"bar": 3})
	if e.Bar != 3 {
		t.Errorf("bar opened: bar %d; want 3", e.Bar)
	}

	// patch(['bar' => 3, 'foo' => 4], guard) as one array.
	e = &Gate{Foo: 1, Bar: 2}
	e.SetAccess(false, "*")
	e.SetAccess(true, "foo")
	ormtest.MustPatchEntity(t, table, e, map[string]any{"bar": 3, "foo": 4})
	if e.Bar != 2 || e.Foo != 4 {
		t.Errorf("guarded patch: bar %d, foo %d; want 2, 4", e.Bar, e.Foo)
	}
	e.SetAccess(true, "bar")
	ormtest.MustPatchEntity(t, table, e, map[string]any{"bar": 3, "foo": 5})
	if e.Bar != 3 || e.Foo != 5 {
		t.Errorf("after opening bar: bar %d, foo %d; want 3, 5", e.Bar, e.Foo)
	}
}

// Ports: ORM/EntityTest::testSetWithAccessibleSingleProperty
// Guards protect against request data only: code assigning a field, or
// SetColumnValue, always sets it.
func TestSetAccessGuardsOnlyPatch(t *testing.T) {
	table := gateTable()
	e := &Gate{Foo: 1, Bar: 2}
	e.SetAccess(false, "*")
	e.SetAccess(true, "title")
	ormtest.MustPatchEntity(t, table, e, map[string]any{"title": "test", "body": "Nope"})
	if e.Title != "test" || e.Body != "" {
		t.Errorf("patch: title %q, body %q; want test and nothing", e.Title, e.Body)
	}
	e.Body = "Yep"
	if e.Body != "Yep" {
		t.Errorf("assignment: body %q", e.Body)
	}
	if err := orm.SetColumnValue(e, "body", "Yes"); err != nil || e.Body != "Yes" {
		t.Errorf("SetColumnValue: body %q, %v; want Yes", e.Body, err)
	}
}

func gateTable() *orm.Table[Gate] {
	return orm.NewTable[Gate](orm.TableConfig{Alias: "Gates"})
}

// Person has a hidden column and a list column, as the toArray cases'
// entities do.
type Person struct {
	orm.Entity
	ID     int      `json:"id"`
	Name   string   `json:"name"`
	Age    int      `json:"age"`
	Secret string   `json:"-"`
	Phones []string `json:"phones"`
	// Nick is a virtual field: it is shown, never stored.
	Nick    string         `json:"nick" orm:"nick,virtual"`
	Profile *PersonProfile `json:"profile,omitempty"`
	Notes   []*PersonNote  `json:"notes,omitzero"`
	Extra   []any          `json:"extra,omitzero"`
	Misc    map[string]any `json:"misc,omitzero"`
}

// PersonProfile does not embed Entity: an association property converts
// whatever entity type it holds.
type PersonProfile struct {
	Email string `json:"email"`
}

type PersonNote struct {
	orm.Entity
	UserID int    `json:"user_id"`
	Body   string `json:"body"`
}

// Ports: ORM/EntityTest::testGetVisible, ORM/EntityTest::testToArrayHiddenProperties
// The visible fields are what ToArray and JSON show: a hidden column (a
// password, a token) never leaves the entity that way.
func TestEntityVisible(t *testing.T) {
	want := []string{"id", "name", "age", "phones", "misc", "extra", "nick", "profile", "notes"}
	got := orm.Visible(&Person{})
	if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Errorf("Visible = %v; want %v", got, want)
	}
	if slices.Contains(got, "secret") {
		t.Error("the hidden column is visible")
	}
	arr := orm.ToArray(&Person{ID: 1, Name: "mark", Secret: "sauce"})
	if _, ok := arr["secret"]; ok || arr["name"] != "mark" || arr["id"] != 1 {
		t.Errorf("ToArray = %v; want name and id without secret", arr)
	}
}

// Ports: ORM/EntityTest::testToArray, ORM/EntityTest::testToArrayRecursive
// ToArray gives an entity's data as plain maps and lists, associated
// entities included, for code that wants data rather than structs (a
// serializer, a template, a log line).
func TestEntityToArray(t *testing.T) {
	p := &Person{ID: 1, Name: "James", Age: 20, Phones: []string{"123", "457"}, Nick: "Jim"}
	want := map[string]any{
		"id": 1, "name": "James", "age": 20, "phones": []string{"123", "457"}, "nick": "Jim",
		"profile": nil, "notes": nil, "extra": []any(nil), "misc": map[string]any(nil),
	}
	if got := orm.ToArray(p); !reflect.DeepEqual(got, want) {
		t.Errorf("ToArray = %#v;\nwant %#v", got, want)
	}

	p.Notes = []*PersonNote{{UserID: 1, Body: "Comment 1"}, {UserID: 1, Body: "Comment 2"}}
	p.Profile = &PersonProfile{Email: "mark@example.com"}
	got := orm.ToArray(p)
	if !reflect.DeepEqual(got["profile"], map[string]any{"email": "mark@example.com"}) {
		t.Errorf("profile = %#v", got["profile"])
	}
	wantNotes := []any{
		map[string]any{"user_id": 1, "body": "Comment 1"},
		map[string]any{"user_id": 1, "body": "Comment 2"},
	}
	if !reflect.DeepEqual(got["notes"], wantNotes) {
		t.Errorf("notes = %#v; want %#v", got["notes"], wantNotes)
	}
	if orm.ToArray((*Person)(nil)) != nil {
		t.Error("ToArray(nil entity) is not nil")
	}
}

// Ports: ORM/EntityTest::testToArrayMixed
// Entities inside a list or map column are converted, other values kept,
// as toArray walks arrays holding entities.
func TestEntityToArrayMixed(t *testing.T) {
	p := &Person{
		ID:    1,
		Extra: []any{&PersonNote{Body: "hi"}, 1},
		Misc:  map[string]any{"0": &PersonNote{Body: "test"}, "notentity": 1},
	}
	got := orm.ToArray(p)
	if want := []any{map[string]any{"user_id": 0, "body": "hi"}, 1}; !reflect.DeepEqual(got["extra"], want) {
		t.Errorf("extra = %#v; want %#v", got["extra"], want)
	}
	if want := map[string]any{"0": map[string]any{"user_id": 0, "body": "test"}, "notentity": 1}; !reflect.DeepEqual(got["misc"], want) {
		t.Errorf("misc = %#v; want %#v", got["misc"], want)
	}
}

// Chain points back at itself through an association property.
type Chain struct {
	orm.Entity
	ID   int
	Next *Chain
}

// A cycle through association properties ends in nil instead of
// recursing until the stack runs out.
func TestEntityToArrayCycle(t *testing.T) {
	c := &Chain{ID: 1}
	c.Next = &Chain{ID: 2, Next: c}
	got := orm.ToArray(c)
	next, _ := got["next"].(map[string]any)
	if next["id"] != 2 || next["next"] != nil {
		t.Errorf("ToArray = %#v; want next id 2 whose next is nil", got)
	}
}

// Ports: ORM/EntityTest::testJsonSerialize, ORM/EntityTest::testJsonSerializeRecursive
// An entity encodes to the JSON of its ToArray, associated entities
// nested, when its fields are tagged with their names: the API page and
// the session see the same data.
func TestEntityJSON(t *testing.T) {
	p := &Person{ID: 1, Name: "James", Age: 20, Phones: []string{"123", "457"}, Secret: "s",
		Profile: &PersonProfile{Email: "james@example.com"}}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var fromJSON map[string]any
	if err := json.Unmarshal(raw, &fromJSON); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"id": 1.0, "name": "James", "age": 20.0, "phones": []any{"123", "457"}, "nick": "",
		"profile": map[string]any{"email": "james@example.com"},
	}
	if !reflect.DeepEqual(fromJSON, want) {
		t.Errorf("JSON = %s;\nwant %v", raw, want)
	}
	// The same fields as ToArray's non-empty ones.
	arr := orm.ToArray(p)
	for k := range arr {
		if _, ok := fromJSON[k]; !ok && arr[k] != nil && !reflect.ValueOf(arr[k]).IsZero() {
			t.Errorf("ToArray has %q = %v, JSON has not", k, arr[k])
		}
	}
	for k := range fromJSON {
		if _, ok := arr[k]; !ok {
			t.Errorf("JSON has %q, ToArray has not", k)
		}
	}
}
