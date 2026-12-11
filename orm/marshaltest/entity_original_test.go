package marshaltest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Sample has a field for each kind of value PHP's getOriginal must not
// confuse with "no original": false, null, zero and the empty string.
type Sample struct {
	orm.Entity
	False bool
	Null  *string
	Zero  int
	Empty string
}

// Ports: ORM/EntityTest::testGetOriginal, ORM/EntityTest::testGetOriginalFallback
// A field's original is the value it had before it was first changed,
// however falsy, so that a callback can compare old and new values (a
// counter moving, an audit log); a field the entity does not have has no
// original at all.
func TestEntityOriginal(t *testing.T) {
	e := &Sample{}
	check := func(stage string) {
		t.Helper()
		want := map[string]any{"false": false, "null": nil, "zero": 0, "empty": ""}
		for f, w := range want {
			if got, ok := orm.Original(e, f); !ok || got != w {
				t.Errorf("%s: Original(%q) = %v, %v; want %v", stage, f, got, ok, w)
			}
		}
	}
	check("built")
	for f, v := range map[string]any{"false": true, "null": "y", "zero": 7, "empty": ""} {
		if err := orm.SetColumnValue(e, f, v); err != nil {
			t.Fatal(err)
		}
	}
	check("changed")
	if !e.HasOriginal("zero") || e.HasOriginal("empty") {
		t.Errorf("HasOriginal: zero %v, empty %v; want true, false (empty did not change)",
			e.HasOriginal("zero"), e.HasOriginal("empty"))
	}

	// getOriginal('baz', true) is null; getOriginal('baz', false) throws:
	// in Go, ok is false and HasOriginal says there is none.
	if v, ok := orm.Original(e, "baz"); ok || v != nil {
		t.Errorf("Original(baz) = %v, %v; want nil, false", v, ok)
	}
	if e.HasOriginal("baz") {
		t.Error("HasOriginal(baz) = true")
	}
}

// Doc is an article-like entity for the extract cases.
type Doc struct {
	orm.Entity
	ID       int
	Title    string
	Body     string
	Null     *string
	AuthorID int
}

// Ports: ORM/EntityTest::testExtractOriginal, ORM/EntityTest::testExtractOriginalValues
// The original values of a set of fields are what an update replaces;
// extractOriginalChanged narrows them to the fields that really changed,
// which is what an audit trail or a counter cache needs.
func TestEntityExtractOriginal(t *testing.T) {
	e := &Doc{ID: 1, Title: "original", Body: "no"}
	if err := orm.SetColumnValue(e, "body", "updated body"); err != nil {
		t.Fatal(err)
	}
	fields := []string{"id", "title", "body", "null", "undefined"}
	want := map[string]any{"id": 1, "title": "original", "body": "no", "null": nil}
	if got := orm.ExtractOriginal(e, fields); !reflect.DeepEqual(got, want) {
		t.Errorf("ExtractOriginal = %v; want %v", got, want)
	}
	if got := orm.ExtractOriginalChanged(e, fields); !reflect.DeepEqual(got, map[string]any{"body": "no"}) {
		t.Errorf("ExtractOriginalChanged = %v; want body: no", got)
	}
	if err := orm.SetColumnValue(e, "null", "not null"); err != nil {
		t.Fatal(err)
	}
	if got := orm.ExtractOriginalChanged(e, fields); !reflect.DeepEqual(got, map[string]any{"body": "no", "null": nil}) {
		t.Errorf("ExtractOriginalChanged = %v; want body: no, null: nil", got)
	}

	// Every field of a Go struct exists, author_id included.
	e = &Doc{ID: 1, Title: "original", Body: "no"}
	if err := orm.SetColumnValue(e, "body", "updated body"); err != nil {
		t.Fatal(err)
	}
	want = map[string]any{"id": 1, "title": "original", "body": "no", "null": nil, "author_id": 0}
	if got := orm.OriginalValues(e); !reflect.DeepEqual(got, want) {
		t.Errorf("OriginalValues = %v; want %v", got, want)
	}
}

