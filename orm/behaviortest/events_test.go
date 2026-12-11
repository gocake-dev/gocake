package behaviortest

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Member is a row of ev_members, CakePHP's users fixture.
type Member struct {
	orm.Entity
	ID       int
	Username string
	Password *string
}

// seedMembers creates ev_members with one row (id 1, "mariano"), next to
// seedTales's authors and tales, and returns its table and connection.
func seedMembers(t *testing.T, kind, dsn string, config orm.TableConfig) (*orm.Table[Member], *database.Connection) {
	t.Helper()
	_, _, name := ormtest.SeedTales(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE ev_members (id " + pk + ", username VARCHAR(50) NOT NULL, password VARCHAR(255) NULL)",
		"CREATE UNIQUE INDEX ev_members_username ON ev_members (username)",
		"INSERT INTO ev_members (username) VALUES ('mariano')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	config.Alias, config.Table, config.Connection = "Members", "ev_members", name
	return orm.NewTable[Member](config), conn
}

func countMembers(t *testing.T, members *orm.Table[Member]) int {
	t.Helper()
	rows, err := members.Find().All(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

// Ports: ORM/TableTest::testAfterSave, ORM/TableTest::testAfterSaveCommitWithTransactionRunning, ORM/TableTest::testAfterSaveCommitTriggeredOnlyForPrimaryTable
// afterSave runs inside the transaction and afterSaveCommit once it is
// committed, both while the entity is still dirty (a listener can see
// what changed). afterSaveCommit does not run when nothing was
// committed: inside a caller's transaction, or for a belongsTo target
// saved inside its source's transaction. Code that sends mail or clears a
// cache must not act on a save that can still be rolled back.
func TestAfterSaveAndAfterSaveCommit(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		members, conn := seedMembers(t, kind, dsn, orm.TableConfig{})
		m, err := members.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		m.Username = "newusername"
		m.SetDirty("username", true)
		var calls []string
		members.OnAfterSave(func(_ context.Context, ev *event.Event, e *Member, isNew bool) error {
			if e == m && (!e.IsDirty("username") || isNew || ev.Subject() != members) {
				t.Errorf("afterSave: entity %p (want %p), dirty %v, isNew %v, subject %T", e, m, e.IsDirty("username"), isNew, ev.Subject())
			}
			calls = append(calls, "afterSave")
			return nil
		})
		members.OnAfterSaveCommit(func(_ context.Context, _ *event.Event, e *Member, _ bool) error {
			if e != m || !e.IsDirty("username") {
				t.Errorf("afterSaveCommit: the entity should be the saved one, still dirty")
			}
			calls = append(calls, "afterSaveCommit")
			return nil
		})
		if ok, err := members.Save(ctx, m); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if !slices.Equal(calls, []string{"afterSave", "afterSaveCommit"}) {
			t.Errorf("calls = %v", calls)
		}

		// In a caller's transaction: no afterSaveCommit.
		calls = nil
		err = conn.Transactional(ctx, func(ctx context.Context) error {
			ok, err := members.Save(ctx, &Member{Username: "superuser"})
			if !ok && err == nil {
				err = errors.New("not saved")
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(calls, []string{"afterSave"}) {
			t.Errorf("calls in a transaction = %v", calls)
		}

		// Only the primary table's afterSaveCommit runs.
		penmen := orm.NewTable[ormtest.Penman](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: conn.ConfigName()})
		tales := orm.NewTable[ormtest.Tale](orm.TableConfig{Alias: "Tales", Connection: conn.ConfigName()})
		orm.AddBelongsTo(tales, "Authors", penmen, orm.BelongsToConfig{})
		var forTale, forAuthor bool
		tales.OnAfterSaveCommit(func(context.Context, *event.Event, *ormtest.Tale, bool) error { forTale = true; return nil })
		penmen.OnAfterSaveCommit(func(context.Context, *event.Event, *ormtest.Penman, bool) error { forAuthor = true; return nil })
		tale := &ormtest.Tale{Title: "A Title", Author: &ormtest.Penman{Name: "Jose"}}
		tale.SetDirty("author", true)
		if ok, err := tales.Save(ctx, tale); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if tale.ID == 0 || tale.Author.ID == 0 || !forTale || forAuthor {
			t.Errorf("tale %d, author %d, afterSaveCommit for the tale %v, for the author %v", tale.ID, tale.Author.ID, forTale, forAuthor)
		}
	})
}

// A save whose write fails runs neither afterSave nor afterSaveCommit, so
// listeners never act on a row that was not written.
func TestAfterSaveNotCalledWhenTheWriteFails(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		members, _ := seedMembers(t, kind, dsn, orm.TableConfig{})
		called := false
		members.OnAfterSave(func(context.Context, *event.Event, *Member, bool) error { called = true; return nil })
		members.OnAfterSaveCommit(func(context.Context, *event.Event, *Member, bool) error { called = true; return nil })
		if ok, err := members.Save(t.Context(), &Member{Username: "mariano"}); ok || err == nil {
			t.Fatalf("saving a duplicate username: %v, %v", ok, err)
		}
		if called {
			t.Error("an after-save listener ran for a failed write")
		}
	})
}

// Ports: ORM/TableTest::testBeforeSaveModifyData, ORM/TableTest::testBeforeSaveGetsCorrectPersistance, ORM/TableTest::testBeforeSaveStopEvent, ORM/TableTest::testBeforeSaveStopEventWithNoResult, ORM/TableTest::testBeforeSaveException
// beforeSave can change what is written, knows whether the entity is
// inserted (also for an entity built in code whose key exists), and can
// stop the save: with no result Save returns false; with the entity as
// result Save succeeds without writing; any other result is an error,
// as CakePHP asserts.
func TestBeforeSaveEvent(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		members, _ := seedMembers(t, kind, dsn, orm.TableConfig{})
		mode := "modify"
		var sawNew []bool
		members.OnBeforeSave(func(_ context.Context, ev *event.Event, e *Member, isNew bool) error {
			sawNew = append(sawNew, isNew)
			switch mode {
			case "modify":
				foo := "foo"
				e.Password = &foo
				e.SetDirty("password", true)
			case "stop with entity":
				ev.StopPropagation()
				ev.SetResult(e)
			case "stop":
				ev.StopPropagation()
			case "stop with int":
				ev.StopPropagation()
				ev.SetResult(1)
			}
			return nil
		})
		m := &Member{Username: "superuser"}
		if ok, err := members.Save(ctx, m); !ok || err != nil {
			t.Fatal(ok, err)
		}
		row, err := members.Get(ctx, m.ID)
		if err != nil || row.Password == nil || *row.Password != "foo" {
			t.Fatalf("row = %+v, %v", row, err)
		}

		// An entity built with the key of an existing row is not new.
		mode = ""
		sawNew = nil
		if ok, err := members.Save(ctx, &Member{ID: m.ID, Username: "baggins"}); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if !slices.Equal(sawNew, []bool{false}) {
			t.Errorf("isNew = %v, want [false]", sawNew)
		}

		mode = "stop with entity"
		stopped := &Member{Username: "stopped"}
		if ok, err := members.Save(ctx, stopped); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if stopped.ID != 0 || countMembers(t, members) != 2 {
			t.Errorf("a save stopped with the entity as result wrote: id %d, %d rows", stopped.ID, countMembers(t, members))
		}

		mode = "stop"
		if ok, err := members.Save(ctx, &Member{Username: "stopped"}); ok || err != nil {
			t.Errorf("a save stopped without result: %v, %v", ok, err)
		}

		mode = "stop with int"
		ok, err := members.Save(ctx, &Member{Username: "stopped"})
		if ok || err == nil || !strings.Contains(err.Error(), "must be false or *behaviortest.Member, got int") {
			t.Errorf("a save stopped with an int result: %v, %v", ok, err)
		}
		if countMembers(t, members) != 2 {
			t.Error("a stopped save wrote a row")
		}
	})
}

