package rulestest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Pair has a nullable pair of columns that must be unique together.
type Pair struct {
	orm.Entity
	ID             int
	FirstAuthorID  *int
	SecondAuthorID *int
}

func always(context.Context, *ormtest.Author) (bool, error) { return true, nil }

// Ports: Datasource/RulesCheckerTest::testAddingRule, Datasource/RulesCheckerTest::testAddingRuleCreateMode, Datasource/RulesCheckerTest::testAddingRuleUpdateMode, Datasource/RulesCheckerTest::testAddingRuleDeleteMode, Datasource/RulesCheckerTest::testAddingRuleWithName
// Each rule applies to the operations it was added for, and a broken rule
// leaves its message on the field it names, where a form shows it.
func TestRulesCheckerModes(t *testing.T) {
	ctx := context.Background()
	broken := validation.FieldErrors{{Rule: "ruleName", Message: "invalid"}}
	cases := []struct {
		add   func(*orm.RulesChecker[ormtest.Author], orm.RuleInvoker[ormtest.Author])
		fails string
	}{
		{func(r *orm.RulesChecker[ormtest.Author], i orm.RuleInvoker[ormtest.Author]) { r.Add(i) }, ""},
		{func(r *orm.RulesChecker[ormtest.Author], i orm.RuleInvoker[ormtest.Author]) { r.AddCreate(i) }, orm.RulesCreate},
		{func(r *orm.RulesChecker[ormtest.Author], i orm.RuleInvoker[ormtest.Author]) { r.AddUpdate(i) }, orm.RulesUpdate},
		{func(r *orm.RulesChecker[ormtest.Author], i orm.RuleInvoker[ormtest.Author]) { r.AddDelete(i) }, orm.RulesDelete},
	}
	for _, c := range cases {
		rules := ormtest.Authors().Rules()
		c.add(rules, orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "ruleName", ErrorField: "name"})
		for _, mode := range []string{orm.RulesCreate, orm.RulesUpdate, orm.RulesDelete} {
			e := &ormtest.Author{Name: "larry"}
			ok, err := rules.Check(ctx, e, mode, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Add applies to create and update, never to delete.
			applies := mode == c.fails || c.fails == "" && mode != orm.RulesDelete
			want := !applies
			if ok != want {
				t.Errorf("rule for %q, check %s = %v, want %v", c.fails, mode, ok, want)
			}
			if !want && !reflect.DeepEqual(e.FieldErrors("name"), broken) {
				t.Errorf("errors = %#v", e.Errors())
			}
			if want && e.HasErrors() {
				t.Errorf("a passing check left errors %#v", e.Errors())
			}
		}
	}
	if _, err := ormtest.Authors().Rules().Check(ctx, &ormtest.Author{}, "save", nil); !errors.Is(err, orm.ErrRulesMode) {
		t.Errorf("unknown mode: %v", err)
	}
}

// Ports: Datasource/RulesCheckerTest::testAddWithMessageOption, Datasource/RulesCheckerTest::testAddWithoutFields
// A rule without a name leaves its message unkeyed, and without an error
// field it goes on "_rule".
func TestRulesCheckerMessages(t *testing.T) {
	ctx := context.Background()
	rules := ormtest.Authors().Rules()
	rules.Add(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Message: "this is bad", ErrorField: "name"})
	e := &ormtest.Author{Name: "larry"}
	if ok, _ := rules.Check(ctx, e, orm.RulesCreate, nil); ok {
		t.Fatal("check passed")
	}
	if got := e.FieldErrors("name").Messages(); !reflect.DeepEqual(got, []string{"this is bad"}) {
		t.Errorf("name errors = %v", got)
	}

	rules = ormtest.Authors().Rules()
	rules.Add(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never})
	e = &ormtest.Author{Name: "larry"}
	if ok, _ := rules.Check(ctx, e, orm.RulesCreate, nil); ok {
		t.Fatal("check passed")
	}
	if got := e.Errors(); !reflect.DeepEqual(got, validation.Errors{"_rule": {{Message: "invalid"}}}) {
		t.Errorf("errors = %#v", got)
	}
}

