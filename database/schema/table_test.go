package schema

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// articlesWithTitle is a schema with one string column, the start of most
// TableSchemaTest cases.
func articlesWithTitle() *TableSchema {
	return NewTableSchema("articles", Column{Name: "title", Type: TypeString, Length: new(25), Null: new(false)})
}

// The ORM and the migrations read a table's columns in the order they were
// declared, by name, with the attributes they were given; a column added
// again keeps its place, and a removed one leaves the type map too.
//
// Ports: Database/Schema/TableSchemaTest::testConstructWithColumns, Database/Schema/TableSchemaTest::testAddColumn, Database/Schema/TableSchemaTest::testHasColumn, Database/Schema/TableSchemaTest::testRemoveColumn, Database/Schema/TableSchemaTest::testGetColumnMissing
func TestTableSchemaColumns(t *testing.T) {
	table := NewTableSchema("articles",
		Column{Name: "id", Type: TypeInteger, Length: new(11)},
		Column{Name: "title", Type: TypeString, Length: new(255)},
	)
	if got := table.Columns(); !slices.Equal(got, []string{"id", "title"}) {
		t.Fatalf("Columns() = %v", got)
	}
	if table.Name() != "articles" {
		t.Errorf("Name() = %q", table.Name())
	}

	table = articlesWithTitle()
	table.AddColumn(Column{Name: "body", Type: TypeText})
	if got := table.Columns(); !slices.Equal(got, []string{"title", "body"}) {
		t.Fatalf("Columns() = %v", got)
	}
	col, err := table.Column("title")
	if err != nil {
		t.Fatal(err)
	}
	if col.Name != "title" || col.Type != TypeString || *col.Length != 25 || *col.Null {
		t.Errorf("title = %+v", col)
	}
	table.AddColumn(Column{Name: "title", Type: TypeText})
	if got := table.Columns(); !slices.Equal(got, []string{"title", "body"}) {
		t.Errorf("re-added column moved: %v", got)
	}

	if !table.HasColumn("title") || table.HasColumn("missing") {
		t.Error("HasColumn")
	}
	if _, err := table.Column("not there"); !errors.Is(err, ErrSchema) {
		t.Errorf("Column(missing) error = %v, want ErrSchema", err)
	}

	table.RemoveColumn("title")
	table.RemoveColumn("unknown")
	table.RemoveColumn("body")
	if got := table.Columns(); len(got) != 0 {
		t.Errorf("Columns() after remove = %v", got)
	}
	if table.HasColumn("title") {
		t.Error("removed column still there")
	}
	if got := table.TypeMap(); len(got) != 0 {
		t.Errorf("TypeMap() after remove = %v", got)
	}
}

// Marshalling decides whether an empty field becomes NULL by asking the
// schema; a column the schema does not know is treated as nullable, and a
// column with Null unset is not.
//
// Ports: Database/Schema/TableSchemaTest::testIsNullable, Database/Schema/TableSchemaTest::testHasAutoincrement
func TestTableSchemaNullableAndAutoIncrement(t *testing.T) {
	table := articlesWithTitle()
	table.AddColumn(Column{Name: "tagline", Type: TypeString, Length: new(25), Null: new(true)})
	table.AddColumn(Column{Name: "body", Type: TypeText})
	if table.IsNullable("title") || !table.IsNullable("tagline") || !table.IsNullable("missing") || table.IsNullable("body") {
		t.Error("IsNullable")
	}

	if table.HasAutoIncrement() {
		t.Error("HasAutoIncrement() with no identity column")
	}
	table.AddColumn(Column{Name: "id", Type: TypeInteger, AutoIncrement: true})
	if !table.HasAutoIncrement() {
		t.Error("HasAutoIncrement() = false after adding an auto-increment id")
	}
}

