package orm_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/orm"
)

type describeAudit struct {
	Created  time.Time  `json:"created"`
	Modified *time.Time `json:"modified,omitempty"`
}

type describeTag struct {
	orm.Entity
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type describeArticle struct {
	orm.Entity
	ID       int64  `json:"id"`
	Title    string `orm:"headline" json:"title"`
	Body     string
	Secret   string `json:"-"`
	Views    int    `json:"views,string"`
	Draft    bool   `json:"draft,omitzero"`
	Password string `orm:"password,virtual" json:"-"`
	Computed string `orm:"-" json:"computed"`
	Ignored  string `orm:"-" json:"-"`
	describeAudit
	Author *describeTag  `json:"author,omitempty"`
	Tags   []describeTag `json:"tags"`
	note   string
}

func TestDescribeFields(t *testing.T) {
	_ = describeArticle{}.note
	got, err := orm.DescribeFields[describeArticle]()
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		name, column string
		kind         orm.FieldKind
		json         string
		omit, str    bool
		typ          reflect.Type
	}
	want := []row{
		{"ID", "id", orm.FieldColumn, "id", false, false, reflect.TypeFor[int64]()},
		{"Title", "headline", orm.FieldColumn, "title", false, false, reflect.TypeFor[string]()},
		{"Body", "body", orm.FieldColumn, "Body", false, false, reflect.TypeFor[string]()},
		{"Secret", "secret", orm.FieldColumn, "", false, false, reflect.TypeFor[string]()},
		{"Views", "views", orm.FieldColumn, "views", false, true, reflect.TypeFor[int]()},
		{"Draft", "draft", orm.FieldColumn, "draft", true, false, reflect.TypeFor[bool]()},
		{"Password", "password", orm.FieldVirtual, "", false, false, reflect.TypeFor[string]()},
		{"Computed", "", orm.FieldUnmapped, "computed", false, false, reflect.TypeFor[string]()},
		{"Ignored", "", orm.FieldUnmapped, "", false, false, reflect.TypeFor[string]()},
		{"Created", "created", orm.FieldColumn, "created", false, false, reflect.TypeFor[time.Time]()},
		{"Modified", "modified", orm.FieldColumn, "modified", true, false, reflect.TypeFor[*time.Time]()},
		{"Author", "author", orm.FieldAssociation, "author", true, false, reflect.TypeFor[*describeTag]()},
		{"Tags", "tags", orm.FieldAssociation, "tags", false, false, reflect.TypeFor[[]describeTag]()},
	}
	if len(got) != len(want) {
		t.Fatalf("DescribeFields returned %d fields, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Name != w.name || g.Column != w.column || g.Kind != w.kind || g.JSONName != w.json ||
			g.OmitEmpty != w.omit || g.JSONString != w.str || g.Type != w.typ {
			t.Errorf("field %d = %+v, want %+v", i, g, w)
		}
	}
}

// The embedded orm.Entity and its state are never described, and the
// result is the caller's own copy.
func TestDescribeFieldsHidesEntityState(t *testing.T) {
	got, err := orm.DescribeFieldsOf(reflect.TypeFor[describeTag]())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "ID" || got[1].Name != "Name" {
		t.Fatalf("DescribeFieldsOf(describeTag) = %+v, want only ID and Name", got)
	}
	got[0].Column = "changed"
	again, _ := orm.DescribeFields[describeTag]()
	if again[0].Column != "id" {
		t.Fatalf("a caller's change reached the cached description: %+v", again[0])
	}
}

func TestDescribeFieldsRejectsNonStruct(t *testing.T) {
	if _, err := orm.DescribeFields[int](); err == nil {
		t.Fatal("DescribeFields[int] returned no error")
	}
	if _, err := orm.DescribeFieldsOf(nil); err == nil {
		t.Fatal("DescribeFieldsOf(nil) returned no error")
	}
}

type describeHiddenAudit struct {
	CreatedBy int `json:"created_by"`
}

type describeNestedAudit struct {
	Approved time.Time `json:"approved"`
	Reviewer string    `orm:"-" json:"reviewer"`
}

type describeEmbedding struct {
	orm.Entity
	ID                  int `json:"id"`
	describeHiddenAudit `json:"-"`
	describeNestedAudit `json:"audit,omitempty"`
	describeAudit       `json:",omitempty"`
	Owner               *describeTag `json:"-"`
}

// encoding/json decides what an embedded struct's fields are in the JSON,
// whatever the ORM flattens: a struct tagged "-" hides them, a named one
// nests them, and one without a name promotes them.
func TestDescribeFieldsFollowsEmbeddedJSONTags(t *testing.T) {
	got, err := orm.DescribeFields[describeEmbedding]()
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		name, column string
		kind         orm.FieldKind
		json         string
		omit         bool
	}
	want := []row{
		{"ID", "id", orm.FieldColumn, "id", false},
		// Hidden with its embedded struct, though the ORM maps the column.
		{"CreatedBy", "created_by", orm.FieldColumn, "", false},
		// One nested object, then its fields, which are not top-level keys.
		{"describeNestedAudit", "", orm.FieldEmbedded, "audit", true},
		{"Approved", "approved", orm.FieldColumn, "", false},
		{"Reviewer", "", orm.FieldUnmapped, "", false},
		// Promoted: the embedded field's tag has options but no name.
		{"Created", "created", orm.FieldColumn, "created", false},
		{"Modified", "modified", orm.FieldColumn, "modified", true},
		{"Owner", "owner", orm.FieldAssociation, "", false},
	}
	var rows []row
	for _, g := range got {
		rows = append(rows, row{g.Name, g.Column, g.Kind, g.JSONName, g.OmitEmpty})
	}
	if !slices.Equal(rows, want) {
		t.Fatalf("DescribeFields =\n  %+v, want\n  %+v", rows, want)
	}
	if got[2].Type != reflect.TypeFor[describeNestedAudit]() {
		t.Errorf("the nested object's type = %s", got[2].Type)
	}

	// The description is the JSON encoding/json writes.
	raw, err := json.Marshal(describeEmbedding{})
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if _, serialized := keys[g.JSONName]; g.JSONName != "" && !g.OmitEmpty && !serialized {
			t.Errorf("%s is described as the key %q, which the JSON %s lacks", g.Name, g.JSONName, raw)
		}
	}
	for key := range keys {
		if !slices.ContainsFunc(got, func(g orm.FieldDescription) bool { return g.JSONName == key }) {
			t.Errorf("the JSON key %q of %s is not described", key, raw)
		}
	}
}

