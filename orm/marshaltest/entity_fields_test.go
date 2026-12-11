package marshaltest

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Filled has a field for each kind of value hasValue must tell from
// "nothing there".
type Filled struct {
	orm.Entity
	ID     int
	Name   string
	Foo    *string
	Zero   string
	Floaty float64
	Off    bool
	List   []string          `orm:"list,virtual"`
	Map    map[string]string `orm:"map,virtual"`
	Labels Labels
	At     time.Time
	Author *ormtest.Bio
	Tags   []ormtest.Bio
}

// Labels is a list column read from comma-separated text.
type Labels []string

func (l *Labels) Scan(src any) error {
	*l = nil
	if s, ok := src.(string); ok && s != "" {
		*l = strings.Split(s, ",")
	}
	return nil
}

// Ports: ORM/EntityTest::testHas, ORM/EntityTest::testGetNoGetters, ORM/EntityTest::testGetNoException, ORM/EntityTest::testEmptyProperties, ORM/EntityTest::testEntitySetException
// Code that reads fields by name (a form, a behavior, a serializer) must
// tell a field that is there but empty from one the entity does not have;
// a nil field is there. An empty name is no field: reading it finds
// nothing and setting it is an error.
func TestEntityHas(t *testing.T) {
	e := &Filled{ID: 1, Name: "Juan"}
	for _, f := range []string{"id", "name", "foo", "author", "tags", "list"} {
		if !orm.Has(e, f) {
			t.Errorf("Has(%q) = false", f)
		}
	}
	if orm.Has(e, "last_name") || orm.Has(e, "") {
		t.Error("Has is true for a field the entity does not have")
	}
	if !orm.Has(e, "id", "foo") || orm.Has(e, "id", "nope") {
		t.Error("Has with several names must need every one")
	}
	if v, ok := orm.ColumnValue(e, "id"); !ok || v != 1 {
		t.Errorf("ColumnValue(id) = %v, %v", v, ok)
	}
	if v, ok := orm.ColumnValue(e, "name"); !ok || v != "Juan" {
		t.Errorf("ColumnValue(name) = %v, %v", v, ok)
	}
	if v, ok := orm.ColumnValue(e, "not_present"); ok || v != nil {
		t.Errorf("ColumnValue(not_present) = %v, %v; want nil, false", v, ok)
	}
	if _, ok := orm.ColumnValue(e, ""); ok {
		t.Error("ColumnValue reads an empty name")
	}
	if err := orm.SetColumnValue(e, "", "value"); !errors.Is(err, orm.ErrUnknownColumn) {
		t.Errorf("SetColumnValue with an empty name: %v", err)
	}
}

// Ports: ORM/EntityTest::testHasValue
// hasValue is how a template decides whether to show a field: only
// nothing, the empty string and an empty list count as no value; zero,
// false and "0" are values.
func TestEntityHasValue(t *testing.T) {
	foo := "x"
	e := &Filled{
		Name: "string", Zero: "0", Foo: &foo, Off: false,
		List: []string{"bar"}, Map: map[string]string{"foo": "bar"},
		At: time.Now(), Author: &ormtest.Bio{},
	}
	for _, f := range []string{"id", "name", "zero", "floaty", "off", "list", "map", "at", "author", "foo"} {
		if !orm.HasValue(e, f) {
			t.Errorf("HasValue(%q) = false", f)
		}
	}
	e.Name, e.Foo, e.List, e.Map, e.Author = "", nil, []string{}, map[string]string{}, nil
	for _, f := range []string{"name", "foo", "list", "map", "author", "tags", "missing"} {
		if orm.HasValue(e, f) {
			t.Errorf("HasValue(%q) = true", f)
		}
	}
	var null sql.Null[string]
	if orm.HasValue(&struct {
		ID   int
		Note sql.Null[string]
	}{Note: null}, "note") {
		t.Error("HasValue of a NULL sql.Null = true")
	}
	e.Floaty = 1.5
	if !orm.HasValue(e, "floaty") {
		t.Error("HasValue(1.5) = false")
	}
}