// The type map drives every conversion between Go and the database, so the
// column type must be settable after reflection (a JSON column SQLite
// reports as text) and the base type must fall back to the type factory,
// where an application's own type says what it is a variant of.
//
// Ports: Database/Schema/TableSchemaTest::testColumnType, Database/Schema/TableSchemaTest::testSetColumnType, Database/Schema/TableSchemaTest::testBaseColumnType, Database/Schema/TableSchemaTest::testBaseColumnTypeInherited, Database/Schema/ColumnTest::testSetBaseTypeExplicit, Database/Schema/ColumnTest::testGetBaseTypeInferredFromTypeFactory
func TestTableSchemaColumnTypes(t *testing.T) {
	table := articlesWithTitle()
	if table.ColumnType("title") != TypeString || table.ColumnType("not there") != "" {
		t.Error("ColumnType")
	}

	table = NewTableSchema("articles", Column{Name: "title", Type: TypeInteger, Length: new(25), Null: new(false)})
	if table.ColumnType("title") != TypeInteger || table.BaseColumnType("title") != TypeInteger {
		t.Errorf("before: %q %q", table.ColumnType("title"), table.BaseColumnType("title"))
	}
	if err := table.SetColumnType("title", TypeJSON); err != nil {
		t.Fatal(err)
	}
	if table.ColumnType("title") != TypeJSON || table.BaseColumnType("title") != TypeJSON {
		t.Errorf("after: %q %q", table.ColumnType("title"), table.BaseColumnType("title"))
	}
	if got := table.TypeMap(); !maps.Equal(got, map[string]string{"title": TypeJSON}) {
		t.Errorf("TypeMap() = %v", got)
	}
	if err := table.SetColumnType("missing", TypeJSON); !errors.Is(err, ErrSchema) {
		t.Errorf("SetColumnType(missing) error = %v", err)
	}

	// An explicit base type wins, and SetColumnType forgets it.
	table = NewTableSchema("articles", Column{Name: "title", Type: TypeJSON, BaseType: TypeText, Length: new(25)})
	if table.ColumnType("title") != TypeJSON || table.BaseColumnType("title") != TypeText {
		t.Errorf("explicit: %q %q", table.ColumnType("title"), table.BaseColumnType("title"))
	}
	table = NewTableSchema("articles", Column{Name: "body", Type: TypeString})
	col, _ := table.Column("body")
	col.Type, col.BaseType = "fancy-int", TypeInteger
	table.AddColumn(col)
	if table.ColumnType("body") != "fancy-int" || table.BaseColumnType("body") != TypeInteger {
		t.Errorf("fancy-int: %q %q", table.ColumnType("body"), table.BaseColumnType("body"))
	}
	if table.BaseColumnType("missing") != "" {
		t.Error("BaseColumnType(missing)")
	}

	saved := database.TypeConstructors()
	t.Cleanup(func() { database.SetTypeConstructors(saved) })
	database.MapType("int", func(name string) database.Type { return intType{database.NewIntegerType(name)} })
	table = NewTableSchema("articles", Column{Name: "thing", Type: "int", Null: new(false)})
	if table.ColumnType("thing") != "int" || table.BaseColumnType("thing") != TypeInteger {
		t.Errorf("inherited: %q %q", table.ColumnType("thing"), table.BaseColumnType("thing"))
	}
}

// intType is TestApp's IntType: an integer type of the application's own
// that names "integer" as its base type.
type intType struct{ *database.IntegerType }

func (intType) BaseType() string { return TypeInteger }

