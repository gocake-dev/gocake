package rulestest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// siteRuleCase saves a new site article (id 10 plus its index) whose composite foreign
// key (author_id, site_id) points at site_authors' (id, site_id), with
// the rule rule builds, and says what the save must do.
type siteRuleCase struct {
	name     string
	authorID *int
	siteID   int
	rule     func(rules *orm.RulesChecker[ormtest.RuledArticle], authors *orm.Table[ormtest.SiteAuthor]) orm.RuleInvoker[ormtest.RuledArticle]
	saved    bool
	// message is the error expected on author_id, the only field with
	// one, when the save fails ("" for none checked).
	message string
}

// runSiteRuleCases runs each case on a fresh copy of the composite-key
// fixtures, with SiteArticles belonging to SiteAuthors.
func runSiteRuleCases(t *testing.T, cases []siteRuleCase) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, authors, name := ormtest.SeedCompositeKeys(t, kind, dsn)
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				ctx := context.Background()
				articles := orm.NewTable[ormtest.RuledArticle](orm.TableConfig{Alias: "SiteArticles", Table: "site_articles", Connection: name, PrimaryKey: []string{"id", "site_id"}})
				orm.AddBelongsTo(articles, "SiteAuthors", authors, orm.BelongsToConfig{ForeignKey: []string{"author_id", "site_id"}})
				rules := articles.Rules()
				rules.Add(c.rule(rules, authors))
				title := "New Site Article"
				a := &ormtest.RuledArticle{ID: 10 + i, AuthorID: c.authorID, SiteID: c.siteID, Title: &title}
				saved, err := articles.Save(ctx, a)
				if err != nil || saved != c.saved {
					t.Fatalf("saved %v, %v; want %v (errors %v)", saved, err, c.saved, a.Errors())
				}
				if c.saved || c.message == "" {
					return
				}
				want := validation.Errors{"author_id": {{Rule: "_existsIn", Message: c.message}}}
				if got := a.Errors(); !reflect.DeepEqual(got, want) {
					t.Errorf("errors = %#v", got)
				}
			})
		}
	})
}

// existsIn and existsInNullable are the checker's two methods on the
// composite key, with message.
func existsIn(message string) func(*orm.RulesChecker[ormtest.RuledArticle], *orm.Table[ormtest.SiteAuthor]) orm.RuleInvoker[ormtest.RuledArticle] {
	return func(rules *orm.RulesChecker[ormtest.RuledArticle], _ *orm.Table[ormtest.SiteAuthor]) orm.RuleInvoker[ormtest.RuledArticle] {
		return rules.ExistsIn([]string{"author_id", "site_id"}, "SiteAuthors", message)
	}
}

// Ports: ORM/Rule/ExistsInNullableTest::testAllowNullableNullsDefaultValue, ORM/Rule/ExistsInNullableTest::testAllowNullableNullsCanBeOverridden, ORM/Rule/ExistsInNullableTest::testAllKeysSet, ORM/Rule/ExistsInNullableTest::testInvalidKey, ORM/Rule/ExistsInNullableTest::testInvalidKeys, ORM/Rule/ExistsInNullableTest::testCustomMessage
// The nullable rule object checks a composite key with a null part on
// its other parts only (site 1 exists), and still fails a key whose set
// parts point nowhere; without AllowNullableNulls the null part is
// compared with IS NULL and nothing matches.
func TestExistsInNullableRule(t *testing.T) {
	runSiteRuleCases(t, []siteRuleCase{
		{name: "null author", authorID: nil, siteID: 1, rule: ormtest.NullableRule(""), saved: true},
		{name: "overridden", authorID: nil, siteID: 1, saved: false, rule: func(rules *orm.RulesChecker[ormtest.RuledArticle], _ *orm.Table[ormtest.SiteAuthor]) orm.RuleInvoker[ormtest.RuledArticle] {
			return orm.RuleInvoker[ormtest.RuledArticle]{Rule: rules.ExistsInRule([]string{"author_id", "site_id"}, orm.ExistsInConfig{Association: "SiteAuthors"})}
		}},
		{name: "all keys set", authorID: ormtest.Intp(1), siteID: 1, rule: ormtest.NullableRule(""), saved: true},
		{name: "invalid key", authorID: ormtest.Intp(99999999), siteID: 1, rule: ormtest.NullableRule("will error"), message: "will error"},
		{name: "invalid keys", authorID: ormtest.Intp(99999999), siteID: 99999999, rule: ormtest.NullableRule("will error"), message: "will error"},
		{name: "custom message", authorID: ormtest.Intp(99999999), siteID: 1, rule: ormtest.NullableRule("Custom error message"), message: "Custom error message"},
	})
}

