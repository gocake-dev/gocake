package behaviortest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// globalManager gives the test a global event manager of its own and
// puts the previous one back afterwards.
func globalManager(t *testing.T) *event.Manager {
	t.Helper()
	old := event.Instance()
	t.Cleanup(func() { event.SetInstance(old) })
	return event.SetInstance(event.NewManager())
}

// someEventsTable defines some of the callback methods, as CakePHP's
// ImplementedEventsTable.
type someEventsTable struct{ *orm.Table[Member] }

func (someEventsTable) BuildValidator(context.Context, *event.Event, *validation.Validator, string) error {
	return nil
}
func (someEventsTable) BeforeMarshal(context.Context, *event.Event, map[string]any, *orm.MarshalEventOptions) error {
	return nil
}
func (someEventsTable) BeforeFind(context.Context, *event.Event, any, bool) error         { return nil }
func (someEventsTable) BeforeSave(context.Context, *event.Event, any, bool) error         { return nil }
func (someEventsTable) AfterSave(context.Context, *event.Event, any, bool) error          { return nil }
func (someEventsTable) BeforeDelete(context.Context, *event.Event, any) error             { return nil }
func (someEventsTable) AfterDelete(context.Context, *event.Event, any) error              { return nil }
func (someEventsTable) AfterRules(context.Context, *event.Event, any, string, bool) error { return nil }

// allEventsTable defines every callback method, as CakePHP's
// TableEventsTrait.
type allEventsTable struct{ someEventsTable }

func (allEventsTable) AfterMarshal(context.Context, *event.Event, any, map[string]any) error {
	return nil
}
func (allEventsTable) AfterSaveCommit(context.Context, *event.Event, any, bool) error { return nil }
func (allEventsTable) AfterDeleteCommit(context.Context, *event.Event, any) error     { return nil }
func (allEventsTable) BeforeRules(context.Context, *event.Event, any, string) error   { return nil }

func bindingNames(s event.Subscriber) []string {
	var names []string
	for _, b := range s.ImplementedEvents() {
		names = append(names, b.Name())
	}
	return names
}

// Ports: ORM/TableImplementedEventsTest::testImplementedEvents, ORM/TableImplementedEventsTest::testImplementedEventsWithTableEventsTrait
// The callback methods an application's table defines become listeners
// of their events, and only those: a table that defines beforeSave but
// not afterSaveCommit must not be called for the commit.
func TestTableImplementedEvents(t *testing.T) {
	some := someEventsTable{orm.NewTable[Member](orm.TableConfig{Alias: "Members"})}
	want := []string{
		orm.EventBeforeMarshal, orm.EventBuildValidator, orm.EventBeforeFind, orm.EventBeforeSave,
		orm.EventAfterSave, orm.EventBeforeDelete, orm.EventAfterDelete, orm.EventAfterRules,
	}
	if got := bindingNames(orm.Hooks(some)); !slices.Equal(got, want) {
		t.Errorf("events = %v\nwant %v", got, want)
	}
	all := allEventsTable{some}
	want = []string{
		orm.EventBeforeMarshal, orm.EventAfterMarshal, orm.EventBuildValidator, orm.EventBeforeFind,
		orm.EventBeforeSave, orm.EventAfterSave, orm.EventAfterSaveCommit, orm.EventBeforeDelete,
		orm.EventAfterDelete, orm.EventAfterDeleteCommit, orm.EventBeforeRules, orm.EventAfterRules,
	}
	if got := bindingNames(orm.Hooks(all)); !slices.Equal(got, want) {
		t.Errorf("events = %v\nwant %v", got, want)
	}
}

// findRecorder is a table type whose BeforeFind method limits every
// query, subscribed with Hooks.
type findRecorder struct {
	*orm.Table[ormtest.Tale]
	calls int
}

func (r *findRecorder) BeforeFind(_ context.Context, _ *event.Event, query any, primary bool) error {
	r.calls++
	if q, ok := query.(*orm.Query[ormtest.Tale]); ok && primary {
		q.Limit(1)
	}
	return nil
}