// Ports: ORM/TableTest::testDeleteCallbacks, ORM/TableTest::testDeleteBeforeDeleteAbort, ORM/TableTest::testDeleteBeforeDeleteReturnResult, ORM/TableTest::testAfterDeleteCommitTriggeredOnlyForPrimaryTable
// Delete dispatches beforeDelete, afterDelete and afterDeleteCommit with
// the entity and the options (CheckRules(false) leaves the rules and
// their events out), through the manager the table was given. Stopping beforeDelete ends the delete with the event's result
// as a bool, deleting nothing. afterDeleteCommit runs for the table that
// was asked to delete, not for rows its cascades delete inside its
// transaction.
func TestDeleteEvents(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		manager := event.NewManager()
		list := event.NewList()
		manager.SetEventList(list)
		members, conn := seedMembers(t, kind, dsn, orm.TableConfig{EventManager: manager})
		if members.EventManager() != manager {
			t.Fatal("the table should use the manager it was given")
		}
		m, err := members.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		// Model.initialize and Model.beforeFind came before.
		list.Flush()
		if ok, err := members.Delete(ctx, m, orm.CheckRules(false)); !ok || err != nil {
			t.Fatal(ok, err)
		}
		var names []string
		wantOptions := orm.Options{"atomic": true, "checkRules": false, "_primary": true}
		for _, ev := range list.Events() {
			names = append(names, ev.Name())
			if ev.Data("entity") != m || ev.Subject() != members {
				t.Errorf("%s: entity %v, subject %T", ev.Name(), ev.Data("entity"), ev.Subject())
			}
			if o := orm.OptionsOf(ev); !maps.Equal(o, wantOptions) {
				t.Errorf("%s: options %v, want %v", ev.Name(), o, wantOptions)
			}
		}
		want := []string{orm.EventBeforeDelete, orm.EventAfterDelete, orm.EventAfterDeleteCommit}
		if !slices.Equal(names, want) {
			t.Errorf("events = %v, want %v", names, want)
		}

		// Stopped beforeDelete: its result decides, nothing is deleted.
		m2 := &Member{Username: "mark"}
		if ok, err := members.Save(ctx, m2); !ok || err != nil {
			t.Fatal(ok, err)
		}
		var result any
		members.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *Member) error {
			ev.StopPropagation()
			ev.SetResult(result)
			return nil
		})
		afterDelete := false
		members.OnAfterDelete(func(context.Context, *event.Event, *Member) error { afterDelete = true; return nil })
		if ok, err := members.Delete(ctx, m2); ok || err != nil {
			t.Errorf("stopped without result: %v, %v", ok, err)
		}
		result = true
		if ok, err := members.Delete(ctx, m2); !ok || err != nil {
			t.Errorf("stopped with a true result: %v, %v", ok, err)
		}
		if afterDelete || countMembers(t, members) != 1 {
			t.Errorf("a stopped delete deleted (afterDelete %v, %d rows)", afterDelete, countMembers(t, members))
		}

		penmen := orm.NewTable[ormtest.Penman](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: conn.ConfigName()})
		tales := orm.NewTable[ormtest.Tale](orm.TableConfig{Alias: "Tales", Connection: conn.ConfigName()})
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
		var forAuthor, forTale, taleDeleted bool
		penmen.OnAfterDeleteCommit(func(context.Context, *event.Event, *ormtest.Penman) error { forAuthor = true; return nil })
		tales.OnAfterDelete(func(context.Context, *event.Event, *ormtest.Tale) error { taleDeleted = true; return nil })
		tales.OnAfterDeleteCommit(func(context.Context, *event.Event, *ormtest.Tale) error { forTale = true; return nil })
		author, err := penmen.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := penmen.Delete(ctx, author); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if !forAuthor || forTale || !taleDeleted {
			t.Errorf("afterDeleteCommit for the author %v, for its tales %v; tales deleted with callbacks %v", forAuthor, forTale, taleDeleted)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testUseBeforeRules, ORM/RulesCheckerIntegrationTest::testUseAfterRules
// beforeRules can decide instead of the rules, and afterRules sees their
// result and can overturn it; both learn the operation. A table can thus
// let an import skip a rule, or relax one in a special case.
func TestRulesEvents(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		members, _ := seedMembers(t, kind, dsn, orm.TableConfig{})
		members.Rules().Add(orm.RuleInvoker[Member]{
			Rule:       func(context.Context, *Member) (bool, error) { return false, nil },
			ErrorField: "username",
			Message:    "Nope",
		})
		if ok, err := members.Save(ctx, &Member{Username: "refused"}); ok || err != nil {
			t.Fatalf("the failing rule should refuse the save: %v, %v", ok, err)
		}

		members.OnBeforeRules(func(_ context.Context, ev *event.Event, _ *Member, operation string) error {
			if operation != orm.RulesCreate {
				t.Errorf("operation = %q", operation)
			}
			ev.StopPropagation()
			ev.SetResult(true)
			return nil
		})
		if ok, err := members.Save(ctx, &Member{Username: "first"}); !ok || err != nil {
			t.Errorf("beforeRules returning true: %v, %v", ok, err)
		}

		members.EventManager().OffEvent(orm.EventBeforeRules)
		var sawResult []bool
		members.OnAfterRules(func(_ context.Context, ev *event.Event, _ *Member, operation string, result bool) error {
			if operation != orm.RulesCreate {
				t.Errorf("operation = %q", operation)
			}
			sawResult = append(sawResult, result)
			ev.StopPropagation()
			ev.SetResult(true)
			return nil
		})
		if ok, err := members.Save(ctx, &Member{Username: "second"}); !ok || err != nil {
			t.Errorf("afterRules overturning the result: %v, %v", ok, err)
		}
		if !slices.Equal(sawResult, []bool{false}) {
			t.Errorf("afterRules saw %v, want [false]", sawResult)
		}
		if countMembers(t, members) != 3 {
			t.Errorf("%d rows, want 3", countMembers(t, members))
		}
	})
}

