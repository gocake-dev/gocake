package savetest

import (
	"context"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A table's DELETE reads the table under its alias, as its SELECT does,
// so conditions written for a find ("Authors.id") delete the same rows;
// the alias is dropped from the SQL, since most databases take none in
// a DELETE (REV-137).
func TestDeleteAllTakesAliasedFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table, _ := ormtest.SeedAuthorsOn(t, kind, dsn)
		n, err := table.DeleteAll(ctx, map[string]any{"Authors.id <": 3})
		if err != nil || n != 2 {
			t.Fatalf("DeleteAll(Authors.id < 3) = %d, %v; want 2", n, err)
		}
		q, err := table.DeleteQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		res, err := q.Where(map[string]any{"Authors.id": 4}).Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n := ormtest.Affected(t, res); n != 1 {
			t.Errorf("DeleteQuery(Authors.id = 4) affected %d rows, want 1", n)
		}
		rows, _ := table.Find().All(ctx)
		if len(rows) != 1 || rows[0].ID != 3 {
			t.Errorf("rows left = %+v, want only id 3", rows)
		}
	})
}

// UpdateAll and DeleteAll are the short forms of the table's UPDATE and
// DELETE queries, so a condition on a date-time column binds a time.Time
// as the column's text, as a find does: the three match the same row
// (an untyped time.Time matched nothing on SQLite before, REV-137).
func TestWriteAllBindConditionsByColumnType(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, name := connectShifts(t, kind, dsn, "")
		shifts := orm.NewTable[Shift](orm.TableConfig{Alias: "Shifts", Connection: name})
		first := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
		second := first.Add(time.Hour)
		for _, at := range []time.Time{first, second} {
			if ok, err := shifts.Save(ctx, &Shift{StartsAt: at}); err != nil || !ok {
				t.Fatalf("Save = %v, %v", ok, err)
			}
		}
		if n, err := shifts.Find().Where(map[string]any{"starts_at": first}).Count(ctx); err != nil || n != 1 {
			t.Fatalf("find by starts_at = %d, %v; want 1", n, err)
		}
		moved := first.Add(24 * time.Hour)
		n, err := shifts.UpdateAll(ctx, map[string]any{"starts_at": moved}, map[string]any{"starts_at": first})
		if err != nil || n != 1 {
			t.Fatalf("UpdateAll where starts_at = %d, %v; want 1", n, err)
		}
		n, err = shifts.DeleteAll(ctx, map[string]any{"Shifts.starts_at": moved})
		if err != nil || n != 1 {
			t.Fatalf("DeleteAll where starts_at = %d, %v; want 1", n, err)
		}
		left, err := shifts.Find().All(ctx)
		if err != nil || len(left) != 1 || !left[0].StartsAt.Equal(second) {
			t.Errorf("left %+v, %v; want only the shift at %v", left, err, second)
		}
	})
}

// The values UpdateAll sets are written as Save writes them: a time in
// the connection's session zone, so a bulk update and a save of the same
// time store the same text.
func TestUpdateAllWritesTimesInTheSessionZone(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, name := connectShifts(t, kind, dsn, "+05:30")
		shifts := orm.NewTable[Shift](orm.TableConfig{Alias: "Shifts", Connection: name})
		start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		s := &Shift{StartsAt: start, Stamp: &start}
		if ok, err := shifts.Save(ctx, s); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
		if n, err := shifts.UpdateAll(ctx, map[string]any{"starts_at": at}, map[string]any{"id": s.ID}); err != nil || n != 1 {
			t.Fatalf("UpdateAll = %d, %v; want 1", n, err)
		}
		if text, _ := rawShift(t, conn, kind, s.ID); text != "2026-03-01 15:30:00" {
			t.Errorf("starts_at stored as %q, want the session zone's 2026-03-01 15:30:00", text)
		}
	})
}

// A typed condition on a date-time column binds its time in the
// connection's session zone, as Save writes it, so a find, an UpdateAll,
// a DeleteAll and the table's own INSERT match the row saved for the
// same instant whatever zone the condition's time is given in; without a
// configured zone the session zone is UTC (REV-143).
func TestTypedConditionsBindTimesInTheSessionZone(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		for _, zone := range []string{"+05:30", ""} {
			t.Run("zone"+zone, func(t *testing.T) {
				ctx := context.Background()
				conn, name := connectShifts(t, kind, dsn, zone)
				shifts := orm.NewTable[Shift](orm.TableConfig{Alias: "Shifts", Connection: name})
				at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
				elsewhere := at.In(time.FixedZone("", 2*3600))
				if ok, err := shifts.Save(ctx, &Shift{StartsAt: at}); err != nil || !ok {
					t.Fatalf("zone %q: Save = %v, %v", zone, ok, err)
				}
				for _, cond := range []time.Time{at, elsewhere} {
					if n, err := shifts.Find().Where(map[string]any{"Shifts.starts_at": cond}).Count(ctx); err != nil || n != 1 {
						t.Errorf("zone %q: find where starts_at = %v: %d, %v; want 1", zone, cond, n, err)
					}
				}
				moved := at.Add(24 * time.Hour)
				if n, err := shifts.UpdateAll(ctx, map[string]any{"starts_at": moved}, map[string]any{"starts_at": elsewhere}); err != nil || n != 1 {
					t.Errorf("zone %q: UpdateAll where starts_at = %d, %v; want 1", zone, n, err)
				}
				iq, err := shifts.InsertQuery(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := iq.Insert("starts_at").Values(map[string]any{"starts_at": moved.In(time.FixedZone("", -3*3600))}).Execute(ctx); err != nil {
					t.Fatal(err)
				}
				if n, err := shifts.DeleteAll(ctx, map[string]any{"starts_at": moved.In(time.FixedZone("", 9*3600))}); err != nil || n != 2 {
					t.Errorf("zone %q: DeleteAll where starts_at = %d, %v; want the updated and the inserted row", zone, n, err)
				}
				if _, err := conn.Execute(ctx, "DROP TABLE shifts"); err != nil {
					t.Fatal(err)
				}
			})
		}
	})
}