// Ports: ORM/EntityTest::testExtract, ORM/EntityTest::testExtractDirty
// Extract reads several fields by name at once, nil for a name the entity
// lacks; onlyDirty narrows it to what changed, the fields an update writes.
func TestEntityExtract(t *testing.T) {
	e := &Doc{ID: 1, Title: "Foo", AuthorID: 3}
	cases := []struct {
		fields []string
		want   map[string]any
	}{
		{[]string{"author_id", "title"}, map[string]any{"author_id": 3, "title": "Foo"}},
		{[]string{"id"}, map[string]any{"id": 1}},
		{nil, map[string]any{}},
		{[]string{"id", "craziness"}, map[string]any{"id": 1, "craziness": nil}},
	}
	for _, c := range cases {
		if got := orm.Extract(e, c.fields, false); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Extract(%v) = %v; want %v", c.fields, got, c.want)
		}
	}

	for _, f := range []string{"id", "title", "author_id"} {
		e.SetDirty(f, true)
	}
	e.SetDirty("id", false)
	e.SetDirty("title", false)
	if got := orm.Extract(e, []string{"id", "title", "author_id"}, true); !reflect.DeepEqual(got, map[string]any{"author_id": 3}) {
		t.Errorf("Extract dirty = %v; want author_id: 3", got)
	}
}

// Ports: ORM/EntityTest::testGetSetInvalid, ORM/EntityTest::testGetSetInvalidField, ORM/EntityTest::testGetInvalidFieldNull
// Invalid values are kept beside the entity so that what a client sent can
// be shown or logged although it was not patched in; the first value kept
// for a field wins unless overwritten.
func TestEntityInvalid(t *testing.T) {
	e := &Doc{}
	e.SetInvalid(map[string]any{"title": "albert", "body": "einstein"}, false)
	first := map[string]any{"title": "albert", "body": "einstein"}
	if got := e.Invalid(); !reflect.DeepEqual(got, first) {
		t.Errorf("Invalid = %v", got)
	}
	e.SetInvalid(map[string]any{"title": "nikola", "body": "tesla"}, false)
	if got := e.Invalid(); !reflect.DeepEqual(got, first) {
		t.Errorf("without overwrite: Invalid = %v; want %v", got, first)
	}
	e.SetInvalid(map[string]any{"title": "nikola", "body": "tesla"}, true)
	if got := e.Invalid(); !reflect.DeepEqual(got, map[string]any{"title": "nikola", "body": "tesla"}) {
		t.Errorf("with overwrite: Invalid = %v", got)
	}

	e = &Doc{}
	e.SetInvalidField("title", "albert")
	if got := e.InvalidField("title"); got != "albert" {
		t.Errorf("InvalidField = %v", got)
	}
	e.SetInvalidField("title", "nikola")
	if got := e.InvalidField("title"); got != "nikola" {
		t.Errorf("InvalidField after set = %v", got)
	}
	if got := (&Doc{}).InvalidField("foo"); got != nil {
		t.Errorf("InvalidField(foo) = %v; want nil", got)
	}

	// Marking a field dirty drops its invalid value (Entity::setDirty).
	e.SetDirty("title", true)
	if got := e.Invalid(); len(got) != 0 {
		t.Errorf("after SetDirty: Invalid = %v", got)
	}
}

