package savetest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// firstAuthors reads the first n authors by id.
func firstAuthors(t *testing.T, table *orm.Table[ormtest.Author], n int) []*ormtest.Author {
	t.Helper()
	rows, err := table.Find().OrderByAsc("id").Limit(n).All(context.Background())
	if err != nil || len(rows) != n {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	entities := make([]*ormtest.Author, n)
	for i := range rows {
		entities[i] = &rows[i]
	}
	return entities
}

// Ports: ORM/TableTest::testDeleteMany, ORM/TableTest::testDeleteManyOrFail
// DeleteMany removes a list of rows together, and afterDeleteCommit hears
// of each entity only once all are gone, so a listener never acts on a
// delete that could still be undone.
func TestDeleteMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		var committed []string
		var left []int
		authors.OnAfterDeleteCommit(func(_ context.Context, _ *event.Event, a *ormtest.Author) error {
			committed = append(committed, a.Name)
			left = append(left, countAuthors(t, authors))
			return nil
		})
		entities := firstAuthors(t, authors, 2)
		if ok, err := authors.DeleteMany(ctx, entities); !ok || err != nil {
			t.Fatalf("DeleteMany = %v, %v", ok, err)
		}
		n, err := authors.Find().Where(map[string]any{"id IN": []int{entities[0].ID, entities[1].ID}}).Count(ctx)
		if err != nil || n != 0 {
			t.Errorf("%d deleted rows still there (%v)", n, err)
		}
		if len(committed) != 2 || committed[0] != "mariano" || committed[1] != "nate" || left[0] != 2 {
			t.Errorf("afterDeleteCommit ran for %v with %v rows left, want both with 2", committed, left)
		}

		rest := firstAuthors(t, authors, 2)
		if err := authors.DeleteManyOrFail(ctx, rest); err != nil {
			t.Fatal(err)
		}
		if n := countAuthors(t, authors); n != 0 || len(committed) != 4 {
			t.Errorf("%d rows left, %d commits; want 0 and 4", n, len(committed))
		}
	})
}

// DeleteMany stops at the first entity it cannot delete and undoes the
// deletes before it, so a list is removed whole or not at all;
// DeleteManyOrFail names that entity. With Atomic(false) there is no
// transaction, and the rows deleted before the failure stay deleted.
func TestDeleteManyFailure(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		authors.Rules().AddDelete(orm.RuleInvoker[ormtest.Author]{Rule: func(_ context.Context, a *ormtest.Author) (bool, error) {
			return a.Name != "larry", nil
		}})
		commits := 0
		authors.OnAfterDeleteCommit(func(context.Context, *event.Event, *ormtest.Author) error {
			commits++
			return nil
		})
		entities := firstAuthors(t, authors, 4)
		if ok, err := authors.DeleteMany(ctx, entities); ok || err != nil {
			t.Fatalf("DeleteMany = %v, %v; want false", ok, err)
		}
		if n := countAuthors(t, authors); n != 4 || commits != 0 {
			t.Errorf("%d rows, %d commits; want 4 and 0", n, commits)
		}

		err := authors.DeleteManyOrFail(ctx, entities)
		var failed *orm.PersistenceFailedError
		if !errors.As(err, &failed) || failed.Entity != entities[2] || failed.Operation != "deleteMany" {
			t.Fatalf("DeleteManyOrFail = %v", err)
		}
		// The broken rule left its error on the entity, and the message
		// lists it.
		if !strings.HasPrefix(err.Error(), `entity deleteMany failure: found the following errors (_rule.0: "invalid"`) {
			t.Errorf("message = %q", err.Error())
		}

		// A new entity has no row: it fails as Delete's does.
		fresh := []*ormtest.Author{entities[0], {Name: "new"}}
		if ok, err := authors.DeleteMany(ctx, fresh); ok || err != nil || countAuthors(t, authors) != 4 {
			t.Errorf("DeleteMany with a new entity = %v, %v", ok, err)
		}

		if ok, err := authors.DeleteMany(ctx, entities, orm.Atomic(false)); ok || err != nil {
			t.Fatalf("non-atomic DeleteMany = %v, %v; want false", ok, err)
		}
		if n := countAuthors(t, authors); n != 2 || commits != 0 {
			t.Errorf("%d rows, %d commits; want 2 and 0", n, commits)
		}

		if _, err := authors.DeleteMany(ctx, []*ormtest.Author{entities[3], nil}); err == nil || countAuthors(t, authors) != 2 {
			t.Errorf("a nil entity: %v", err)
		}
	})
}

// Deleting a list inside a caller's transaction leaves the commit, and
// the afterDeleteCommit listeners, to the caller: Model.afterDeleteCommit
// waits for a commit that is not DeleteMany's to make.
func TestDeleteManyInTransaction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		commits := 0
		authors.OnAfterDeleteCommit(func(context.Context, *event.Event, *ormtest.Author) error {
			commits++
			return nil
		})
		conn, err := authors.Connection()
		if err != nil {
			t.Fatal(err)
		}
		entities := firstAuthors(t, authors, 2)
		err = conn.Transactional(ctx, func(ctx context.Context) error {
			ok, err := authors.DeleteMany(ctx, entities)
			if !ok && err == nil {
				err = errors.New("DeleteMany returned false")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if n := countAuthors(t, authors); n != 2 || commits != 0 {
			t.Errorf("%d rows, %d commits; want 2 and 0", n, commits)
		}
	})
}

// A list that fails inside a caller's transaction does not make the
// caller's commit fail, as CakePHP's _deleteMany returns the failed
// entity rather than false: without save points the deletes before the
// failed entity stay in the caller's transaction and are committed with
// it; with save points the list runs in one and is rolled back whole,
// while the caller's own writes are committed.
func TestDeleteManyFailureInTransaction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)
		authors.Rules().AddDelete(orm.RuleInvoker[ormtest.Author]{Rule: func(_ context.Context, a *ormtest.Author) (bool, error) {
			return a.Name != "larry", nil
		}})
		conn, err := authors.Connection()
		if err != nil {
			t.Fatal(err)
		}
		entities := firstAuthors(t, authors, 3)
		// list deletes entities in the caller's transaction, which also
		// deletes the fourth author, and returns DeleteMany's result.
		list := func() bool {
			var ok bool
			err := conn.Transactional(ctx, func(ctx context.Context) error {
				var err error
				if ok, err = authors.DeleteMany(ctx, entities); err != nil {
					return err
				}
				_, err = authors.DeleteAll(ctx, map[string]any{"name": "garrett"})
				return err
			})
			if err != nil {
				t.Fatalf("the caller's transaction: %v", err)
			}
			return ok
		}

		conn.EnableSavePoints(true)
		defer conn.EnableSavePoints(false)
		if list() {
			t.Fatal("DeleteMany with a broken rule = true")
		}
		if n := countAuthors(t, authors); n != 3 {
			t.Errorf("save points: %d rows, want 3 (the list rolled back, garrett deleted)", n)
		}

		conn.EnableSavePoints(false)
		if list() {
			t.Fatal("DeleteMany with a broken rule = true")
		}
		// mariano and nate were deleted before larry failed.
		if n := countAuthors(t, authors); n != 1 {
			t.Errorf("no save points: %d rows, want 1 (larry)", n)
		}
	})
}