// recorder is a behavior implementing every hook.
type recorder struct{ calls *[]string }

func (r recorder) rec(s string) error { *r.calls = append(*r.calls, s); return nil }
func (r recorder) BeforeRules(_ context.Context, _ *event.Event, _ any, op string) error {
	return r.rec("beforeRules " + op)
}
func (r recorder) AfterRules(_ context.Context, _ *event.Event, _ any, op string, result bool) error {
	if !result {
		return errors.New("rules failed")
	}
	return r.rec("afterRules " + op)
}
func (r recorder) BeforeSave(context.Context, *event.Event, any, bool) error {
	return r.rec("beforeSave")
}
func (r recorder) AfterSave(context.Context, *event.Event, any, bool) error {
	return r.rec("afterSave")
}
func (r recorder) AfterSaveCommit(context.Context, *event.Event, any, bool) error {
	return r.rec("afterSaveCommit")
}
func (r recorder) BeforeDelete(context.Context, *event.Event, any) error {
	return r.rec("beforeDelete")
}
func (r recorder) AfterDelete(context.Context, *event.Event, any) error { return r.rec("afterDelete") }
func (r recorder) AfterDeleteCommit(context.Context, *event.Event, any) error {
	return r.rec("afterDeleteCommit")
}

// subscribing is a behavior that chooses its own bindings, at a priority
// that runs it before the table's callbacks.
type subscribing struct{ calls *[]string }

