package behaviortest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// sluggableFinder is sluggable with TestApp's SluggableBehavior's finder
// and method (sluggable itself is loaded twice by other tests, which its
// finder would forbid).
type sluggableFinder struct{ sluggable }

// FindNoSlug finds the rows whose author is unknown, standing in for
// "slug IS NULL".
func (s *sluggableFinder) FindNoSlug(q orm.AnyQuery, _ ...any) (orm.AnyQuery, error) {
	return q.Where(map[string]any{q.Table().Alias() + ".author_id IS": nil}), nil
}

// Slugify is a behavior method, not a finder.
func (s *sluggableFinder) Slugify(v string) string { return strings.ReplaceAll(v, " ", s.Replacement) }

// fooFinder stands for TestApp's Test2Behavior: one finder, one method,
// and a Find method of another signature, which is no finder.
type fooFinder struct{}

func (fooFinder) FindFoo(q orm.AnyQuery, _ ...any) (orm.AnyQuery, error) { return q, nil }
func (fooFinder) FindBad(q orm.AnyQuery) orm.AnyQuery                    { return q }
func (fooFinder) DoSomething()                                           {}

// childrenFinder is a behavior with a "children" finder, as TreeBehavior
// and TestApp's DuplicateBehavior both have.
type childrenFinder struct{ name string }

func (*childrenFinder) FindChildren(q orm.AnyQuery, _ ...any) (orm.AnyQuery, error) { return q, nil }

// recordingFinder records the query and arguments its finder gets.
type recordingFinder struct {
	calls int
	got   orm.AnyQuery
	args  []any
}

func (r *recordingFinder) FindNoSlug(q orm.AnyQuery, args ...any) (orm.AnyQuery, error) {
	r.calls++
	r.got, r.args = q, args
	return q, nil
}

// Ports: ORM/BehaviorTest::testImplementedFinders, ORM/BehaviorTest::testImplementedFindersAliased, ORM/BehaviorTest::testImplementedFindersDisabled
// A behavior's finders are its Find<Name> methods of the finder
// signature, found by convention so that writing the method is all it
// takes; configuration renames them or switches them off, which is how two
// behaviors with the same finder name live on one table.
func TestBehaviorImplementedFinders(t *testing.T) {
	if got := orm.ImplementedFinders(fooFinder{}); !maps.Equal(got, map[string]string{"foo": "FindFoo"}) {
		t.Fatalf("ImplementedFinders = %v, want foo: FindFoo (FindBad has another signature)", got)
	}
	// The result is a copy: changing it changes no later answer.
	orm.ImplementedFinders(fooFinder{})["bar"] = "FindBar"
	if got := orm.ImplementedFinders(fooFinder{}); len(got) != 1 {
		t.Fatalf("cached finders changed: %v", got)
	}

	aliased := registryTable()
	if err := aliased.Behaviors().Load("Test2", fooFinder{}, orm.BehaviorFinders(map[string]string{"aliased": "FindFoo"})); err != nil {
		t.Fatal(err)
	}
	if !aliased.Behaviors().HasFinder("aliased") || aliased.Behaviors().HasFinder("foo") {
		t.Fatal("an aliased finder is found by its alias only")
	}

	disabled := registryTable()
	if err := disabled.Behaviors().Load("Test2", fooFinder{}, orm.BehaviorFinders(map[string]string{})); err != nil {
		t.Fatal(err)
	}
	if disabled.Behaviors().HasFinder("foo") {
		t.Fatal("an empty finder map provides no finder")
	}
}

// Ports: ORM/BehaviorTest::testVerifyConfig, ORM/BehaviorTest::testVerifyConfigImplementedFindersOverridden, ORM/BehaviorTest::testVerifyImplementedFindersInvalid
// A configured finder must name a finder method the behavior has: a typo
// is caught when the behavior is loaded, not when a page first asks for
// the finder.
func TestBehaviorVerifyFinders(t *testing.T) {
	for _, opts := range [][]orm.BehaviorOption{nil, {orm.BehaviorFinders(map[string]string{"aliased": "FindFoo"})}} {
		if err := registryTable().Behaviors().Load("Test2", fooFinder{}, opts...); err != nil {
			t.Fatalf("Load(%d options) = %v", len(opts), err)
		}
	}
	for _, method := range []string{"FindNotDefined", "FindBad", "DoSomething"} {
		table := registryTable()
		err := table.Behaviors().Load("Test2", fooFinder{}, orm.BehaviorFinders(map[string]string{"aliased": method}))
		want := fmt.Sprintf("the method `%s` is not callable on `behaviortest.fooFinder`", method)
		if !errors.Is(err, orm.ErrFinderNotCallable) || !strings.Contains(err.Error(), want) {
			t.Fatalf("Load with %s = %v, want ErrFinderNotCallable %q", method, err, want)
		}
		if table.Behaviors().Has("Test2") {
			t.Fatal("a behavior with a bad finder configuration was loaded")
		}
	}
}

