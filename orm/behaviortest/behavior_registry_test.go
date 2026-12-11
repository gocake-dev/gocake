package behaviortest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/orm"
)

// sluggable is a behavior with one hook, standing in for TestApp's
// SluggableBehavior; Replacement is its config.
type sluggable struct {
	Replacement string
	finds       int
}

func (s *sluggable) BeforeFind(context.Context, *event.Event, any, bool) error {
	s.finds++
	return nil
}

// sixHooks implements the hooks of TestApp's TestBehavior.
type sixHooks struct{}

func (sixHooks) BeforeFind(context.Context, *event.Event, any, bool) error         { return nil }
func (sixHooks) AfterSaveCommit(context.Context, *event.Event, any, bool) error    { return nil }
func (sixHooks) BuildRules(context.Context, *event.Event, any) error               { return nil }
func (sixHooks) BeforeRules(context.Context, *event.Event, any, string) error      { return nil }
func (sixHooks) AfterRules(context.Context, *event.Event, any, string, bool) error { return nil }
func (sixHooks) AfterDeleteCommit(context.Context, *event.Event, any) error        { return nil }

// tableKeeper keeps the table it is initialized with (Behavior::table()).
type tableKeeper struct {
	table orm.AnyTable
	err   error
}

func (k *tableKeeper) InitializeBehavior(table orm.AnyTable) error {
	k.table = table
	return k.err
}

func registryTable() *orm.Table[Unstamped] {
	return orm.NewTable[Unstamped](orm.TableConfig{Table: "articles"})
}

// Ports: ORM/BehaviorRegistryTest::testLoadBindEvents, ORM/BehaviorRegistryTest::testLoadEnabledFalse
// Loading a behavior subscribes its hooks to the table's manager, so the
// table's finds reach it; a disabled behavior is registered but hears
// nothing, which is how an application keeps one around switched off.
func TestBehaviorLoadBindsEvents(t *testing.T) {
	ctx := context.Background()
	table := registryTable()
	m := table.EventManager()
	if n := len(m.Listeners(orm.EventBeforeFind)); n != 0 {
		t.Fatalf("listeners before loading = %d, want 0", n)
	}
	s := &sluggable{}
	if err := table.Behaviors().Load("Sluggable", s); err != nil {
		t.Fatal(err)
	}
	ls := m.Listeners(orm.EventBeforeFind)
	if len(ls) != 1 {
		t.Fatalf("listeners after loading = %d, want 1", len(ls))
	}
	if err := ls[0].HandleEvent(ctx, event.New(orm.EventBeforeFind, table, nil)); err != nil {
		t.Fatal(err)
	}
	if s.finds != 1 {
		t.Errorf("the listener calls the behavior's BeforeFind: finds = %d, want 1", s.finds)
	}

	table = registryTable()
	off := &sluggable{}
	if err := table.Behaviors().Load("Sluggable", off, orm.BehaviorDisabled()); err != nil {
		t.Fatal(err)
	}
	if n := len(table.EventManager().Listeners(orm.EventBeforeFind)); n != 0 {
		t.Errorf("a disabled behavior attaches %d listeners, want 0", n)
	}
	if got, ok := table.Behaviors().Get("Sluggable"); !ok || got != orm.Behavior(off) {
		t.Errorf("a disabled behavior is still registered: Get = %v, %v", got, ok)
	}
}

// Ports: ORM/BehaviorRegistryTest::testLoad, ORM/BehaviorRegistryTest::testLoadPlugin
// A plugin's behavior is registered under its short name, keeps the
// settings it was built with, and can be loaded again after an unload;
// loading another value under a taken name is refused rather than
// silently replacing the first.
func TestBehaviorLoad(t *testing.T) {
	r := registryTable().Behaviors()
	s := &sluggable{Replacement: "-"}
	if err := r.Load("Sluggable", s); err != nil {
		t.Fatal(err)
	}
	got, ok := r.Get("Sluggable")
	if !ok || got.(*sluggable).Replacement != "-" {
		t.Fatalf("Get(Sluggable) = %v, %v; want the loaded behavior with its config", got, ok)
	}

	p := &sluggable{}
	if err := r.Load("TestPlugin.PersisterOne", p); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Get("PersisterOne"); !ok || got != orm.Behavior(p) {
		t.Fatalf("a plugin behavior is registered under its short name: Get = %v, %v", got, ok)
	}
	if err := r.Load("PersisterOne", p); err != nil {
		t.Errorf("loading the same behavior again: %v, want nil", err)
	}
	err := r.Load("PersisterOne", &sluggable{})
	if !errors.Is(err, orm.ErrBehaviorLoaded) {
		t.Errorf("loading another behavior under a taken name: %v, want ErrBehaviorLoaded", err)
	}
	if err := r.Unload("PersisterOne"); err != nil {
		t.Fatal(err)
	}
	p2 := &sluggable{Replacement: "bar"}
	if err := r.Load("TestPlugin.PersisterOne", p2); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Get("PersisterOne"); got != orm.Behavior(p2) {
		t.Errorf("after reloading, Get = %v, want the new behavior", got)
	}
}