// A schema reflected from the database or written by hand keeps only the
// attributes that mean something for the column's type, so that a later
// CREATE TABLE does not write a collation on an integer or UNSIGNED on a
// string.
//
// Ports: Database/Schema/TableSchemaTest::testAddColumnFiltersAttributes
func TestTableSchemaAddColumnFiltersAttributes(t *testing.T) {
	all := func(name, typ string) Column {
		return Column{
			Name: name, Type: typ, Length: new(10), Precision: new(3), Comment: "c",
			Collate: "utf8mb4_general_ci", Unsigned: true, AutoIncrement: true, Generated: "ALWAYS",
			Srid: new(4326), OnUpdate: "CURRENT_TIMESTAMP", Fixed: true,
		}
	}
	common := func(name, typ string) Column {
		return Column{Name: name, Type: typ, Length: new(10), Precision: new(3), Comment: "c"}
	}
	cases := []struct {
		in   Column
		want Column
	}{
		{all("title", TypeString), func() Column { c := common("title", TypeString); c.Collate = "utf8mb4_general_ci"; return c }()},
		{all("author_id", TypeInteger), func() Column {
			c := common("author_id", TypeInteger)
			c.Unsigned, c.AutoIncrement, c.Generated = true, true, "ALWAYS"
			return c
		}()},
		{all("amount", TypeDecimal), func() Column { c := common("amount", TypeDecimal); c.Unsigned = true; return c }()},
		{all("rank", TypeSmallInteger), func() Column {
			c := common("rank", TypeSmallInteger)
			c.Unsigned, c.AutoIncrement = true, true
			return c
		}()},
		{all("place", TypePoint), func() Column { c := common("place", TypePoint); c.Srid = new(4326); return c }()},
		{all("modified", TypeTimestamp), func() Column {
			c := common("modified", TypeTimestamp)
			c.OnUpdate = "CURRENT_TIMESTAMP"
			return c
		}()},
		{all("hash", TypeBinary), func() Column { c := common("hash", TypeBinary); c.Fixed = true; return c }()},
		{all("data", TypeJSON), common("data", TypeJSON)},
	}
	for _, tc := range cases {
		table := NewTableSchema("articles", tc.in)
		got, err := table.Column(tc.in.Name)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got  %+v\n want %+v", tc.in.Type, got, tc.want)
		}
	}
}

// New entities are filled with the columns' defaults; a NOT NULL column
// with no default must stay unset so that validation can ask for it.
//
// Ports: Database/Schema/TableSchemaTest::testDefaultValues
func TestTableSchemaDefaultValues(t *testing.T) {
	table := NewTableSchema("articles",
		Column{Name: "id", Type: TypeInteger, Default: 0},
		Column{Name: "title", Type: TypeString, Default: "A title"},
		Column{Name: "name", Type: TypeString, Null: new(false)},
		Column{Name: "body", Type: TypeText, Null: new(true)},
		Column{Name: "hash", Type: TypeChar, Default: "098f6bcd4621d373cade4e832627b4f6", Length: new(32)},
	)
	want := map[string]any{"id": 0, "title": "A title", "body": nil, "hash": "098f6bcd4621d373cade4e832627b4f6"}
	if got := table.DefaultValues(); !reflect.DeepEqual(got, want) {
		t.Errorf("DefaultValues() = %v, want %v", got, want)
	}
}

// Indexes are kept in order under their names; one on a column the
// schema does not have, or of a kind no dialect writes, is refused before
// any SQL is generated.
//
// Ports: Database/Schema/TableSchemaTest::testAddIndex, Database/Schema/TableSchemaTest::testAddIndexError, Database/Schema/TableSchemaTest::testAddIndexTypes
func TestTableSchemaIndexes(t *testing.T) {
	table := NewTableSchema("articles", Column{Name: "title", Type: TypeString})
	if err := table.AddIndex(Index{Name: "faster", Type: IndexIndex, Columns: []string{"title"}}); err != nil {
		t.Fatal(err)
	}
	if err := table.AddIndex(Index{Name: "no_columns", Type: IndexIndex}); err != nil {
		t.Fatal(err)
	}
	if got := table.Indexes(); !slices.Equal(got, []string{"faster", "no_columns"}) {
		t.Fatalf("Indexes() = %v", got)
	}
	idx, err := table.Index("faster")
	if err != nil {
		t.Fatal(err)
	}
	if idx.Name != "faster" || !slices.Equal(idx.Columns, []string{"title"}) || idx.Type != IndexIndex {
		t.Errorf("faster = %+v", idx)
	}
	if idx, _ := table.Index("no_columns"); len(idx.Columns) != 0 {
		t.Errorf("no_columns = %+v", idx)
	}
	if _, err := table.Index("missing"); !errors.Is(err, ErrSchema) {
		t.Errorf("Index(missing) error = %v", err)
	}

	table = NewTableSchema("articles",
		Column{Name: "id", Type: TypeInteger}, Column{Name: "title", Type: TypeString}, Column{Name: "author_id", Type: TypeInteger})
	if err := table.AddIndex(Index{Name: "author_idx", Type: IndexIndex, Columns: []string{"author_id"}}); err != nil {
		t.Fatal(err)
	}
	if err := table.AddIndex(Index{Name: "texty", Type: IndexFulltext, Columns: []string{"title"}}); err != nil {
		t.Fatal(err)
	}
	if got := table.Indexes(); !slices.Equal(got, []string{"author_idx", "texty"}) {
		t.Errorf("Indexes() = %v", got)
	}

	for _, bad := range []Index{
		{Name: "author_idx"},
		{Name: "author_idx", Type: "derp", Columns: []string{"author_id"}},
		{Name: "author_idx", Type: IndexIndex, Columns: []string{"not_there"}},
		{Name: "author_idx", Type: ConstraintUnique, Columns: []string{"author_id"}},
	} {
		table := NewTableSchema("articles", Column{Name: "author_id", Type: TypeInteger})
		if err := table.AddIndex(bad); !errors.Is(err, ErrSchema) {
			t.Errorf("AddIndex(%+v) error = %v, want ErrSchema", bad, err)
		}
		if len(table.Indexes()) != 0 {
			t.Errorf("AddIndex(%+v) added the index", bad)
		}
	}
}