// Ports: Datasource/RulesCheckerTest::testAddDuplicateName, Datasource/RulesCheckerTest::testAddCreateDuplicateName, Datasource/RulesCheckerTest::testAddUpdateDuplicateName, Datasource/RulesCheckerTest::testAddDeleteDuplicateName
// Two rules with one name would make one of them unreachable by Remove;
// that is a mistake in the table's set-up and panics.
func TestRulesCheckerDuplicateName(t *testing.T) {
	adds := map[string]func(*orm.RulesChecker[ormtest.Author], orm.RuleInvoker[ormtest.Author]) *orm.RulesChecker[ormtest.Author]{
		"add":    (*orm.RulesChecker[ormtest.Author]).Add,
		"create": (*orm.RulesChecker[ormtest.Author]).AddCreate,
		"update": (*orm.RulesChecker[ormtest.Author]).AddUpdate,
		"delete": (*orm.RulesChecker[ormtest.Author]).AddDelete,
	}
	for name, add := range adds {
		func() {
			rules := ormtest.Authors().Rules()
			add(rules, orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "myUniqueName"})
			defer func() {
				if r := recover(); r != "orm: a rule with the name `myUniqueName` already exists" {
					t.Errorf("%s: panic = %v", name, r)
				}
			}()
			add(rules, orm.RuleInvoker[ormtest.Author]{Rule: always, Name: "myUniqueName"})
		}()
	}
}

// Ports: Datasource/RulesCheckerTest::testRemove, Datasource/RulesCheckerTest::testRemoveCreate, Datasource/RulesCheckerTest::testRemoveUpdate, Datasource/RulesCheckerTest::testRemoveDelete
// A removed rule no longer runs.
func TestRulesCheckerRemove(t *testing.T) {
	ctx := context.Background()
	rules := ormtest.Authors().Rules()
	rules.Add(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "ruleName"}).
		AddCreate(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "c"}).
		AddUpdate(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "u"}).
		AddDelete(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, Name: "d"})
	for _, mode := range []string{orm.RulesCreate, orm.RulesUpdate, orm.RulesDelete} {
		if ok, _ := rules.Check(ctx, &ormtest.Author{}, mode, nil); ok {
			t.Errorf("%s passed before the rules were removed", mode)
		}
	}
	rules.Remove("ruleName").RemoveCreate("c").RemoveUpdate("u").RemoveDelete("d")
	for _, mode := range []string{orm.RulesCreate, orm.RulesUpdate, orm.RulesDelete} {
		if ok, err := rules.Check(ctx, &ormtest.Author{}, mode, nil); !ok || err != nil {
			t.Errorf("%s after removing every rule: %v, %v", mode, ok, err)
		}
	}
}

// Team counts its players, for a rule whose message names the count.
type Team struct {
	orm.Entity
	ID      int
	Players int
}

// Ports: Datasource/RuleInvokerTest::testInvoke
// A message built from the entity tells the user what was wrong with
// their data, not just that something was; it goes on the error field
// keyed by the rule's name.
func TestRuleInvokerMessageFunc(t *testing.T) {
	const count = 2
	rules := orm.NewTable[Team](orm.TableConfig{Alias: "Teams"}).Rules()
	rules.Add(orm.RuleInvoker[Team]{
		Name:       "countPlayers",
		ErrorField: "player_id",
		Rule: func(_ context.Context, e *Team) (bool, error) {
			return e.Players == count, nil
		},
		MessageFunc: func(e *Team) string {
			return fmt.Sprintf("Player count should be %d not %d", count, e.Players)
		},
	})
	e := &Team{Players: 1}
	if ok, err := rules.Check(context.Background(), e, orm.RulesCreate, nil); ok || err != nil {
		t.Fatal(ok, err)
	}
	want := validation.FieldErrors{{Rule: "countPlayers", Message: "Player count should be 2 not 1"}}
	if got := e.FieldErrors("player_id"); !reflect.DeepEqual(got, want) {
		t.Errorf("errors = %#v", e.Errors())
	}
}

