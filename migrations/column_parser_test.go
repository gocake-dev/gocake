package migrations

import (
	"errors"
	"reflect"
	"testing"
)

func field(name, typ string, options Options) ParsedField {
	return ParsedField{Name: name, Type: typ, Options: options}
}

func mustParseFields(t *testing.T, args ...string) []ParsedField {
	t.Helper()
	fields, err := ParseFields(args)
	if err != nil {
		t.Fatal(err)
	}
	return fields
}

// Ports: Migrations/Util/ColumnParserTest::testParseFields
//
// The fields of `bake migration` become the columns of the migration: their
// types come from the grammar or, when left out, from the field's name, and
// each type gets the length the plugin gives it, so a baked migration
// creates the columns a CakePHP developer expects.
func TestParseFields(t *testing.T) {
	id := field("id", TypeInteger, Options{"null": false, "default": nil, "limit": 11})
	cases := []struct {
		args []string
		want []ParsedField
	}{
		{[]string{"id"}, []ParsedField{id}},
		{[]string{"id:primary"}, []ParsedField{field("id", TypeInteger, Options{"null": false, "default": nil, "limit": 11, "autoIncrement": true})}},
		{[]string{"id", "name"}, []ParsedField{id, field("name", TypeString, Options{"null": false, "default": nil, "limit": 255})}},
		{[]string{"id", "created", "modified", "updated", "deleted_at", "latitude", "longitude"}, []ParsedField{
			id,
			field("created", TypeDatetime, Options{"null": false, "default": nil}),
			field("modified", TypeDatetime, Options{"null": false, "default": nil}),
			field("updated", TypeDatetime, Options{"null": false, "default": nil}),
			field("deleted_at", TypeDatetime, Options{"null": false, "default": nil}),
			field("latitude", TypeDecimal, Options{"null": false, "default": nil, "precision": 10, "scale": 6}),
			field("longitude", TypeDecimal, Options{"null": false, "default": nil, "precision": 10, "scale": 6}),
		}},
		{[]string{"id", "name:string", "description:string?", "age:integer?", "amount:decimal?[6,3]"}, []ParsedField{
			id,
			field("name", TypeString, Options{"null": false, "default": nil, "limit": 255}),
			field("description", TypeString, Options{"null": true, "default": nil, "limit": 255}),
			field("age", TypeInteger, Options{"null": true, "default": nil, "limit": 11}),
			field("amount", TypeDecimal, Options{"null": true, "default": nil, "precision": 6, "scale": 3}),
		}},
		{[]string{"id", "name:string[125]", "description:string?[50]", "age:integer?"}, []ParsedField{
			id,
			field("name", TypeString, Options{"null": false, "default": nil, "limit": 125}),
			field("description", TypeString, Options{"null": true, "default": nil, "limit": 50}),
			field("age", TypeInteger, Options{"null": true, "default": nil, "limit": 11}),
		}},
	}
	for _, c := range cases {
		if got := mustParseFields(t, c.args...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseFields(%q)\n got %v\nwant %v", c.args, got, c.want)
		}
	}
}

// Ports: Migrations/Util/ColumnParserTest::testParseFieldsWithReferences
//
// A `references` field is the integer column a belongsTo needs; `?` makes
// it nullable, and the referenced table does not change the column.
func TestParseFieldsWithReferences(t *testing.T) {
	cases := map[string]ParsedField{
		"user_id:references":                field("user_id", TypeInteger, Options{"null": false, "default": nil, "limit": 11}),
		"category_id:references?":           field("category_id", TypeInteger, Options{"null": true, "default": nil, "limit": 11}),
		"category_id:references:categories": field("category_id", TypeInteger, Options{"null": false, "default": nil, "limit": 11}),
	}
	for arg, want := range cases {
		if got := mustParseFields(t, arg); !reflect.DeepEqual(got, []ParsedField{want}) {
			t.Errorf("ParseFields(%q) = %v, want %v", arg, got, want)
		}
	}
}