// Constraints are keyed by the name they were added under; PostgreSQL's
// real primary key name travels in Index.Constraint. The primary key is
// what the ORM finds rows by, and a check constraint has no columns.
//
// Ports: Database/Schema/TableSchemaTest::testAddConstraint, Database/Schema/TableSchemaTest::testAddConstraintCheck, Database/Schema/TableSchemaTest::testPrimaryKey, Database/Schema/TableSchemaTest::testGetConstraintMissing, Database/Schema/TableSchemaTest::testAddConstraintOverwriteUniqueIndex
func TestTableSchemaConstraints(t *testing.T) {
	table := NewTableSchema("articles", Column{Name: "id", Type: TypeInteger})
	if err := table.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}, Constraint: "postgres_name"}); err != nil {
		t.Fatal(err)
	}
	if got := table.Constraints(); !slices.Equal(got, []string{"primary"}) {
		t.Fatalf("Constraints() = %v", got)
	}
	c, err := table.Constraint("primary")
	if err != nil {
		t.Fatal(err)
	}
	if pk := c.(*Index); pk.Constraint != "postgres_name" {
		t.Errorf("primary keeps its real name: %+v", pk)
	}
	if _, err := table.Constraint("not there"); !errors.Is(err, ErrSchema) {
		t.Errorf("Constraint(missing) error = %v", err)
	}

	table = NewTableSchema("articles", Column{Name: "age", Type: TypeInteger})
	if err := table.AddConstraint(&CheckConstraint{Name: "age_check", Expression: "age > 19"}); err != nil {
		t.Fatal(err)
	}
	if got := table.Constraints(); !slices.Equal(got, []string{"age_check"}) {
		t.Fatalf("Constraints() = %v", got)
	}
	c, _ = table.Constraint("age_check")
	if check := c.(*CheckConstraint); check.Name != "age_check" || check.Expression != "age > 19" {
		t.Errorf("check = %+v", check)
	}

	table = NewTableSchema("articles",
		Column{Name: "id", Type: TypeInteger}, Column{Name: "title", Type: TypeString}, Column{Name: "author_id", Type: TypeInteger})
	if table.PrimaryKey() != nil {
		t.Errorf("PrimaryKey() with none = %v", table.PrimaryKey())
	}
	if err := table.AddConstraint(&Index{Name: "author_idx", Type: ConstraintUnique, Columns: []string{"author_id"}}); err != nil {
		t.Fatal(err)
	}
	if err := table.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}); err != nil {
		t.Fatal(err)
	}
	if got := table.PrimaryKey(); !slices.Equal(got, []string{"id"}) {
		t.Errorf("PrimaryKey() = %v", got)
	}
	table.DropConstraint("primary")
	table.DropConstraint("unknown")
	if table.PrimaryKey() != nil || !slices.Equal(table.Constraints(), []string{"author_idx"}) {
		t.Errorf("after DropConstraint: %v %v", table.PrimaryKey(), table.Constraints())
	}

	// A foreign key added under a unique key's name replaces it.
	table = NewTableSchema("articles",
		Column{Name: "project_id", Type: TypeInteger, Null: new(false)},
		Column{Name: "id", Type: TypeInteger, AutoIncrement: true},
		Column{Name: "user_id", Type: TypeInteger, Null: new(false)})
	if err := table.AddConstraint(&Index{Name: "users_idx", Type: ConstraintUnique, Columns: []string{"project_id", "user_id"}}); err != nil {
		t.Fatal(err)
	}
	if err := table.AddConstraint(&ForeignKey{Name: "users_idx", Columns: []string{"project_id", "user_id"}, ReferencedTable: "users", ReferencedColumns: []string{"project_id"}}); err != nil {
		t.Fatal(err)
	}
	if got := table.Constraints(); !slices.Equal(got, []string{"users_idx"}) {
		t.Errorf("Constraints() = %v", got)
	}
	if c, _ := table.Constraint("users_idx"); reflect.TypeOf(c) != reflect.TypeFor[*ForeignKey]() {
		t.Errorf("users_idx is a %T", c)
	}
}