// Ports: Datasource/RulesCheckerTest::testAddWithErrorMessage
// A rule that knows why it broke says so with RuleFailed; the message
// replaces the default one, and the check reports a broken rule rather
// than an error.
func TestRuleFailedMessage(t *testing.T) {
	rules := ormtest.Authors().Rules()
	rules.Add(orm.RuleInvoker[ormtest.Author]{
		ErrorField:  "name",
		Message:     "not this one",
		MessageFunc: func(*ormtest.Author) string { return "nor this one" },
		Rule: func(context.Context, *ormtest.Author) (bool, error) {
			return false, orm.RuleFailed("worst thing ever")
		},
	})
	e := &ormtest.Author{Name: "larry"}
	if ok, err := rules.Check(context.Background(), e, orm.RulesCreate, nil); ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := e.FieldErrors("name").Messages(); !reflect.DeepEqual(got, []string{"worst thing ever"}) {
		t.Errorf("name errors = %v", got)
	}
	// A failure to check is still an error.
	broken := errors.New("connection lost")
	rules = ormtest.Authors().Rules()
	rules.Add(orm.RuleInvoker[ormtest.Author]{Rule: func(context.Context, *ormtest.Author) (bool, error) { return false, broken }})
	if _, err := rules.Check(context.Background(), &ormtest.Author{}, orm.RulesCreate, nil); !errors.Is(err, broken) {
		t.Errorf("err = %v", err)
	}
}

// Ports: Datasource/RulesAwareTraitTest::testRulesCheckerWithoutEventDispatcher
// A table's rules are built once and kept, so rules added at set-up are
// the ones Save checks; building them needs nothing else.
func TestRulesCheckerIsKept(t *testing.T) {
	table := ormtest.Authors()
	first := table.Rules()
	if table.Rules() != first {
		t.Error("Rules returned two checkers")
	}
}

// A table whose entity cannot hold errors cannot have rules or validators.
func TestRulesNeedAnErrorHolder(t *testing.T) {
	for name, f := range map[string]func(){
		"rules": func() { orm.NewTable[ormtest.User](orm.TableConfig{Alias: "Users"}).Rules() },
		"validator": func() {
			orm.NewTable[ormtest.User](orm.TableConfig{Alias: "Users"}).SetValidator("default", validation.NewValidator())
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsUniqueDomainRule
// isUnique refuses a second row with the same value, with CakePHP's
// message, and lets a row be saved again with its own value.
func TestIsUnique(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "name VARCHAR(50)", "authors")
		table := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors", Connection: name})
		rules := table.Rules()
		rules.Add(rules.IsUnique([]string{"name"}, ""))

		if saved, err := table.Save(ctx, &ormtest.Author{Name: "larry"}); err != nil || !saved {
			t.Fatal(saved, err)
		}
		e := &ormtest.Author{Name: "larry"}
		if saved, err := table.Save(ctx, e); err != nil || saved {
			t.Fatalf("duplicate saved: %v, %v", saved, err)
		}
		if got := e.FieldErrors("name"); !reflect.DeepEqual(got, validation.FieldErrors{{Rule: "_isUnique", Message: "This value is already in use"}}) {
			t.Errorf("errors = %#v", got)
		}
		e = &ormtest.Author{Name: "jose"}
		if saved, err := table.Save(ctx, e); err != nil || !saved {
			t.Fatal(saved, err)
		}
		first, err := table.Find().Where(map[string]any{"name": "larry"}).First(ctx)
		if err != nil || first == nil {
			t.Fatal(first, err)
		}
		if saved, err := table.Save(ctx, first); err != nil || !saved {
			t.Errorf("saving a row with its own value: %v, %v (%v)", saved, err, first.Errors())
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsUniqueMultipleFields, ORM/RulesCheckerIntegrationTest::testIsUniqueAllowMultipleNulls
// Uniqueness over several fields compares them together; a null in one
// of them never conflicts, as SQL's NULL never equals NULL.
func TestIsUniqueMultipleFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "first_author_id INTEGER NULL, second_author_id INTEGER NULL", "pairs")
		table := orm.NewTable[Pair](orm.TableConfig{Alias: "Pairs", Connection: name})
		rules := table.Rules()
		rules.Add(rules.IsUnique([]string{"first_author_id", "second_author_id"}, "Nope"))
		one, two := 1, 2

		for range 2 {
			if saved, err := table.Save(ctx, &Pair{SecondAuthorID: &one}); err != nil || !saved {
				t.Fatalf("a null pair: %v, %v", saved, err)
			}
		}
		if saved, err := table.Save(ctx, &Pair{FirstAuthorID: &two, SecondAuthorID: &one}); err != nil || !saved {
			t.Fatal(saved, err)
		}
		e := &Pair{FirstAuthorID: &two, SecondAuthorID: &one}
		if saved, err := table.Save(ctx, e); err != nil || saved {
			t.Fatalf("duplicate pair saved: %v, %v", saved, err)
		}
		if got := e.Errors(); !reflect.DeepEqual(got, validation.Errors{"first_author_id": {{Rule: "_isUnique", Message: "Nope"}}}) {
			t.Errorf("errors = %#v", got)
		}
		e = &Pair{FirstAuthorID: &one, SecondAuthorID: &two}
		if saved, err := table.Save(ctx, e); err != nil || !saved {
			t.Errorf("a different pair: %v, %v", saved, err)
		}
	})
}

