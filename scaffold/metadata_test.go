package scaffold_test

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/controller"
	alphamodel "github.com/gocake-dev/gocake/internal/typeidtest/alpha/model"
	betamodel "github.com/gocake-dev/gocake/internal/typeidtest/beta/model"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

// metaPkg is the package path the tests' entity types are keyed by.
const metaPkg = "github.com/gocake-dev/gocake/scaffold_test"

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
	if meta.EntityName != "Product" || meta.EntityType != "scaffold_test.metaProduct" || meta.EntityKey != metaPkg+".metaProduct" {
		t.Errorf("entity = %q (%q, %q)", meta.EntityName, meta.EntityType, meta.EntityKey)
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
		// inputNullable: a request may send null wherever the type takes
		// it, whatever omitempty does to the response.
		inputNullable bool
	}{
		{"ID", "id", "id", "column", "int64", false, false, false, shape{Type: "integer"}, false},
		{"Name", "name", "name", "column", "string", false, false, true, shape{Type: "string"}, false},
		{"Status", "status", "status", "column", "scaffold_test.metaStatus", false, false, true, shape{Type: "string"}, false},
		{"Price", "price", "price", "column", "float64", false, false, true, shape{Type: "number"}, false},
		{"Stock", "stock", "stock", "column", "int", false, false, false, shape{Type: "string"}, false},
		{"Active", "active", "active", "column", "bool", false, false, false, shape{Type: "boolean"}, false},
		{"Photo", "photo", "photo", "column", "[]uint8", true, false, false, shape{Type: "string", Format: "byte", Nullable: true}, true},
		{"Labels", "labels", "labels", "column", "[]string", false, true, false, shape{Type: "array", Items: &shape{Type: "string"}}, true},
		{"Released", "released", "released_at", "column", "*time.Time", true, false, false, shape{Type: "string", Format: "date-time", Nullable: true}, true},
		{"Extra", "extra", "extra", "column", "map[string]string", false, false, false, shape{Type: "unknown"}, false},
		{"Cost", "cost", "", "column", "float64", false, false, false, shape{Type: "number"}, false},
		{"Created", "created", "created", "column", "time.Time", false, false, false, shape{Type: "string", Format: "date-time"}, false},
		{"Draft", "", "draft-note", "unmapped", "string", false, false, false, shape{Type: "string"}, false},
		{"Category", "category", "category", "association", "*scaffold_test.metaCategory", false, true, false, shape{Type: "entity", Entity: metaPkg + ".metaCategory"}, true},
		{"Tags", "tags", "tags", "association", "[]scaffold_test.mtTag", true, false, true, shape{Type: "array", Nullable: true, Items: &shape{Type: "entity", Entity: metaPkg + ".mtTag"}}, true},
	} {
		f := metaField(t, meta.Fields, tc.name)
		got, _ := json.Marshal(f)
		want, _ := json.Marshal(controller.ScaffoldFieldMetadata{
			Name: tc.name, Column: tc.column, JSON: tc.jsonName, Kind: tc.kind, GoType: tc.goType,
			Nullable: tc.nullable, InputNullable: tc.inputNullable, OmitEmpty: tc.omit, Writable: tc.writable, Shape: tc.shape,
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
		names = append(names, e.Name+"="+e.GoType+"="+e.Key)
	}
	if want := []string{
		"MetaCategory=scaffold_test.metaCategory=" + metaPkg + ".metaCategory",
		"MtTag=scaffold_test.mtTag=" + metaPkg + ".mtTag",
	}; !slices.Equal(names, want) {
		t.Errorf("entities = %v, want %v", names, want)
	}
	parent := metaField(t, meta.Entities[0].Fields, "Parent")
	if parent.Shape.Type != "entity" || parent.Shape.Entity != metaPkg+".metaCategory" {
		t.Errorf("recursive parent = %+v", parent)
	}

	var assocs []string
	for _, a := range meta.Associations {
		assocs = append(assocs, strings.Join([]string{a.Alias, a.Type, a.Property, a.ForeignKey, a.Target, a.Entity, a.FlatIDsKey}, "|")+
			map[bool]string{true: "|read"}[a.Readable]+map[bool]string{true: "|write"}[a.Writable])
	}
	if want := []string{
		"Categories|belongsTo|category|category_id|Categories|scaffold_test.metaCategory||read|write",
		"Tags|belongsToMany|tags|product_id|Tags|scaffold_test.mtTag|tag_ids|write",
	}; !slices.Equal(assocs, want) {
		t.Errorf("associations = %v, want %v", assocs, want)
	}
}

// A read-only scaffold reports no writable action and no writable field,
// whatever its allowlist: the generated starter sets FormFields and leaves
// Writes at zero.
func TestScaffoldMetadataReadOnly(t *testing.T) {
	products, _ := metaTables()
	s := scaffold.NewAPI(products)
	s.FormFields = []string{"name"}
	s.CustomFieldsFunc = func(context.Context, controller.Controller) ([]orm.CustomFieldDef, error) { return nil, nil }
	meta, _ := s.ScaffoldMetadata()
	if len(meta.Writes) != 0 || len(meta.WritableActions) != 0 || meta.DeleteNoContent || meta.StrictJSON {
		t.Errorf("read-only metadata = %+v", meta)
	}
	if len(meta.EffectiveAddFields) != 0 || len(meta.EffectiveEditFields) != 0 || !meta.HasDynamicFields {
		t.Errorf("effective fields = %v / %v, dynamic = %v", meta.EffectiveAddFields, meta.EffectiveEditFields, meta.HasDynamicFields)
	}
	if !slices.Equal(meta.FormFields, []string{"name"}) {
		t.Errorf("the configured allowlist = %v", meta.FormFields)
	}
	for _, f := range meta.Fields {
		if f.Writable {
			t.Errorf("a read-only scaffold advertises %s as writable", f.Name)
		}
	}
}

// The effective write permissions are the scaffold's whole answer, per
// action: Writes, Authorize or AllowPublicWrites, a field to set, and the
// AssociationOptions the written associations require.
func TestScaffoldMetadataEffectiveWrites(t *testing.T) {
	options := func(context.Context, controller.Controller, string) ([]view.Option, error) { return nil, nil }
	authorize := func(context.Context, controller.Controller, string, *metaProduct) error { return nil }
	for _, tc := range []struct {
		name      string
		configure func(s *scaffold.Scaffold[metaProduct])
		actions   []string
		add, edit []string
		missing   []string
		writable  []string // associations
	}{
		{
			name: "writes without authorization",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.FormFields = scaffold.AllowAllWrites, []string{"name"}
			},
		},
		{
			name: "authorized",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.FormFields, s.Authorize = scaffold.AllowAllWrites, []string{"name"}, authorize
			},
			actions: []string{"add", "edit", "delete"}, add: []string{"name"}, edit: []string{"name"},
		},
		{
			name: "one action named",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.FormFields, s.Authorize = scaffold.AllowEdit, []string{"name", "price"}, authorize
			},
			actions: []string{"edit"}, edit: []string{"name", "price"},
		},
		{
			name: "no field a request can set",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
				s.AddFields, s.EditFields = []string{"id", "created", "cost"}, []string{"name"}
			},
			actions: []string{"edit", "delete"}, edit: []string{"name"},
		},
		{
			name: "foreign key without association options",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
				s.AddFields, s.EditFields = []string{"name", "category_id"}, []string{"name"}
			},
			actions: []string{"edit", "delete"}, edit: []string{"name"}, missing: []string{"Categories"},
		},
		{
			name: "belongsToMany without association options",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
				s.FormFields = []string{"name", "tags", "category_id"}
			},
			actions: []string{"delete"}, missing: []string{"Categories", "Tags"},
		},
		{
			name: "association options",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.AllowPublicWrites, s.AssociationOptions = scaffold.AllowAllWrites, true, options
				s.FormFields = []string{"name", "tags", "category_id"}
			},
			actions: []string{"add", "edit", "delete"},
			add:     []string{"name", "tags", "category_id"}, edit: []string{"name", "tags", "category_id"},
			writable: []string{"Categories", "Tags"},
		},
		{
			name: "missing options of a disabled action",
			configure: func(s *scaffold.Scaffold[metaProduct]) {
				s.Writes, s.AllowPublicWrites = scaffold.AllowDelete, true
				s.FormFields = []string{"name", "tags"}
			},
			actions: []string{"delete"},
		},
	} {
		products, _ := metaTables()
		s := scaffold.NewAPI(products)
		tc.configure(s)
		meta, _ := s.ScaffoldMetadata()
		if !slices.Equal(meta.WritableActions, tc.actions) {
			t.Errorf("%s: writable actions = %v, want %v", tc.name, meta.WritableActions, tc.actions)
		}
		if !slices.Equal(meta.EffectiveAddFields, tc.add) || !slices.Equal(meta.EffectiveEditFields, tc.edit) {
			t.Errorf("%s: effective fields = %v / %v, want %v / %v", tc.name, meta.EffectiveAddFields, meta.EffectiveEditFields, tc.add, tc.edit)
		}
		if !slices.Equal(meta.MissingAssociationOptions, tc.missing) {
			t.Errorf("%s: missing association options = %v, want %v", tc.name, meta.MissingAssociationOptions, tc.missing)
		}
		var writable []string
		for _, a := range meta.Associations {
			if a.Writable {
				writable = append(writable, a.Alias)
			}
		}
		if !slices.Equal(writable, tc.writable) {
			t.Errorf("%s: writable associations = %v, want %v", tc.name, writable, tc.writable)
		}
		for _, f := range meta.Fields {
			if want := f.Column != "" && (slices.Contains(tc.add, f.Column) || slices.Contains(tc.edit, f.Column)); f.Writable != want {
				t.Errorf("%s: field %s writable = %v, want %v", tc.name, f.Name, f.Writable, want)
			}
		}
	}
}

