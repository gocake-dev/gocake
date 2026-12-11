package rulestest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Ports: ORM/RulesCheckerIntegrationTest::testAddingRuleWithName, ORM/RulesCheckerIntegrationTest::testCustomErrorMessageFromRule, ORM/RulesCheckerIntegrationTest::testCustomErrorMessageFromRuleNoErrorField
// Where a broken rule's error lands decides which form field shows it: a
// named rule keys its message by its name, a rule's own message replaces
// the default, and a rule without an error field reports under "_rule".
func TestRuleErrorsOnSave(t *testing.T) {
	nope := func(context.Context, *ormtest.Author) (bool, error) { return false, orm.RuleFailed("So much nope") }
	cases := []struct {
		name  string
		rule  orm.RuleInvoker[ormtest.Author]
		field string
		want  validation.FieldErrors
	}{
		{"named", orm.RuleInvoker[ormtest.Author]{Name: "ruleName", ErrorField: "name", Rule: ormtest.Never}, "name", validation.FieldErrors{{Rule: "ruleName", Message: "invalid"}}},
		{"own message", orm.RuleInvoker[ormtest.Author]{ErrorField: "name", Rule: nope}, "name", validation.FieldErrors{{Message: "So much nope"}}},
		{"no error field", orm.RuleInvoker[ormtest.Author]{Rule: nope}, "_rule", validation.FieldErrors{{Message: "So much nope"}}},
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, name := ormtest.SeedAuthorsOn(t, kind, dsn)
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				table := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors", Connection: name})
				table.Rules().Add(c.rule)
				e := &ormtest.Author{Name: "larry"}
				if saved, err := table.Save(context.Background(), e); err != nil || saved {
					t.Fatalf("saved %v, %v", saved, err)
				}
				if got := e.Errors(); !reflect.DeepEqual(got, validation.Errors{c.field: c.want}) {
					t.Errorf("errors = %#v", got)
				}
			})
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testCustomOptionsPassingSave, ORM/RulesCheckerIntegrationTest::testCustomOptionsPassingDelete
// A rule sees the options of the save or delete it checks, under its own
// options, and the table it belongs to: a rule can depend on why the
// application is saving (an import, an administrator's override).
func TestRuleOptionsPassing(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := ormtest.SeedAuthors(t, kind, dsn)
		var seen []orm.Options
		rule := func(ctx context.Context, _ *ormtest.Author) (bool, error) {
			seen = append(seen, orm.RuleOptions(ctx))
			return false, nil
		}
		rules := table.Rules()
		rules.Add(orm.RuleInvoker[ormtest.Author]{Rule: rule, Options: orm.Options{"another": "option", "foo": "rule's own"}})
		rules.AddDelete(orm.RuleInvoker[ormtest.Author]{Rule: rule, Options: orm.Options{"another": "option"}})

		if saved, err := table.Save(ctx, &ormtest.Author{Name: "jose"}, orm.WithOption("foo", "bar")); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		first, err := table.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if deleted, err := table.Delete(ctx, first, orm.WithOption("foo", "bar")); err != nil || deleted {
			t.Fatalf("deleted %v, %v", deleted, err)
		}
		if len(seen) != 2 {
			t.Fatalf("the rules ran %d times", len(seen))
		}
		if seen[0]["foo"] != "rule's own" || seen[1]["foo"] != "bar" {
			t.Errorf("foo = %v, %v: the rule's own options come first", seen[0]["foo"], seen[1]["foo"])
		}
		for i, o := range seen {
			if o["another"] != "option" || o["repository"] != orm.AnyTable(table) || o["checkRules"] != true || o["_primary"] != true {
				t.Errorf("rule %d options = %v", i, o)
			}
		}
		if orm.RuleOptions(ctx) != nil {
			t.Error("options outside a rule")
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testSkipRulesChecking
// CheckRules(false) saves without the rules (and their events), for
// trusted writes such as data the application generated itself.
func TestSaveSkipsRules(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		rules := stories.Rules()
		rules.Add(orm.RuleInvoker[ormtest.Story]{Name: "_existsIn", ErrorField: "author_id", Message: "Nope",
			Rule: rules.ExistsInRule([]string{"author_id"}, orm.ExistsInConfig{Table: authors})})
		events := 0
		stories.OnBeforeRules(func(context.Context, *event.Event, *ormtest.Story, string) error { events++; return nil })
		missing := 500

		checked := &ormtest.Story{Title: "An Article", AuthorID: &missing}
		if saved, err := stories.Save(ctx, checked); err != nil || saved {
			t.Fatalf("checked save: %v, %v", saved, err)
		}
		if got := checked.FieldErrors("author_id"); !reflect.DeepEqual(got, validation.FieldErrors{{Rule: "_existsIn", Message: "Nope"}}) {
			t.Errorf("errors = %#v", got)
		}
		unchecked := &ormtest.Story{Title: "An Article", AuthorID: &missing}
		if saved, err := stories.Save(ctx, unchecked, orm.CheckRules(false)); err != nil || !saved {
			t.Fatalf("unchecked save: %v, %v (%v)", saved, err, unchecked.Errors())
		}
		if events != 1 {
			t.Errorf("Model.beforeRules ran %d times, want once", events)
		}
	})
}

