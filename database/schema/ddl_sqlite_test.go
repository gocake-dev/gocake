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

// must fails the test on a TableSchema error (AddIndex, AddConstraint).
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// articlesForKeys is the table the constraintSql and indexSql cases add
// their key to: a string title and an integer author_id.
func articlesForKeys(name string) *TableSchema {
	return NewTableSchema(name,
		Column{Name: "title", Type: TypeString, Length: new(255)},
		Column{Name: "author_id", Type: TypeInteger})
}

// constraintCases are the constraintSql cases of the three dialect tests:
// each adds one constraint to articlesForKeys.
var constraintCases = []struct {
	name string
	c    Constraint
}{
	{"primary", &Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"title"}}},
	{"unique_idx", &Index{Name: "unique_idx", Type: ConstraintUnique, Columns: []string{"title", "author_id"}}},
	{"fk", &ForeignKey{Name: "author_id_idx", Columns: []string{"author_id"}, ReferencedTable: "authors", ReferencedColumns: []string{"id"}}},
	{"fk cascade", &ForeignKey{Name: "author_id_idx", Columns: []string{"author_id"}, ReferencedTable: "authors", ReferencedColumns: []string{"id"}, Update: ActionCascade}},
	{"fk restrict", &ForeignKey{Name: "author_id_idx", Columns: []string{"author_id"}, ReferencedTable: "authors", ReferencedColumns: []string{"id"}, Update: ActionRestrict}},
	{"fk set null", &ForeignKey{Name: "author_id_idx", Columns: []string{"author_id"}, ReferencedTable: "authors", ReferencedColumns: []string{"id"}, Update: ActionSetNull}},
	{"fk no action", &ForeignKey{Name: "author_id_idx", Columns: []string{"author_id"}, ReferencedTable: "authors", ReferencedColumns: []string{"id"}, Update: ActionNoAction}},
	{"fk deferred", &ForeignKey{Name: "author_id_idx", Columns: []string{"author_id"}, ReferencedTable: "authors", ReferencedColumns: []string{"id"}, Update: ActionNoAction, Deferrable: Deferred}},
	{"check", &CheckConstraint{Name: "author_id_check", Expression: "author_id > 0"}},
}

// postsWithForeignKeys is the table of the addConstraintSql and
// dropConstraintSql cases: two foreign keys, one on two columns.
func postsWithForeignKeys(t *testing.T) *TableSchema {
	t.Helper()
	posts := NewTableSchema("posts",
		Column{Name: "author_id", Type: TypeInteger, Null: new(false)},
		Column{Name: "category_id", Type: TypeInteger, Null: new(false)},
		Column{Name: "category_name", Type: TypeInteger, Null: new(false)})
	must(t, posts.AddConstraint(&ForeignKey{Name: "author_fk", Columns: []string{"author_id"},
		ReferencedTable: "authors", ReferencedColumns: []string{"id"}, Update: ActionCascade, Delete: ActionCascade}))
	must(t, posts.AddConstraint(&ForeignKey{Name: "category_fk", Columns: []string{"category_id", "category_name"},
		ReferencedTable: "categories", ReferencedColumns: []string{"id", "name"}, Update: ActionCascade, Delete: ActionCascade}))
	return posts
}

// articlesWithCreated holds the columns of CakePHP's create SQL cases.
func articlesWithCreated(name string) *TableSchema {
	return NewTableSchema(name,
		Column{Name: "id", Type: TypeInteger, Null: new(false)},
		Column{Name: "title", Type: TypeString, Null: new(false)},
		Column{Name: "body", Type: TypeText},
		Column{Name: "data", Type: TypeJSON},
		Column{Name: "created", Type: TypeDatetime})
}