// ScopeMember is reported apart from ScopeQuery.
func TestScaffoldMetadataReportsScopeMember(t *testing.T) {
	products, _ := metaTables()
	s := scaffold.NewAPI(products)
	if meta, _ := s.ScaffoldMetadata(); meta.HasScopeMember || meta.HasScopeQuery {
		t.Errorf("a scaffold without scopes reports %+v", meta)
	}
	s.ScopeMember = func(_ context.Context, _ controller.Controller, _ string, q *orm.Query[metaProduct]) (*orm.Query[metaProduct], error) {
		return q, nil
	}
	if meta, _ := s.ScaffoldMetadata(); !meta.HasScopeMember || meta.HasScopeQuery {
		t.Errorf("hasScopeMember = %v, hasScopeQuery = %v", meta.HasScopeMember, meta.HasScopeQuery)
	}
}

// Two packages' entity types of one name are two types: reflect prints
// both "model.Item", their keys tell them apart.
func TestScaffoldMetadataKeysTypesByPackage(t *testing.T) {
	type holder struct {
		orm.Entity
		ID    int              `json:"id"`
		Alpha *alphamodel.Item `json:"alpha"`
		Beta  []betamodel.Item `json:"beta"`
	}
	alphas := orm.NewTable[alphamodel.Item](orm.TableConfig{Alias: "Items", Table: "items", Connection: "meta_no_such_connection"})
	betas := orm.NewTable[betamodel.Item](orm.TableConfig{Alias: "Items", Table: "items", Connection: "meta_no_such_connection"})
	a, _ := scaffold.NewAPI(alphas).ScaffoldMetadata()
	b, _ := scaffold.NewAPI(betas).ScaffoldMetadata()
	if a.EntityType != "model.Item" || b.EntityType != "model.Item" {
		t.Fatalf("displayed types = %q, %q, want model.Item twice", a.EntityType, b.EntityType)
	}
	const pkg = "github.com/gocake-dev/gocake/internal/typeidtest/"
	if a.EntityKey != pkg+"alpha/model.Item" || b.EntityKey != pkg+"beta/model.Item" {
		t.Errorf("keys = %q, %q", a.EntityKey, b.EntityKey)
	}

	holders := orm.NewTable[holder](orm.TableConfig{Alias: "Holders", Table: "holders", Connection: "meta_no_such_connection"})
	meta, _ := scaffold.NewAPI(holders).ScaffoldMetadata()
	if len(meta.Entities) != 2 || meta.Entities[0].Key != a.EntityKey || meta.Entities[1].Key != b.EntityKey ||
		meta.Entities[0].GoType != "model.Item" || meta.Entities[1].GoType != "model.Item" {
		t.Fatalf("nested entities = %+v, want the two Items by key", meta.Entities)
	}
	if got := metaField(t, meta.Fields, "Alpha").Shape.Entity; got != a.EntityKey {
		t.Errorf("Alpha refers to %q", got)
	}
	if got := metaField(t, meta.Fields, "Beta").Shape.Items.Entity; got != b.EntityKey {
		t.Errorf("Beta refers to %q", got)
	}
	if metaField(t, meta.Entities[0].Fields, "Name").JSON != "name" || metaField(t, meta.Entities[1].Fields, "Code").JSON != "code" {
		t.Errorf("the two Items share their fields: %+v", meta.Entities)
	}
}

