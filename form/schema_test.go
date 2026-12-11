package form_test

import (
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/form"
)

// AddFields registers multiple fields in declaration order with either shorthand types or attribute maps.
// Ports: Form/SchemaTest::testAddingMultipleFields
func TestSchemaAddingMultipleFields(t *testing.T) {
	schema := &form.Schema{}
	schema.AddFields(
		form.FieldDefinition{Name: "email", Attributes: "string"},
		form.FieldDefinition{Name: "body", Attributes: map[string]any{"type": "string", "length": 1000}},
	)

	wantFields := []string{"email", "body"}
	if got := schema.Fields(); !reflect.DeepEqual(got, wantFields) {
		t.Fatalf("Fields() = %v, want %v", got, wantFields)
	}
	if got := schema.Field("email")["type"]; got != "string" {
		t.Fatalf("Field(email)[type] = %v, want string", got)
	}
	if got := schema.Field("body")["type"]; got != "string" {
		t.Fatalf("Field(body)[type] = %v, want string", got)
	}
	if got := schema.Field("body")["length"]; got != 1000 {
		t.Fatalf("Field(body)[length] = %v, want 1000", got)
	}
}

// AddField supports chaining, fills default attribute keys, and accepts both maps and type strings.
// Ports: Form/SchemaTest::testAddingFields
func TestSchemaAddingFields(t *testing.T) {
	schema := &form.Schema{}

	res := schema.AddField("name", map[string]any{"type": "string"})
	if res != schema {
		t.Fatal("AddField should return the schema for chaining")
	}
	if got := schema.Fields(); !reflect.DeepEqual(got, []string{"name"}) {
		t.Fatalf("Fields() = %v, want [name]", got)
	}
	want := map[string]any{"type": "string", "length": nil, "precision": nil, "default": nil}
	if got := schema.Field("name"); !reflect.DeepEqual(got, want) {
		t.Fatalf("Field(name) = %#v, want %#v", got, want)
	}

	res = schema.AddField("email", "string")
	if res != schema {
		t.Fatal("AddField should return the schema for chaining")
	}
	if got := schema.Fields(); !reflect.DeepEqual(got, []string{"name", "email"}) {
		t.Fatalf("Fields() = %v, want [name email]", got)
	}
	if got := schema.Field("email"); !reflect.DeepEqual(got, want) {
		t.Fatalf("Field(email) = %#v, want %#v", got, want)
	}
}

// AddField drops unsupported attribute keys so schemas only expose whitelisted metadata.
// Ports: Form/SchemaTest::testAddingFieldsWhitelist
func TestSchemaAddingFieldsWhitelist(t *testing.T) {
	schema := &form.Schema{}
	schema.AddField("name", map[string]any{"derp": "derp", "type": "string"})

	want := map[string]any{"type": "string", "length": nil, "precision": nil, "default": nil}
	if got := schema.Field("name"); !reflect.DeepEqual(got, want) {
		t.Fatalf("Field(name) = %#v, want %#v", got, want)
	}
}

// RemoveField deletes a field from the schema and returns the schema for chaining.
// Ports: Form/SchemaTest::testRemovingFields
func TestSchemaRemovingFields(t *testing.T) {
	schema := &form.Schema{}
	schema.AddField("name", map[string]any{"type": "string"})
	if got := schema.Fields(); !reflect.DeepEqual(got, []string{"name"}) {
		t.Fatalf("Fields() = %v, want [name]", got)
	}

	res := schema.RemoveField("name")
	if res != schema {
		t.Fatal("RemoveField should return the schema for chaining")
	}
	if got := schema.Fields(); len(got) != 0 {
		t.Fatalf("Fields() = %v, want empty", got)
	}
	if got := schema.Field("name"); got != nil {
		t.Fatalf("Field(name) = %#v, want nil", got)
	}
}

// FieldType reports a field's type string when present and false for missing fields.
// Ports: Form/SchemaTest::testFieldType
func TestSchemaFieldType(t *testing.T) {
	schema := &form.Schema{}
	schema.AddField("name", "string").
		AddField("numbery", map[string]any{
			"type":     "decimal",
			"required": true,
		})

	if got, ok := schema.FieldType("name"); !ok || got != "string" {
		t.Fatalf("FieldType(name) = (%q, %v), want (string, true)", got, ok)
	}
	if got, ok := schema.FieldType("numbery"); !ok || got != "decimal" {
		t.Fatalf("FieldType(numbery) = (%q, %v), want (decimal, true)", got, ok)
	}
	if got, ok := schema.FieldType("nope"); ok || got != "" {
		t.Fatalf("FieldType(nope) = (%q, %v), want (\"\", false)", got, ok)
	}
}

// DebugInfo exposes a defensive snapshot of all registered schema fields under _fields.
// Ports: Form/SchemaTest::testDebugInfo
func TestSchemaDebugInfo(t *testing.T) {
	schema := &form.Schema{}
	schema.AddField("name", "string").
		AddField("numbery", map[string]any{
			"type":     "decimal",
			"required": true,
		})

	got := schema.DebugInfo()
	want := map[string]any{
		"_fields": map[string]map[string]any{
			"name":    {"type": "string", "length": nil, "precision": nil, "default": nil},
			"numbery": {"type": "decimal", "length": nil, "precision": nil, "default": nil},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DebugInfo() = %#v, want %#v", got, want)
	}

	// Mutating returned maps must not mutate the schema.
	got["_fields"].(map[string]map[string]any)["name"]["type"] = "mutated"
	if typ, _ := schema.FieldType("name"); typ != "string" {
		t.Fatalf("schema mutated through DebugInfo: FieldType(name) = %q", typ)
	}
}