// CheckRules(false) reaches the saves the associations run, as CakePHP
// passes a save's options down; the save's listeners see it too.
func TestSkipRulesReachesAssociations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		authors.Rules().Add(orm.RuleInvoker[ormtest.Author]{Rule: ormtest.Never, ErrorField: "name"})
		var options orm.Options
		authors.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *ormtest.Author, _ bool) error {
			options = orm.OptionsOf(ev)
			return nil
		})

		s := &ormtest.Story{Title: "A Title", Author: &ormtest.Author{Name: "Jose"}}
		s.SetDirty("author", true)
		if saved, err := stories.Save(ctx, s, orm.CheckRules(false)); err != nil || !saved {
			t.Fatalf("saved %v, %v (%v, %v)", saved, err, s.Errors(), s.Author.Errors())
		}
		if s.Author.ID == 0 || options["checkRules"] != false {
			t.Errorf("author id %d, options %v", s.Author.ID, options)
		}
		s = &ormtest.Story{Title: "Another", Author: &ormtest.Author{Name: "Ann"}}
		s.SetDirty("author", true)
		if saved, err := stories.Save(ctx, s, orm.CheckRules(false), orm.SaveAssociatedWith("Authors", orm.CheckRules(true))); err != nil || saved {
			t.Fatalf("the association's own CheckRules(true): saved %v, %v", saved, err)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsUniqueAliasPrefix
// isUnique names its columns with the table's alias, so a finder that
// joins another table with the same columns does not make them ambiguous.
func TestIsUniqueAliasPrefix(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		rules := stories.Rules()
		rules.Add(rules.IsUnique([]string{"author_id"}, ""))
		authors.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Author], _ bool) error {
			q.Join(database.JoinLeft, "authors", "a2", nil)
			return nil
		})
		stories.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Story], _ bool) error {
			q.Join(database.JoinLeft, "stories", "s2", nil)
			return nil
		})
		one := 1
		e := &ormtest.Story{Title: "An Article", AuthorID: &one}
		if saved, err := stories.Save(context.Background(), e); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if got := e.FieldErrors("author_id"); !reflect.DeepEqual(got, validation.FieldErrors{{Rule: "_isUnique", Message: "This value is already in use"}}) {
			t.Errorf("errors = %#v", got)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsUniqueNonUniqueNulls
// With CompareNulls a null is a value like another ('allowMultipleNulls'
// => false): a second (null, 1) pair is a duplicate.
func TestIsUniqueComparingNulls(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "first_author_id INTEGER NULL, second_author_id INTEGER NOT NULL", "unique_authors")
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx, "INSERT INTO unique_authors (first_author_id, second_author_id) VALUES (NULL, 1)"); err != nil {
			t.Fatal(err)
		}
		table := orm.NewTable[Pair](orm.TableConfig{Alias: "UniqueAuthors", Table: "unique_authors", Connection: name})
		fields := []string{"first_author_id", "second_author_id"}
		rules := table.Rules()
		rules.Add(orm.RuleInvoker[Pair]{Name: "_isUnique", ErrorField: "first_author_id", Message: "This value is already in use",
			Rule: rules.IsUniqueRule(fields, orm.IsUniqueConfig{CompareNulls: true})})
		one, two := 1, 2

		e := &Pair{SecondAuthorID: &one}
		if saved, err := table.Save(ctx, e); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if got := e.Errors(); !reflect.DeepEqual(got, validation.Errors{"first_author_id": {{Rule: "_isUnique", Message: "This value is already in use"}}}) {
			t.Errorf("errors = %#v", got)
		}
		if saved, err := table.Save(ctx, &Pair{SecondAuthorID: &two}); err != nil || !saved {
			t.Errorf("a different pair: %v, %v", saved, err)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testIsUniqueRuleSingleInvocation
// The checker's isUnique can report on another field: the error goes
// there only, not also on the field it checks.
func TestIsUniqueOtherErrorField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		table := ormtest.SeedAuthors(t, kind, dsn)
		rules := table.Rules()
		unique := rules.IsUnique([]string{"name"}, "")
		unique.ErrorField = "title"
		rules.Add(unique)
		e := &ormtest.Author{Name: "larry"}
		if saved, err := table.Save(context.Background(), e); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if got := e.Errors(); !reflect.DeepEqual(got, validation.Errors{"title": {{Rule: "_isUnique", Message: "This value is already in use"}}}) {
			t.Errorf("errors = %#v", got)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testSaveBelongsToWithValidationError
// A parent that breaks its table's rules stops the save before anything
// is written: neither entity gets a key, and the error is on the parent,
// whose rule ran with its own table as the repository.
func TestSaveBelongsToRuleError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		var repository any
		authors.Rules().Add(orm.RuleInvoker[ormtest.Author]{ErrorField: "name", Message: "This is an error",
			Rule: func(ctx context.Context, _ *ormtest.Author) (bool, error) {
				repository = orm.RuleOptions(ctx)["repository"]
				return false, nil
			}})
		s := &ormtest.Story{Title: "A Title", Author: &ormtest.Author{Name: "Jose"}}
		s.SetDirty("author", true)
		if saved, err := stories.Save(context.Background(), s); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if repository != orm.AnyTable(authors) {
			t.Errorf("repository = %v", repository)
		}
		if !stories.IsNew(s) || !authors.IsNew(s.Author) || s.AuthorID != nil {
			t.Errorf("story %+v, author %+v", s, s.Author)
		}
		if got := s.Author.FieldErrors("name"); !reflect.DeepEqual(got, validation.FieldErrors{{Message: "This is an error"}}) {
			t.Errorf("author errors = %#v", got)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testSaveHasOneWithValidationError
// A child that breaks its rules rolls the whole save back: the parent and
// the child stay new, the child's foreign key is put back, and the
// value its rule refused is kept as invalid.
func TestSaveHasOneRuleError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		writers, bios, _ := ormtest.SeedWriters(t, kind, dsn)
		orm.AddHasOne(writers, "Bios", bios, orm.HasOneConfig{})
		bios.Rules().Add(orm.RuleInvoker[ormtest.Bio]{ErrorField: "body", Message: "This is an error", Rule: func(context.Context, *ormtest.Bio) (bool, error) { return false, nil }})
		w := &ormtest.Writer{Name: "Jose", Bio: &ormtest.Bio{Body: "A body"}}
		w.SetDirty("bio", true)
		if saved, err := writers.Save(context.Background(), w); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if !writers.IsNew(w) || w.ID != 0 || !bios.IsNew(w.Bio) || w.Bio.ID != 0 || w.Bio.AuthorID != nil || w.Bio.IsDirty("author_id") {
			t.Errorf("writer %+v, bio %+v", w, w.Bio)
		}
		if got := w.Bio.FieldErrors("body"); !reflect.DeepEqual(got, validation.FieldErrors{{Message: "This is an error"}}) {
			t.Errorf("bio errors = %#v", got)
		}
		if got := w.Bio.InvalidField("body"); got != "A body" {
			t.Errorf("invalid body = %#v", got)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testSaveHasManyWithErrorsAtomic
// One child of a hasMany that breaks its rules rolls back the parent and
// every sibling; the rule ran knowing which table it was saved for
// (_sourceTable), and only the child that broke it has errors.
func TestSaveHasManyRuleError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		penmen, tales, _ := ormtest.SeedTales(t, kind, dsn)
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{})
		var sources []any
		tales.Rules().Add(orm.RuleInvoker[ormtest.Tale]{ErrorField: "title", Message: "This is an error",
			Rule: func(ctx context.Context, tale *ormtest.Tale) (bool, error) {
				sources = append(sources, orm.RuleOptions(ctx)["_sourceTable"])
				return tale.Title == "1", nil
			}})
		p := &ormtest.Penman{Name: "Jose", Tales: []ormtest.Tale{{Title: "1"}, {Title: "Another Title"}}}
		p.SetDirty("tales", true)
		if saved, err := penmen.Save(context.Background(), p); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if len(sources) == 0 || sources[0] != orm.AnyTable(penmen) {
			t.Errorf("_sourceTable = %v", sources)
		}
		if !penmen.IsNew(p) || p.ID != 0 {
			t.Errorf("author %+v", p)
		}
		for i := range p.Tales {
			if tale := &p.Tales[i]; !tales.IsNew(tale) || tale.ID != 0 || tale.AuthorID != nil {
				t.Errorf("tale %d: %+v", i, tale)
			}
		}
		if len(p.Tales[0].Errors()) != 0 || len(p.Tales[1].Errors()) == 0 {
			t.Errorf("errors %v, %v", p.Tales[0].Errors(), p.Tales[1].Errors())
		}
	})
}