// compositeKeyTables are the two tables of testCreateSqlCompositeIntegerKey:
// a join table keyed on two integers, and a composite key whose first
// column asks to auto-increment.
func compositeKeyTables(t *testing.T) (*TableSchema, *TableSchema) {
	t.Helper()
	tags := NewTableSchema("articles_tags",
		Column{Name: "article_id", Type: TypeInteger, Null: new(false)},
		Column{Name: "tag_id", Type: TypeInteger, Null: new(false)})
	must(t, tags.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"article_id", "tag_id"}}))
	composite := NewTableSchema("composite_key",
		Column{Name: "id", Type: TypeInteger, Null: new(false), AutoIncrement: true},
		Column{Name: "account_id", Type: TypeInteger, Null: new(false)})
	must(t, composite.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id", "account_id"}}))
	return tags, composite
}

// run executes each statement on conn.
func run(t *testing.T, conn *database.Connection, statements []string) {
	t.Helper()
	execAll(t, conn, statements...)
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testColumnSqlPrimaryKey, Database/Schema/SqliteSchemaDialectTest::testColumnSqlPrimaryKeyBigInt
//
// SQLite auto-increments only an INTEGER PRIMARY KEY declared on the column
// itself, so a lone integer key is written there and its constraint is
// left out; a BIGINT key cannot be one and keeps its constraint.
func TestSqliteColumnSQLPrimaryKey(t *testing.T) {
	d, conn := sqliteDialect(t)
	articles := NewTableSchema("articles", Column{Name: "id", Type: TypeInteger, Null: new(false), Length: new(11), Unsigned: true})
	must(t, articles.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	assertSQL(t, d.ColumnSQL, articles, "id", `"id" INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT`)
	assertSQL(t, d.ConstraintSQL, articles, "primary", "")
	created, err := articles.CreateSQL(conn)
	must(t, err)
	run(t, conn, created)

	big := NewTableSchema("big", Column{Name: "id", Type: TypeBigInteger, Null: new(false)})
	must(t, big.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	assertSQL(t, d.ColumnSQL, big, "id", `"id" BIGINT NOT NULL`)
	assertSQL(t, d.ConstraintSQL, big, "primary", `CONSTRAINT "primary" PRIMARY KEY ("id")`)
	created, err = big.CreateSQL(conn)
	must(t, err)
	run(t, conn, created)
}

// assertSQL checks what one of a dialect's *SQL methods writes for name.
func assertSQL(t *testing.T, write func(*TableSchema, string) (string, error), table *TableSchema, name, want string) {
	t.Helper()
	got, err := write(table, name)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("%s:\n got %s\nwant %s", name, got, want)
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testConstraintSql, Database/Schema/SqliteSchemaDialectTest::testIndexSql
//
// Keys are declared inside CREATE TABLE and indexes after it; each is
// created on SQLite to show the database accepts what is written.
func TestSqliteConstraintAndIndexSQL(t *testing.T) {
	d, conn := sqliteDialect(t)
	want := []string{
		`CONSTRAINT "primary" PRIMARY KEY ("title")`,
		`CONSTRAINT "unique_idx" UNIQUE ("title", "author_id")`,
		`CONSTRAINT "author_id_idx" FOREIGN KEY ("author_id") REFERENCES "authors" ("id") ON UPDATE RESTRICT ON DELETE RESTRICT`,
		`CONSTRAINT "author_id_idx" FOREIGN KEY ("author_id") REFERENCES "authors" ("id") ON UPDATE CASCADE ON DELETE RESTRICT`,
		`CONSTRAINT "author_id_idx" FOREIGN KEY ("author_id") REFERENCES "authors" ("id") ON UPDATE RESTRICT ON DELETE RESTRICT`,
		`CONSTRAINT "author_id_idx" FOREIGN KEY ("author_id") REFERENCES "authors" ("id") ON UPDATE SET NULL ON DELETE RESTRICT`,
		`CONSTRAINT "author_id_idx" FOREIGN KEY ("author_id") REFERENCES "authors" ("id") ON UPDATE NO ACTION ON DELETE RESTRICT`,
		`CONSTRAINT "author_id_idx" FOREIGN KEY ("author_id") REFERENCES "authors" ("id") ON UPDATE NO ACTION ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED`,
		`CONSTRAINT "author_id_check" CHECK (author_id > 0)`,
	}
	run(t, conn, []string{`CREATE TABLE authors (id INTEGER PRIMARY KEY)`})
	for i, tc := range constraintCases {
		articles := articlesForKeys("articles")
		must(t, articles.AddConstraint(tc.c))
		assertSQL(t, d.ConstraintSQL, articles, constraintName(tc.c), want[i])
		created, err := articles.CreateSQL(conn)
		must(t, err)
		run(t, conn, append(created, "DROP TABLE articles"))
	}

	articles := articlesForKeys("articles")
	must(t, articles.AddIndex(Index{Name: "author_idx", Type: IndexIndex, Columns: []string{"title", "author_id"}}))
	assertSQL(t, d.IndexSQL, articles, "author_idx", `CREATE INDEX "author_idx" ON "articles" ("title", "author_id")`)
	created, err := articles.CreateSQL(conn)
	must(t, err)
	run(t, conn, created)
}

func constraintName(c Constraint) string { return c.constraintName() }

// Ports: Database/Schema/SqliteSchemaDialectTest::testCreateSql, Database/Schema/SqliteSchemaDialectTest::testCreateTemporary, Database/Schema/SqliteSchemaDialectTest::testCreateSqlCompositeIntegerKey
//
// CreateSQL is what fixtures and migrations run to build a table: SQLite
// gets the CREATE TABLE and then one CREATE INDEX per index. In a composite
// key no column may auto-increment.
func TestSqliteCreateSQL(t *testing.T) {
	_, conn := sqliteDialect(t)
	articles := articlesWithCreated("articles")
	must(t, articles.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	must(t, articles.AddIndex(Index{Name: "title_idx", Type: IndexIndex, Columns: []string{"title"}}))
	assertStatements(t, articles, conn, []string{`CREATE TABLE "articles" (
"id" INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
"title" VARCHAR NOT NULL,
"body" TEXT,
"data" TEXT,
"created" DATETIME
)`, `CREATE INDEX "title_idx" ON "articles" ("title")`})

	temporary := NewTableSchema("schema_articles", Column{Name: "id", Type: TypeInteger, Null: new(false)})
	temporary.SetTemporary(true)
	sql, err := temporary.CreateSQL(conn)
	must(t, err)
	if !strings.Contains(sql[0], "CREATE TEMPORARY TABLE") {
		t.Errorf("temporary: %s", sql[0])
	}
	run(t, conn, sql)

	tags, composite := compositeKeyTables(t)
	assertStatements(t, tags, conn, []string{`CREATE TABLE "articles_tags" (
"article_id" INTEGER NOT NULL,
"tag_id" INTEGER NOT NULL,
CONSTRAINT "primary" PRIMARY KEY ("article_id", "tag_id")
)`})
	assertStatements(t, composite, conn, []string{`CREATE TABLE "composite_key" (
"id" INTEGER NOT NULL,
"account_id" INTEGER NOT NULL,
CONSTRAINT "primary" PRIMARY KEY ("id", "account_id")
)`})
}

// assertStatements checks table.CreateSQL on conn and runs the statements.
func assertStatements(t *testing.T, table *TableSchema, conn *database.Connection, want []string) {
	t.Helper()
	got, err := table.CreateSQL(conn)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("CreateSQL of %s:\n got %q\nwant %q", table.Name(), got, want)
	}
	run(t, conn, got)
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testDropSql, Database/Schema/SqliteSchemaDialectTest::testTruncateSqlNoSequences, Database/Schema/SqliteSchemaDialectTest::testAddConstraintSql, Database/Schema/SqliteSchemaDialectTest::testDropConstraintSql
//
// SQLite has no TRUNCATE: a table is emptied with DELETE, and its
// AUTOINCREMENT counter in sqlite_sequence is reset only when that table
// exists (it appears with the first AUTOINCREMENT table). Constraints
// cannot be altered, so no statements are written for them.
func TestSqliteDropAndTruncateSQL(t *testing.T) {
	_, conn := sqliteDialect(t)
	ctx := context.Background()
	articles := NewTableSchema("articles", Column{Name: "id", Type: TypeInteger})
	created, err := articles.CreateSQL(conn)
	must(t, err)
	run(t, conn, created)

	truncate, err := articles.TruncateSQL(ctx, conn)
	must(t, err)
	if !slices.Equal(truncate, []string{`DELETE FROM "articles"`}) {
		t.Errorf("truncate without sequences: %q", truncate)
	}
	run(t, conn, truncate)

	// A sqlite_sequence table exists once a table auto-increments; its
	// counter is reset by name (a string literal, see specs/schema.md).
	keyed := NewTableSchema("it's", Column{Name: "id", Type: TypeInteger, Null: new(false)})
	must(t, keyed.AddConstraint(&Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}}))
	created, err = keyed.CreateSQL(conn)
	must(t, err)
	run(t, conn, append(created, `INSERT INTO "it's" DEFAULT VALUES`))
	truncate, err = keyed.TruncateSQL(ctx, conn)
	must(t, err)
	if !slices.Equal(truncate, []string{`DELETE FROM sqlite_sequence WHERE name='it''s'`, `DELETE FROM "it's"`}) {
		t.Errorf("truncate with sequences: %q", truncate)
	}
	run(t, conn, truncate)
	var seq int
	stmt, err := conn.Query(ctx, `SELECT COUNT(*) FROM sqlite_sequence`)
	must(t, err)
	for stmt.Next() {
		must(t, stmt.Scan(&seq))
	}
	must(t, stmt.Err())
	_ = stmt.Close()
	if seq != 0 {
		t.Errorf("sqlite_sequence still has %d rows", seq)
	}

	drop, err := articles.DropSQL(conn)
	must(t, err)
	if !slices.Equal(drop, []string{`DROP TABLE "articles"`}) {
		t.Errorf("drop: %q", drop)
	}
	run(t, conn, drop)

	posts := postsWithForeignKeys(t)
	add, err := posts.AddConstraintSQL(conn)
	must(t, err)
	dropKeys, err := posts.DropConstraintSQL(conn)
	must(t, err)
	if len(add) != 0 || len(dropKeys) != 0 {
		t.Errorf("SQLite cannot alter constraints, got %q and %q", add, dropKeys)
	}
}

// Ports: Database/Schema/ColumnTest::testToArrayDatetimeToDatetimeFractional
//
// A datetime or timestamp column with sub-second precision is written as
// its fractional type, so that the database keeps the fraction; precision
// 0 or none keeps the plain type.
func TestSQLColumnFractionalTypes(t *testing.T) {
	cases := []struct {
		in        string
		precision *int
		out       string
	}{
		{TypeDatetime, nil, TypeDatetime},
		{TypeDatetime, new(0), TypeDatetime},
		{TypeDatetime, new(6), TypeDatetimeFractional},
		{TypeTimestamp, nil, TypeTimestamp},
		{TypeTimestamp, new(0), TypeTimestamp},
		{TypeTimestamp, new(6), TypeTimestampFractional},
	}
	for _, tc := range cases {
		table := NewTableSchema("articles", Column{Name: "created", Type: tc.in, Precision: tc.precision})
		c, err := table.sqlColumn("created")
		must(t, err)
		if c.Type != tc.out || !reflect.DeepEqual(c.Precision, tc.precision) {
			t.Errorf("%s/%v: got %s/%v, want %s", tc.in, tc.precision, c.Type, c.Precision, tc.out)
		}
	}
	d := offlinePostgresDialect(t)
	table := NewTableSchema("articles", Column{Name: "created", Type: TypeTimestamp, Precision: new(6)})
	assertSQL(t, d.ColumnSQL, table, "created", `"created" TIMESTAMP(6)`)
}

// The *SQL methods report a name the table does not have instead of
// writing SQL for nothing (CakePHP asserts).
func TestDDLUnknownName(t *testing.T) {
	d, _ := sqliteDialect(t)
	table := articlesForKeys("articles")
	for _, write := range []func(*TableSchema, string) (string, error){d.ColumnSQL, d.ConstraintSQL, d.IndexSQL} {
		if _, err := write(table, "missing"); !errors.Is(err, ErrSchema) {
			t.Errorf("got %v, want ErrSchema", err)
		}
	}
}
