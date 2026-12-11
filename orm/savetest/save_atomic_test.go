package savetest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// talesConnection returns the connection the seeded tales live on.
func talesConnection(t *testing.T, name string) *database.Connection {
	t.Helper()
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	return c.(*database.Connection)
}

// Ports: ORM/TableTest::testAtomicSave, ORM/TableTest::testAtomicSaveRollback, ORM/TableTest::testAtomicSaveRollbackOnFailure
// A Save runs in a transaction of its own: its listeners see it open, an
// error after the INSERT rolls the row back, and so does a save that
// returns false after its INSERT ran (a child that cannot be saved), so
// that a failed save never leaves half of what it wrote. Atomic(false)
// opens none, and what it wrote before the error stays.
func TestAtomicSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		conn := talesConnection(t, name)
		var inTransaction []bool
		fail := errors.New("listener failed")
		failing := false
		penmen.OnBeforeSave(func(ctx context.Context, _ *event.Event, _ *ormtest.Penman, _ bool) error {
			inTransaction = append(inTransaction, conn.InTransaction(ctx))
			return nil
		})
		penmen.OnAfterSave(func(context.Context, *event.Event, *ormtest.Penman, bool) error {
			if failing {
				return fail
			}
			return nil
		})
		count := func(n string) int {
			t.Helper()
			c, err := penmen.Find().Where(map[string]any{"name": n}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}

		if ok, err := penmen.Save(ctx, &ormtest.Penman{Name: "superuser"}); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if ok, err := penmen.Save(ctx, &ormtest.Penman{Name: "plain"}, orm.Atomic(false)); !ok || err != nil {
			t.Fatalf("non-atomic Save = %v, %v", ok, err)
		}
		if len(inTransaction) != 2 || !inTransaction[0] || inTransaction[1] {
			t.Errorf("in a transaction during beforeSave: %v, want [true false]", inTransaction)
		}

		failing = true
		p := &ormtest.Penman{Name: "rolled back"}
		if ok, err := penmen.Save(ctx, p); ok || !errors.Is(err, fail) {
			t.Fatalf("Save with a failing afterSave = %v, %v", ok, err)
		}
		if count("rolled back") != 0 || p.ID != 0 {
			t.Errorf("atomic: %d rows, id %d; want the insert rolled back", count("rolled back"), p.ID)
		}
		p = &ormtest.Penman{Name: "kept"}
		if ok, err := penmen.Save(ctx, p, orm.Atomic(false)); ok || !errors.Is(err, fail) {
			t.Fatalf("non-atomic Save with a failing afterSave = %v, %v", ok, err)
		}
		if count("kept") != 1 {
			t.Errorf("non-atomic: %d rows, want the insert kept", count("kept"))
		}
		failing = false

		// False after the INSERT: a child refused by its rules.
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		tales.Rules().Add(orm.RuleInvoker[ormtest.Tale]{Rule: func(_ context.Context, tale *ormtest.Tale) (bool, error) {
			return tale.Title != "refused", nil
		}})
		p = &ormtest.Penman{Name: "parent", Tales: []ormtest.Tale{{Title: "refused"}}}
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p); ok || err != nil {
			t.Fatalf("Save with a refused child = %v, %v", ok, err)
		}
		if count("parent") != 0 || p.ID != 0 {
			t.Errorf("%d rows, id %d; want the parent's insert rolled back", count("parent"), p.ID)
		}
	})
}

