package migrations_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// A default that SQLite reports as an expression and a Literal written by
// hand are the same type, so either kind of SQL in a seed row is evaluated
// by the database instead of being stored as text.
func TestInsertLiteralRowValueIsSQL(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, _ string) {
		a := insertAdapter(t, testdb.New(t, kind))
		err := migrations.NewTable("table1", nil, a).
			AddColumn("column1", migrations.TypeInteger, nil).
			Insert(migrations.Row{"column1": migrations.Literal("(2) + (3)")}).
			Save(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		wantColumn(t, table1Rows(t, a), "column1", "5")
	})
}

// One INSERT has one column list: rows with other columns given to
// BulkInsert must be refused, not inserted with their extra values dropped
// or NULL bound for columns they never named.
func TestBulkInsertRowsOfDifferentColumns(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, _ string) {
		ctx := context.Background()
		a := insertAdapter(t, testdb.New(t, kind))
		table := migrations.NewTable("table1", nil, a).
			AddColumn("column1", migrations.TypeString, migrations.Options{"null": true}).
			AddColumn("column2", migrations.TypeString, migrations.Options{"null": true})
		mustSave(t, table)
		def, err := migrations.NewTableDef("table1", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, rows := range [][]migrations.Row{
			{{"column1": "a"}, {"column2": "b"}},
			{{"column1": "a"}, {"column1": "b", "column2": "c"}},
			{{"column1": "a", "column2": "b"}, {"column1": "c"}},
		} {
			err := a.BulkInsert(ctx, def, rows)
			if !errors.Is(err, migrations.ErrRowColumns) {
				t.Errorf("BulkInsert(%v) = %v, want ErrRowColumns", rows, err)
			}
		}
		if rows := table1Rows(t, a); len(rows) != 0 {
			t.Fatalf("rows after refused bulk inserts = %v, want none", rows)
		}
	})
}

// Rows of different columns are inserted one at a time; when one fails,
// the rows already written leave the queue, so a migration that retries
// SaveData after fixing the cause does not seed them twice.
func TestSaveDataRetryDoesNotDuplicateRows(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	table := migrations.NewTable("ntable", nil, a).
		AddColumn("column1", migrations.TypeString, migrations.Options{"null": true}).
		AddColumn("column2", migrations.TypeString, migrations.Options{"null": true})
	mustSave(t, table)
	table.Insert(
		migrations.Row{"column1": "first"},
		migrations.Row{"column1": "second", "column2": "x"},
		migrations.Row{"missing": "value"},
		migrations.Row{"column2": "last"},
	)
	if err := table.SaveData(ctx); err == nil {
		t.Fatal("SaveData with an unknown column succeeded")
	}
	left := table.Data()
	if len(left) != 2 || left[0]["missing"] != "value" || left[1]["column2"] != "last" {
		t.Fatalf("Data() after the failure = %v, want the failed row and the one after it", left)
	}
	wantColumn(t, fetchRows(t, a, "SELECT column1 FROM ntable ORDER BY id"), "column1", "first", "second")
}

// A time is stored as the same instant whatever zone the migration built
// it in, and a fraction of a second is not cut off.
func TestInsertTimeIsUTCWithFraction(t *testing.T) {
	zone := time.FixedZone("UTC+2", 2*60*60)
	testdb.Run(t, func(t *testing.T, kind, _ string) {
		a := insertAdapter(t, testdb.New(t, kind))
		err := migrations.NewTable("table1", nil, a).
			AddColumn("column1", migrations.TypeString, nil).
			Insert(
				migrations.Row{"column1": time.Date(2024, 1, 2, 3, 4, 5, 250_000_000, zone)},
				migrations.Row{"column1": time.Date(2024, 1, 2, 3, 4, 5, 123_456_789, time.UTC)},
				migrations.Row{"column1": time.Date(2024, 1, 2, 3, 4, 5, 0, zone)},
			).
			Save(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		wantColumn(t, table1Rows(t, a), "column1",
			"2024-01-02 01:04:05.25", "2024-01-02 03:04:05.123456", "2024-01-02 01:04:05")
	})
}