// Ports: ORM/EntityTest::testCleanRemovesErrors, ORM/TableTest::testEntityClean
// Cleaning an entity (as reading or saving it does) starts its history
// afresh: no errors, no dirty field, no invalid value, and the current
// values become the originals.
func TestEntityCleanForgetsState(t *testing.T) {
	e := &Doc{Title: "b"}
	e.SetFieldErrors("title", validation.FieldErrors{{Message: "is not good"}}, false)
	e.Clean()
	if len(e.Errors()) != 0 {
		t.Errorf("errors after Clean: %v", e.Errors())
	}

	table := orm.NewTable[Doc](orm.TableConfig{Alias: "Docs"})
	table.SetValidator(orm.DefaultValidator, validation.NewValidator().RequirePresence("body"))
	e = ormtest.MustNewEntity(t, table, map[string]any{"title": "mark"})
	e.SetDirty("title", true)
	e.SetInvalidField("title", "albert")
	if len(e.Errors()) == 0 || len(e.Dirty()) == 0 {
		t.Fatalf("errors %v, dirty %v; want both", e.Errors(), e.Dirty())
	}
	if got := e.Invalid(); !reflect.DeepEqual(got, map[string]any{"title": "albert"}) {
		t.Errorf("Invalid = %v", got)
	}
	if err := orm.SetColumnValue(e, "title", "alex"); err != nil {
		t.Fatal(err)
	}
	if got, _ := orm.Original(e, "title"); got != "mark" {
		t.Errorf("Original(title) = %v; want mark", got)
	}

	e.Clean()
	if len(e.Errors()) != 0 || len(e.Dirty()) != 0 || len(e.Invalid()) != 0 {
		t.Errorf("after Clean: errors %v, dirty %v, invalid %v", e.Errors(), e.Dirty(), e.Invalid())
	}
	if got, _ := orm.Original(e, "title"); got != "alex" {
		t.Errorf("Original(title) after Clean = %v; want alex", got)
	}
}

// Ports: ORM/MarshallerTest::testValidationWithInvalidFilled
// A value that fails validation is not patched in but kept as invalid, so
// the form can show what was typed next to the error.
func TestNewEntityKeepsInvalidValues(t *testing.T) {
	type Counted struct {
		orm.Entity
		ID     int
		Title  string
		Number *int
	}
	table := orm.NewTable[Counted](orm.TableConfig{Alias: "Counted"})
	table.SetValidator(orm.DefaultValidator, validation.NewValidator().Numeric("number"))
	e := ormtest.MustNewEntity(t, table, map[string]any{"title": "foo", "number": "bar"})
	if len(e.FieldErrors("number")) == 0 {
		t.Errorf("no error on number: %v", e.Errors())
	}
	if e.Number != nil {
		t.Errorf("Number = %v; want nil", *e.Number)
	}
	if got := e.Invalid(); !reflect.DeepEqual(got, map[string]any{"number": "bar"}) {
		t.Errorf("Invalid = %v; want number: bar", got)
	}
}

// PatchEntity records the value a field had before it changed it, and
// SetDirty(field, false) accepts the current value as the original, as
// Entity::patch and Entity::setDirty do.
func TestPatchEntityKeepsOriginals(t *testing.T) {
	table := orm.NewTable[Doc](orm.TableConfig{Alias: "Docs"})
	e := &Doc{ID: 1, Title: "first", Body: "b"}
	e.Clean()
	ormtest.MustPatchEntity(t, table, e, map[string]any{"title": "second", "body": "b"})
	ormtest.MustPatchEntity(t, table, e, map[string]any{"title": "third"})
	if got, _ := orm.Original(e, "title"); got != "first" {
		t.Errorf("Original(title) = %v; want first (the first change wins)", got)
	}
	if e.HasOriginal("body") {
		t.Error("an unchanged field has an original")
	}
	e.SetDirty("title", false)
	if got, _ := orm.Original(e, "title"); got != "third" || e.HasOriginal("title") {
		t.Errorf("after SetDirty(false): Original(title) = %v", got)
	}
}

// A broken rule keeps the value of its error field as invalid
// (RuleInvoker::__invoke), so a message such as "already taken" can name it.
func TestBrokenRuleKeepsInvalidValue(t *testing.T) {
	rules := ormtest.Authors().Rules()
	rules.Add(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "taken", ErrorField: "name"})
	rules.Add(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "nowhere"})
	e := &ormtest.Author{Name: "larry"}
	if ok, err := rules.Check(context.Background(), e, orm.RulesCreate, nil); ok || err != nil {
		t.Fatalf("Check = %v, %v", ok, err)
	}
	if got := e.Invalid(); !reflect.DeepEqual(got, map[string]any{"name": "larry"}) {
		t.Errorf("Invalid = %v; want name: larry (nowhere is no field)", got)
	}
}