// Ports: ORM/Rule/ExistsInNullableTest::testWithTableObject, ORM/Rule/ExistsInNullableTest::testUsingRulesCheckerMethod, ORM/Rule/ExistsInNullableTest::testUsingRulesCheckerMethodWithCustomMessage, ORM/RulesCheckerIntegrationTest::testExistsInNullableMethod, ORM/RulesCheckerIntegrationTest::testExistsInNullableMethodWithValidValues, ORM/RulesCheckerIntegrationTest::testExistsInNullableMethodWithInvalidValues
// ExistsInNullable is the checker's shorthand for the nullable rule; the
// rule also checks against a table given directly (its primary key),
// with no association between the two.
func TestExistsInNullableMethod(t *testing.T) {
	runSiteRuleCases(t, []siteRuleCase{
		{name: "table object", authorID: nil, siteID: 1, saved: true, rule: func(rules *orm.RulesChecker[ormtest.RuledArticle], authors *orm.Table[ormtest.SiteAuthor]) orm.RuleInvoker[ormtest.RuledArticle] {
			return orm.RuleInvoker[ormtest.RuledArticle]{Rule: rules.ExistsInRule([]string{"author_id", "site_id"}, orm.ExistsInConfig{Table: authors, AllowNullableNulls: true})}
		}},
		{name: "table object, invalid", authorID: ormtest.Intp(99999999), siteID: 1, saved: false, rule: func(rules *orm.RulesChecker[ormtest.RuledArticle], authors *orm.Table[ormtest.SiteAuthor]) orm.RuleInvoker[ormtest.RuledArticle] {
			return orm.RuleInvoker[ormtest.RuledArticle]{Rule: rules.ExistsInRule([]string{"author_id", "site_id"}, orm.ExistsInConfig{Table: authors, AllowNullableNulls: true})}
		}},
		{name: "method", authorID: nil, siteID: 1, rule: ormtest.ExistsInNullable(""), saved: true},
		{name: "method, custom message", authorID: ormtest.Intp(99999999), siteID: 1, rule: ormtest.ExistsInNullable("Custom message via method"), message: "Custom message via method"},
		{name: "method, valid values", authorID: ormtest.Intp(1), siteID: 1, rule: ormtest.ExistsInNullable(""), saved: true},
		{name: "method, invalid values", authorID: ormtest.Intp(99999999), siteID: 1, rule: ormtest.ExistsInNullable(""), message: "This value does not exist"},
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInNullableMethodWithCustomMessage, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOn, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOff, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsDefaultValue, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsCustomMessage, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOnAllKeysSet
// CakePHP's existsIn with allowNullableNulls on is ExistsInNullable,
// off (the default) ExistsIn: a key with a null part passes only with
// it on.
func TestExistsInAllowNullableNulls(t *testing.T) {
	runSiteRuleCases(t, []siteRuleCase{
		{name: "nullable method, custom message", authorID: ormtest.Intp(99999999), siteID: 1, rule: ormtest.ExistsInNullable("Custom nullable message"), message: "Custom nullable message"},
		{name: "on", authorID: nil, siteID: 1, rule: ormtest.ExistsInNullable(""), saved: true},
		{name: "off", authorID: nil, siteID: 1, rule: existsIn(""), saved: false},
		{name: "default", authorID: nil, siteID: 1, rule: existsIn(""), message: "This value does not exist"},
		{name: "custom message", authorID: nil, siteID: 1, rule: existsIn("Niente"), message: "Niente"},
		{name: "on, all keys set", authorID: ormtest.Intp(1), siteID: 1, rule: ormtest.ExistsInNullable(""), saved: true},
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOffAllKeysSet, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOnAllKeysCustomMessage, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOnInvalidKey, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOnInvalidKeys, ORM/RulesCheckerIntegrationTest::testExistsInAllowNullableNullsOnInvalidKeySecond
// A complete key is checked whole either way: an unknown author or site
// fails it, whichever part is wrong.
func TestExistsInCompositeKeySet(t *testing.T) {
	runSiteRuleCases(t, []siteRuleCase{
		{name: "off, all keys set", authorID: ormtest.Intp(1), siteID: 1, rule: existsIn(""), saved: true},
		{name: "on, all keys, custom message", authorID: ormtest.Intp(1), siteID: 1, rule: ormtest.ExistsInNullable("will not error"), saved: true},
		{name: "on, invalid key", authorID: ormtest.Intp(99999999), siteID: 1, rule: ormtest.ExistsInNullable("will error"), message: "will error"},
		{name: "on, invalid keys", authorID: ormtest.Intp(99999999), siteID: 99999999, rule: ormtest.ExistsInNullable("will error"), message: "will error"},
		{name: "on, invalid second key", authorID: ormtest.Intp(1), siteID: 99999999, rule: ormtest.ExistsInNullable("will error"), message: "will error"},
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInDomainRuleWithObject, ORM/RulesCheckerIntegrationTest::testExistsInDomainRuleWithAssociationConditions, ORM/RulesCheckerIntegrationTest::testExistsInAliasPrefix
// The rule looks in a table given directly as well as through an
// association, whose conditions then apply (mariano is excluded); its
// conditions name the target's alias, so a join the target's beforeFind
// adds of the same table does not make them ambiguous.
func TestExistsInRepositories(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		stories, authors, name := ormtest.SeedStories(t, kind, dsn)
		rules := stories.Rules()
		rules.Add(orm.RuleInvoker[ormtest.Story]{
			Name: "_existsIn", ErrorField: "author_id", Message: "Nope",
			Rule: rules.ExistsInRule([]string{"author_id"}, orm.ExistsInConfig{Table: authors}),
		})
		s := ormtest.MustNewEntity(t, stories, map[string]any{"title": "An Article", "author_id": 500})
		if saved, err := stories.Save(ctx, s); err != nil || saved {
			t.Fatalf("table object: saved %v, %v", saved, err)
		}
		if got, want := s.FieldErrors("author_id"), (validation.FieldErrors{{Rule: "_existsIn", Message: "Nope"}}); !reflect.DeepEqual(got, want) {
			t.Errorf("table object: errors = %#v", got)
		}

		conditioned := orm.NewTable[ormtest.Story](orm.TableConfig{Alias: "Stories", Connection: name})
		orm.AddBelongsTo(conditioned, "Authors", authors, orm.BelongsToConfig{Conditions: map[string]any{"Authors.name !=": "mariano"}})
		crules := conditioned.Rules()
		crules.Add(crules.ExistsIn([]string{"author_id"}, "Authors", ""))
		s = ormtest.MustNewEntity(t, conditioned, map[string]any{"title": "An Article", "author_id": 1})
		if saved, err := conditioned.Save(ctx, s); err != nil || saved {
			t.Fatalf("conditions: saved %v, %v", saved, err)
		}
		if got := s.FieldErrors("author_id"); !reflect.DeepEqual(got, ormtest.ExistsInError) {
			t.Errorf("conditions: errors = %#v", got)
		}

		joined := orm.NewTable[ormtest.Story](orm.TableConfig{Alias: "Stories", Connection: name})
		prefixed := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors", Connection: name})
		prefixed.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.Author], _ bool) error {
			q.Join(database.JoinLeft, "authors", "a2", "1 = 1")
			return nil
		})
		orm.AddBelongsTo(joined, "Authors", prefixed, orm.BelongsToConfig{})
		jrules := joined.Rules()
		jrules.Add(jrules.ExistsIn([]string{"author_id"}, "Authors", ""))
		s = ormtest.MustNewEntity(t, joined, map[string]any{"title": "An Article", "author_id": 500})
		if saved, err := joined.Save(ctx, s); err != nil || saved {
			t.Fatalf("alias prefix: saved %v, %v", saved, err)
		}
		if got := s.FieldErrors("author_id"); !reflect.DeepEqual(got, ormtest.ExistsInError) {
			t.Errorf("alias prefix: errors = %#v", got)
		}
	})
}

// Storyteller is an authors row with its stories.
type Storyteller struct {
	orm.Entity
	ID      int
	Name    string
	Stories []ToldStory
}

// ToldStory is a stories row that belongs to its Storyteller.
type ToldStory struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Writer   *Storyteller
}

// Ports: ORM/RulesCheckerIntegrationTest::testExistsInHasManyNewEntities, ORM/RulesCheckerIntegrationTest::testExistsInHasManyNewEntitiesViaAssociation, ORM/RulesCheckerIntegrationTest::testAvoidExistsInOnAutomaticSaving
// The stories a writer's hasMany saves get their foreign key from the
// association, so their ExistsIn rule on the writers table (given
// directly or through their belongsTo) is not checked during that save:
// even a key pointing nowhere passes there, and fails outside it.
func TestExistsInSkippedForHasManySource(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, name := ormtest.SeedStories(t, kind, dsn)
		stories := orm.NewTable[ToldStory](orm.TableConfig{Alias: "Stories", Connection: name})
		writers := orm.NewTable[Storyteller](orm.TableConfig{Alias: "Writers", Table: "authors", Connection: name})
		orm.AddHasMany(writers, "Stories", stories, orm.HasManyConfig{ForeignKey: []string{"author_id"}})
		orm.AddBelongsTo(stories, "Writers", writers, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		rules := stories.Rules()
		rules.Add(orm.RuleInvoker[ToldStory]{Name: "byTable", Rule: rules.ExistsInRule([]string{"author_id"}, orm.ExistsInConfig{Table: writers})})
		rules.Add(rules.ExistsIn([]string{"author_id"}, "Writers", ""))
		probe := rules.ExistsIn([]string{"author_id"}, "Writers", "")
		probed := 0
		rules.Add(orm.RuleInvoker[ToldStory]{Name: "probe", Rule: func(ctx context.Context, s *ToldStory) (bool, error) {
			id := s.AuthorID
			s.AuthorID = ormtest.Intp(5000)
			s.SetDirty("author_id", true)
			ok, err := probe.Rule(ctx, s)
			s.AuthorID = id
			if err != nil || !ok {
				t.Errorf("ExistsIn on the source being saved = %v, %v; want true", ok, err)
			}
			probed++
			return true, nil
		}})

		w := ormtest.MustNewEntity(t, writers, map[string]any{"name": "new writer"})
		w.Stories = []ToldStory{
			*ormtest.MustNewEntity(t, stories, map[string]any{"title": "comment 1"}),
			*ormtest.MustNewEntity(t, stories, map[string]any{"title": "comment 2"}),
		}
		w.SetDirty("stories", true)
		if saved, err := writers.Save(ctx, w); err != nil || !saved {
			t.Fatalf("saved %v, %v; errors %v", saved, err, w.Errors())
		}
		if probed != 2 || w.Stories[0].AuthorID == nil || *w.Stories[0].AuthorID != w.ID {
			t.Errorf("probed %d stories, author %v of writer %d", probed, w.Stories[0].AuthorID, w.ID)
		}

		s := &ToldStory{Title: "alone", AuthorID: ormtest.Intp(5000)}
		if ok, err := probe.Rule(ctx, s); err != nil || ok {
			t.Errorf("ExistsIn outside the hasMany save = %v, %v; want false", ok, err)
		}
	})
}