// Ports: Migrations/Util/ColumnParserTest::testParseIndexes
//
// The index part of a field adds an index, unique or not; fields that name
// the same index share it, which is how a composite unique key is baked.
func TestParseIndexes(t *testing.T) {
	cases := []struct {
		args []string
		want []ParsedIndex
	}{
		{[]string{"id:integer:unique"}, []ParsedIndex{{Name: "UNIQUE_ID", Columns: []string{"id"}, Unique: true}}},
		{[]string{"email:string:unique:UNIQUE_USER"}, []ParsedIndex{{Name: "UNIQUE_USER", Columns: []string{"email"}, Unique: true}}},
		{[]string{"some_field", "event_id:integer:unique:UNIQUE_EVENT", "market_id:integer:unique:UNIQUE_EVENT"},
			[]ParsedIndex{{Name: "UNIQUE_EVENT", Columns: []string{"event_id", "market_id"}, Unique: true}}},
		{[]string{"slug:string:index", "user_id:references:people:by_user", "id:primary"}, []ParsedIndex{{Name: "BY_SLUG", Columns: []string{"slug"}}}},
	}
	for _, c := range cases {
		got, err := ParseIndexes(c.args)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseIndexes(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}

// Ports: Migrations/Util/ColumnParserTest::testParsePrimaryKey
//
// `primary` as the type or as the index makes the field part of the
// primary key, in the order the fields are given.
func TestParsePrimaryKey(t *testing.T) {
	cases := []struct {
		args []string
		want []string
	}{
		{[]string{"id:primary"}, []string{"id"}},
		{[]string{"id:integer:primary"}, []string{"id"}},
		{[]string{"id:integer:primary:ID_INDEX"}, []string{"id"}},
		{[]string{"id:integer:primary", "name:primary_key"}, []string{"id", "name"}},
	}
	for _, c := range cases {
		got, err := ParsePrimaryKey(c.args)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParsePrimaryKey(%q) = %v, %v, want %v", c.args, got, err, c.want)
		}
	}
}

// Ports: Migrations/Util/ColumnParserTest::testParseForeignKeys
//
// A `references` field gets a foreign key to the table its name implies or
// the one it names, cascading on update and delete as the plugin bakes it.
func TestParseForeignKeys(t *testing.T) {
	fk := func(name, column, table string) ParsedForeignKey {
		return ParsedForeignKey{Name: name, Columns: []string{column}, ReferencedTable: table, ReferencedColumns: []string{"id"}, Update: "CASCADE", Delete: "CASCADE"}
	}
	cases := []struct {
		args []string
		want []ParsedForeignKey
	}{
		{[]string{"user_id:references"}, []ParsedForeignKey{fk("fk_user_id", "user_id", "users")}},
		{[]string{"category_id:references:custom_categories"}, []ParsedForeignKey{fk("fk_category_id", "category_id", "custom_categories")}},
		{[]string{"author_id:references:authors:custom_fk"}, []ParsedForeignKey{fk("custom_fk", "author_id", "authors")}},
		{[]string{"user_id:references", "category_id:references"}, []ParsedForeignKey{fk("fk_user_id", "user_id", "users"), fk("fk_category_id", "category_id", "categories")}},
		{[]string{"name:string", "age:integer"}, nil},
	}
	for _, c := range cases {
		got, err := ParseForeignKeys(c.args)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseForeignKeys(%q) = %v, %v, want %v", c.args, got, err, c.want)
		}
	}
}

// Ports: Migrations/Util/ColumnParserTest::testValidArguments
//
// Every argument in the grammar is kept as given. One that is not is an
// error naming it (the plugin fails on it with an undefined index), so a
// mistyped field never bakes a migration without it.
func TestValidArguments(t *testing.T) {
	for _, args := range [][]string{
		{"id"}, {"id", "id"}, {"id:primary_key"}, {"id:primary_key:primary"}, {"id:integer:primary"},
		{"id:integer:primary:ID_INDEX"}, {"id", "field:string:unique"}, {"field:fieldType:indexType:indexName"},
		{"field:fieldType[128]:indexType:indexName"}, {"field:integer[9]:indexType:indexName"},
		{"field:string?[50]:indexType:indexName"}, {"field:biginteger[18]:indexType:indexName"},
	} {
		got, err := ValidArguments(args)
		if err != nil || !reflect.DeepEqual(got, args) {
			t.Errorf("ValidArguments(%q) = %v, %v", args, got, err)
		}
	}
	for _, bad := range []string{"name:string:unique:x:y", "my-field", "name:string[01]", "price:decimal[10,]", "a:b c", ""} {
		if _, err := ValidArguments([]string{"id", bad}); !errors.Is(err, ErrColumnGrammar) || !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("ValidArguments(%q) = %v, want ErrColumnGrammar", bad, err)
		}
		if _, err := ParseFields([]string{bad}); !errors.Is(err, ErrColumnGrammar) {
			t.Errorf("ParseFields(%q) = %v, want ErrColumnGrammar", bad, err)
		}
	}
}

