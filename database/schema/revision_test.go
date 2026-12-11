package schema

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/database"
)

func TestReviewSchemaOptionsAndConstraintMetadata(t *testing.T) {
	mysql := offlineMysqlDialect(t)
	for _, key := range []string{"engine", "charset", "collate", "collation"} {
		table := NewTableSchema("t", Column{Name: "n", Type: TypeString})
		table.SetOptions(map[string]any{key: "InnoDB AS SELECT 1"})
		if _, err := mysql.CreateTableSQL(table, nil, nil, nil); !errors.Is(err, ErrSchema) {
			t.Fatalf("unsafe %s: %v", key, err)
		}
	}
	table := NewTableSchema("t", Column{Name: "n", Type: TypeString})
	table.SetOptions(map[string]any{"collation": "utf8mb4_bin"})
	statements, err := mysql.CreateTableSQL(table, nil, nil, nil)
	if err != nil || !strings.Contains(statements[0], "COLLATE=utf8mb4_bin") {
		t.Fatalf("collation lost: %v %v", statements, err)
	}
	primary := &Index{Name: "primary", Type: ConstraintPrimary, Columns: []string{"n"}, Length: map[string]int{"n": 10}}
	must(t, table.AddConstraint(primary))
	if sql, err := mysql.ConstraintSQL(table, "primary"); err != nil || sql != "PRIMARY KEY (`n`(10))" {
		t.Fatalf("prefix lost: %s %v", sql, err)
	}
	unique := &Index{Name: "u", Type: ConstraintUnique, Columns: []string{"n"}, Include: []string{"n"}, AccessMethod: "btree"}
	must(t, table.AddConstraint(unique))
	c, err := table.Constraint("u")
	must(t, err)
	if idx := c.(*Index); !slices.Equal(idx.Include, []string{"n"}) || idx.AccessMethod != "btree" {
		t.Fatalf("unique metadata lost: %+v", idx)
	}
	pg := offlinePostgresDialect(t)
	must(t, table.AddIndex(Index{Name: "i", Type: IndexIndex, Columns: []string{"n"}, AccessMethod: "btree; DROP TABLE t"}))
	if _, err := pg.IndexSQL(table, "i"); !errors.Is(err, ErrSchema) {
		t.Fatalf("access method: %v", err)
	}
	if _, err := pg.ColumnDefinitionSQL(Column{Name: "id", Type: TypeInteger, AutoIncrement: true, Generated: "ALWAYS AS SELECT 1"}); !errors.Is(err, ErrSchema) {
		t.Fatalf("identity mode: %v", err)
	}
}

func TestReviewExpressionIndexesAndChecks(t *testing.T) {
	d, c := sqliteDialect(t)
	run(t, c, []string{"CREATE TABLE t (n TEXT DEFAULT 'CHECK (fake)', flag INTEGER, CONSTRAINT good CHECK (((length(n) + (1 * (2 + 3))) > 0)))", "CREATE INDEX expr ON t (lower(n))", "CREATE UNIQUE INDEX unique_expr ON t (upper(n))"})
	indexes, err := d.DescribeIndexes(t.Context(), "t")
	must(t, err)
	if len(indexes) != 2 || !slices.ContainsFunc(indexes, func(idx Index) bool { return idx.Name == "expr" && idx.Definition == "(lower(n))" }) {
		t.Fatalf("expression index lost: %+v", indexes)
	}
	collection, err := NewCollection(c)
	must(t, err)
	described, err := collection.Describe(t.Context(), "t")
	must(t, err)
	if sql, err := d.IndexSQL(described, "expr"); err != nil || !strings.Contains(sql, "(lower(n))") {
		t.Fatalf("expression index DDL: %s %v", sql, err)
	}
	statements, err := described.CreateSQL(c)
	must(t, err)
	run(t, c, append([]string{"DROP TABLE t"}, statements...))
	checks, err := d.DescribeCheckConstraints(t.Context(), "t")
	must(t, err)
	if len(checks) != 1 || checks[0].Name != "good" || checks[0].Expression != "((length(n) + (1 * (2 + 3))) > 0)" {
		t.Fatalf("checks: %+v", checks)
	}
	checks = sqliteChecks("CREATE TABLE t (n TEXT DEFAULT 'CHECK (fake)', -- CHECK (fake)\n /* CHECK (fake) */ CHECK ((((n > 0)))))")
	if len(checks) != 1 || checks[0].Expression != "(((n > 0)))" {
		t.Fatalf("quoted/comment checks: %+v", checks)
	}
	if got := postgresCheckExpression("CHECK ((a > 0) OR (b > 0))"); got != "(a > 0) OR (b > 0)" {
		t.Fatalf("split parentheses: %s", got)
	}
	if got := postgresCheckExpression("CHECK (flag)"); got != "flag" {
		t.Fatalf("postgres check: %s", got)
	}
	mysql := offlineMysqlDialect(t)
	indexes = mysqlIndexes([]map[string]sql.NullString{row("Key_name", "expr", "Non_unique", "1", "Seq_in_index", "1", "Index_type", "BTREE", "Expression", "lower(`n`)")})
	table := NewTableSchema("t", Column{Name: "n", Type: TypeString})
	must(t, addDescribedIndexes(table, indexes))
	if sql, err := mysql.IndexSQL(table, "expr"); err != nil || sql != "KEY `expr` ((lower(`n`)))" {
		t.Fatalf("functional index: %s %v", sql, err)
	}
}