// Ports: ORM/TableTest::testAfterSaveCommitForNonAtomic, ORM/TableTest::testAfterSaveCommitWithNonAtomicAndTransactionRunning
// A non-atomic save still tells its afterSaveCommit listeners that it is
// over, once no caller's transaction is open: code waiting for committed
// data (a cache, a queue) must not miss the non-atomic saves. Inside a
// caller's transaction it does not, since nothing is committed yet; the
// listeners see atomic false in the options.
func TestAfterSaveCommitNonAtomic(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, _, name := ormtest.SeedTales(t, kind, dsn)
		conn := talesConnection(t, name)
		var afterSave, afterCommit int
		var atomic any
		penmen.OnAfterSave(func(_ context.Context, ev *event.Event, _ *ormtest.Penman, _ bool) error {
			afterSave++
			atomic = orm.OptionsOf(ev)["atomic"]
			return nil
		})
		penmen.OnAfterSaveCommit(func(context.Context, *event.Event, *ormtest.Penman, bool) error {
			afterCommit++
			return nil
		})
		p := &ormtest.Penman{Name: "superuser"}
		if ok, err := penmen.Save(ctx, p, orm.Atomic(false)); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if p.ID == 0 || afterSave != 1 || afterCommit != 1 || atomic != false {
			t.Errorf("id %d, afterSave %d, afterSaveCommit %d, atomic %v; want 1, 1, false", p.ID, afterSave, afterCommit, atomic)
		}

		err := conn.Transactional(ctx, func(ctx context.Context) error {
			ok, err := penmen.Save(ctx, &ormtest.Penman{Name: "in a transaction"}, orm.Atomic(false))
			if !ok && err == nil {
				err = errors.New("not saved")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if afterSave != 2 || afterCommit != 1 {
			t.Errorf("in a caller's transaction: afterSave %d, afterSaveCommit %d; want 2, 1", afterSave, afterCommit)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testSaveHasManyWithErrorsNonAtomic
// Without atomic, a hasMany child that breaks a rule does not stop the
// save: the author and the valid child are stored, and the refused child
// stays new with its error, so that only it needs correcting.
func TestSaveHasManyRuleErrorNonAtomic(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		tales.Rules().Add(orm.RuleInvoker[ormtest.Tale]{ErrorField: "title", Message: "This is an error",
			Rule: func(_ context.Context, tale *ormtest.Tale) (bool, error) {
				return tale.Title == "1", nil
			}})
		var commits int
		tales.OnAfterSaveCommit(func(context.Context, *event.Event, *ormtest.Tale, bool) error { commits++; return nil })
		p := &ormtest.Penman{Name: "Jose", Tales: []ormtest.Tale{{Title: "A title"}, {Title: "1"}}}
		p.SetDirty("tales", true)
		if ok, err := penmen.Save(ctx, p, orm.Atomic(false)); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if penmen.IsNew(p) {
			t.Error("author still new")
		}
		first, second := &p.Tales[0], &p.Tales[1]
		if !tales.IsNew(first) || first.ID != 0 || len(first.Errors()["title"]) == 0 {
			t.Errorf("first tale %+v, errors %v; want new with a title error", first, first.Errors())
		}
		if tales.IsNew(second) || second.ID != 5 || second.AuthorID == nil || *second.AuthorID != p.ID {
			t.Errorf("second tale %+v; want stored as row 5 of the author", second)
		}
		if commits != 0 {
			t.Errorf("the nested non-atomic save ran afterSaveCommit %d times, want 0", commits)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testSaveBelongsToManyWithValidationErrorInJointEntityNonAtomic
// Without atomic, a junction row refused by the junction table's rules
// does not stop the save: the post and both new tags are stored, the
// other link is written, and the refused tag holds its unsaved junction
// entity, so that the caller can see which link is missing.
func TestSaveJoinDataRuleFailureNonAtomic(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		db.Links.Rules().Add(orm.RuleInvoker[ormtest.JdLink]{Rule: func(_ context.Context, j *ormtest.JdLink) (bool, error) {
			return j.TagID > 4, nil
		}})
		post := &ormtest.JdPost{Title: "A Title", Body: "A body", Tags: []ormtest.JdTag{{Name: "Something New"}, {Name: "New one"}}}
		post.SetDirty("tags", true)
		if ok, err := db.Posts.Save(ctx, post, orm.Atomic(false)); !ok || err != nil {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if db.Posts.IsNew(post) || post.ID != 4 {
			t.Errorf("post %+v, want stored as row 4", post)
		}
		first, second := &post.Tags[0], &post.Tags[1]
		if db.Tags.IsNew(first) || first.ID != 4 || db.Tags.IsNew(second) || second.ID != 5 {
			t.Errorf("tags %d, %d; want stored as rows 4 and 5", first.ID, second.ID)
		}
		if first.JoinData == nil || !db.Links.IsNew(first.JoinData) {
			t.Errorf("first tag's _joinData %+v, want the refused, new junction entity", first.JoinData)
		}
		if j := second.JoinData; j == nil || db.Links.IsNew(j) || j.PostID != 4 || j.TagID != 5 {
			t.Errorf("second tag's _joinData %+v, want the stored link (4, 5)", j)
		}
		if rows := ormtest.JunctionRows(t, db, 4); len(rows) != 1 {
			t.Errorf("junction rows of post 4 %v, want only tag 5's", rows)
		}
	})
}