// A table may have several isUnique rules (a username and an e-mail
// address): CakePHP adds the checker's own rules without a name, so
// "_isUnique" is only their error key, neither a duplicate name nor
// something Remove finds. Each rule still refuses its own duplicates.
func TestSeveralIsUniqueRules(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "first_author_id INTEGER NULL, second_author_id INTEGER NULL", "pairs")
		table := orm.NewTable[Pair](orm.TableConfig{Alias: "Pairs", Connection: name})
		rules := table.Rules()
		rules.Add(rules.IsUnique([]string{"first_author_id"}, "")).
			Add(rules.IsUnique([]string{"second_author_id"}, "")).
			Remove("_isUnique")
		one, two, three := 1, 2, 3
		if saved, err := table.Save(ctx, &Pair{FirstAuthorID: &one, SecondAuthorID: &two}); err != nil || !saved {
			t.Fatal(saved, err)
		}
		for _, e := range []*Pair{{FirstAuthorID: &one, SecondAuthorID: &three}, {FirstAuthorID: &three, SecondAuthorID: &two}} {
			if saved, err := table.Save(ctx, e); err != nil || saved {
				t.Fatalf("a duplicate saved: %v, %v", saved, err)
			}
			if len(e.Errors()) != 1 {
				t.Errorf("errors = %#v", e.Errors())
			}
		}
	})
}

// Ports: ORM/MarshallerTest::testValidationFail
// Request data is validated when it becomes an entity: a missing
// required field is an error on the entity, and the entity is not saved.
func TestNewEntityValidation(t *testing.T) {
	table := ormtest.Authors()
	v := validation.NewValidator()
	v.RequirePresence("thing")
	v.MinLength("name", 3)
	table.SetValidator(orm.DefaultValidator, v)

	e := ormtest.MustNewEntity(t, table, map[string]any{"name": "Thing", "body": "hey"})
	if len(e.FieldErrors("thing")) == 0 {
		t.Errorf("no error for the missing field: %#v", e.Errors())
	}
	if e.Name != "Thing" {
		t.Errorf("a valid field was not set: %q", e.Name)
	}
	if saved, err := table.Save(context.Background(), e); saved || err != nil {
		t.Errorf("an invalid entity was saved: %v, %v", saved, err)
	}

	e = ormtest.MustNewEntity(t, table, map[string]any{"name": "ab", "thing": 1})
	if e.Name != "" || len(e.FieldErrors("name")) != 1 {
		t.Errorf("an invalid value was set: %q, %#v", e.Name, e.Errors())
	}
}

