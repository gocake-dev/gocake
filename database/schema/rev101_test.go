package schema

import (
	"errors"
	"slices"
	"testing"
)

// A column retyped with SetColumnType is written with only the fields its
// new type carries: an integer id retyped to string must not become
// `VARCHAR(255) AUTO_INCREMENT` (which MySQL refuses), and a datetime
// retyped to string loses ON UPDATE CURRENT_TIMESTAMP, while the common
// fields such as Length stay. Retyped back, the column has them again, as
// CakePHP keeps them on the Column and filters on every getColumn (REV-101).
func TestColumnFollowsCurrentType(t *testing.T) {
	retyped := func() *TableSchema {
		table := NewTableSchema("retyped",
			Column{Name: "id", Type: TypeInteger, AutoIncrement: true, Unsigned: true},
			Column{Name: "code", Type: TypeInteger, Length: new(50), AutoIncrement: true},
			Column{Name: "stamp", Type: TypeDatetime, OnUpdate: "CURRENT_TIMESTAMP"},
		)
		for _, name := range table.Columns() {
			must(t, table.SetColumnType(name, TypeString))
		}
		return table
	}

	d, conn := mysqlDialect(t)
	table := retyped()
	for name, want := range map[string]string{
		"id":    "`id` VARCHAR(255)",
		"code":  "`code` VARCHAR(50)",
		"stamp": "`stamp` VARCHAR(255)",
	} {
		assertSQL(t, d.ColumnSQL, table, name, want)
	}
	created, err := table.CreateSQL(conn)
	must(t, err)
	run(t, conn, append(created, "DROP TABLE retyped"))

	s, sconn := sqliteDialect(t)
	assertSQL(t, s.ColumnSQL, table, "code", `"code" VARCHAR(50)`)
	created, err = table.CreateSQL(sconn)
	must(t, err)
	run(t, sconn, created)

	c, err := table.Column("id")
	must(t, err)
	if c.AutoIncrement || c.Unsigned || !table.HasAutoIncrement() {
		t.Errorf("a string column auto-increments: %+v, HasAutoIncrement %v", c, table.HasAutoIncrement())
	}
	if c, _ := table.Column("stamp"); c.OnUpdate != "" {
		t.Errorf("a string column keeps ON UPDATE: %+v", c)
	}

	must(t, table.SetColumnType("id", TypeInteger))
	if c, _ := table.Column("id"); !c.AutoIncrement || !c.Unsigned {
		t.Errorf("retyped back to integer: %+v", c)
	}
}

// The getters return copies: changing what Column, Index or Constraint
// returned cannot break the table's DDL (a renamed column, an invalid
// foreign key action or deferrable mode). A change goes through AddColumn,
// AddIndex or AddConstraint, which filter and validate it (REV-101).
func TestSchemaGettersReturnCopies(t *testing.T) {
	d, _ := sqliteDialect(t)
	table := articlesForKeys("articles")
	must(t, table.AddIndex(Index{Name: "title_idx", Type: IndexIndex, Columns: []string{"title"}}))
	must(t, table.AddConstraint(&ForeignKey{Name: "fk", Columns: []string{"author_id"},
		ReferencedTable: "authors", ReferencedColumns: []string{"id"}}))
	wantColumn, _ := d.ColumnSQL(table, "title")
	wantFK, _ := d.ConstraintSQL(table, "fk")
	wantIndex, _ := d.IndexSQL(table, "title_idx")

	col, err := table.Column("title")
	must(t, err)
	col.Name, col.Type = "headline", "no such type"
	*col.Length = 1
	idx, err := table.Index("title_idx")
	must(t, err)
	idx.Columns[0] = "missing"
	c, err := table.Constraint("fk")
	must(t, err)
	fk := c.(*ForeignKey)
	fk.Name, fk.Delete, fk.Deferrable = "renamed", "explode", "sometimes"
	fk.Columns[0] = "missing"

	for _, check := range []struct{ got, want string }{
		{must1(d.ColumnSQL(table, "title")), wantColumn},
		{must1(d.ConstraintSQL(table, "fk")), wantFK},
		{must1(d.IndexSQL(table, "title_idx")), wantIndex},
	} {
		if check.got != check.want {
			t.Errorf("changed through a copy:\n got %q\nwant %q", check.got, check.want)
		}
	}
	if table.HasColumn("headline") || !slices.Contains(table.Columns(), "title") {
		t.Errorf("Columns() = %v", table.Columns())
	}

	// The changed copy is validated when it is put back.
	fk.Name, fk.Columns[0] = "fk", "author_id"
	if err := table.AddConstraint(fk); !errors.Is(err, ErrSchema) {
		t.Errorf("invalid action put back: %v, want ErrSchema", err)
	}
	fk.Delete = ActionCascade
	if err := table.AddConstraint(fk); !errors.Is(err, ErrSchema) {
		t.Errorf("invalid deferrable put back: %v, want ErrSchema", err)
	}
	if got := must1(d.ConstraintSQL(table, "fk")); got != wantFK {
		t.Errorf("a refused change was kept: %q", got)
	}
	fk.Deferrable = Deferred
	must(t, table.AddConstraint(fk))
	if got := must1(d.ConstraintSQL(table, "fk")); got == wantFK {
		t.Errorf("a valid change was not kept: %q", got)
	}
}

func must1(s string, err error) string {
	if err != nil {
		return "error: " + err.Error()
	}
	return s
}
