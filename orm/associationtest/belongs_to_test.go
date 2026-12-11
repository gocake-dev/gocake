package associationtest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Association/BelongsToTest::testSetForeignKey, ORM/Association/BelongsToTest::testPropertyOption
// The defaults come from the names: "Authors" is held in "author" and
// keyed by "author_id", as CakePHP singularizes the alias; both can be
// chosen instead.
func TestBelongsToDefaults(t *testing.T) {
	stories := orm.NewTable[ormtest.Story](orm.TableConfig{Alias: "Stories"})
	authors := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors"})
	a := orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
	if a.Property() != "author" || !slices.Equal(a.ForeignKey(), []string{"author_id"}) || !slices.Equal(a.BindingKey(), []string{"id"}) || a.Name() != "Authors" {
		t.Errorf("property %q, foreign key %q, binding key %q, name %q", a.Property(), a.ForeignKey(), a.BindingKey(), a.Name())
	}
	b := orm.AddBelongsTo(stories, "Writers", authors, orm.BelongsToConfig{Property: "foo_author", ForeignKey: []string{"author_id"}})
	if b.Property() != "foo_author" || !slices.Equal(b.ForeignKey(), []string{"author_id"}) {
		t.Errorf("property %q, foreign key %q", b.Property(), b.ForeignKey())
	}
	if !stories.HasAssociation("Writers") || stories.HasAssociation("writers") {
		t.Error("the association is not registered under its exact name")
	}
}

// A belongsTo whose entity has no property of the right type, or no
// foreign key column, is a set-up mistake found when the tables are made.
func TestBelongsToSetUpMistakes(t *testing.T) {
	stories := orm.NewTable[ormtest.Story](orm.TableConfig{Alias: "Stories"})
	authors := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors"})
	categories := orm.NewTable[ormtest.Category](orm.TableConfig{Alias: "Categories"})
	for name, add := range map[string]func(){
		"no property": func() { orm.AddBelongsTo(stories, "Writers", authors, orm.BelongsToConfig{}) },
		"wrong type": func() {
			orm.AddBelongsTo(stories, "Categories", categories, orm.BelongsToConfig{Property: "author", ForeignKey: []string{"author_id"}})
		},
		"no foreign key": func() {
			orm.AddBelongsTo(stories, "Parents", authors, orm.BelongsToConfig{Property: "author", ForeignKey: []string{"parent_id"}})
		},
		"no binding key": func() {
			orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{BindingKey: []string{"email"}})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			add()
		}()
	}
}

// Ports: ORM/Association/BelongsToTest::testCustomAlias
// Contain puts the row each foreign key points to in the association's
// property, and only there; a null key leaves it nil.
func TestBelongsToContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsTo(stories, "FooAuthors", authors, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})

		got, err := stories.Find().Contain("FooAuthors").OrderByAsc("Stories.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"mariano", "larry", "mariano", ""}
		for i, s := range got {
			name := ""
			if s.FooAuthor != nil {
				name = s.FooAuthor.Name
			}
			if name != want[i] || s.Author != nil {
				t.Errorf("story %d: foo_author %q, author %v", s.ID, name, s.Author)
			}
		}
		first, err := stories.Find().Contain("Authors").Where(map[string]any{"Stories.id": 2}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if first.Author == nil || first.Author.Name != "larry" || first.Author.ID != 3 {
			t.Errorf("author = %+v", first.Author)
		}
	})
}

