package behaviortest

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// panicText runs f and returns what it panicked with, "" when it did not.
func panicText(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = fmt.Sprint(r)
		}
	}()
	f()
	return ""
}

// Ports: ORM/TableTest::testAddBehavior, ORM/TableTest::testAddBehaviorDuplicate
// AddBehavior is how a table's constructor sets itself up, so it chains
// and loads into the table's registry; loading the same behavior twice
// is harmless (a constructor shared by two code paths), while a second,
// different behavior under the same name is a set-up mistake that must
// not silently replace the first.
func TestTableAddBehavior(t *testing.T) {
	table := registryTable()
	s := &sluggable{Replacement: "value"}
	if got := table.AddBehavior("Sluggable", s); got != table {
		t.Fatalf("AddBehavior returned %p, want the table %p", got, table)
	}
	if got, ok := table.Behaviors().Get("Sluggable"); !ok || got != orm.Behavior(s) {
		t.Fatalf("Behaviors().Get(Sluggable) = %v, %v; want the added behavior", got, ok)
	}
	if got := table.AddBehavior("Sluggable", s); got != table {
		t.Errorf("adding the same behavior again returned %p, want the table", got)
	}
	msg := panicText(func() { table.AddBehavior("Sluggable", &sluggable{Replacement: "thing"}) })
	if !strings.Contains(msg, "the `Sluggable` alias has already been loaded") {
		t.Errorf("adding another behavior under Sluggable panicked with %q, want the already-loaded message", msg)
	}
	if got, _ := table.Behaviors().Get("Sluggable"); got != orm.Behavior(s) {
		t.Errorf("after the refused add, Get(Sluggable) = %v, want the first behavior", got)
	}
}

// Ports: ORM/TableTest::testAddBehaviorPlugin
// A plugin's behavior added by its plugin-qualified name is registered
// under its short name and keeps the settings it was built with, so the
// application refers to it the way CakePHP applications do.
func TestTableAddBehaviorPlugin(t *testing.T) {
	table := registryTable()
	p := &sluggable{Replacement: "key"}
	result := table.AddBehavior("TestPlugin.PersisterOne", p)
	if got := result.Behaviors().Loaded(); len(got) != 1 || got[0] != "PersisterOne" {
		t.Fatalf("Loaded() = %v, want [PersisterOne]", got)
	}
	got, ok := result.Behaviors().Get("PersisterOne")
	if !ok || got.(*sluggable).Replacement != "key" {
		t.Errorf("Get(PersisterOne) = %v, %v; want the plugin behavior with its settings", got, ok)
	}
}

// Ports: ORM/TableTest::testAddBehaviors
// Several behaviors are added by chaining AddBehavior (Table::addBehaviors
// takes them as one ordered array); each is registered and a configured
// one keeps its configuration, here Timestamp's events.
func TestTableAddBehaviors(t *testing.T) {
	table := orm.NewTable[Unstamped](orm.TableConfig{Table: "comments"})
	events := map[string][]orm.TimestampField{
		orm.EventBeforeSave: {{Column: "created", When: orm.New}, {Column: "updated", When: orm.Always}},
	}
	ts := &orm.TimestampBehavior{Events: events}
	if got := table.AddBehavior("Sluggable", &sluggable{}).AddBehavior("Timestamp", ts); got != table {
		t.Fatalf("chained AddBehavior returned %p, want the table", got)
	}
	if !table.Behaviors().Has("Sluggable") || !table.Behaviors().Has("Timestamp") {
		t.Fatalf("Loaded() = %v, want Sluggable and Timestamp", table.Behaviors().Loaded())
	}
	got, _ := table.Behaviors().Get("Timestamp")
	gotEvents := got.(*orm.TimestampBehavior).Events
	if fmt.Sprint(gotEvents) != fmt.Sprint(events) {
		t.Errorf("Timestamp events = %v, want %v", gotEvents, events)
	}
}

// Ports: ORM/TableTest::testBehaviorIntrospection, ORM/TableTest::testBehaviors
// Code that works on any table (a plugin, a scaffold) asks whether a
// behavior is there before relying on it, and reaches the registry
// itself to load or list behaviors.
func TestTableBehaviorIntrospection(t *testing.T) {
	table := orm.NewTable[Unstamped](orm.TableConfig{Table: "users"})
	table.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	if !table.HasBehavior("Timestamp") {
		t.Error("HasBehavior(Timestamp) = false on a loaded behavior")
	}
	if table.HasBehavior("Tree") {
		t.Error("HasBehavior(Tree) = true on an unloaded behavior")
	}
	r := table.Behaviors()
	if r == nil || table.Behaviors() != r {
		t.Errorf("Behaviors() = %p then %p, want the table's one registry", r, table.Behaviors())
	}
}

// Ports: ORM/TableTest::testGetBehavior, ORM/TableTest::testGetBehaviorThrowsExceptionForMissingBehavior
// GetBehavior is how a caller reaches a behavior's own methods (gocake
// mixes none into the table); asking for one that is not there is an
// error naming the behavior and the table, not a nil to trip over later.
func TestTableGetBehavior(t *testing.T) {
	table := orm.NewTable[Unstamped](orm.TableConfig{Table: "comments"})
	if table.HasBehavior("Sluggable") {
		t.Fatal("HasBehavior(Sluggable) = true before adding it")
	}
	_, err := table.GetBehavior("Sluggable")
	want := "orm: unknown behavior: the `Sluggable` behavior is not defined on `" + table.Alias() + "`"
	if !errors.Is(err, orm.ErrUnknownBehavior) || err.Error() != want {
		t.Errorf("GetBehavior(Sluggable) error = %v, want %q", err, want)
	}

	table.AddBehavior("Sluggable", &sluggable{})
	got, err := table.GetBehavior("Sluggable")
	reg, _ := table.Behaviors().Get("Sluggable")
	if err != nil || got != reg {
		t.Errorf("GetBehavior(Sluggable) = %v, %v; want the registry's behavior %v", got, err, reg)
	}
}

// Ports: ORM/TableTest::testRemoveBehavior
// RemoveBehavior unloads through the registry and chains like
// AddBehavior; the removed behavior stops hearing the table's events,
// and removing one that is not there is a set-up mistake.
func TestTableRemoveBehavior(t *testing.T) {
	table := registryTable()
	table.AddBehavior("Sluggable", &sluggable{})
	if got := table.RemoveBehavior("Sluggable"); got != table {
		t.Fatalf("RemoveBehavior returned %p, want the table", got)
	}
	if table.HasBehavior("Sluggable") {
		t.Error("HasBehavior(Sluggable) after RemoveBehavior = true")
	}
	if n := len(table.EventManager().Listeners(orm.EventBeforeFind)); n != 0 {
		t.Errorf("listeners after RemoveBehavior = %d, want 0", n)
	}
	msg := panicText(func() { table.RemoveBehavior("Sluggable") })
	if msg != "orm: unknown behavior: unknown object `Sluggable`" {
		t.Errorf("removing an unknown behavior panicked with %q", msg)
	}
}