// Ports: ORM/MarshallerTest::testMergeWithValidation
// Patching an existing entity validates as an update with the entity's
// primary key in the data, and an invalid value keeps the old one.
func TestPatchEntityValidation(t *testing.T) {
	table := ormtest.Authors()
	v := validation.NewValidator()
	v.RequirePresence("thing", validation.On(validation.OnUpdate)).
		RequirePresence("id", validation.On(validation.OnUpdate)).
		Add("name", "short", validation.Rule{Func: func(value any, _ *validation.Context) (bool, string) {
			s, _ := value.(string)
			return len(s) < 5, ""
		}}).
		Add("id", "positive", validation.Rule{On: validation.OnUpdate, Func: func(value any, _ *validation.Context) (bool, string) {
			id, _ := value.(int)
			return id > 0, ""
		}})
	table.SetValidator(orm.DefaultValidator, v)

	e := &ormtest.Author{ID: 1, Name: "Foo"}
	if len(e.Invalid()) != 0 {
		t.Fatalf("a built entity has invalid values: %v", e.Invalid())
	}
	ormtest.MustPatchEntity(t, table, e, map[string]any{"name": "too long"})
	if e.Name != "Foo" {
		t.Errorf("an invalid value replaced the old one: %q", e.Name)
	}
	// The rejected value is kept beside the entity, not in it.
	if got := e.Invalid(); len(got) != 1 || got["name"] != "too long" {
		t.Errorf("Invalid() = %v; want name: too long", got)
	}
	if len(e.FieldErrors("thing")) == 0 || len(e.FieldErrors("id")) != 0 {
		t.Errorf("errors = %#v", e.Errors())
	}

	v.RequirePresence("thing", validation.On(validation.OnCreate))
	e = &ormtest.Author{ID: 1, Name: "Foo"}
	ormtest.MustPatchEntity(t, table, e, map[string]any{"name": "Bar"})
	if e.HasErrors() || e.Name != "Bar" {
		t.Errorf("a valid patch: %q, %#v", e.Name, e.Errors())
	}
}

// Entity errors merge by rule name unless overwritten.
func TestEntityErrors(t *testing.T) {
	var e ormtest.Author
	if e.HasErrors() || len(e.Errors()) != 0 {
		t.Fatal("a new entity has errors")
	}
	e.SetFieldErrors("foo", validation.FieldErrors{{Message: "bar"}}, false)
	if got := e.FieldErrors("foo").Messages(); !reflect.DeepEqual(got, []string{"bar"}) {
		t.Errorf("foo = %v", got)
	}
	if len(e.FieldErrors("non_existent")) != 0 {
		t.Error("errors for an unknown field")
	}
	e.SetErrors(validation.Errors{"foo": {{Rule: "r", Message: "baz"}}}, false)
	if got := e.FieldErrors("foo").Messages(); !reflect.DeepEqual(got, []string{"bar", "baz"}) {
		t.Errorf("merged = %v", got)
	}
	e.SetErrors(validation.Errors{"foo": {{Rule: "r", Message: "qux"}}}, true)
	if got := e.FieldErrors("foo").Messages(); !reflect.DeepEqual(got, []string{"qux"}) {
		t.Errorf("overwritten = %v", got)
	}
	e.SetFieldErrors("foo", nil, true)
	if e.HasErrors() {
		t.Error("an empty error list counts as an error")
	}
}

// Ports: ORM/EntityTest::testDirtyRemovesError
// An error describes the value a field had: changing the field (by a
// patch or by marking it dirty) drops it, or the entity could never be
// saved again after one failed attempt. Other fields keep theirs.
func TestDirtyRemovesError(t *testing.T) {
	table := ormtest.Authors()
	e := &ormtest.Author{Name: "b"}
	e.SetFieldErrors("name", validation.FieldErrors{{Message: "is not good"}}, false)
	e.SetFieldErrors("id", validation.FieldErrors{{Message: "also bad"}}, false)
	ormtest.MustPatchEntity(t, table, e, map[string]any{"name": "c"})
	if got := e.FieldErrors("name"); len(got) != 0 {
		t.Errorf("patched field keeps its errors: %v", got)
	}
	if got := e.FieldErrors("id"); len(got) != 1 {
		t.Errorf("an untouched field lost its errors: %v", got)
	}

	e.SetFieldErrors("name", validation.FieldErrors{{Message: "is not good"}}, false)
	e.SetDirty("name", true)
	if got := e.FieldErrors("name"); len(got) != 0 {
		t.Errorf("dirty field keeps its errors: %v", got)
	}
	e.SetFieldErrors("name", validation.FieldErrors{{Message: "is not good"}}, false)
	e.SetDirty("name", false)
	if got := e.FieldErrors("name"); len(got) != 1 {
		t.Errorf("marking a field clean dropped its errors: %v", got)
	}
}