func TestReviewMysqlTimestampDefault(t *testing.T) {
	for _, maria := range []bool{false, true} {
		for _, typ := range []string{TypeDatetime, TypeString} {
			got := parseMysqlDefault(typ, sql.NullString{String: "current_timestamp()", Valid: true}, maria)
			want := "current_timestamp()"
			if maria && typ == TypeDatetime {
				want = "CURRENT_TIMESTAMP"
			}
			if got != want {
				t.Fatalf("type=%s maria=%v: %v", typ, maria, got)
			}
		}
	}
	d, c := mysqlDialect(t)
	run(t, c, []string{"CREATE TABLE defaults_test (stamp DATETIME DEFAULT CURRENT_TIMESTAMP, literal_value VARCHAR(50) DEFAULT 'current_timestamp()')"})
	options, err := d.DescribeOptions(t.Context(), "defaults_test")
	must(t, err)
	table := NewTableSchema("defaults_test")
	table.SetOptions(options)
	statements, err := d.CreateTableSQL(table, nil, nil, nil)
	must(t, err)
	if collation, ok := options["collation"].(string); !ok || !strings.Contains(statements[0], "COLLATE="+collation) {
		t.Fatalf("described collation lost: %v %v", options, statements)
	}
	columns, err := d.DescribeColumns(t.Context(), "defaults_test")
	must(t, err)
	if columns[1].Default != "current_timestamp()" {
		t.Fatalf("literal default rewritten: %v", columns[1].Default)
	}
}

func TestReviewPostgresExpressionIndexAndBooleanCheck(t *testing.T) {
	d, c := postgresDialect(t)
	run(t, c, []string{"CREATE TABLE exprs (n TEXT, flag BOOLEAN, CONSTRAINT enabled CHECK (flag))", "CREATE UNIQUE INDEX expr ON exprs (n, lower(n))"})
	indexes, err := d.DescribeIndexes(t.Context(), "exprs")
	must(t, err)
	if len(indexes) != 0 {
		t.Fatalf("partial unique index described: %+v", indexes)
	}
	checks, err := d.DescribeCheckConstraints(t.Context(), "exprs")
	must(t, err)
	if len(checks) != 1 || checks[0].Expression != "flag" {
		t.Fatalf("check round trip: %+v", checks)
	}
}

func TestReviewMetadataCachePreservedAndConcurrentDisable(t *testing.T) {
	_, conn := sqliteDialect(t)
	engine := cache.NewArrayEngine(0)
	conn.SetCacher(engine)
	for _, setting := range []string{database.DefaultMetadataCache, ""} {
		conn.CacheMetadata(setting)
		got, err := conn.Cacher()
		must(t, err)
		if got != engine {
			t.Fatal("cache engine forgotten")
		}
	}
	schemaCache, err := NewCache(conn)
	must(t, err)
	if schemaCache.Collection().Cacher() != engine {
		t.Fatal("NewCache discarded engine")
	}
	table := NewTableSchema("t", Column{Name: "id", Type: TypeInteger, AutoIncrement: true})
	must(t, table.SetColumnType("id", TypeString))
	if !table.HasAutoIncrement() {
		t.Fatal("stored auto-increment hidden after retyping")
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 1000 {
			conn.CacheMetadata("")
			conn.CacheMetadata(database.DefaultMetadataCache)
		}
	})
	for range 1000 {
		cache, err := NewCache(conn)
		if err != nil && !errors.Is(err, ErrSchema) {
			t.Fatal(err)
		}
		if err == nil && cache.Collection() == nil {
			t.Fatal("nil cached collection")
		}
	}
	wg.Wait()
	// Verify that the supplied engine remains usable after the concurrent toggles.
	if err := engine.Set(context.Background(), "review", true, 0); err != nil {
		t.Fatal(err)
	}
}