func (s subscribing) ImplementedEvents() []event.Binding {
	return []event.Binding{event.Bind(orm.EventBeforeSave, event.Func(func(context.Context, *event.Event) error {
		*s.calls = append(*s.calls, "subscriber beforeSave")
		return errors.New("refused")
	}), event.Priority(1))}
}

// A behavior takes part in every table event through the hooks it
// implements, or through its own bindings when it is an event.Subscriber;
// an error from it names the behavior.
func TestBehaviorHooks(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		members, _ := seedMembers(t, kind, dsn, orm.TableConfig{})
		var calls []string
		members.AddBehavior("Recorder", recorder{&calls})
		m := &Member{Username: "superuser"}
		if ok, err := members.Save(ctx, m); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if ok, err := members.Delete(ctx, m); !ok || err != nil {
			t.Fatal(ok, err)
		}
		want := []string{"beforeRules create", "afterRules create", "beforeSave", "afterSave", "afterSaveCommit",
			"beforeRules delete", "afterRules delete", "beforeDelete", "afterDelete", "afterDeleteCommit"}
		if !slices.Equal(calls, want) {
			t.Errorf("calls = %v\nwant %v", calls, want)
		}

		calls = nil
		members.AddBehavior("Guard", subscribing{&calls})
		_, err := members.Save(ctx, &Member{Username: "other"})
		if err == nil || err.Error() != "Guard behavior: refused" {
			t.Errorf("err = %v", err)
		}
		if !slices.Equal(calls, []string{"beforeRules create", "afterRules create", "subscriber beforeSave"}) {
			t.Errorf("calls = %v", calls)
		}
	})
}