type metaStamps struct {
	CreatedBy int `json:"created_by"`
}

type metaAudit struct {
	Approved time.Time `json:"approved"`
}

type metaOwner struct {
	orm.Entity
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type metaDocument struct {
	orm.Entity
	ID         int `json:"id"`
	metaStamps `json:"-"`
	metaAudit  `json:"audit"`
	OwnerID    int         `json:"owner_id"`
	Owner      *metaOwner  `json:"-"`
	Reviewers  []metaOwner `json:"reviewers"`
}

// The described JSON is encoding/json's, whatever the ORM flattens: an
// embedded struct tagged "-" emits nothing, a named one is one nested
// object, and a hidden association's entity is not exported.
func TestScaffoldMetadataFollowsEmbeddedAndHiddenJSON(t *testing.T) {
	documents := orm.NewTable[metaDocument](orm.TableConfig{Alias: "Documents", Table: "documents", Connection: "meta_no_such_connection"})
	owners := orm.NewTable[metaOwner](orm.TableConfig{Alias: "Owners", Table: "owners", Connection: "meta_no_such_connection"})
	orm.AddBelongsTo(documents, "Owners", owners, orm.BelongsToConfig{ForeignKey: []string{"owner_id"}, Property: "owner"})
	s := scaffold.NewAPI(documents)
	s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
	s.FormFields = []string{"approved", "created_by"}
	meta, _ := s.ScaffoldMetadata()

	// Hidden with its embedded struct.
	if f := metaField(t, meta.Fields, "CreatedBy"); f.JSON != "" || f.Column != "created_by" {
		t.Errorf("a field of an embedded struct tagged \"-\" = %+v", f)
	}
	// Nested under the embedded struct's name, not a top-level key; the
	// column is still the request's key.
	if f := metaField(t, meta.Fields, "Approved"); f.JSON != "" || f.Column != "approved" || !f.Writable {
		t.Errorf("a field of a named embedded struct = %+v", f)
	}
	audit := metaField(t, meta.Fields, "metaAudit")
	if audit.JSON != "audit" || audit.Kind != "embedded" || audit.Column != "" || audit.Shape.Type != "entity" || audit.Shape.Entity != metaPkg+".metaAudit" {
		t.Errorf("the nested object = %+v", audit)
	}

	var keys []string
	for _, e := range meta.Entities {
		keys = append(keys, e.Key)
	}
	// metaOwner is described once, for the reviewers the JSON shows; the
	// hidden owner alone would not have exported it.
	if want := []string{metaPkg + ".metaAudit", metaPkg + ".metaOwner"}; !slices.Equal(keys, want) {
		t.Fatalf("entities = %v, want %v", keys, want)
	}
	if f := metaField(t, meta.Entities[0].Fields, "Approved"); f.JSON != "approved" || f.Shape.Format != "date-time" {
		t.Errorf("the nested object's field = %+v", f)
	}

	type hiddenOnly struct {
		orm.Entity
		ID    int        `json:"id"`
		Owner *metaOwner `json:"-"`
	}
	hidden := orm.NewTable[hiddenOnly](orm.TableConfig{Alias: "Hidden", Table: "hidden", Connection: "meta_no_such_connection"})
	if meta, _ := scaffold.NewAPI(hidden).ScaffoldMetadata(); len(meta.Entities) != 0 {
		t.Errorf("a hidden association exported %+v", meta.Entities)
	}

	// The description is the JSON the entity really has.
	raw, err := json.Marshal(metaDocument{})
	if err != nil {
		t.Fatal(err)
	}
	var served map[string]json.RawMessage
	if err := json.Unmarshal(raw, &served); err != nil {
		t.Fatal(err)
	}
	var described []string
	for _, f := range meta.Fields {
		if f.JSON != "" {
			described = append(described, f.JSON)
		}
	}
	slices.Sort(described)
	if got := slices.Sorted(maps.Keys(served)); !slices.Equal(got, described) {
		t.Errorf("the JSON has %v, the metadata describes %v", got, described)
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