// Ports: ORM/TableTest::testFindBeforeFindEventMutateQuery, ORM/TableTest::testFindBeforeFindEventOverrideReturn, ORM/Query/SelectQueryTest::testBeforeFindCalledOnce, ORM/Query/SelectQueryTest::testCountBeforeFind
// Model.beforeFind runs once per query before it reads anything, so a
// listener can narrow every find (a tenant's rows, a soft-delete flag),
// or answer the query itself (a cache) by giving it a result and
// stopping the event. A query a listener runs itself does not dispatch
// again, and Count ignores the limit a listener sets.
func TestBeforeFindEvent(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, tales, _ := ormtest.SeedTales(t, kind, dsn)
		r := &findRecorder{Table: tales}
		tales.EventManager().Subscribe(orm.Hooks(r))
		rows, err := tales.Find().All(ctx)
		if err != nil || len(rows) != 1 || r.calls != 1 {
			t.Fatalf("limited find: %d rows (want 1), %d calls, %v", len(rows), r.calls, err)
		}
		n, err := tales.Find().Count(ctx)
		if err != nil || n != 4 || r.calls != 2 {
			t.Fatalf("Count = %d (want 4, the limit ignored), %d calls, %v", n, r.calls, err)
		}

		// A listener running the query itself dispatches nothing more.
		calls := 0
		counted := orm.FindCallback[ormtest.Tale](func(ctx context.Context, _ *event.Event, q *orm.Query[ormtest.Tale], _ bool) error {
			calls++
			_, err := q.Count(ctx)
			return err
		})
		other := ormtest.SeedTalesTable(t, tales)
		other.OnBeforeFind(counted)
		if _, err := other.Find().All(ctx); err != nil || calls != 1 {
			t.Fatalf("calls = %d, want 1 (%v)", calls, err)
		}

		// A stopped event with a result: no query, formatters still run.
		answer := []ormtest.Tale{{Title: "One"}, {Title: "Two"}, {Title: "Three"}}
		cached := ormtest.SeedTalesTable(t, tales)
		cached.OnBeforeFind(func(_ context.Context, ev *event.Event, q *orm.Query[ormtest.Tale], _ bool) error {
			q.SetResult(answer)
			ev.StopPropagation()
			return nil
		})
		formatted := 0
		got, err := cached.Find().FormatResults(func(rows []ormtest.Tale, _ orm.AnyQuery) []ormtest.Tale { formatted++; return rows }, orm.FormatAppend).Limit(1).All(ctx)
		if err != nil || len(got) != 3 || got[0].Title != "One" || got[2].Title != "Three" || formatted != 1 {
			t.Fatalf("All = %v, %v (formatted %d times)", got, err, formatted)
		}
	})
}

// Ports: ORM/TableTest::testBuildValidatorEvent
// Model.buildValidator runs once per validator, when it is first used, so
// a behavior adds its rules to the validator once, not on every request.
// A listener's error is returned and the event comes again next time; a
// validator set anew is built anew.
func TestBuildValidatorEvent(t *testing.T) {
	global := globalManager(t)
	count := 0
	var fail error
	global.On(orm.EventBuildValidator, event.Func(func(_ context.Context, ev *event.Event) error {
		count++
		if ev.Data("name") != orm.DefaultValidator {
			t.Errorf("name = %v", ev.Data("name"))
		}
		return fail
	}))
	members := orm.NewTable[Member](orm.TableConfig{Alias: "Members"})
	ctx := t.Context()
	fail = errors.New("not now")
	if _, err := members.Validator(ctx, orm.DefaultValidator); !errors.Is(err, fail) || count != 1 {
		t.Fatalf("Validator = %v, count %d", err, count)
	}
	fail = nil
	v, err := members.Validator(ctx, orm.DefaultValidator)
	if err != nil || count != 2 {
		t.Fatalf("Validator = %v, count %d", err, count)
	}
	if again, err := members.Validator(ctx, orm.DefaultValidator); err != nil || again != v || count != 2 {
		t.Fatalf("Validator again = %v, count %d; the event should run once", err, count)
	}
	members.SetValidator(orm.DefaultValidator, validation.NewValidator())
	if _, err := members.Validator(ctx, orm.DefaultValidator); err != nil || count != 3 {
		t.Fatalf("a validator set anew: count %d (%v)", count, err)
	}
}

// A buildValidator listener that adds its rules and then fails must not
// leave those rules behind: the retry adds them again, and a duplicate
// rule name panics, so one transient error would turn every later
// validation on the table into a panic. The retry starts from the
// validator as it was before the failed dispatch, the same *Validator.
func TestBuildValidatorRetryStartsAfresh(t *testing.T) {
	members := orm.NewTable[Member](orm.TableConfig{Alias: "Members"})
	set := validation.NewValidator()
	set.MaxLength("username", 20)
	members.SetValidator(orm.DefaultValidator, set)
	fail := errors.New("not now")
	members.OnBuildValidator(func(_ context.Context, _ *event.Event, v *validation.Validator, _ string) error {
		v.MinLength("username", 3)
		v.NotEmptyString("password")
		return fail
	})
	ctx := t.Context()
	if _, err := members.Validator(ctx, orm.DefaultValidator); !errors.Is(err, fail) {
		t.Fatalf("Validator = %v, want the listener's error", err)
	}
	if set.Field("username").Has("minLength") || set.HasField("password") {
		t.Fatal("the failed buildValidator left its changes on the validator")
	}
	fail = nil
	v, err := members.Validator(ctx, orm.DefaultValidator)
	if err != nil {
		t.Fatal(err)
	}
	if v != set {
		t.Fatal("the retry returned another validator than the one set")
	}
	if names := v.Field("username").Names(); !slices.Equal(names, []string{"maxLength", "minLength"}) {
		t.Fatalf("username rules = %v", names)
	}
}

