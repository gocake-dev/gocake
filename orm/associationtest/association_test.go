package associationtest

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/orm"
)

// assocTestTables are tables without a connection, enough for what an
// association decides when it is added.
func assocTestTables() (*orm.Table[ormtest.JoinArticle], *orm.Table[ormtest.JoinAuthor], *orm.Table[ormtest.JoinTranslation]) {
	return orm.NewTable[ormtest.JoinArticle](orm.TableConfig{Alias: "Articles"}),
		orm.NewTable[ormtest.JoinAuthor](orm.TableConfig{Alias: "Authors"}),
		orm.NewTable[ormtest.JoinTranslation](orm.TableConfig{Alias: "Translations"})
}

// Ports: ORM/AssociationTest::testSetForeignKey, ORM/AssociationTest::testSetBindingKey, ORM/AssociationTest::testBindingKeyDefault, ORM/AssociationTest::testBindingDefaultNoOwningSide, ORM/AssociationTest::testSetProperty
// An association's keys and property default from the tables and its
// name, and a configured value replaces the default: the binding key is
// the source's primary key on the owning side (hasOne, hasMany) and the
// target's on the other (belongsTo). Joins and saves are built from these.
func TestAssociationKeysAndPropertyDefaults(t *testing.T) {
	articles, authors, _ := assocTestTables()
	belongs := orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
	if got := belongs.Config(); !slices.Equal(got.ForeignKey, []string{"author_id"}) || !slices.Equal(got.BindingKey, []string{"id"}) || got.Property != "author" {
		t.Errorf("belongsTo defaults = %q %q %q, want author_id id author", got.ForeignKey, got.BindingKey, got.Property)
	}
	many := orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{})
	if got := many.Config(); !slices.Equal(got.ForeignKey, []string{"author_id"}) || !slices.Equal(got.BindingKey, []string{"id"}) || got.Property != "articles" {
		t.Errorf("hasMany defaults = %q %q %q, want author_id id articles", got.ForeignKey, got.BindingKey, got.Property)
	}

	articles, authors, _ = assocTestTables()
	belongs = orm.AddBelongsTo(articles, "Writers", authors, orm.BelongsToConfig{
		ForeignKey: []string{"author_id"}, BindingKey: []string{"name"}, Property: "author",
	})
	if !slices.Equal(belongs.ForeignKey(), []string{"author_id"}) || !slices.Equal(belongs.BindingKey(), []string{"name"}) || belongs.Property() != "author" {
		t.Errorf("belongsTo configured = %q %q %q, want author_id name author", belongs.ForeignKey(), belongs.BindingKey(), belongs.Property())
	}
	if belongs.Name() != "Writers" {
		t.Errorf("Name() = %q, want Writers", belongs.Name())
	}
}

// Ports: ORM/AssociationTest::testPropertyNameClash
// A property that names one of the source's columns is a mistake CakePHP
// warns about at run time; a Go entity cannot hold an association in a
// column's field, so adding it panics.
func TestAssociationPropertyNameClash(t *testing.T) {
	articles, authors, _ := assocTestTables()
	defer func() {
		r, _ := recover().(string)
		if !strings.Contains(r, `association property "title"`) {
			t.Errorf("recover() = %q, want the missing property panic", r)
		}
	}()
	orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{Property: "title"})
}

// Ports: ORM/AssociationTest::testSetStrategy, ORM/AssociationTest::testCanBeJoined, ORM/AssociationTest::testSetJoinType
// belongsTo and hasOne join by default with a LEFT join (canBeJoined),
// and may be told to select or to INNER join; the to-many kinds select
// by default and may use a subquery.
func TestAssociationStrategyAndJoinType(t *testing.T) {
	articles, authors, translations := assocTestTables()
	belongs := orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
	if belongs.Strategy() != orm.StrategyJoin || belongs.Config().JoinType != database.JoinLeft {
		t.Errorf("belongsTo = %q %q, want join LEFT", belongs.Strategy(), belongs.Config().JoinType)
	}
	one := orm.AddHasOne(articles, "Translations", translations, orm.HasOneConfig{ForeignKey: []string{"id"}, Strategy: orm.StrategySelect})
	if one.Strategy() != orm.StrategySelect {
		t.Errorf("hasOne strategy = %q, want select", one.Strategy())
	}
	many := orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{})
	if many.Strategy() != orm.StrategySelect {
		t.Errorf("hasMany strategy = %q, want select", many.Strategy())
	}

	articles, authors, _ = assocTestTables()
	belongs = orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{JoinType: database.JoinInner})
	if belongs.Strategy() != orm.StrategyJoin || belongs.Config().JoinType != database.JoinInner {
		t.Errorf("belongsTo = %q %q, want join INNER", belongs.Strategy(), belongs.Config().JoinType)
	}
	many = orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{Strategy: orm.StrategySubquery})
	if many.Strategy() != orm.StrategySubquery {
		t.Errorf("hasMany strategy = %q, want subquery", many.Strategy())
	}
}