// InnerJoinWith joins the target on the foreign key, so conditions can
// name the target's fields; LeftJoinWith keeps rows with no target.
func TestBelongsToJoinWith(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		got, err := stories.Find().InnerJoinWith("Authors").Where(map[string]any{"Authors.name": "mariano"}).OrderByAsc("Stories.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
			t.Errorf("stories by mariano = %+v", got)
		}
		n, err := stories.Find().LeftJoinWith("Authors").Where(map[string]any{"Authors.id IS": nil}).Count(ctx)
		if err != nil || n != 1 {
			t.Errorf("stories without author = %d, %v", n, err)
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testSaveAssociatedOnlyEntities
// Saving saves the target first and copies its key into the foreign key,
// in the source's transaction; with no target nothing is saved for it.
func TestBelongsToSaveAssociated(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})

		s := ormtest.MustNewEntity(t, stories, map[string]any{"title": "New"})
		if saved, err := stories.Save(ctx, s); err != nil || !saved || s.AuthorID != nil {
			t.Fatalf("saved %v, %v, author_id %v", saved, err, s.AuthorID)
		}
		if n, _ := authors.Find().Count(ctx); n != 4 {
			t.Errorf("a story without author saved an author: %d authors", n)
		}

		s = ormtest.MustNewEntity(t, stories, map[string]any{"title": "By Jose"})
		s.Author = &ormtest.Author{Name: "Jose"}
		s.SetDirty("author", true)
		if saved, err := stories.Save(ctx, s); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if s.Author.ID == 0 || s.AuthorID == nil || *s.AuthorID != s.Author.ID {
			t.Fatalf("author %+v, author_id %v", s.Author, s.AuthorID)
		}
		read, err := stories.Find().Contain("Authors").Where(map[string]any{"Stories.id": s.ID}).FirstOrFail(ctx)
		if err != nil || read.Author == nil || read.Author.Name != "Jose" {
			t.Fatalf("read back %+v, %v", read, err)
		}
	})
}

// A target that cannot be saved stops the save: neither row is written.
func TestBelongsToSaveAssociatedFails(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		authors.Rules().Add(orm.RuleInvoker[ormtest.Author]{Name: "never", Rule: ormtest.Never})

		s := ormtest.MustNewEntity(t, stories, map[string]any{"title": "Lost"})
		s.Author = &ormtest.Author{Name: "Nobody"}
		s.SetDirty("author", true)
		if saved, err := stories.Save(ctx, s); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if s.ID != 0 {
			t.Errorf("a failed save of a new entity keeps no key, got %d", s.ID)
		}
		if n, _ := stories.Find().Count(ctx); n != 4 {
			t.Errorf("%d stories", n)
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testCascadeDelete
// Deleting a row leaves the row it belongs to alone.
func TestBelongsToCascadeDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		s, err := stories.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := stories.Delete(ctx, s); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n, _ := authors.Find().Count(ctx); n != 4 {
			t.Errorf("%d authors after deleting a story", n)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInDomainRule, ORM/RulesCheckerIntegrationTest::testExistsInErrorWithArrayField, ORM/RulesCheckerIntegrationTest::testExistsInNullValue
// A foreign key must point at a row of the association's target; null
// (a nil pointer) points nowhere and passes.
func TestExistsIn(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		rules := stories.Rules()
		rules.Add(rules.ExistsIn([]string{"author_id"}, "Authors", ""))

		s := ormtest.MustNewEntity(t, stories, map[string]any{"title": "An Article", "author_id": 500})
		if saved, err := stories.Save(ctx, s); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if got := s.FieldErrors("author_id"); !reflect.DeepEqual(got, ormtest.ExistsInError) {
			t.Errorf("errors = %#v", got)
		}

		s = ormtest.MustNewEntity(t, stories, map[string]any{"title": "An Article", "author_id": nil})
		if saved, err := stories.Save(ctx, s); err != nil || !saved {
			t.Fatalf("null: saved %v, %v", saved, err)
		}
		if got := s.FieldErrors("author_id"); len(got) != 0 {
			t.Errorf("null: errors = %#v", got)
		}

		s = ormtest.MustNewEntity(t, stories, map[string]any{"title": "An Article", "author_id": 3})
		if saved, err := stories.Save(ctx, s); err != nil || !saved {
			t.Fatalf("existing author: saved %v, %v", saved, err)
		}
	})
}

// ExistsIn checks the key through the association's query, as
// Association::exists keeps the where clause of Association::find: an
// author the association's finder excludes does not exist for the rule,
// while the finder's limit (which would find nothing) is not kept. A
// finder the target lacks fails the check instead of being ignored.
func TestExistsInUsesAssociationFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, name := ormtest.SeedStories(t, kind, dsn)
		authors.AddFinder("named", func(q *orm.Query[ormtest.Author], args ...any) (*orm.Query[ormtest.Author], error) {
			return q.Where(map[string]any{"Authors.name !=": args[0]}).Limit(0), nil
		})
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{Finder: "named", FinderArgs: []any{"larry"}})
		rules := stories.Rules()
		rules.Add(rules.ExistsIn([]string{"author_id"}, "Authors", ""))

		s := ormtest.MustNewEntity(t, stories, map[string]any{"title": "By larry", "author_id": 3})
		if saved, err := stories.Save(ctx, s); err != nil || saved {
			t.Fatalf("excluded author: saved %v, %v", saved, err)
		}
		if got := s.FieldErrors("author_id"); !reflect.DeepEqual(got, ormtest.ExistsInError) {
			t.Errorf("excluded author: errors = %#v", got)
		}
		s = ormtest.MustNewEntity(t, stories, map[string]any{"title": "By mariano", "author_id": 1})
		if saved, err := stories.Save(ctx, s); err != nil || !saved {
			t.Fatalf("found author: saved %v, %v; errors %v", saved, err, s.Errors())
		}

		missing := orm.NewTable[ormtest.Story](orm.TableConfig{Alias: "Stories", Connection: name})
		orm.AddBelongsTo(missing, "Authors", authors, orm.BelongsToConfig{Finder: "nothing"})
		mrules := missing.Rules()
		mrules.Add(mrules.ExistsIn([]string{"author_id"}, "Authors", ""))
		s = ormtest.MustNewEntity(t, missing, map[string]any{"title": "By mariano", "author_id": 1})
		if saved, err := missing.Save(ctx, s); err == nil || saved {
			t.Errorf("unknown finder: saved %v, %v, want an error", saved, err)
		}
	})
}