// The same for Model.buildRules: a listener that adds a rule and fails
// leaves nothing behind, so the next Save builds the rules again without
// panicking on its duplicate name, and the rule applies.
func TestBuildRulesRetryStartsAfresh(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddBelongsTo(tales, "Authors", penmen, orm.BelongsToConfig{})
		fail := errors.New("not now")
		tales.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[ormtest.Tale]) error {
			known := rules.ExistsIn([]string{"author_id"}, "Authors", "Nope")
			rules.Add(orm.RuleInvoker[ormtest.Tale]{Name: "authorKnown", ErrorField: "author_id", Message: "Nope", Rule: known.Rule})
			return fail
		})
		missing := 500
		if ok, err := tales.Save(ctx, &ormtest.Tale{Title: "First", AuthorID: &missing}); ok || !errors.Is(err, fail) {
			t.Fatalf("Save = %v, %v; want the listener's error", ok, err)
		}
		fail = nil
		tale := &ormtest.Tale{Title: "Second", AuthorID: &missing}
		if ok, err := tales.Save(ctx, tale); ok || err != nil {
			t.Fatalf("Save with a missing author = %v, %v; want false", ok, err)
		}
		if got := tale.FieldErrors("author_id"); len(got) != 1 {
			t.Fatalf("author_id errors = %v, want the rule's one message", got)
		}
	})
}

// Ports: ORM/TableTest::testInitializeEvent
// Every table made dispatches Model.initialize, so a global listener can
// set up tables it does not construct.
func TestInitializeEvent(t *testing.T) {
	global := globalManager(t)
	var made []any
	global.On(orm.EventInitialize, event.Func(func(_ context.Context, ev *event.Event) error {
		made = append(made, ev.Subject())
		return nil
	}))
	members := orm.NewTable[Member](orm.TableConfig{Alias: "Members"})
	if len(made) != 1 || made[0] != members {
		t.Fatalf("Model.initialize subjects = %v, want the table", made)
	}
}

// Ports: ORM/TableTest::testCallbackArgumentTypes, ORM/RulesCheckerIntegrationTest::testUseBuildRulesEvent
// Each event reaches its typed callback with what it promises: beforeFind
// tells the root query (primary) from the query loading a contained
// association, buildValidator names the validator, the rules events
// carry the operation and result. buildRules runs once, before the first
// rules check, so a listener can add a rule that refuses a save.
func TestCallbackArgumentTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddBelongsTo(tales, "Authors", penmen, orm.BelongsToConfig{})
		var primaries, targets []bool
		penmen.OnBeforeFind(func(_ context.Context, _ *event.Event, _ *orm.Query[ormtest.Penman], primary bool) error {
			targets = append(targets, primary)
			return nil
		})
		tales.OnBeforeFind(func(_ context.Context, _ *event.Event, _ *orm.Query[ormtest.Tale], primary bool) error {
			primaries = append(primaries, primary)
			return nil
		})
		if _, err := tales.Find().Contain("Authors").First(ctx); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(primaries, []bool{true}) || !slices.Equal(targets, []bool{false}) {
			t.Fatalf("beforeFind primary: tales %v, authors %v", primaries, targets)
		}

		var names []string
		tales.OnBuildValidator(func(_ context.Context, _ *event.Event, v *validation.Validator, name string) error {
			if v == nil {
				t.Error("buildValidator without a validator")
			}
			names = append(names, name)
			return nil
		})
		if _, err := tales.Validator(ctx, orm.DefaultValidator); err != nil || !slices.Equal(names, []string{"default"}) {
			t.Fatalf("buildValidator names = %v, %v", names, err)
		}

		var calls []string
		tales.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[ormtest.Tale]) error {
			calls = append(calls, "buildRules")
			rules.Add(rules.ExistsIn([]string{"author_id"}, "Authors", "Nope"))
			return nil
		})
		tales.OnBeforeRules(func(_ context.Context, _ *event.Event, _ *ormtest.Tale, op string) error {
			calls = append(calls, "beforeRules "+op)
			return nil
		})
		tales.OnAfterRules(func(_ context.Context, _ *event.Event, _ *ormtest.Tale, op string, result bool) error {
			calls = append(calls, "afterRules "+op+map[bool]string{true: " true", false: " false"}[result])
			return nil
		})
		tales.OnBeforeSave(func(context.Context, *event.Event, *ormtest.Tale, bool) error {
			calls = append(calls, "beforeSave")
			return nil
		})
		tales.OnAfterSave(func(context.Context, *event.Event, *ormtest.Tale, bool) error {
			calls = append(calls, "afterSave")
			return nil
		})
		tales.OnBeforeDelete(func(context.Context, *event.Event, *ormtest.Tale) error {
			calls = append(calls, "beforeDelete")
			return nil
		})
		tales.OnAfterDelete(func(context.Context, *event.Event, *ormtest.Tale) error {
			calls = append(calls, "afterDelete")
			return nil
		})

		// The rule buildRules added refuses an author that does not exist.
		missing := 500
		if ok, err := tales.Save(ctx, &ormtest.Tale{Title: "An Article", AuthorID: &missing}); ok || err != nil {
			t.Fatalf("Save with a missing author = %v, %v; want false", ok, err)
		}
		tale := &ormtest.Tale{Title: "Title"}
		if ok, err := tales.Save(ctx, tale); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if ok, err := tales.Delete(ctx, tale); !ok || err != nil {
			t.Fatal(ok, err)
		}
		want := []string{
			"buildRules", "beforeRules create", "afterRules create false",
			"beforeRules create", "afterRules create true", "beforeSave", "afterSave",
			"beforeRules delete", "afterRules delete true", "beforeDelete", "afterDelete",
		}
		if !slices.Equal(calls, want) {
			t.Errorf("calls = %v\nwant %v", calls, want)
		}
	})
}