// The schema keeps its own copy of a constraint, so the caller's value can
// be reused without changing what was added.
func TestTableSchemaAddConstraintCopies(t *testing.T) {
	table := NewTableSchema("articles", Column{Name: "id", Type: TypeInteger}, Column{Name: "title", Type: TypeString})
	pk := &Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}
	if err := table.AddConstraint(pk); err != nil {
		t.Fatal(err)
	}
	pk.Columns[0] = "title"
	if got := table.PrimaryKey(); !slices.Equal(got, []string{"id"}) {
		t.Errorf("PrimaryKey() = %v after changing the caller's value", got)
	}
}

// A key with no columns, on a column the schema lacks, or of an unknown
// kind would produce broken DDL, so it is refused when it is added.
//
// Ports: Database/Schema/TableSchemaTest::testAddConstraintError
func TestTableSchemaAddConstraintError(t *testing.T) {
	for _, bad := range []Constraint{
		&Index{Name: "author_idx"},
		&Index{Name: "author_idx", Type: ConstraintUnique},
		&Index{Name: "author_idx", Type: ConstraintUnique, Columns: []string{}},
		&Index{Name: "author_idx", Type: ConstraintUnique, Columns: []string{"derp"}},
		&Index{Name: "author_idx", Type: "derp", Columns: []string{"author_id"}},
		&Index{Name: "author_idx", Type: IndexIndex, Columns: []string{"author_id"}},
		(*Index)(nil),
		nil,
	} {
		table := NewTableSchema("articles", Column{Name: "author_id", Type: TypeInteger})
		if err := table.AddConstraint(bad); !errors.Is(err, ErrSchema) {
			t.Errorf("AddConstraint(%#v) error = %v, want ErrSchema", bad, err)
		}
		if len(table.Constraints()) != 0 {
			t.Errorf("AddConstraint(%#v) added the constraint", bad)
		}
	}
}

// A foreign key's actions and deferrable mode end up in DDL, so they are
// checked against the known values when the key is added; unset actions
// become RESTRICT, and the deferrable mode may be written short.
//
// Ports: Database/Schema/TableSchemaTest::testAddConstraintForeignKey, Database/Schema/ForeignKeyTest::testSetDeferrable
func TestTableSchemaForeignKeys(t *testing.T) {
	table := NewTableSchema("articles", Column{Name: "author_id", Type: TypeInteger})
	err := table.AddConstraint(&ForeignKey{Name: "author_id_idx", Columns: []string{"author_id"},
		ReferencedTable: "authors", ReferencedColumns: []string{"id"}, Update: ActionCascade, Delete: ActionCascade})
	if err != nil {
		t.Fatal(err)
	}
	if got := table.Constraints(); !slices.Equal(got, []string{"author_id_idx"}) {
		t.Fatalf("Constraints() = %v", got)
	}

	fk, err := addForeignKey(t, ForeignKey{})
	if err != nil {
		t.Fatal(err)
	}
	if fk.Update != ActionRestrict || fk.Delete != ActionRestrict || fk.Deferrable != "" {
		t.Errorf("defaults = %+v", fk)
	}
	for _, mode := range []struct{ in, want string }{
		{Deferred, Deferred}, {Immediate, Immediate}, {NotDeferred, NotDeferred},
		{"deferred", Deferred}, {"IMMEDIATE", Immediate}, {"not_deferred", NotDeferred},
	} {
		fk, err := addForeignKey(t, ForeignKey{Deferrable: mode.in, Update: ActionCascade, Delete: ActionSetDefault})
		if err != nil {
			t.Errorf("Deferrable %q: %v", mode.in, err)
			continue
		}
		if fk.Deferrable != mode.want || fk.Update != ActionCascade || fk.Delete != ActionSetDefault {
			t.Errorf("Deferrable %q gave %+v", mode.in, fk)
		}
	}
}