// An association's conditions apply to the query its finder answers
// with, even one the finder made afresh instead of changing the one it
// was given (Association::find calls where() on find()'s result): a
// finder must not be a way around the association's conditions, on
// contain by select or join, or in ExistsIn.
func TestAssociationConditionsApplyToFreshFinderQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, name := ormtest.SeedStories(t, kind, dsn)
		authors.AddFinder("fresh", func(_ *orm.Query[ormtest.Author], _ ...any) (*orm.Query[ormtest.Author], error) {
			return authors.Find(), nil
		})
		cond := map[string]any{"Authors.name !=": "larry"}
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			contained := orm.NewTable[ormtest.Story](orm.TableConfig{Alias: "Stories", Connection: name})
			orm.AddBelongsTo(contained, "Authors", authors, orm.BelongsToConfig{Finder: "fresh", Conditions: cond, Strategy: strategy})
			rows, err := contained.Find().Contain("Authors").OrderBy("Stories.id").All(ctx)
			if err != nil {
				t.Fatalf("strategy %v: %v", strategy, err)
			}
			if len(rows) != 4 || rows[0].Author == nil || rows[0].Author.Name != "mariano" || rows[1].Author != nil {
				t.Errorf("strategy %v: first author %v, second author %v (larry, excluded by the conditions)", strategy, rows[0].Author, rows[1].Author)
			}
		}

		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{Finder: "fresh", Conditions: cond})
		rules := stories.Rules()
		rules.Add(rules.ExistsIn([]string{"author_id"}, "Authors", ""))
		s := ormtest.MustNewEntity(t, stories, map[string]any{"title": "By larry", "author_id": 3})
		if saved, err := stories.Save(ctx, s); err != nil || saved {
			t.Fatalf("excluded author: saved %v, %v", saved, err)
		}
		s = ormtest.MustNewEntity(t, stories, map[string]any{"title": "By mariano", "author_id": 1})
		if saved, err := stories.Save(ctx, s); err != nil || !saved {
			t.Fatalf("found author: saved %v, %v; errors %v", saved, err, s.Errors())
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInNotNullValueNewEntity, ORM/RulesCheckerIntegrationTest::testExistsInWithCleanFields
// A foreign key nobody set or changed (or explicitly marked clean with
// SetDirty(field, false)) is not checked.
func TestExistsInSkipsCleanFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, name := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		rules := stories.Rules()
		rules.Add(rules.ExistsIn([]string{"author_id"}, "Authors", ""))

		s, err := stories.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		ormtest.MustPatchEntity(t, stories, s, map[string]any{"title": "Foo"})
		bad := 1000
		s.AuthorID = &bad
		s.SetDirty("author_id", false)
		if saved, err := stories.Save(ctx, s); err != nil || !saved {
			t.Fatalf("saved %v, %v; errors %v", saved, err, s.Errors())
		}

		categories := orm.NewTable[ormtest.Category](orm.TableConfig{Alias: "Categories", Connection: name})
		orm.AddBelongsTo(categories, "Parents", categories, orm.BelongsToConfig{ForeignKey: []string{"parent_id"}, Property: "parent"})
		crules := categories.Rules()
		crules.Add(crules.ExistsIn([]string{"parent_id"}, "Parents", ""))
		c := &ormtest.Category{Name: "A Category"}
		if ok, err := crules.Check(ctx, c, orm.RulesCreate, nil); err != nil || !ok {
			t.Fatalf("check %v, %v", ok, err)
		}
		if got := c.FieldErrors("parent_id"); len(got) != 0 {
			t.Errorf("errors = %#v", got)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInInvalidAssociation
// Naming an association the table does not have is a mistake reported
// when the rule runs.
func TestExistsInInvalidAssociation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		rules := stories.Rules()
		rules.Add(rules.ExistsIn([]string{"author_id"}, "NotValid", ""))
		_, err := stories.Save(ctx, ormtest.MustNewEntity(t, stories, map[string]any{"title": "x", "author_id": 500}))
		if !errors.Is(err, orm.ErrInvalidExistsIn) {
			t.Fatalf("err = %v", err)
		}
		want := "orm: invalid rule: ExistsIn rule for `author_id` is invalid. `NotValid` is not associated with `Stories`"
		if err.Error() != want {
			t.Errorf("message %q", err.Error())
		}
	})
}