// A form that failed isUnique is corrected and submitted again: the
// patched value replaces the error, and the second save succeeds.
func TestSaveAfterFixingUniqueError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "name VARCHAR(50)", "fixed_authors")
		table := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "FixedAuthors", Table: "fixed_authors", Connection: name})
		rules := table.Rules()
		rules.Add(rules.IsUnique([]string{"name"}, ""))

		if saved, err := table.Save(ctx, ormtest.MustNewEntity(t, table, map[string]any{"name": "larry"})); err != nil || !saved {
			t.Fatal(saved, err)
		}
		e := ormtest.MustNewEntity(t, table, map[string]any{"name": "larry"})
		if saved, err := table.Save(ctx, e); err != nil || saved {
			t.Fatalf("duplicate saved: %v, %v", saved, err)
		}
		ormtest.MustPatchEntity(t, table, e, map[string]any{"name": "jose"})
		if saved, err := table.Save(ctx, e); err != nil || !saved {
			t.Fatalf("corrected entity not saved: %v, %v, errors %v", saved, err, e.Errors())
		}
	})
}

// UniqueArticle has a pair of columns that must be unique together.
type UniqueArticle struct {
	orm.Entity
	ID       int
	Title    string
	AuthorID int
	Body     string
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsUniqueWithCleanFields
// isUnique checks only when one of its fields changed, so editing another
// field of a row is not refused (nor costs a query) because of rows the
// rule did not see written.
func TestIsUniqueWithCleanFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "title VARCHAR(50), author_id INTEGER, body VARCHAR(50)", "unique_articles")
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx, "INSERT INTO unique_articles (title, author_id, body) VALUES ('First', 1, 'a'), ('First', 1, 'b'), ('Third Article', 1, 'c')"); err != nil {
			t.Fatal(err)
		}
		table := orm.NewTable[UniqueArticle](orm.TableConfig{Alias: "UniqueArticles", Connection: name})
		rules := table.Rules()
		rules.Add(rules.IsUnique([]string{"title", "author_id"}, "Nope"))
		e, err := table.Find().Where(map[string]any{"body": "a"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ormtest.MustPatchEntity(t, table, e, map[string]any{"body": "Foo"})
		if saved, err := table.Save(ctx, e); err != nil || !saved {
			t.Fatalf("clean unique fields: saved %v, err %v, errors %v", saved, err, e.Errors())
		}
		ormtest.MustPatchEntity(t, table, e, map[string]any{"title": "Third Article"})
		if saved, err := table.Save(ctx, e); err != nil || saved {
			t.Fatalf("dirty unique fields: saved %v, err %v", saved, err)
		}
		if got := e.FieldErrors("title"); len(got) != 1 || got[0].Message != "Nope" {
			t.Errorf("errors = %v", got)
		}
	})
}

// Rules added to the "default" validator that Validator returns before
// any SetValidator must apply: Table::getValidator builds and keeps it,
// and a table set up as `table.Validator("default")` then `.NotBlank(...)`
// would otherwise accept blank data without a word.
func TestDefaultValidatorIsKept(t *testing.T) {
	table := ormtest.Authors()
	v, err := table.Validator(t.Context(), orm.DefaultValidator)
	if err != nil {
		t.Fatal(err)
	}
	v.NotBlank("name")
	if again, _ := table.Validator(t.Context(), orm.DefaultValidator); again != v {
		t.Fatal("Validator returned another default validator")
	}
	e := ormtest.MustNewEntity(t, table, map[string]any{"name": " "})
	if len(e.FieldErrors("name")) == 0 {
		t.Errorf("a rule added to the default validator did not run: %#v", e.Errors())
	}
	if _, err := table.Validator(t.Context(), "other"); !errors.Is(err, orm.ErrMissingValidator) {
		t.Errorf("an unknown validator: %v", err)
	}
}