// Ports: ORM/BehaviorRegistryTest::testHasFinder
// Finder names are matched without regard to case, as PHP method names
// are; behavior methods and hooks are not finders.
func TestBehaviorRegistryHasFinder(t *testing.T) {
	table := registryTable()
	if err := table.Behaviors().Load("Sluggable", &sluggableFinder{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"noSlug", "noslug", "NOSLUG"} {
		if !table.Behaviors().HasFinder(name) {
			t.Errorf("HasFinder(%q) = false", name)
		}
	}
	for _, name := range []string{"slugify", "beforeFind", "nope"} {
		if table.Behaviors().HasFinder(name) {
			t.Errorf("HasFinder(%q) = true", name)
		}
	}
}

// Ports: ORM/BehaviorRegistryTest::testCallFinder, ORM/BehaviorRegistryTest::testCallFinderError, ORM/BehaviorRegistryTest::testUnloadBehaviorThenCallFinder, ORM/BehaviorRegistryTest::testUnload
// CallFinder reaches the behavior that provides the finder now: a behavior
// replaced with Set answers for its successor, and an unloaded one leaves
// neither finder nor listener behind.
func TestBehaviorRegistryCallFinder(t *testing.T) {
	table := registryTable()
	reg := table.Behaviors()
	if err := reg.Load("Sluggable", &sluggableFinder{}); err != nil {
		t.Fatal(err)
	}
	rec := &recordingFinder{}
	if err := reg.Set("Sluggable", rec); err != nil {
		t.Fatal(err)
	}
	q := table.Find().Any()
	got, err := reg.CallFinder("noSlug", q, "x", 2)
	if err != nil || got != q || rec.calls != 1 || rec.got != q || fmt.Sprint(rec.args) != "[x 2]" {
		t.Fatalf("CallFinder = %v, %v; calls %d, args %v", got, err, rec.calls, rec.args)
	}

	_, err = reg.CallFinder("nope", q)
	if !errors.Is(err, orm.ErrUnknownFinder) || !strings.Contains(err.Error(), "cannot call finder `nope`") {
		t.Fatalf("unknown finder: %v", err)
	}

	if err := reg.Set("Sluggable", &sluggableFinder{}); err != nil {
		t.Fatal(err)
	}
	if !reg.HasFinder("noSlug") {
		t.Fatal("no finder after Set")
	}
	if err := reg.Unload("Sluggable"); err != nil {
		t.Fatal(err)
	}
	if reg.HasFinder("noSlug") || reg.HasFinder("noslug") || len(reg.Loaded()) != 0 {
		t.Fatalf("after Unload: HasFinder %v, loaded %v", reg.HasFinder("noSlug"), reg.Loaded())
	}
	if n := len(table.EventManager().Listeners(orm.EventBeforeFind)); n != 0 {
		t.Fatalf("beforeFind listeners after Unload = %d, want 0", n)
	}
	_, err = reg.CallFinder("noSlug", q)
	want := "cannot call finder `noslug`, it does not belong to any attached behavior"
	if !errors.Is(err, orm.ErrUnknownFinder) || !strings.Contains(err.Error(), want) {
		t.Fatalf("finder of an unloaded behavior: %v", err)
	}
}

// Ports: ORM/BehaviorRegistryTest::testLoadDuplicateFinderError, ORM/BehaviorRegistryTest::testLoadDuplicateFinderAliasing
// Two behaviors cannot both answer one finder name, or which one runs
// would depend on load order; renaming the second one's finder resolves it.
func TestBehaviorDuplicateFinder(t *testing.T) {
	reg := registryTable().Behaviors()
	if err := reg.Load("Tree", &childrenFinder{name: "tree"}); err != nil {
		t.Fatal(err)
	}
	err := reg.Load("Duplicate", &childrenFinder{name: "duplicate"})
	want := "`*behaviortest.childrenFinder` contains duplicate finder `children` which is already provided by `Tree`"
	if !errors.Is(err, orm.ErrDuplicateFinder) || !strings.Contains(err.Error(), want) || reg.Has("Duplicate") {
		t.Fatalf("duplicate finder: %v (loaded %v)", err, reg.Loaded())
	}
	if err := reg.Set("Duplicate", &childrenFinder{}); !errors.Is(err, orm.ErrDuplicateFinder) {
		t.Fatalf("Set with a duplicate finder: %v", err)
	}
	err = reg.Load("Duplicate", &childrenFinder{name: "duplicate"}, orm.BehaviorFinders(map[string]string{"renamed": "FindChildren"}))
	if err != nil || !reg.HasFinder("renamed") {
		t.Fatalf("aliased duplicate: %v, HasFinder(renamed) %v", err, reg.HasFinder("renamed"))
	}
}

// Ports: ORM/TableTest::testCallBehaviorFinder, ORM/TableTest::testCallBehaviorAliasedFinder
// A query applies a behavior's finder by name, under its own name or the
// alias it was loaded with, and the finder's conditions filter the rows;
// an unknown finder is an error when the query runs, not a panic.
func TestQueryFindBehaviorFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tales, _ := ormtest.SeedTales(t, kind, dsn)
		tales.AddBehavior("Sluggable", &sluggableFinder{})
		rows, err := tales.Find().Find("noSlug").All(ctx)
		if err != nil || len(rows) != 1 || rows[0].Title != "Anonymous" {
			t.Fatalf("Find(noSlug) = %v, %v", rows, err)
		}
		if n, err := tales.Find().Find("all").Count(ctx); err != nil || n != 4 {
			t.Fatalf("Find(all) counts %d, %v", n, err)
		}

		special := ormtest.SeedTalesTable(t, tales)
		special.AddBehavior("Sluggable", &sluggableFinder{}, orm.BehaviorFinders(map[string]string{"special": "FindNoSlug"}))
		n, err := special.Find().Find("special").Count(ctx)
		if err != nil || n != 1 {
			t.Fatalf("Find(special) counts %d, %v", n, err)
		}

		_, err = special.Find().Find("noSlug").All(ctx)
		if !errors.Is(err, orm.ErrUnknownFinder) || !strings.Contains(err.Error(), "unknown finder method `noSlug` on `Tales`") {
			t.Fatalf("unknown finder: %v", err)
		}
		if _, err := special.Find().Find("nope").First(ctx); !errors.Is(err, orm.ErrUnknownFinder) {
			t.Fatalf("First with an unknown finder: %v", err)
		}
	})
}
