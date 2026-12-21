package orm_test

import (
	"reflect"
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
