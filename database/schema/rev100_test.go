package schema

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

// A "main.t" name describes t everywhere else, so its CHECK constraints
// must not vanish when the name is qualified: a migration that diffs a
// described table against the wanted one would drop and re-add them
// (REV-100).
func TestSqliteCheckConstraintsOfQualifiedName(t *testing.T) {
	d, conn := sqliteDialect(t)
	execAll(t, conn, `CREATE TABLE t (id INTEGER PRIMARY KEY, n INT, CONSTRAINT n_positive CHECK (n > 0))`)
	ctx := context.Background()
	want := []CheckConstraint{{Name: "n_positive", Expression: "n > 0"}}
	for _, name := range []string{"t", "main.t"} {
		got, err := d.DescribeCheckConstraints(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("DescribeCheckConstraints(%q) = %v, want %v", name, got, want)
		}
		table, err := d.Describe(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		got2, err := table.Constraint("n_positive")
		if c, ok := got2.(*CheckConstraint); err != nil || !ok || c.Expression != "n > 0" {
			t.Errorf("Describe(%q) has no n_positive check: %v", name, table.Constraints())
		}
	}
}

// On one line, the constraint name must stop at the name: reading up to
// the next UNIQUE would name the unique key "pk PRIMARY KEY (id),
// CONSTRAINT uq", and a migration could not drop it by its name (REV-100).
func TestSqliteConstraintNamesOnOneLine(t *testing.T) {
	d, conn := sqliteDialect(t)
	execAll(t, conn,
		`CREATE TABLE p (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE t (id INT, e TEXT, p_id INT, CONSTRAINT pk PRIMARY KEY (id), CONSTRAINT uq UNIQUE (e), CONSTRAINT "the fk" FOREIGN KEY (p_id) REFERENCES p (id) DEFERRABLE INITIALLY DEFERRED)`)
	ctx := context.Background()
	indexes, err := d.DescribeIndexes(ctx, "t")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(indexes, func(ix Index) bool {
		return ix.Name == "uq" && ix.Type == ConstraintUnique && slices.Equal(ix.Columns, []string{"e"})
	}) {
		t.Errorf("indexes = %+v, want a unique key uq on e", indexes)
	}
	keys, err := d.DescribeForeignKeys(ctx, "t")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].Name != "the fk" {
		t.Errorf("foreign keys = %+v, want one named \"the fk\"", keys)
	}
}

// MySQL before 8.0.16 has no CHECK_CONSTRAINTS table: asking it would fail
// every describe, so, as CakePHP does, an older server has no checks and is
// not asked (the offline connection fails any query) (REV-100).
func TestMysqlCheckConstraintsNeedTheFeature(t *testing.T) {
	d := offlineMysqlDialect(t)
	for _, version := range []string{"5.7.30", "10.1.48-MariaDB"} {
		d.serverVersion = func(context.Context) (string, error) { return version, nil }
		got, err := d.DescribeCheckConstraints(context.Background(), "t")
		if err != nil || got != nil {
			t.Errorf("%s: DescribeCheckConstraints = %v, %v; want none without a query", version, got, err)
		}
	}
	d.serverVersion = func(context.Context) (string, error) { return "8.0.36", nil }
	if _, err := d.DescribeCheckConstraints(context.Background(), "t"); err == nil {
		t.Error("8.0.36: DescribeCheckConstraints did not query the (offline) server")
	}
}

