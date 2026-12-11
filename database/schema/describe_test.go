package schema

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// describeDialects returns a fresh database on each server with CakePHP's
// users, products, orders, tags and articles_tags fixture tables, created
// from TableSchemas.
func describeDialects(t *testing.T) map[string]struct {
	d    Dialect
	conn *database.Connection
} {
	t.Helper()
	sqlite, sqliteConn := sqliteDialect(t)
	mysql, mysqlConn := mysqlDialect(t)
	postgres, postgresConn := postgresDialect(t)
	out := map[string]struct {
		d    Dialect
		conn *database.Connection
	}{
		"sqlite":   {sqlite, sqliteConn},
		"mysql":    {mysql, mysqlConn},
		"postgres": {postgres, postgresConn},
	}
	for _, e := range out {
		for _, table := range fixtureTables(t) {
			statements, err := table.CreateSQL(e.conn)
			if err != nil {
				t.Fatal(err)
			}
			run(t, e.conn, statements)
		}
	}
	return out
}

// fixtureTables are the fixture tables SchemaDialectTest, CollectionTest and
// TableSchemaTest describe, in the order they can be created.
func fixtureTables(t *testing.T) []*TableSchema {
	t.Helper()
	users := NewTableSchema("users",
		Column{Name: "id", Type: TypeInteger},
		Column{Name: "username", Type: TypeString, Null: new(true)},
		Column{Name: "password", Type: TypeString, Null: new(true)},
		Column{Name: "created", Type: TypeTimestamp, Null: new(true)},
		Column{Name: "updated", Type: TypeTimestamp, Null: new(true)})
	must(t, users.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	products := NewTableSchema("products",
		Column{Name: "id", Type: TypeInteger},
		Column{Name: "category", Type: TypeInteger, Null: new(false)},
		Column{Name: "name", Type: TypeString, Null: new(false)},
		Column{Name: "price", Type: TypeInteger})
	must(t, products.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"category", "id"}}))
	orders := NewTableSchema("orders",
		Column{Name: "id", Type: TypeInteger},
		Column{Name: "product_category", Type: TypeInteger, Null: new(false)},
		Column{Name: "product_id", Type: TypeInteger, Null: new(false)})
	must(t, orders.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	must(t, orders.AddConstraint(&ForeignKey{Name: "product_category_fk", Columns: []string{"product_category", "product_id"},
		ReferencedTable: "products", ReferencedColumns: []string{"category", "id"}, Update: ActionCascade, Delete: ActionCascade}))
	must(t, orders.AddIndex(Index{Name: "product_category", Type: IndexIndex, Columns: []string{"product_category", "product_id"}}))
	tags := NewTableSchema("tags",
		Column{Name: "id", Type: TypeInteger, Null: new(false)},
		Column{Name: "name", Type: TypeString, Null: new(false)},
		Column{Name: "description", Type: TypeText, Length: new(LengthMedium)},
		Column{Name: "created", Type: TypeDatetime, Null: new(true)})
	must(t, tags.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	articlesTags := NewTableSchema("articles_tags",
		Column{Name: "article_id", Type: TypeInteger, Null: new(false)},
		Column{Name: "tag_id", Type: TypeInteger, Null: new(false)})
	must(t, articlesTags.AddConstraint(&Index{Name: "unique_tag", Type: ConstraintPrimary, Columns: []string{"article_id", "tag_id"}}))
	must(t, articlesTags.AddConstraint(&ForeignKey{Name: "tag_id_fk", Columns: []string{"tag_id"},
		ReferencedTable: "tags", ReferencedColumns: []string{"id"}, Update: ActionCascade, Delete: ActionCascade}))
	return []*TableSchema{users, products, orders, tags, articlesTags}
}

// Ports: Database/Schema/SchemaDialectTest::testDescribe, Database/Schema/SchemaDialectTest::testDescribeIncorrectTable, Database/Schema/SchemaDialectTest::testDescribeColumns, Database/Schema/SchemaDialectTest::testDescribeIndexes, Database/Schema/SchemaDialectTest::testDescribeForeignKeys, Database/Schema/SchemaDialectTest::testDescribeOptions
//
// Describe is how the ORM learns a table's structure, so every dialect must
// build the same TableSchema from its catalog, and a table that does not
// exist must be an error rather than an empty schema the ORM would then
// query against.
func TestSchemaDialectDescribe(t *testing.T) {
	ctx := context.Background()
	for name, e := range describeDialects(t) {
		users, err := e.d.Describe(ctx, "users")
		if err != nil {
			t.Fatalf("%s: Describe(users): %v", name, err)
		}
		if users.Name() != "users" || !users.HasColumn("username") || !slices.Equal(users.PrimaryKey(), []string{"id"}) {
			t.Errorf("%s: Describe(users) = %s %v primary %v", name, users.Name(), users.Columns(), users.PrimaryKey())
		}
		if _, err := e.d.Describe(ctx, "derp"); !errors.Is(err, ErrSchema) {
			t.Errorf("%s: Describe(derp) error = %v, want ErrSchema", name, err)
		}
		columns, err := e.d.DescribeColumns(ctx, "users")
		if err != nil || len(columns) != 5 {
			t.Errorf("%s: DescribeColumns(users) = %d columns, %v", name, len(columns), err)
		}
		for _, c := range columns {
			if c.Name == "" || c.Type == "" || c.Null == nil {
				t.Errorf("%s: users column %+v lacks a name, type or nullability", name, c)
			}
		}
		indexes, err := e.d.DescribeIndexes(ctx, "orders")
		if err != nil || !slices.ContainsFunc(indexes, func(ix Index) bool {
			return ix.Name == "product_category" && ix.Type == IndexIndex && slices.Equal(ix.Columns, []string{"product_category", "product_id"})
		}) {
			t.Errorf("%s: DescribeIndexes(orders) = %+v, %v", name, indexes, err)
		}
		keys, err := e.d.DescribeForeignKeys(ctx, "orders")
		if err != nil || len(keys) != 1 || keys[0].Name != "product_category_fk" || keys[0].ReferencedTable != "products" {
			t.Errorf("%s: DescribeForeignKeys(orders) = %+v, %v", name, keys, err)
		}
		options, err := e.d.DescribeOptions(ctx, "orders")
		if err != nil || options == nil {
			t.Errorf("%s: DescribeOptions(orders) = %v, %v", name, options, err)
		}
		orders, err := e.d.Describe(ctx, "orders")
		if err != nil {
			t.Fatalf("%s: Describe(orders): %v", name, err)
		}
		if !slices.Contains(orders.Indexes(), "product_category") || !slices.Contains(orders.Constraints(), "product_category_fk") {
			t.Errorf("%s: Describe(orders) indexes %v constraints %v", name, orders.Indexes(), orders.Constraints())
		}
	}
}

// Ports: Database/Schema/SchemaDialectTest::testListTables, Database/Schema/SchemaDialectTest::testListTablesWithoutViews, Database/Schema/SchemaDialectTest::testHasTable, Database/Schema/SchemaDialectTest::testHasTableWithSchema, Database/Schema/SchemaDialectTest::testDescribeOptionsMysql, Database/Schema/MysqlSchemaDialectTest::testDescribeTableOptions
//
// Migrations and the schema cache decide what to create from these
// answers: table names compare exactly, and a schema (PostgreSQL) or
// database (MySQL) other than the connection's is looked up there.
func TestSchemaDialectTables(t *testing.T) {
	ctx := context.Background()
	for name, e := range describeDialects(t) {
		for _, list := range []func(context.Context) ([]string, error){e.d.ListTables, e.d.ListTablesWithoutViews} {
			tables, err := list(ctx)
			if err != nil || !slices.Contains(tables, "users") {
				t.Errorf("%s: tables = %v, %v", name, tables, err)
			}
		}
		for table, want := range map[string]bool{"nope": false, "USERS": false, "user": false, "users": true} {
			if got, err := e.d.HasTable(ctx, table); err != nil || got != want {
				t.Errorf("%s: HasTable(%s) = %v, %v; want %v", name, table, got, err, want)
			}
		}
		var in func(context.Context, string, string) (bool, error)
		var own string
		switch d := e.d.(type) {
		case *MysqlDialect:
			in, own = d.HasTableIn, e.conn.Driver().Config().Database
			options, err := d.DescribeOptions(ctx, "orders")
			if err != nil || options["engine"] == "" || options["collation"] == "" {
				t.Errorf("mysql: DescribeOptions(orders) = %v, %v", options, err)
			}
			described, err := d.Describe(ctx, "orders")
			if err != nil || !reflect.DeepEqual(described.Options(), options) {
				t.Errorf("mysql: Describe(orders) options = %v, %v; want %v", described.Options(), err, options)
			}
		case *PostgresDialect:
			in, own = d.HasTableIn, d.Schema()
		default:
			continue // SQLite has no schemas.
		}
		if got, err := in(ctx, own, "users"); err != nil || !got {
			t.Errorf("%s: HasTableIn(%s, users) = %v, %v", name, own, got, err)
		}
		if got, err := in(ctx, "other", "users"); err != nil || got {
			t.Errorf("%s: HasTableIn(other, users) = %v, %v", name, got, err)
		}
	}
}

// Ports: Database/Schema/SchemaDialectTest::testHasColumn, Database/Schema/SchemaDialectTest::testHasIndex, Database/Schema/SchemaDialectTest::testHasForeignKey, Database/Schema/SchemaDialectTest::testHasForeignKeyNamed
//
// Migrations ask these before adding or dropping a column, index or key:
// names compare exactly, columns in order, a name given with columns must
// match too, and a missing table answers false on every database (MySQL's
// SHOW fails where the others answer nothing).
func TestSchemaDialectHas(t *testing.T) {
	ctx := context.Background()
	for name, e := range describeDialects(t) {
		check := func(what string, got bool, err error, want bool) {
			t.Helper()
			if err != nil || got != want {
				t.Errorf("%s: %s = %v, %v; want %v", name, what, got, err, want)
			}
		}
		for _, c := range []struct {
			table, column string
			want          bool
		}{{"orders", "nope", false}, {"orders", "", false}, {"invalid", "also invalid", false}, {"users", "username", true}, {"users", "USERNAME", false}} {
			got, err := e.d.HasColumn(ctx, c.table, c.column)
			check("HasColumn("+c.table+", "+c.column+")", got, err, c.want)
		}
		pair, reversed := []string{"product_category", "product_id"}, []string{"product_id", "product_category"}
		for _, c := range []struct {
			columns []string
			name    string
			want    bool
		}{
			{[]string{"product_category"}, "", false},
			{reversed, "", false},
			{pair, "product_category_index", false},
			{pair, "", true},
			{pair, "product_category", true},
			{nil, "product_category", true},
		} {
			got, err := e.d.HasIndex(ctx, "orders", c.columns, c.name)
			check("HasIndex("+strings.Join(c.columns, ",")+" "+c.name+")", got, err, c.want)
		}
		got, err := e.d.HasIndex(ctx, "invalid", pair, "")
		check("HasIndex(invalid)", got, err, false)
		for _, c := range []struct {
			columns []string
			name    string
			want    bool
		}{
			{[]string{"product_category"}, "", false},
			{reversed, "", false},
			{pair, "", true},
			{pair, "product_category_index", false},
			{pair, "product_category_fk", true},
			{nil, "product_category_fk", true},
		} {
			got, err := e.d.HasForeignKey(ctx, "orders", c.columns, c.name)
			check("HasForeignKey("+strings.Join(c.columns, ",")+" "+c.name+")", got, err, c.want)
		}
		got, err = e.d.HasForeignKey(ctx, "invalid", pair, "")
		check("HasForeignKey(invalid)", got, err, false)
	}
}

// Ports: Database/Schema/CollectionTest::testDescribeIncorrectTable, Database/Schema/CollectionTest::testListTables
//
// The collection is the connection's entry point to its schema: it picks
// the dialect from the driver, lists tables, and refuses to describe a
// table that does not exist.
func TestCollection(t *testing.T) {
	ctx := context.Background()
	for name, e := range describeDialects(t) {
		c, err := NewCollection(e.conn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Describe(ctx, "derp"); !errors.Is(err, ErrSchema) {
			t.Errorf("%s: Describe(derp) error = %v, want ErrSchema", name, err)
		}
		if tables, err := c.ListTables(ctx); err != nil || !slices.Contains(tables, "users") {
			t.Errorf("%s: ListTables = %v, %v", name, tables, err)
		}
		if tables, err := c.ListTablesWithoutViews(ctx); err != nil || !slices.Contains(tables, "users") {
			t.Errorf("%s: ListTablesWithoutViews = %v, %v", name, tables, err)
		}
		users, err := c.Describe(ctx, "users")
		if err != nil || users.Name() != "users" {
			t.Errorf("%s: Describe(users) = %v, %v", name, users, err)
		}
	}
}

// Ports: Database/Schema/TableSchemaTest::testConstraintForeignKey, Database/Schema/TableSchemaTest::testConstraintForeignKeyTwoColumns
//
// A foreign key read back from the database must come out as the
// constraint it was declared as (PostgreSQL always reports a deferrable
// mode), so that the schema written from a described table declares the
// same key again.
func TestDescribedForeignKeyConstraints(t *testing.T) {
	ctx := context.Background()
	for name, e := range describeDialects(t) {
		deferrable := ""
		if _, ok := e.d.(*PostgresDialect); ok {
			deferrable = Immediate
		}
		q := e.conn.Driver().QuoteIdentifier
		for _, c := range []struct {
			table string
			want  ForeignKey
		}{
			{"articles_tags", ForeignKey{Name: "tag_id_fk", Columns: []string{"tag_id"}, ReferencedTable: "tags",
				ReferencedColumns: []string{"id"}, Update: ActionCascade, Delete: ActionCascade, Deferrable: deferrable}},
			{"orders", ForeignKey{Name: "product_category_fk", Columns: []string{"product_category", "product_id"},
				ReferencedTable: "products", ReferencedColumns: []string{"category", "id"}, Update: ActionCascade, Delete: ActionCascade, Deferrable: deferrable}},
		} {
			table, err := e.d.Describe(ctx, c.table)
			if err != nil {
				t.Fatalf("%s: Describe(%s): %v", name, c.table, err)
			}
			got, err := table.Constraint(c.want.Name)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if fk, ok := got.(*ForeignKey); !ok || !reflect.DeepEqual(*fk, c.want) {
				t.Errorf("%s: %s constraint = %+v, want %+v", name, c.table, got, c.want)
			}
			statements, err := table.CreateSQL(e.conn)
			if err != nil {
				t.Fatal(err)
			}
			quoted := make([]string, len(c.want.Columns))
			for i, col := range c.want.Columns {
				quoted[i] = q(col)
			}
			refs := make([]string, len(c.want.ReferencedColumns))
			for i, col := range c.want.ReferencedColumns {
				refs[i] = q(col)
			}
			want := "CONSTRAINT " + q(c.want.Name) + " FOREIGN KEY (" + strings.Join(quoted, ", ") + ") REFERENCES " +
				q(c.want.ReferencedTable) + " (" + strings.Join(refs, ", ") + ")"
			if !strings.Contains(statements[0], want) {
				t.Errorf("%s: CreateSQL of described %s = %s, want it to contain %s", name, c.table, statements[0], want)
			}
		}
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testDescribeTable, Database/Schema/SqliteSchemaDialectTest::testDescribeTableCompositeKey, Database/Schema/SqliteSchemaDialectTest::testDescribeView
//
// The TableSchema of a SQLite table keeps only what each column type
// carries (no unsigned on a string, no auto-increment outside the lone
// integer key), finds composite keys, and describes views as well.
func TestSqliteDescribeTable(t *testing.T) {
	ctx := context.Background()
	d, conn := sqliteDialect(t)
	createTables(t, conn)
	c, err := NewCollection(conn)
	if err != nil {
		t.Fatal(err)
	}
	articles, err := c.Describe(ctx, "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(articles.PrimaryKey(), []string{"id"}) {
		t.Errorf("PrimaryKey = %v", articles.PrimaryKey())
	}
	for _, want := range []Column{
		{Name: "id", Type: TypeInteger, Null: new(false), AutoIncrement: true},
		{Name: "title", Type: TypeString, Null: new(true), Default: "Let 'em eat cake", Length: new(20)},
		{Name: "body", Type: TypeText, Null: new(true)},
		{Name: "author_id", Type: TypeInteger, Null: new(false), Length: new(11)},
		{Name: "published", Type: TypeBoolean, Null: new(true), Default: 0},
		{Name: "reviewed", Type: TypeBoolean, Null: new(true), Default: 1},
		{Name: "created", Type: TypeDatetime, Null: new(true)},
		{Name: "field1", Type: TypeString, Null: new(true), Length: new(10)},
		{Name: "field2", Type: TypeString, Null: new(true), Default: "NULL", Length: new(10)},
		{Name: "location", Type: TypePoint, Null: new(true)},
	} {
		got, err := articles.Column(want.Name)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("column %s = %+v, %v; want %+v", want.Name, got, err, want)
		}
	}
	composite, err := d.Describe(ctx, "schema_composite")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(composite.PrimaryKey(), []string{"id", "site_id"}) {
		t.Errorf("composite PrimaryKey = %v", composite.PrimaryKey())
	}
	for _, name := range []string{"id", "site_id"} {
		if col, err := composite.Column(name); err != nil || col.AutoIncrement {
			t.Errorf("composite %s auto-increments: %+v, %v", name, col, err)
		}
	}
	view, err := c.Describe(ctx, "view_schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := view.Column("total"); err != nil || !reflect.DeepEqual(got, Column{Name: "total", Type: TypeText, Null: new(true)}) {
		t.Errorf("view column total = %+v, %v", got, err)
	}
}
