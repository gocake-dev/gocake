package scaffold_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

type metaStatus string

type metaCategory struct {
	orm.Entity
	ID       int            `json:"id"`
	ParentID *int           `json:"parent_id"`
	Name     string         `json:"name"`
	Parent   *metaCategory  `json:"parent,omitempty"`
	Children []metaCategory `json:"children"`
}

type metaProduct struct {
	orm.Entity
	ID         int64             `json:"id"`
	CategoryID int               `json:"category_id"`
	Name       string            `json:"name"`
	Status     metaStatus        `json:"status"`
	Price      float64           `json:"price"`
	Stock      int               `json:"stock,string"`
	Active     bool              `json:"active"`
	Photo      []byte            `json:"photo"`
	Labels     []string          `json:"labels,omitempty"`
	Released   *time.Time        `json:"released_at"`
	Extra      map[string]string `json:"extra"`
	Cost       float64           `json:"-"`
	Created    time.Time         `json:"created"`
	Draft      string            `orm:"-" json:"draft-note"`
	Category   *metaCategory     `json:"category,omitempty"`
	Tags       []mtTag           `json:"tags"`
}

// metaTables are tables without a connection: the metadata must come from
// the types and the configuration alone.
func metaTables() (*orm.Table[metaProduct], *orm.Table[metaCategory]) {
	categories := orm.NewTable[metaCategory](orm.TableConfig{Alias: "Categories", Table: "categories", Connection: "meta_no_such_connection"})
	products := orm.NewTable[metaProduct](orm.TableConfig{Alias: "Products", Table: "products", Connection: "meta_no_such_connection"})
	tags := orm.NewTable[mtTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: "meta_no_such_connection"})
	orm.AddBelongsTo(products, "Categories", categories, orm.BelongsToConfig{ForeignKey: []string{"category_id"}, Property: "category"})
	orm.AddBelongsToMany(products, "Tags", tags, orm.BelongsToManyConfig{JoinTable: "products_tags", ForeignKey: "product_id", TargetForeignKey: "tag_id", Property: "tags"})
	orm.AddBelongsTo(categories, "Parents", categories, orm.BelongsToConfig{ForeignKey: []string{"parent_id"}, Property: "parent"})
	orm.AddHasMany(categories, "Children", categories, orm.HasManyConfig{ForeignKey: []string{"parent_id"}, Property: "children"})
	return products, categories
}