// Ports: ORM/MarshallerTest::testBeforeMarshalEvent, ORM/MarshallerTest::testAfterMarshalEvent, ORM/MarshallerTest::testAfterMarshalEventOnPatchEntity
// beforeMarshal can change the request data before it is read, nested
// data for an association too, without touching the caller's map;
// afterMarshal sees the finished entity and may change it, but changing
// its data changes nothing, as the entity is already built.
func TestMarshalEvents(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddBelongsTo(tales, "Authors", penmen, orm.BelongsToConfig{})
		data := map[string]any{"title": "My title", "author": map[string]any{"name": "Robert"}}
		tales.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, options *orm.MarshalEventOptions) error {
			if !options.Validate || options.Validator != "" || options.Association != nil || !slices.Equal(options.Associated, []string{"Authors"}) {
				t.Errorf("options = %+v, want validation by default and every association", options)
			}
			options.Associated = []string{"Authors"}
			data["title"] = "Modified title"
			if author, ok := data["author"].(map[string]any); ok {
				author["name"] = "robert"
			}
			return nil
		})
		var targetData []map[string]any
		penmen.OnBeforeMarshal(func(_ context.Context, _ *event.Event, data map[string]any, _ *orm.MarshalEventOptions) error {
			targetData = append(targetData, data)
			return nil
		})
		tale, err := tales.NewEntity(ctx, data)
		if err != nil {
			t.Fatal(err)
		}
		if tale.Title != "Modified title" || tale.Author == nil || tale.Author.Name != "robert" {
			t.Fatalf("entity = %q, author %+v", tale.Title, tale.Author)
		}
		if len(targetData) != 1 || targetData[0]["name"] != "robert" {
			t.Errorf("the target's beforeMarshal got %v", targetData)
		}
		if data["title"] != "My title" || data["author"].(map[string]any)["name"] != "Robert" {
			t.Errorf("the caller's data changed: %v", data)
		}

		five := 5
		for _, patch := range []bool{false, true} {
			other := ormtest.SeedTalesTable(t, tales)
			var seen *ormtest.Tale
			other.OnAfterMarshal(func(_ context.Context, _ *event.Event, e *ormtest.Tale, data map[string]any) error {
				seen = e
				data["title"] = "Modified title"
				e.AuthorID = &five
				return nil
			})
			e := &ormtest.Tale{}
			in := map[string]any{"title": "original title"}
			if patch {
				err = other.PatchEntity(ctx, e, in)
			} else {
				e, err = other.NewEntity(ctx, in)
			}
			if err != nil {
				t.Fatal(err)
			}
			if seen != e || e.Title != "original title" || e.AuthorID == nil || *e.AuthorID != 5 {
				t.Errorf("patch %v: entity %q author %v, seen %p want %p", patch, e.Title, e.AuthorID, seen, e)
			}
		}
	})
}
