package migrations_test

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// insertAdapter returns a connected adapter on a fresh database of kind.
func insertAdapter(t *testing.T, dsn string) migrations.Adapter {
	t.Helper()
	conn, err := database.Open("test", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

// table1Rows reads table1 in insertion order.
func table1Rows(t *testing.T, a migrations.Adapter) []map[string]sql.NullString {
	t.Helper()
	return fetchRows(t, a, "SELECT * FROM "+a.QuoteTableName("table1")+" ORDER BY "+a.QuoteColumnName("id"))
}

// wantColumn checks one column of every row; "<null>" stands for NULL.
func wantColumn(t *testing.T, rows []map[string]sql.NullString, column string, want ...string) {
	t.Helper()
	got := make([]string, len(rows))
	for i, r := range rows {
		got[i] = "<null>"
		if r[column].Valid {
			got[i] = r[column].String
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", column, got, want)
	}
}

// dateTime reads a stored datetime as "YYYY-MM-DD HH:MM:SS", whichever way
// the driver hands it back.
func dateTime(v sql.NullString) string {
	s := strings.Replace(v.String, "T", " ", 1)
	if len(s) > 19 {
		s = s[:19]
	}
	return s
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testInsertData, Migrations/Db/Adapter/SqliteAdapterTest::testBulkInsertData, Migrations/Db/Adapter/MysqlAdapterTest::testInsertData, Migrations/Db/Adapter/MysqlAdapterTest::testBulkInsertData, Migrations/Db/Adapter/PostgresAdapterTest::testInsertData, Migrations/Db/Adapter/PostgresAdapterTest::testBulkInsertData
//
// Seed data written in a migration must land in the new table exactly, in
// order, with quotes kept, NULLs stored and omitted columns taking their
// defaults, whether the rows go in one statement or one at a time.
func TestTableInsertData(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, _ string) {
		ctx := context.Background()
		t.Run("one shape", func(t *testing.T) {
			a := insertAdapter(t, testdb.New(t, kind))
			err := migrations.NewTable("table1", nil, a).
				AddColumn("column1", migrations.TypeString, nil).
				AddColumn("column2", migrations.TypeInteger, migrations.Options{"null": true}).
				AddColumn("column3", migrations.TypeString, migrations.Options{"default": "test"}).
				Insert(migrations.Row{"column1": "value1", "column2": 1}, migrations.Row{"column1": "value2", "column2": 2}).
				Insert(migrations.Row{"column1": "value3", "column2": 3}).
				Insert(migrations.Row{"column1": "'value4'", "column2": nil}).
				Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			rows := table1Rows(t, a)
			wantColumn(t, rows, "column1", "value1", "value2", "value3", "'value4'")
			wantColumn(t, rows, "column2", "1", "2", "3", "<null>")
			wantColumn(t, rows, "column3", "test", "test", "test", "test")
		})
		t.Run("mixed shapes", func(t *testing.T) {
			a := insertAdapter(t, testdb.New(t, kind))
			err := migrations.NewTable("table1", nil, a).
				AddColumn("column1", migrations.TypeString, nil).
				AddColumn("column2", migrations.TypeInteger, nil).
				AddColumn("column3", migrations.TypeString, migrations.Options{"default": "test"}).
				Insert(
					migrations.Row{"column1": "value1", "column2": 1},
					migrations.Row{"column1": "value2", "column2": 2},
					migrations.Row{"column1": "value3", "column2": 3, "column3": "foo"},
				).
				Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			rows := table1Rows(t, a)
			wantColumn(t, rows, "column1", "value1", "value2", "value3")
			wantColumn(t, rows, "column2", "1", "2", "3")
			wantColumn(t, rows, "column3", "test", "test", "foo")
		})
	})
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testInsertLiteral, Migrations/Db/Adapter/SqliteAdapterTest::testBulkInsertLiteral, Migrations/Db/Adapter/MysqlAdapterTest::testInsertLiteral, Migrations/Db/Adapter/MysqlAdapterTest::testBulkInsertLiteral, Migrations/Db/Adapter/PostgresAdapterTest::testInsertLiteral, Migrations/Db/Adapter/PostgresAdapterTest::testBulkInsertLiteral
//
// A Literal is SQL, not a string: CURRENT_TIMESTAMP must be evaluated by
// the database, in a single-row insert and in a bulk one alike.
func TestTableInsertLiteral(t *testing.T) {
	stamp := regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}$`)
	testdb.Run(t, func(t *testing.T, kind, _ string) {
		ctx := context.Background()
		t.Run("rows one by one", func(t *testing.T) {
			a := insertAdapter(t, testdb.New(t, kind))
			err := migrations.NewTable("table1", nil, a).
				AddColumn("column1", migrations.TypeString, nil).
				AddColumn("column2", migrations.TypeString, migrations.Options{"default": "test"}).
				AddColumn("column3", migrations.TypeDatetime, nil).
				Insert(
					migrations.Row{"column1": "value1", "column3": migrations.Literal("CURRENT_TIMESTAMP")},
					migrations.Row{"column1": "value2", "column3": "2024-01-01 00:00:00"},
					migrations.Row{"column1": "value3", "column2": "foo", "column3": "2025-01-01 00:00:00"},
				).
				Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			rows := table1Rows(t, a)
			wantColumn(t, rows, "column1", "value1", "value2", "value3")
			wantColumn(t, rows, "column2", "test", "test", "foo")
			if got := dateTime(rows[0]["column3"]); !stamp.MatchString(got) {
				t.Errorf("CURRENT_TIMESTAMP stored as %q", got)
			}
			if got := dateTime(rows[1]["column3"]) + "|" + dateTime(rows[2]["column3"]); got != "2024-01-01 00:00:00|2025-01-01 00:00:00" {
				t.Errorf("column3 = %q", got)
			}
		})
		t.Run("bulk", func(t *testing.T) {
			a := insertAdapter(t, testdb.New(t, kind))
			err := migrations.NewTable("table1", nil, a).
				AddColumn("column1", migrations.TypeString, nil).
				AddColumn("column2", migrations.TypeDatetime, nil).
				Insert(
					migrations.Row{"column1": "value1", "column2": migrations.Literal("CURRENT_TIMESTAMP")},
					migrations.Row{"column1": "value2", "column2": "2024-01-01 00:00:00"},
					migrations.Row{"column1": "value3", "column2": "2025-01-01 00:00:00"},
				).
				Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			rows := table1Rows(t, a)
			wantColumn(t, rows, "column1", "value1", "value2", "value3")
			if got := dateTime(rows[0]["column2"]); !stamp.MatchString(got) {
				t.Errorf("CURRENT_TIMESTAMP stored as %q", got)
			}
			if got := dateTime(rows[1]["column2"]) + "|" + dateTime(rows[2]["column2"]); got != "2024-01-01 00:00:00|2025-01-01 00:00:00" {
				t.Errorf("column2 = %q", got)
			}
		})
	})
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testInsertBoolean, Migrations/Db/Adapter/PostgresAdapterTest::testBulkInsertBoolean
//
// Go booleans must be stored in whatever form the database keeps booleans
// (a boolean on PostgreSQL, 1/0 elsewhere), with NULL kept apart from false.
func TestTableInsertBoolean(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, _ string) {
		ctx := context.Background()
		yes, no := "1", "0"
		if kind == "postgres" {
			yes, no = "true", "false"
		}
		t.Run("rows one by one", func(t *testing.T) {
			a := insertAdapter(t, testdb.New(t, kind))
			err := migrations.NewTable("table1", nil, a).
				AddColumn("column1", migrations.TypeBoolean, migrations.Options{"null": true}).
				AddColumn("column2", migrations.TypeText, migrations.Options{"null": true}).
				Insert(
					migrations.Row{"column1": true, "column2": "value"},
					migrations.Row{"column1": false},
					migrations.Row{"column1": nil},
				).
				Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			wantColumn(t, table1Rows(t, a), "column1", yes, no, "<null>")
		})
		t.Run("bulk", func(t *testing.T) {
			a := insertAdapter(t, testdb.New(t, kind))
			err := migrations.NewTable("table1", nil, a).
				AddColumn("column1", migrations.TypeBoolean, migrations.Options{"null": true}).
				Insert(migrations.Row{"column1": true}, migrations.Row{"column1": false}, migrations.Row{"column1": nil}).
				Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			wantColumn(t, table1Rows(t, a), "column1", yes, no, "<null>")
		})
	})
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testBulkInsertDataEnum
//
// A single row naming only some columns leaves the others NULL or at their
// default.
func TestTableInsertPartialRow(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, _ string) {
		a := insertAdapter(t, testdb.New(t, kind))
		err := migrations.NewTable("table1", nil, a).
			AddColumn("column1", migrations.TypeString, nil).
			AddColumn("column2", migrations.TypeString, migrations.Options{"null": true}).
			AddColumn("column3", migrations.TypeString, migrations.Options{"default": "c"}).
			Insert(migrations.Row{"column1": "a"}).
			Save(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		rows := table1Rows(t, a)
		wantColumn(t, rows, "column1", "a")
		wantColumn(t, rows, "column2", "<null>")
		wantColumn(t, rows, "column3", "c")
	})
}

// countingAdapter counts the inserts that reach the adapter.
type countingAdapter struct {
	migrations.Adapter
	inserts int
	bulk    [][]migrations.Row
}

func (c *countingAdapter) Insert(ctx context.Context, table *migrations.TableDef, row migrations.Row) error {
	c.inserts++
	return c.Adapter.Insert(ctx, table, row)
}

func (c *countingAdapter) BulkInsert(ctx context.Context, table *migrations.TableDef, rows []migrations.Row) error {
	c.bulk = append(c.bulk, rows)
	return c.Adapter.BulkInsert(ctx, table, rows)
}

// Ports: Migrations/Db/Table/TableTest::testInsert, Migrations/Db/Table/TableTest::testInsertSaveEmptyData, Migrations/Db/Table/TableTest::testPendingAfterAddingData, Migrations/Db/Table/TableTest::testResetAfterAddingData
//
// Rows wait in the table until it is saved, count as pending work, and are
// gone once saved; an empty row is no row at all, so saving it runs no
// insert.
func TestTableInsertQueuesRows(t *testing.T) {
	ctx := context.Background()
	a := &countingAdapter{Adapter: sqliteAdapter(t)}
	table := migrations.NewTable("ntable", nil, a)
	row := migrations.Row{"column1": "value1", "column2": "value2"}
	table.Insert(row)
	if got := table.Data(); len(got) != 1 || len(got[0]) != 2 || got[0]["column1"] != "value1" || got[0]["column2"] != "value2" {
		t.Fatalf("Data() = %v", got)
	}
	if !table.HasPendingActions() {
		t.Fatal("no pending actions after Insert")
	}

	empty := migrations.NewTable("empty", nil, a)
	empty.AddColumn("column1", migrations.TypeString, migrations.Options{"null": true})
	if err := empty.Insert(migrations.Row{}).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if a.inserts != 0 || len(a.bulk) != 0 {
		t.Fatalf("an empty row ran %d inserts and %d bulk inserts", a.inserts, len(a.bulk))
	}

	table.AddColumn("column1", migrations.TypeString, nil).AddColumn("column2", migrations.TypeString, nil)
	if err := table.Save(ctx); err != nil {
		t.Fatal(err)
	}
	if got := table.Data(); len(got) != 0 {
		t.Fatalf("Data() after Save = %v, want none", got)
	}
	if table.HasPendingActions() {
		t.Fatal("pending actions after Save")
	}
}

// Ports: Migrations/Db/Table/TableTest::testInsertSaveData, Migrations/Db/Table/TableTest::testSaveAfterSaveData
//
// Rows of the same shape go to the database in one statement, and rows
// saved with SaveData are not inserted again by a later save of the table.
func TestTableSaveDataBulk(t *testing.T) {
	ctx := context.Background()
	t.Run("one statement", func(t *testing.T) {
		a := &countingAdapter{Adapter: sqliteAdapter(t)}
		data := []migrations.Row{{"column1": "value1"}, {"column1": "value2"}}
		more := []migrations.Row{{"column1": "value3"}, {"column1": "value4"}}
		err := migrations.NewTable("ntable", nil, a).
			AddColumn("column1", migrations.TypeString, nil).
			Insert(data...).Insert(more...).
			Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if a.inserts != 0 || len(a.bulk) != 1 || len(a.bulk[0]) != 4 {
			t.Fatalf("inserts = %d, bulk = %v; want one bulk insert of 4 rows", a.inserts, a.bulk)
		}
		for i, want := range []string{"value1", "value2", "value3", "value4"} {
			if a.bulk[0][i]["column1"] != want {
				t.Fatalf("bulk row %d = %v, want %s", i, a.bulk[0][i], want)
			}
		}
	})
	t.Run("save after SaveData", func(t *testing.T) {
		a := &countingAdapter{Adapter: sqliteAdapter(t)}
		table := migrations.NewTable("ntable", nil, a)
		mustSave(t, table.AddColumn("column1", migrations.TypeString, migrations.Options{"null": true}))
		if err := table.Insert(migrations.Row{"column1": "value1"}, migrations.Row{"column1": "value2"}).SaveData(ctx); err != nil {
			t.Fatal(err)
		}
		mustSave(t, table.ChangeColumn("column1", migrations.TypeString, migrations.Options{"null": false}))
		if a.inserts != 0 || len(a.bulk) != 1 || len(a.bulk[0]) != 2 {
			t.Fatalf("inserts = %d, bulk = %v; want one bulk insert of 2 rows", a.inserts, a.bulk)
		}
		wantColumn(t, fetchRows(t, a, "SELECT column1 FROM ntable ORDER BY id"), "column1", "value1", "value2")
	})
}

// A failed insert keeps the rows queued and reports the table, so the
// migration fails instead of silently losing seed data.
func TestTableSaveDataFailureKeepsRows(t *testing.T) {
	a := sqliteAdapter(t)
	table := migrations.NewTable("ntable", nil, a).AddColumn("column1", migrations.TypeString, nil)
	mustSave(t, table)
	table.Insert(migrations.Row{"missing": "value"})
	err := table.SaveData(context.Background())
	if err == nil || !strings.Contains(err.Error(), `"ntable"`) {
		t.Fatalf("SaveData = %v, want an error naming the table", err)
	}
	if len(table.Data()) != 1 {
		t.Fatalf("Data() after a failed insert = %v, want the row kept", table.Data())
	}
	if err := migrations.NewTable("ntable", nil, nil).Insert(migrations.Row{"a": 1}).SaveData(context.Background()); !errors.Is(err, migrations.ErrNoAdapter) {
		t.Fatalf("SaveData without an adapter = %v, want ErrNoAdapter", err)
	}
}