func metaField(t *testing.T, fields []controller.ScaffoldFieldMetadata, name string) controller.ScaffoldFieldMetadata {
	t.Helper()
	for _, f := range fields {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("no field %s in %+v", name, fields)
	return controller.ScaffoldFieldMetadata{}
}

func TestScaffoldMetadataDescribesContract(t *testing.T) {
	products, _ := metaTables()
	s := scaffold.NewAPI(products)
	s.Writes = scaffold.AllowAdd | scaffold.AllowEdit
	s.AllowPublicWrites = true
	s.FormFields = []string{"name", "status", "price", "category_id", "tags", "id", "created", "cost", "no_such_column"}
	s.EditFields = []string{"name", "price"}
	s.ReadAssociations = []string{"Categories"}
	s.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) { return nil, nil }
	s.DeleteNoContent = true
	s.StrictJSON = true

	meta, ok := s.ScaffoldMetadata()
	if !ok {
		t.Fatal("ScaffoldMetadata() reported no metadata")
	}
	if meta.EntityName != "Product" || meta.EntityType != "scaffold_test.metaProduct" {
		t.Errorf("entity = %q (%q)", meta.EntityName, meta.EntityType)
	}
	if !meta.DeleteNoContent || !meta.StrictJSON || !meta.AllowPublicWrites || meta.HasDynamicFields {
		t.Errorf("flags = %+v", meta)
	}
	if !slices.Equal(meta.Writes, []string{"add", "edit"}) || !slices.Equal(meta.WritableActions, []string{"add", "edit"}) {
		t.Errorf("writes = %v, writable actions = %v", meta.Writes, meta.WritableActions)
	}
	if !slices.Equal(meta.ReadAssociations, []string{"Categories"}) {
		t.Errorf("read associations = %v", meta.ReadAssociations)
	}
	// The primary key, the timestamps, hidden fields and names that are not
	// fields of the entity are never writable.
	if want := []string{"name", "status", "price", "category_id", "tags"}; !slices.Equal(meta.EffectiveAddFields, want) {
		t.Errorf("effective add fields = %v, want %v", meta.EffectiveAddFields, want)
	}
	if want := []string{"name", "price"}; !slices.Equal(meta.EffectiveEditFields, want) {
		t.Errorf("effective edit fields = %v, want %v", meta.EffectiveEditFields, want)
	}

	type shape = controller.ScaffoldTypeMetadata
	for _, tc := range []struct {
		name, column, jsonName, kind, goType string
		nullable, omit, writable             bool
		shape                                shape
	}{
		{"ID", "id", "id", "column", "int64", false, false, false, shape{Type: "integer"}},
		{"Name", "name", "name", "column", "string", false, false, true, shape{Type: "string"}},
		{"Status", "status", "status", "column", "scaffold_test.metaStatus", false, false, true, shape{Type: "string"}},
		{"Price", "price", "price", "column", "float64", false, false, true, shape{Type: "number"}},
		{"Stock", "stock", "stock", "column", "int", false, false, false, shape{Type: "string"}},
		{"Active", "active", "active", "column", "bool", false, false, false, shape{Type: "boolean"}},
		{"Photo", "photo", "photo", "column", "[]uint8", true, false, false, shape{Type: "string", Format: "byte", Nullable: true}},
		{"Labels", "labels", "labels", "column", "[]string", false, true, false, shape{Type: "array", Items: &shape{Type: "string"}}},
		{"Released", "released", "released_at", "column", "*time.Time", true, false, false, shape{Type: "string", Format: "date-time", Nullable: true}},
		{"Extra", "extra", "extra", "column", "map[string]string", false, false, false, shape{Type: "unknown"}},
		{"Cost", "cost", "", "column", "float64", false, false, false, shape{Type: "number"}},
		{"Created", "created", "created", "column", "time.Time", false, false, false, shape{Type: "string", Format: "date-time"}},
		{"Draft", "", "draft-note", "unmapped", "string", false, false, false, shape{Type: "string"}},
		{"Category", "category", "category", "association", "*scaffold_test.metaCategory", false, true, false, shape{Type: "entity", Entity: "scaffold_test.metaCategory"}},
		{"Tags", "tags", "tags", "association", "[]scaffold_test.mtTag", true, false, true, shape{Type: "array", Nullable: true, Items: &shape{Type: "entity", Entity: "scaffold_test.mtTag"}}},
	} {
		f := metaField(t, meta.Fields, tc.name)
		got, _ := json.Marshal(f)
		want, _ := json.Marshal(controller.ScaffoldFieldMetadata{
			Name: tc.name, Column: tc.column, JSON: tc.jsonName, Kind: tc.kind, GoType: tc.goType,
			Nullable: tc.nullable, OmitEmpty: tc.omit, Writable: tc.writable, Shape: tc.shape,
		})
		if string(got) != string(want) {
			t.Errorf("field %s =\n  %s, want\n  %s", tc.name, got, want)
		}
	}
	if len(meta.Fields) != 16 {
		t.Errorf("%d fields, want 16: the embedded orm.Entity is not one", len(meta.Fields))
	}

	// The entities the JSON can nest, the recursive one once.
	var names []string
	for _, e := range meta.Entities {
		names = append(names, e.Name+"="+e.GoType)
	}
	if want := []string{"MetaCategory=scaffold_test.metaCategory", "MtTag=scaffold_test.mtTag"}; !slices.Equal(names, want) {
		t.Errorf("entities = %v, want %v", names, want)
	}
	parent := metaField(t, meta.Entities[0].Fields, "Parent")
	if parent.Shape.Type != "entity" || parent.Shape.Entity != "scaffold_test.metaCategory" {
		t.Errorf("recursive parent = %+v", parent)
	}

	var assocs []string
	for _, a := range meta.Associations {
		assocs = append(assocs, strings.Join([]string{a.Alias, a.Type, a.Property, a.ForeignKey, a.Target, a.Entity}, "|")+
			map[bool]string{true: "|read"}[a.Readable]+map[bool]string{true: "|write"}[a.Writable])
	}
	if want := []string{
		"Categories|belongsTo|category|category_id|Categories|scaffold_test.metaCategory|read|write",
		"Tags|belongsToMany|tags|product_id|Tags|scaffold_test.mtTag|write",
	}; !slices.Equal(assocs, want) {
		t.Errorf("associations = %v, want %v", assocs, want)
	}
}

// A read-only scaffold reports no writable action, whatever its allowlist.
func TestScaffoldMetadataReadOnly(t *testing.T) {
	products, _ := metaTables()
	s := scaffold.NewAPI(products)
	s.FormFields = []string{"name"}
	s.CustomFieldsFunc = func(context.Context, controller.Controller) ([]orm.CustomFieldDef, error) { return nil, nil }
	meta, _ := s.ScaffoldMetadata()
	if len(meta.Writes) != 0 || len(meta.WritableActions) != 0 || meta.DeleteNoContent || meta.StrictJSON {
		t.Errorf("read-only metadata = %+v", meta)
	}
	if !slices.Equal(meta.EffectiveAddFields, []string{"name"}) || !meta.HasDynamicFields {
		t.Errorf("effective add fields = %v, dynamic = %v", meta.EffectiveAddFields, meta.HasDynamicFields)
	}
}

// Describing a scaffold twice gives the same bytes.
func TestScaffoldMetadataIsDeterministic(t *testing.T) {
	_, categories := metaTables()
	s := scaffold.New(categories)
	first, _ := s.ScaffoldMetadata()
	a, _ := json.Marshal(first)
	for range 5 {
		again, _ := s.ScaffoldMetadata()
		if b, _ := json.Marshal(again); string(a) != string(b) {
			t.Fatalf("metadata changed between calls:\n%s\n%s", a, b)
		}
	}
	if len(first.Entities) != 0 {
		t.Errorf("a self-referential entity lists itself as related: %+v", first.Entities)
	}
}