// addForeignKey adds fk, named author_id_idx on author_id and referencing
// authors.id unless it says otherwise, to a fresh articles schema and
// returns the key the schema keeps. A key that is refused must not be
// added.
func addForeignKey(t *testing.T, fk ForeignKey) (*ForeignKey, error) {
	t.Helper()
	table := NewTableSchema("articles", Column{Name: "author_id", Type: TypeInteger})
	fk.Name, fk.Columns = "author_id_idx", []string{"author_id"}
	if fk.ReferencedTable == "" && fk.ReferencedColumns == nil {
		fk.ReferencedTable, fk.ReferencedColumns = "authors", []string{"id"}
	}
	if err := table.AddConstraint(&fk); err != nil {
		if len(table.Constraints()) != 0 {
			t.Errorf("%+v was added", fk)
		}
		return nil, err
	}
	c, _ := table.Constraint("author_id_idx")
	return c.(*ForeignKey), nil
}

// A foreign key with no referenced table or columns, an action no
// database knows, or an unknown deferrable mode would write broken DDL;
// gocake has no setters, so each is refused when the key is added.
//
// Ports: Database/Schema/TableSchemaTest::testAddConstraintForeignKeyBadData, Database/Schema/ForeignKeyTest::testSetDeleteValidateConstructor, Database/Schema/ForeignKeyTest::testSetUpdateValidateConstructor, Database/Schema/ForeignKeyTest::testSetOnUpdateValidateSetter, Database/Schema/ForeignKeyTest::testSetOnDeleteValidateSetter, Database/Schema/ForeignKeyTest::testSetDeferrableInvalid
func TestTableSchemaForeignKeyBadData(t *testing.T) {
	for name, bad := range map[string]ForeignKey{
		"references is bad":  {ReferencedTable: "authors", ReferencedColumns: []string{}, Delete: "derp"},
		"no table":           {ReferencedColumns: []string{"id"}},
		"bad update value":   {Update: "derp"},
		"bad delete value":   {Delete: "derp"},
		"bad deferrable":     {Deferrable: "invalid"},
		"SQL is not allowed": {Update: "CASCADE"},
	} {
		if _, err := addForeignKey(t, bad); !errors.Is(err, ErrSchema) {
			t.Errorf("%s: error = %v, want ErrSchema", name, err)
		}
	}
}

// Table options (MySQL's engine, collation) and the temporary flag reach
// CREATE TABLE; options given later are merged in.
//
// Ports: Database/Schema/TableSchemaTest::testOptions, Database/Schema/TableSchemaTest::testSetTemporary
func TestTableSchemaOptionsAndTemporary(t *testing.T) {
	table := NewTableSchema("articles")
	table.SetOptions(map[string]any{"engine": "InnoDB"})
	if got := table.Options(); !reflect.DeepEqual(got, map[string]any{"engine": "InnoDB"}) {
		t.Errorf("Options() = %v", got)
	}
	table.SetOptions(map[string]any{"engine": "MyISAM", "collation": "utf8mb4_bin"})
	if got := table.Options(); !reflect.DeepEqual(got, map[string]any{"engine": "MyISAM", "collation": "utf8mb4_bin"}) {
		t.Errorf("Options() after merge = %v", got)
	}

	if table.Temporary() {
		t.Error("new table is temporary")
	}
	table.SetTemporary(true)
	if !table.Temporary() {
		t.Error("SetTemporary(true)")
	}
	table.SetTemporary(false)
	if table.Temporary() {
		t.Error("SetTemporary(false)")
	}
}