// Byline reads the stories table with a belongsTo keyed by the title.
type Byline struct {
	orm.Entity
	ID     int
	Title  string
	Author *ormtest.Author
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInWithBindingKey
// With a binding key the foreign key is compared with that column of the
// target, not its primary key.
func TestExistsInWithBindingKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, authors, name := ormtest.SeedStories(t, kind, dsn)
		bylines := orm.NewTable[Byline](orm.TableConfig{Alias: "Bylines", Table: "stories", Connection: name})
		orm.AddBelongsTo(bylines, "Authors", authors, orm.BelongsToConfig{ForeignKey: []string{"title"}, BindingKey: []string{"name"}})
		rules := bylines.Rules()
		rules.Add(rules.ExistsIn([]string{"title"}, "Authors", ""))

		b := ormtest.MustNewEntity(t, bylines, map[string]any{"title": "An Article"})
		if saved, err := bylines.Save(ctx, b); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if len(b.FieldErrors("title")) == 0 {
			t.Error("no error on title")
		}
		b = ormtest.MustNewEntity(t, bylines, map[string]any{"title": "larry"})
		if saved, err := bylines.Save(ctx, b); err != nil || !saved {
			t.Fatalf("larry: saved %v, %v", saved, err)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInRuleSingleInvocation
// The rule's error field can be changed: the error goes there only.
func TestExistsInErrorField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		rules := stories.Rules()
		rule := rules.ExistsIn([]string{"author_id"}, "Authors", "")
		rule.ErrorField = "other"
		rules.Add(rule)
		s := ormtest.MustNewEntity(t, stories, map[string]any{"title": "larry", "author_id": 500})
		if saved, err := stories.Save(ctx, s); err != nil || saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		if got := s.FieldErrors("other"); !reflect.DeepEqual(got, ormtest.ExistsInError) {
			t.Errorf("other: %#v", got)
		}
		if got := s.FieldErrors("author_id"); len(got) != 0 {
			t.Errorf("author_id: %#v", got)
		}
	})
}