// MariaDB names a column-level CHECK after its column, so two tables can
// each have a check called "n"; each table must describe its own, and the
// checks come sorted by name (REV-100).
func TestMysqlCheckConstraintsOfTheirOwnTable(t *testing.T) {
	d, conn := mysqlDialect(t)
	execAll(t, conn,
		"CREATE TABLE a (n INT CHECK (n > 1), m INT, CONSTRAINT z_check CHECK (m > 0), CONSTRAINT a_check CHECK (m < 100))",
		"CREATE TABLE b (n INT CHECK (n < 5))")
	ctx := context.Background()
	names := func(checks []CheckConstraint) []string {
		var out []string
		for _, c := range checks {
			out = append(out, c.Name)
		}
		return out
	}
	a, err := d.DescribeCheckConstraints(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.DescribeCheckConstraints(ctx, "b")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(names(a)) || len(a) != 3 || !slices.Contains(names(a), "a_check") {
		t.Errorf("checks of a = %v, want three sorted by name", a)
	}
	if len(b) != 1 || !slices.Contains([]string{"`n` < 5", "n < 5"}, b[0].Expression) {
		t.Errorf("checks of b = %v, want only n < 5", b)
	}
	if isMariaDB(t, conn) {
		if i := slices.Index(names(a), "n"); i < 0 || a[i].Expression != "`n` > 1" {
			t.Errorf("checks of a = %v, want n as `n` > 1", a)
		}
		if b[0].Name != "n" {
			t.Errorf("check of b is named %q, want n", b[0].Name)
		}
	}
}

// A composite index is only usable in its own column order, so describe
// must report (b, a) as [b a]; HasIndex(t, [b a]) asks exactly that. The
// INCLUDE columns of a covering index are not key columns. Indexes are
// ordered by their own names and checks by name, so a described table is
// the same from run to run (REV-100).
func TestPostgresIndexColumnsInIndexOrder(t *testing.T) {
	d, conn := postgresDialect(t)
	execAll(t, conn,
		`CREATE TABLE t (a INT, b INT, c INT, CONSTRAINT z_check CHECK (a > 0), CONSTRAINT a_check CHECK (b > 0))`,
		`CREATE INDEX z_ix ON t (b, a)`,
		`CREATE INDEX m_ix ON t (c, b, a)`,
		`CREATE INDEX a_ix ON t (b) INCLUDE (a)`)
	ctx := context.Background()
	indexes, err := d.DescribeIndexes(ctx, "t")
	if err != nil {
		t.Fatal(err)
	}
	want := []Index{
		{Name: "a_ix", Type: IndexIndex, Columns: []string{"b"}, Include: []string{"a"}, Length: map[string]int{}},
		{Name: "m_ix", Type: IndexIndex, Columns: []string{"c", "b", "a"}, Length: map[string]int{}},
		{Name: "z_ix", Type: IndexIndex, Columns: []string{"b", "a"}, Length: map[string]int{}},
	}
	if !reflect.DeepEqual(indexes, want) {
		t.Errorf("indexes = %+v\nwant %+v", indexes, want)
	}
	for _, columns := range [][]string{{"b", "a"}, {"c", "b", "a"}} {
		if ok, err := d.HasIndex(ctx, "t", columns, ""); err != nil || !ok {
			t.Errorf("HasIndex(t, %v) = %v, %v; want true", columns, ok, err)
		}
	}
	if ok, err := d.HasIndex(ctx, "t", []string{"a", "b"}, ""); err != nil || ok {
		t.Errorf("HasIndex(t, [a b]) = %v, %v; want false", ok, err)
	}
	checks, err := d.DescribeCheckConstraints(ctx, "t")
	if err != nil {
		t.Fatal(err)
	}
	if len(checks) != 2 || checks[0].Name != "a_check" || checks[1].Name != "z_check" {
		t.Errorf("checks = %v, want a_check then z_check", checks)
	}
}

// A Has* question about a table that exists must not answer "no" when
// describing it fails: a view whose table was dropped cannot be read, and
// a migration that took that for a missing column would try to add it.
// The qualified name was looked up in the connection's own table list,
// where "main.v" never is (REV-100).
func TestHasOnQualifiedNameReturnsDescribeError(t *testing.T) {
	ctx := context.Background()
	check := func(t *testing.T, d Dialect, qualified string) {
		t.Helper()
		if ok, err := d.HasColumn(ctx, qualified, "id"); err == nil {
			t.Errorf("HasColumn(%s) = %v with no error, want the describe error", qualified, ok)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		d, conn := sqliteDialect(t)
		execAll(t, conn, `CREATE TABLE gone (id INT)`, `CREATE VIEW v AS SELECT id FROM gone`, `DROP TABLE gone`)
		check(t, d, "main.v")
		if ok, err := d.HasColumn(ctx, "main.missing", "id"); ok || err != nil {
			t.Errorf("HasColumn(main.missing) = %v, %v; want false, nil", ok, err)
		}
	})
	t.Run("mysql", func(t *testing.T) {
		d, conn := mysqlDialect(t)
		execAll(t, conn, `CREATE TABLE gone (id INT)`, `CREATE VIEW v AS SELECT id FROM gone`, `DROP TABLE gone`)
		db := d.driver.Config().Database
		check(t, d, db+".v")
		if ok, err := d.HasColumn(ctx, db+".missing", "id"); ok || err != nil {
			t.Errorf("HasColumn(%s.missing) = %v, %v; want false, nil", db, ok, err)
		}
		_, err := d.HasColumn(ctx, db+".v", "id")
		if !errors.Is(err, ErrSchema) {
			t.Errorf("HasColumn(%s.v) error %v does not wrap ErrSchema", db, err)
		}
	})
	t.Run("postgres", func(t *testing.T) {
		d, conn := postgresDialect(t)
		execAll(t, conn, `CREATE SCHEMA other`, `CREATE TABLE other.t (id INT)`)
		if ok, err := d.HasColumn(ctx, "other.t", "id"); !ok || err != nil {
			t.Errorf("HasColumn(other.t) = %v, %v; want true, nil", ok, err)
		}
		if ok, err := d.HasColumn(ctx, "other.missing", "id"); ok || err != nil {
			t.Errorf("HasColumn(other.missing) = %v, %v; want false, nil", ok, err)
		}
	})
}