// uniqueLine is a row of order_lines, whose key is (order_id, line_no)
// and whose lines are numbered from 0.
type uniqueLine struct {
	orm.Entity
	OrderID int
	LineNo  int
	Sku     string
}

// A stored row whose composite key has a zero column (order 7, line 0)
// is excluded from its own IsUnique check, as IsNew counts it stored:
// editing it must not report its own value as already in use, while
// another row with the same value still does (REV-157).
func TestIsUniqueZeroKeyColumn(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		for _, stmt := range []string{
			"CREATE TABLE order_lines (order_id INTEGER NOT NULL, line_no INTEGER NOT NULL, sku VARCHAR(20), PRIMARY KEY (order_id, line_no))",
			"INSERT INTO order_lines (order_id, line_no, sku) VALUES (7, 0, 'A-1'), (7, 1, 'B-2')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		table := orm.NewTable[uniqueLine](orm.TableConfig{Alias: "OrderLines", Table: "order_lines", Connection: name, PrimaryKey: []string{"order_id", "line_no"}})
		rules := table.Rules()
		rules.Add(rules.IsUnique([]string{"sku"}, ""))

		line, err := table.Find().Where(map[string]any{"order_id": 7, "line_no": 0}).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		line.Sku = "A-1"
		line.SetDirty("sku", true)
		if saved, err := table.Save(ctx, line); err != nil || !saved {
			t.Fatalf("saving line 0 with its own sku: %v, %v, errors %v", saved, err, line.Errors())
		}

		line.Sku = "B-2"
		line.SetDirty("sku", true)
		if saved, err := table.Save(ctx, line); err != nil || saved {
			t.Fatalf("saving line 0 with line 1's sku: %v, %v", saved, err)
		}
		if got := line.FieldErrors("sku"); !reflect.DeepEqual(got, validation.FieldErrors{{Rule: "_isUnique", Message: "This value is already in use"}}) {
			t.Errorf("errors = %#v", got)
		}
	})
}