// Ports: ORM/AssociationTest::testSetConditions, ORM/AssociationTest::testSetFinderMethod, ORM/AssociationTest::testFinderInConstructor, ORM/AssociationTest::testSetCascadeCallbacks
// What an association was given is what it reads its targets with: the
// conditions, the finder ("all" unless one is named) and whether a
// dependent delete runs each target's callbacks (not by default).
func TestAssociationConditionsFinderCascade(t *testing.T) {
	articles, authors, _ := assocTestTables()
	many := orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{})
	if got := many.Config(); got.Finder != "all" || got.Conditions != nil || got.CascadeCallbacks {
		t.Errorf("hasMany defaults = finder %q conditions %v cascade %v, want all, none, false", got.Finder, got.Conditions, got.CascadeCallbacks)
	}

	articles, authors, _ = assocTestTables()
	conds := map[string]any{"Articles.published": "Y"}
	many = orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{
		Conditions: conds, Finder: "published", CascadeCallbacks: true,
	})
	got := many.Config()
	if !reflect.DeepEqual(got.Conditions, conds) || got.Finder != "published" || !got.CascadeCallbacks {
		t.Errorf("hasMany configured = finder %q conditions %v cascade %v", got.Finder, got.Conditions, got.CascadeCallbacks)
	}
	belongs := orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
	if belongs.Config().Finder != "all" {
		t.Errorf("belongsTo finder = %q, want all", belongs.Config().Finder)
	}
}

// Ports: ORM/AssociationTest::testSetTarget, ORM/AssociationTest::testSetSource
// The association keeps the tables it was added between: its Source is
// the table that has it, its Target the one it reads.
func TestAssociationSourceAndTarget(t *testing.T) {
	articles, authors, _ := assocTestTables()
	belongs := orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
	if belongs.Source() != articles || belongs.Target() != authors {
		t.Error("belongsTo Source/Target are not the tables it was added with")
	}
	many := orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{})
	if many.Source() != authors || many.Target() != articles {
		t.Error("hasMany Source/Target are not the tables it was added with")
	}
	if got, err := articles.GetAssociation("Authors"); err != nil || got != orm.Association(belongs) {
		t.Errorf("GetAssociation(Authors) = %v, %v; want the association", got, err)
	}
}

// Ports: ORM/AssociationTest::testCustomFinderWithTypedArgs
// The association's finder gets its FinderArgs, and its own default when
// there are none: a finder that takes an argument can be configured once
// on the association instead of at each query.
func TestAssociationFinderArgs(t *testing.T) {
	var got []any
	finderOf := func() (*orm.Table[ormtest.JoinArticle], *orm.Table[ormtest.JoinAuthor]) {
		articles, authors, _ := assocTestTables()
		articles.AddFinder("publishedWithArgOnly", func(q *orm.Query[ormtest.JoinArticle], args ...any) (*orm.Query[ormtest.JoinArticle], error) {
			what := any("worked")
			if len(args) > 0 {
				what = args[0]
			}
			got = append(got, what)
			return q.Where(map[string]any{"Articles.published": what}), nil
		})
		return articles, authors
	}

	articles, authors := finderOf()
	many := orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{Finder: "publishedWithArgOnly", FinderArgs: []any{"custom"}})
	many.Find()
	articles, authors = finderOf()
	many = orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{Finder: "publishedWithArgOnly"})
	many.Find()
	if want := []any{"custom", "worked"}; !reflect.DeepEqual(got, want) {
		t.Errorf("finder arguments = %v, want %v", got, want)
	}
}