type describeDomInner struct {
	Label string `json:"name" orm:"inner_label"`
	Same  string `orm:"same_a"`
}

type describeDomOther struct {
	Same string `orm:"same_b"`
	Tag  string `json:"tagged" orm:"tag_b"`
}

type describeDomOuter struct {
	orm.Entity
	ID int `json:"id"`
	describeDomInner
	describeDomOther
	Name int    `json:"name" orm:"outer_name"`
	Tag  string `orm:"tag_a"`
}

// TestDescribeFieldsJSONDominance verifies that DescribeFields resolves
// competing JSON keys using encoding/json's depth, explicit-tag, and ambiguity
// rules so exported contracts never emit duplicate properties.
func TestDescribeFieldsJSONDominance(t *testing.T) {
	got, err := orm.DescribeFields[describeDomOuter]()
	if err != nil {
		t.Fatalf("DescribeFields: %v", err)
	}
	jsonByField := map[string]string{}
	seenJSON := map[string]int{}
	for _, f := range got {
		if f.JSONName != "" {
			jsonByField[f.Name] = f.JSONName
			seenJSON[f.JSONName]++
		}
	}
	for k, n := range seenJSON {
		if n > 1 {
			t.Errorf("duplicate JSON key %q emitted %d times", k, n)
		}
	}
	// Outer Name (depth 1) dominates embedded Label (depth 2) on "name".
	if jsonByField["Name"] != "name" {
		t.Errorf("expected outer Name to win JSON key \"name\", got %q", jsonByField["Name"])
	}
	if jsonByField["Label"] != "" {
		t.Errorf("expected embedded Label to be dominated, got JSON key %q", jsonByField["Label"])
	}
	// Ambiguous Same (both depth 2, untagged) cancels both in encoding/json.
	if seenJSON["Same"] != 0 {
		t.Errorf("expected ambiguous Same to be omitted from JSON, got count %d", seenJSON["Same"])
	}
	// Cross-check against actual encoding/json output.
	raw, err := json.Marshal(describeDomOuter{Name: 7})
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]json.RawMessage
	if err := json.Unmarshal(raw, &actual); err != nil {
		t.Fatal(err)
	}
	if len(actual) != len(seenJSON) {
		t.Errorf("described keys %v != encoding/json keys %v (%s)", seenJSON, actual, raw)
	}
	for k := range actual {
		if seenJSON[k] != 1 {
			t.Errorf("encoding/json emitted %q, DescribeFields count=%d", k, seenJSON[k])
		}
	}
}