// countedPost holds its tags in a virtual field of any type, so that a
// rule can meet values a []Tag property cannot hold.
type countedPost struct {
	orm.Entity
	ID    int
	Title string
	Tags  any `orm:"tags,virtual"`
}

// Ports: ORM/RulesCheckerIntegrationTest::testCountOfAssociatedItems
// A rule on how many tags an article has stops a save that would leave
// it with too few, with a message naming the requirement; anything that
// is not a list of tags (unset, a scalar, a struct) can never satisfy it.
func TestValidCountOfAssociatedItems(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		posts.Rules().Add(posts.Rules().ValidCount("tags", 3, "", ""))
		p := &ormtest.Post{Title: "A Title", Tags: []ormtest.Tag{{Name: "Something New"}, {Name: "100"}}}
		if saved, err := posts.Save(ctx, p); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		want := validation.Errors{"tags": {{Rule: "_validCount", Message: "The count does not match >3"}}}
		if got := p.Errors(); !reflect.DeepEqual(got, want) {
			t.Errorf("errors = %#v", got)
		}
		p.Tags = nil
		if saved, err := posts.Save(ctx, p); err != nil || saved {
			t.Errorf("nil tags: saved %v, %v", saved, err)
		}
		p.Tags = []ormtest.Tag{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}}
		p.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, p); err != nil || !saved {
			t.Errorf("four tags: saved %v, %v (%v)", saved, err, p.Errors())
		}
	})

	counted := orm.NewTable[countedPost](orm.TableConfig{Alias: "Posts", Table: "posts"})
	rule := counted.Rules().ValidCount("tags", 1, validation.CompareGreaterOrEqual, "")
	counted.Rules().Add(rule)
	for name, value := range map[string]any{
		"nil": nil, "struct": struct{}{}, "string": "string", "int": 123456, "float": 0.512, "nil slice": []string(nil),
	} {
		e := &countedPost{Tags: value}
		if ok, err := counted.Rules().Check(context.Background(), e, orm.RulesCreate, nil); err != nil || ok {
			t.Errorf("%s: passed %v, %v", name, ok, err)
		}
	}
	if rule.Message != "The count does not match >=1" {
		t.Errorf("message %q", rule.Message)
	}
	for name, value := range map[string]any{"slice": []string{"a"}, "map": map[string]int{"a": 1}, "array": [2]int{}} {
		if ok, err := counted.Rules().Check(context.Background(), &countedPost{Tags: value}, orm.RulesCreate, nil); err != nil || !ok {
			t.Errorf("%s: passed %v, %v", name, ok, err)
		}
	}
}