// Ports: ORM/EntityTest::testIsDirty, ORM/EntityTest::testGetDirty, ORM/EntityTest::testSetDirty
// Save writes only the dirty columns of a stored entity, so each field
// is cleaned and dirtied on its own; marking a field dirty drops the
// errors about its old value, or the entity could never be saved.
func TestEntityDirtyFields(t *testing.T) {
	e := &Filled{}
	for _, f := range []string{"id", "name", "zero"} {
		e.SetDirty(f, true)
	}
	if got := e.Dirty(); !slices.Equal(got, []string{"id", "name", "zero"}) {
		t.Errorf("Dirty() = %v", got)
	}
	for i, f := range []string{"id", "name", "zero"} {
		e.SetDirty(f, false)
		if e.IsDirty(f) || len(e.Dirty()) != 2-i {
			t.Errorf("after cleaning %s: Dirty() = %v", f, e.Dirty())
		}
	}
	if e.IsDirty("missing") {
		t.Error("a field nobody touched is dirty")
	}

	e.SetFieldErrors("name", validation.FieldErrors{{Message: "badness"}}, false)
	e.SetInvalidField("name", "x")
	e.SetDirty("name", true)
	if e.HasErrors() || e.InvalidField("name") != nil {
		t.Errorf("SetDirty kept errors %v / invalid %v", e.Errors(), e.Invalid())
	}
}