// Ports: Migrations/Util/ColumnParserTest::testGetType
//
// A field without a known type is typed by its name: ids are integers,
// timestamps datetimes, coordinates decimals, everything else a string.
func TestColumnType(t *testing.T) {
	cases := []struct{ field, typ, want string }{
		{"id", "", "integer"}, {"id", "primary_key", "integer"}, {"id", "integer", "integer"},
		{"id", "other", "integer"}, {"id", "uuid", "uuid"}, {"created", "uuid", "uuid"},
		{"created", "", "datetime"}, {"modified", "", "datetime"}, {"updated", "", "datetime"},
		{"created_at", "", "datetime"}, {"deleted_at", "", "datetime"}, {"changed_at", "", "datetime"},
		{"some_field", "", "string"}, {"some_field", "string", "string"}, {"field", "boolean", "boolean"},
		{"field", "polygon", "polygon"}, {"latitude", "", "decimal"}, {"longitude", "", "decimal"},
	}
	for _, c := range cases {
		if got := ColumnType(c.field, c.typ); got != c.want {
			t.Errorf("ColumnType(%q, %q) = %q, want %q", c.field, c.typ, got, c.want)
		}
	}
}

// Ports: Migrations/Util/ColumnParserTest::testGetTypeAndLength, Migrations/Util/ColumnParserTest::testGetLength
//
// A length in brackets wins over the type's default length; a datetime has
// none and a decimal a precision and scale.
func TestTypeAndLength(t *testing.T) {
	ptr := func(n int) *int { return &n }
	cases := []struct {
		field, typ, want string
		length           *int
		precision        []int
	}{
		{"name", "string", "string", ptr(255), nil},
		{"counter", "integer", "integer", ptr(11), nil},
		{"name", "string[128]", "string", ptr(128), nil},
		{"counter", "integer[9]", "integer", ptr(9), nil},
		{"bigcounter", "biginteger[18]", "biginteger", ptr(18), nil},
		{"id", "", "integer", ptr(11), nil},
		{"username", "", "string", ptr(255), nil},
		{"created", "", "datetime", nil, nil},
		{"changed_at", "", "datetime", nil, nil},
		{"latitude", "decimal[10,6]", "decimal", nil, []int{10, 6}},
	}
	for _, c := range cases {
		typ, length, precision := TypeAndLength(c.field, c.typ)
		if typ != c.want || !reflect.DeepEqual(length, c.length) || !reflect.DeepEqual(precision, c.precision) {
			t.Errorf("TypeAndLength(%q, %q) = %q, %v, %v", c.field, c.typ, typ, length, precision)
		}
	}
	for typ, want := range map[string]int{"string": 255, "integer": 11, "biginteger": 20, "tinyinteger": 4, "smallinteger": 6} {
		if l, p := DefaultLength(typ); l == nil || *l != want || p != nil {
			t.Errorf("DefaultLength(%q) = %v, %v, want %d", typ, l, p, want)
		}
	}
	if l, p := DefaultLength("decimal"); l != nil || !reflect.DeepEqual(p, []int{10, 6}) {
		t.Errorf("DefaultLength(decimal) = %v, %v", l, p)
	}
	if l, p := DefaultLength("text"); l != nil || p != nil {
		t.Errorf("DefaultLength(text) = %v, %v", l, p)
	}
}

// Ports: Migrations/Util/ColumnParserTest::testGetIndexName
//
// A named index keeps its name; otherwise it is called after its kind and
// column, so two baked migrations name the same index the same way.
func TestIndexName(t *testing.T) {
	cases := []struct {
		indexType, name string
		unique          bool
		want            string
	}{
		{"", "SOME_INDEX", true, "SOME_INDEX"}, {"", "SOME_INDEX", false, "SOME_INDEX"},
		{"primary", "SOME_INDEX", false, "SOME_INDEX"}, {"primary", "SOME_INDEX", true, "SOME_INDEX"},
		{"", "", true, "UNIQUE_ID"}, {"", "", false, "BY_ID"},
		{"primary", "", false, "PRIMARY"}, {"primary", "", true, "PRIMARY"},
	}
	for _, c := range cases {
		if got := IndexName("id", c.indexType, c.name, c.unique); got != c.want {
			t.Errorf("IndexName(id, %q, %q, %v) = %q, want %q", c.indexType, c.name, c.unique, got, c.want)
		}
	}
}
