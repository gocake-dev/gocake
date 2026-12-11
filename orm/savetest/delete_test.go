package savetest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/TableTest::testDelete, ORM/TableTest::testDeleteIsNew
// Deleting an entity removes its row and nothing else; a new entity has
// no row, so nothing is deleted and no query runs (there is no
// connection to run one on).
func TestDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := ormtest.SeedAuthors(t, kind, dsn)
		nate, err := table.Find().Where(map[string]any{"name": "nate"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if deleted, err := table.Delete(ctx, nate); err != nil || !deleted {
			t.Fatalf("Delete = %v, %v", deleted, err)
		}
		if got, _ := table.Find().Where(map[string]any{"name": "nate"}).First(ctx); got != nil {
			t.Errorf("the row is still there: %+v", got)
		}
		if rows, _ := table.Find().All(ctx); len(rows) != 3 {
			t.Errorf("%d rows left, want 3", len(rows))
		}
		// The row is gone, so a second delete finds nothing to delete.
		if deleted, err := table.Delete(ctx, nate); err != nil || deleted {
			t.Errorf("second Delete = %v, %v", deleted, err)
		}
		// PHP's testDeleteIsNew passes new Entity(['id' => 1, 'name' => 'mark'])
		// with setNew(true). Because gocake has no separate new flag (specs/orm.md),
		// a hand-built entity with its key set deletes that row.
		handBuilt := &ormtest.Author{ID: 1, Name: "mark"}
		if deleted, err := table.Delete(ctx, handBuilt); err != nil || !deleted {
			t.Errorf("Delete of hand-built keyed entity = %v, %v; want true", deleted, err)
		}
		if got, _ := table.Find().Where(map[string]any{"id": 1}).First(ctx); got != nil {
			t.Errorf("row 1 should be deleted: %+v", got)
		}
	})
	unconnected := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors", Connection: "no-such-connection"})
	if deleted, err := unconnected.Delete(context.Background(), &ormtest.Author{Name: "mark"}); deleted || err != nil {
		t.Errorf("Delete of a new entity = %v, %v", deleted, err)
	}
}

// Ports: ORM/RulesCheckerIntegrationTest::testDeleteRules
// A broken delete rule keeps the row, so an application can forbid
// deleting records that others still need.
func TestDeleteRules(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := ormtest.SeedAuthors(t, kind, dsn)
		table.Rules().AddDelete(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never})
		first, err := table.Find().FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if deleted, err := table.Delete(ctx, first); err != nil || deleted {
			t.Errorf("Delete = %v, %v; want false", deleted, err)
		}
		if rows, _ := table.Find().All(ctx); len(rows) != 4 {
			t.Errorf("%d rows left, want 4", len(rows))
		}
	})
}

// Ports: ORM/TableTest::testDeleteOrFail, ORM/TableTest::testDeleteOrFailGetEntity
// DeleteOrFail turns "nothing deleted" into an error a caller cannot
// overlook, and the error carries the entity concerned.
func TestDeleteOrFail(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := ormtest.SeedAuthors(t, kind, dsn)
		ghost := &ormtest.Author{ID: 999}
		err := table.DeleteOrFail(ctx, ghost)
		var failed *orm.PersistenceFailedError
		if !errors.As(err, &failed) || failed.Entity != ghost || failed.Operation != "delete" || err.Error() != "entity delete failure" {
			t.Errorf("DeleteOrFail = %v", err)
		}
		first, _ := table.Find().FirstOrFail(ctx)
		if err := table.DeleteOrFail(ctx, first); err != nil {
			t.Errorf("DeleteOrFail of a stored entity = %v", err)
		}
	})
}

// Ports: ORM/TableTest::testDeleteAll, ORM/TableTest::testDeleteAllFailure
// deleteAll removes every matching row in one statement and says how
// many; a statement the database refuses is an error, not a count.
func TestDeleteAll(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table, name := ormtest.SeedAuthorsOn(t, kind, dsn)
		n, err := table.DeleteAll(ctx, map[string]any{"id <": 4})
		if err != nil || n != 3 {
			t.Fatalf("DeleteAll = %d, %v; want 3", n, err)
		}
		rows, _ := table.Find().All(ctx)
		if len(rows) != 1 || rows[0].ID != 4 {
			t.Errorf("rows left = %+v", rows)
		}
		// The statement fails when it runs (testDeleteAllFailure's
		// execute): the table went after its schema was read.
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx, "DROP TABLE authors"); err != nil {
			t.Fatal(err)
		}
		var qerr *database.QueryError
		if _, err := table.DeleteAll(ctx, map[string]any{"id >": 4}); !errors.As(err, &qerr) {
			t.Errorf("DeleteAll on a dropped table = %v, want a query error", err)
		}
		// A missing table fails earlier, reading the schema for the
		// condition types, as Table::deleteQuery does.
		missing := orm.NewTable[ormtest.Author](orm.TableConfig{Table: "no_such_table", Connection: name})
		if _, err := missing.DeleteAll(ctx, map[string]any{"id >": 4}); err == nil {
			t.Error("DeleteAll on a missing table is no error")
		}
	})
}

// Ports: ORM/TableTest::testUpdateAll, ORM/TableTest::testUpdateAllFailure
// updateAll sets the fields on every matching row in one statement and
// says how many; the other rows keep their values, and a table the
// database does not have is an error, not a count.
func TestUpdateAll(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table, name := ormtest.SeedAuthorsOn(t, kind, dsn)
		n, err := table.UpdateAll(ctx, map[string]any{"name": "mark"}, map[string]any{"id <": 4})
		if err != nil || n != 3 {
			t.Fatalf("UpdateAll = %d, %v; want 3", n, err)
		}
		rows, _ := table.Find().OrderByAsc("id").All(ctx)
		var names []string
		for _, r := range rows {
			names = append(names, r.Name)
		}
		if want := []string{"mark", "mark", "mark", "garrett"}; !slices.Equal(names, want) {
			t.Errorf("names %v, want %v", names, want)
		}
		if _, err := table.UpdateAll(ctx, nil, nil); err == nil {
			t.Error("UpdateAll with no fields is no error")
		}
		missing := orm.NewTable[ormtest.Author](orm.TableConfig{Table: "no_such_table", Connection: name})
		if _, err := missing.UpdateAll(ctx, map[string]any{"name": "mark"}, nil); err == nil {
			t.Error("UpdateAll on a missing table is no error")
		}
	})
}