// Ports: ORM/EntityTest::testDirtyChangingProperties, ORM/EntityTest::testDirtyObjectReplacingEquivalentObject, ORM/EntityTest::testSetOneParamNoSetters
// Setting a field to the value it has is no change: an update must not
// write it, and its original stays. Times compare by instant, as PHP's
// == compares DateTime objects, so the same moment in another zone is no
// change; a list is always a change.
func TestSetColumnValueDirtiesOnChange(t *testing.T) {
	at := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	e := &Filled{Name: "Foo", At: at}
	e.Clean()
	if err := orm.SetColumnValue(e, "name", "Foo"); err != nil {
		t.Fatal(err)
	}
	if e.IsDirty("name") || e.HasOriginal("name") {
		t.Error("setting the same value dirtied the field")
	}
	if err := orm.SetColumnValue(e, "name", "Bar"); err != nil {
		t.Fatal(err)
	}
	if !e.IsDirty("name") {
		t.Error("a changed field is not dirty")
	}
	if err := orm.SetColumnValue(e, "name", "Baz"); err != nil {
		t.Fatal(err)
	}
	if v, _ := orm.Original(e, "name"); v != "Foo" {
		t.Errorf("Original(name) = %v; the first change wins", v)
	}

	if err := orm.SetColumnValue(e, "at", at.In(time.FixedZone("X", 3600))); err != nil {
		t.Fatal(err)
	}
	if e.IsDirty("at") {
		t.Error("the same instant in another zone dirtied the field")
	}
	if err := orm.SetColumnValue(e, "at", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !e.IsDirty("at") {
		t.Error("another instant did not dirty the field")
	}

	e.Clean()
	if err := orm.SetColumnValue(e, "labels", ""); err != nil {
		t.Fatal(err)
	}
	if !e.IsDirty("labels") {
		t.Error("a list did not count as a change")
	}
}

// Ports: ORM/EntityTest::testGetErrorAndSetError, ORM/EntityTest::testSetErrorDottedPath
// A field's errors are read back as set; a dotted name (the "_ids" of a
// belongsToMany field, a path into nested data) is kept whole, so the
// same path finds it again.
func TestEntityFieldErrorsAt(t *testing.T) {
	e := &Filled{}
	if len(e.Errors()) != 0 {
		t.Errorf("a new entity has errors %v", e.Errors())
	}
	e.SetFieldErrors("foo", validation.FieldErrors{{Message: "bar"}}, false)
	if got := orm.FieldErrorsAt(e, "foo"); !slices.Equal(got.Messages(), []string{"bar"}) {
		t.Errorf("FieldErrorsAt(foo) = %v", got)
	}
	if got := orm.FieldErrorsAt(e, "non_existent"); got != nil {
		t.Errorf("FieldErrorsAt(non_existent) = %v", got)
	}
	if got := e.Errors(); len(got) != 1 || got["foo"][0].Message != "bar" {
		t.Errorf("Errors() = %v", got)
	}

	ids := validation.FieldErrors{{Rule: "dummyRule", Message: "Error message"}}
	e.SetFieldErrors("patients._ids", ids, false)
	if got := orm.FieldErrorsAt(e, "patients._ids"); !slices.Equal(got, ids) {
		t.Errorf("FieldErrorsAt(patients._ids) = %v", got)
	}
	e.SetFieldErrors("foo.bar.baz", validation.FieldErrors{{Message: "deep error"}}, false)
	if got := orm.FieldErrorsAt(e, "foo.bar.baz"); !slices.Equal(got.Messages(), []string{"deep error"}) {
		t.Errorf("FieldErrorsAt(foo.bar.baz) = %v", got)
	}
}

// Ports: ORM/EntityTest::testErrorPathReading
// A form showing a nested input ("tags.0.body") reads its errors through
// the associated entities; the association itself gives the errors of
// what it holds, a list's by index without the clean ones, and a path
// that leads nowhere gives none.
func TestEntityErrorPathReading(t *testing.T) {
	terrible := validation.FieldErrors{{Message: "Terrible things"}}
	e := &Filled{Author: &ormtest.Bio{}, Tags: []ormtest.Bio{{}}}
	e.SetFieldErrors("wrong", validation.FieldErrors{{Message: "Bad stuff"}}, false)
	e.Author.SetFieldErrors("nope", terrible, false)
	e.Tags[0].SetFieldErrors("nope", terrible, false)

	for path, want := range map[string][]string{
		"wrong":          {"Bad stuff"},
		"author.nope":    {"Terrible things"},
		"tags.0.nope":    {"Terrible things"},
		"tags.0.mistake": nil,
		"author.mistake": nil,
		"author.1.nope":  nil,
		"tags.1.nope":    nil,
	} {
		if got := orm.FieldErrorsAt(e, path).Messages(); !slices.Equal(got, want) {
			t.Errorf("FieldErrorsAt(%q) = %v; want %v", path, got, want)
		}
	}
	if got := orm.ErrorsAt(e, "author"); !slices.Equal(got.Fields["nope"], terrible) {
		t.Errorf("ErrorsAt(author) = %v", got)
	}
	if got := orm.ErrorsAt(e, "tags.0"); !slices.Equal(got.Fields["nope"], terrible) {
		t.Errorf("ErrorsAt(tags.0) = %v", got)
	}
	e.Tags = append(e.Tags, ormtest.Bio{})
	got := orm.ErrorsAt(e, "tags")
	if len(got.Associated) != 1 || !slices.Equal(got.Associated["0"].Fields["nope"], terrible) {
		t.Errorf("ErrorsAt(tags) = %v", got)
	}
	for _, path := range []string{"wrong", "tags.5", "author.nope", "missing"} {
		if got := orm.ErrorsAt(e, path); !got.Empty() {
			t.Errorf("ErrorsAt(%q) = %v; want none", path, got)
		}
	}
}

// Ports: ORM/EntityTest::testHasErrorsRecursionError
// A parent and a child holding each other is a normal shape (a tree, a
// back-reference); asking whether either has errors must end.
func TestErrorsOfCycleWithoutErrors(t *testing.T) {
	parent := &Shelf{}
	parent.Self = &Shelf{Self: parent}
	if !orm.ErrorsOf(parent).Empty() || !orm.ErrorsOf(parent.Self).Empty() {
		t.Error("a cycle without errors has errors")
	}
}