// Ports: ORM/BehaviorRegistryTest::testSet
// Set puts a behavior built elsewhere under a name, replacing the one
// there: the old one stops hearing the table's events, the new one
// starts.
func TestBehaviorSet(t *testing.T) {
	table := registryTable()
	r := table.Behaviors()
	old := &sluggable{}
	if err := r.Load("Sluggable", old); err != nil {
		t.Fatal(err)
	}
	repl := &sluggable{Replacement: "_"}
	if err := r.Set("Sluggable", repl); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Get("Sluggable"); got.(*sluggable).Replacement != "_" {
		t.Errorf("Get(Sluggable) after Set = %+v, want the replacement", got)
	}
	if _, err := table.DispatchEvent(context.Background(), orm.EventBeforeFind, nil, table); err != nil {
		t.Fatal(err)
	}
	if old.finds != 0 || repl.finds != 1 {
		t.Errorf("finds: replaced %d (want 0), replacement %d (want 1)", old.finds, repl.finds)
	}
	if got := r.Loaded(); len(got) != 1 || got[0] != "Sluggable" {
		t.Errorf("Loaded() = %v, want [Sluggable]", got)
	}
}

// Ports: ORM/BehaviorRegistryTest::testUnloadUnknown, ORM/BehaviorRegistryTest::testUnloadBehaviorThenReload
// Unloading detaches the behavior's listeners so it stops changing the
// table's saves and finds; unloading a name nobody loaded is a mistake
// worth an error, not a silent no-op.
func TestBehaviorUnload(t *testing.T) {
	table := registryTable()
	r := table.Behaviors()
	err := r.Unload("Foo")
	if !errors.Is(err, orm.ErrUnknownBehavior) || err.Error() != "orm: unknown behavior: unknown object `Foo`" {
		t.Errorf("Unload(Foo) = %v, want ErrUnknownBehavior naming Foo", err)
	}

	if err := r.Load("Sluggable", &sluggable{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Unload("Sluggable"); err != nil {
		t.Fatal(err)
	}
	if got := r.Loaded(); len(got) != 0 {
		t.Errorf("Loaded() after Unload = %v, want none", got)
	}
	if n := len(table.EventManager().Listeners(orm.EventBeforeFind)); n != 0 {
		t.Errorf("listeners after Unload = %d, want 0", n)
	}
	if table.HasBehavior("Sluggable") {
		t.Error("HasBehavior after Unload = true")
	}
	if err := r.Load("Sluggable", &sluggable{}); err != nil {
		t.Fatal(err)
	}
	if got := r.Loaded(); len(got) != 1 || got[0] != "Sluggable" {
		t.Errorf("Loaded() after reloading = %v, want [Sluggable]", got)
	}
}

// Ports: ORM/BehaviorTest::testGetTable
// A behavior that queries its table (Tree, CounterCache) is handed the
// table it was loaded into; one that fails to initialize is not loaded.
func TestBehaviorInitializeGetsTable(t *testing.T) {
	table := registryTable()
	k := &tableKeeper{}
	if err := table.Behaviors().Load("Keeper", k); err != nil {
		t.Fatal(err)
	}
	if k.table != orm.AnyTable(table) {
		t.Errorf("InitializeBehavior got %v, want the table", k.table)
	}

	broken := &tableKeeper{err: errors.New("no tree columns")}
	err := table.Behaviors().Load("Broken", broken)
	if err == nil || err.Error() != "orm: initializing the Broken behavior: no tree columns" {
		t.Errorf("Load of a failing behavior = %v", err)
	}
	if table.HasBehavior("Broken") {
		t.Error("a behavior whose InitializeBehavior failed is registered")
	}
}

// Ports: ORM/BehaviorTest::testImplementedEvents, ORM/BehaviorTest::testImplementedEventsWithPriority
// A behavior hears exactly the events whose hooks it implements; with a
// priority it runs before (or after) the table's own callbacks, which is
// how a behavior that must see the data first (Translate) gets there.
func TestBehaviorImplementedEventsAndPriority(t *testing.T) {
	implemented := []string{orm.EventBeforeFind, orm.EventAfterSaveCommit, orm.EventBuildRules, orm.EventBeforeRules, orm.EventAfterRules, orm.EventAfterDeleteCommit}
	others := []string{orm.EventBeforeMarshal, orm.EventAfterMarshal, orm.EventBeforeSave, orm.EventAfterSave, orm.EventBeforeDelete, orm.EventAfterDelete, orm.EventBuildValidator}

	table := registryTable()
	table.AddBehavior("Test", sixHooks{})
	m := table.EventManager()
	for _, name := range implemented {
		if n := len(m.Listeners(name)); n != 1 {
			t.Errorf("%s: %d listeners, want 1", name, n)
		}
	}
	for _, name := range others {
		if n := len(m.Listeners(name)); n != 0 {
			t.Errorf("%s: %d listeners, want 0", name, n)
		}
	}

	// The table's own listener at the default priority; the behavior at 9
	// runs before it although it was attached later, at the default after.
	order := func(opts ...orm.BehaviorOption) []string {
		table := registryTable()
		var ran []string
		table.EventManager().On(orm.EventBeforeRules, event.Func(func(context.Context, *event.Event) error {
			ran = append(ran, "table")
			return nil
		}))
		table.AddBehavior("Test", orderRecorder{&ran}, opts...)
		if _, err := table.DispatchEvent(context.Background(), orm.EventBeforeRules, nil, table); err != nil {
			t.Fatal(err)
		}
		return ran
	}
	if got := order(orm.BehaviorPriority(9)); len(got) != 2 || got[0] != "behavior" {
		t.Errorf("priority 9: ran %v, want the behavior first", got)
	}
	if got := order(); len(got) != 2 || got[0] != "table" {
		t.Errorf("default priority: ran %v, want the table's listener first", got)
	}
}

type orderRecorder struct{ ran *[]string }

func (r orderRecorder) BeforeRules(context.Context, *event.Event, any, string) error {
	*r.ran = append(*r.ran, "behavior")
	return nil
}

// A value that cannot take part in its table (a TimestampBehavior by
// value has none of the pointer's hooks) is refused when loaded instead
// of doing nothing on every save.
func TestBehaviorLoadRefusesValueWithoutHooks(t *testing.T) {
	r := registryTable().Behaviors()
	for _, b := range []orm.Behavior{nil, orm.TimestampBehavior{}} {
		if err := r.Load("Timestamp", b); !errors.Is(err, orm.ErrBehaviorHooks) {
			t.Errorf("Load(%T) = %v, want ErrBehaviorHooks", b, err)
		}
	}
	if len(r.Loaded()) != 0 {
		t.Errorf("Loaded() = %v, want none", r.Loaded())
	}
}

// Ports: ORM/BehaviorRegistryTest::testSetTable
// The registry subscribes behaviors to the table's event manager as it is
// when they load, so a table given another manager (TableConfig.
// EventManager, SetEventManager) gets its later behaviors' hooks there.
func TestBehaviorRegistryUsesTablesManager(t *testing.T) {
	m := event.NewManager()
	table := orm.NewTable[Unstamped](orm.TableConfig{Table: "users", EventManager: m})
	table.AddBehavior("Sluggable", &sluggable{})
	if n := len(m.Listeners(orm.EventBeforeFind)); n != 1 {
		t.Errorf("configured manager: %d listeners, want 1", n)
	}
	m2 := event.NewManager()
	table.SetEventManager(m2)
	table.AddBehavior("Other", &sluggable{})
	if n := len(m2.Listeners(orm.EventBeforeFind)); n != 1 {
		t.Errorf("replaced manager: %d listeners, want 1", n)
	}
}
