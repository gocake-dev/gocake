package containtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// keyAuthor is an author with the hasMany and hasOne the key checks load.
type keyAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []keyArticle
	Article  *keyArticle
}

// keyArticle is an article with its author and tags.
type keyArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Author   *keyAuthor
	Tags     []ormtest.JoinTag
}

// keyTables are the join fixtures with Authors hasMany Articles, a second
// Authors table hasOne Articles, and Articles belongsTo Authors (by
// select) and belongsToMany Tags.
type keyTables struct {
	authors, authorsOne *orm.Table[keyAuthor]
	articles            *orm.Table[keyArticle]
}

func seedKeyTables(t *testing.T, kind, dsn string) keyTables {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	kt := keyTables{
		authors:    orm.NewTable[keyAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name}),
		authorsOne: orm.NewTable[keyAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name}),
		articles:   orm.NewTable[keyArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name}),
	}
	orm.AddHasMany(kt.authors, "Articles", kt.articles, orm.HasManyConfig{Strategy: orm.StrategySelect})
	orm.AddHasOne(kt.authorsOne, "Articles", kt.articles, orm.HasOneConfig{Strategy: orm.StrategySelect})
	orm.AddBelongsTo(kt.articles, "Authors", kt.authors, orm.BelongsToConfig{Strategy: orm.StrategySelect})
	orm.AddBelongsToMany(kt.articles, "Tags", jt.Tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id"})
	return kt
}

// wantKeyNotSelected fails t unless err is ErrKeyNotSelected naming the
// association and the source.
func wantKeyNotSelected(t *testing.T, err error, association, source string) {
	t.Helper()
	if !errors.Is(err, orm.ErrKeyNotSelected) {
		t.Fatalf("err = %v, want ErrKeyNotSelected", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "`"+association+"`") || !strings.Contains(msg, "`"+source+"`") {
		t.Errorf("err = %q, want it to name %s and %s", msg, association, source)
	}
}

// Ports: ORM/Association/HasManyTest::testEagerloaderNoForeignKeys
// A hasMany matches its targets to the sources by the sources' binding
// key: a query that does not select it would give every source an empty
// list without saying why, so it fails naming the association and the
// table whose key is missing, by either strategy, for entities and rows.
func TestContainHasManyNeedsBindingKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		kt := seedKeyTables(t, kind, dsn)
		ctx := context.Background()
		q := func() *orm.Query[keyAuthor] {
			return kt.authors.Find().Select("Authors.name").Where(map[string]any{"Authors.id": 1})
		}
		_, err := q().Contain("Articles").First(ctx)
		wantKeyNotSelected(t, err, "Articles", "Authors")
		_, err = q().Contain("Articles").AllRows(ctx)
		wantKeyNotSelected(t, err, "Articles", "Authors")
		_, err = q().ContainWithOptions("Articles", orm.ContainOptions{Strategy: orm.StrategySubquery}).All(ctx)
		wantKeyNotSelected(t, err, "Articles", "Authors")

		got, err := q().Select("Authors.id").Contain("Articles").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Articles) != 2 {
			t.Errorf("articles = %v, want mariano's two", got.Articles)
		}
		rows, err := kt.authors.Find().Select("name").SelectAs("Authors__id", "Authors.id").Where(map[string]any{"Authors.id": 1}).Contain("Articles").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if arts, _ := rows[0]["articles"].([]map[string]any); len(arts) != 2 {
			t.Errorf("rows = %v, want mariano's two articles", rows)
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testAttachToNoForeignKeySelect
// A belongsTo read by select finds each source's target by the source's
// foreign key: selected, the author is loaded; not selected, the query
// fails instead of leaving every author nil. Joined, the key is not
// needed, since the join reads the target's selected columns in the same
// row.
func TestContainBelongsToNeedsForeignKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		kt := seedKeyTables(t, kind, dsn)
		ctx := context.Background()
		got, err := kt.articles.Find().Select("Articles.title", "Articles.author_id").Where(map[string]any{"Articles.id": 1}).Contain("Authors").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.Author == nil || got.Author.ID != 1 {
			t.Fatalf("author = %+v, want author 1", got.Author)
		}
		_, err = kt.articles.Find().Select("Articles.title").Where(map[string]any{"Articles.id": 1}).Contain("Authors").First(ctx)
		wantKeyNotSelected(t, err, "Authors", "Articles")
		_, err = kt.articles.Find().Select("Articles.title").Where(map[string]any{"Articles.id": 1}).Contain("Authors").AllRows(ctx)
		wantKeyNotSelected(t, err, "Authors", "Articles")

		joined, err := kt.articles.Find().Select("Articles.title", "Authors.name").Where(map[string]any{"Articles.id": 1}).
			ContainWithOptions("Authors", orm.ContainOptions{Strategy: orm.StrategyJoin}).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if joined.Author == nil || joined.Author.Name != "mariano" {
			t.Errorf("joined author = %+v, want mariano", joined.Author)
		}
	})
}

// A hasOne read by select and a belongsToMany match their targets by the
// source's binding key (the primary key for belongsToMany): without it
// selected the query fails, as entities and as rows, rather than leaving
// the properties empty.
func TestContainHasOneAndBelongsToManyNeedBindingKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		kt := seedKeyTables(t, kind, dsn)
		ctx := context.Background()
		_, err := kt.authorsOne.Find().Select("Authors.name").Contain("Articles").All(ctx)
		wantKeyNotSelected(t, err, "Articles", "Authors")
		_, err = kt.authorsOne.Find().Select("Authors.name").Contain("Articles").AllRows(ctx)
		wantKeyNotSelected(t, err, "Articles", "Authors")
		one, err := kt.authorsOne.Find().Select("Authors.id", "Authors.name").Where(map[string]any{"Authors.id": 3}).Contain("Articles").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if one.Article == nil || one.Article.ID != 2 {
			t.Errorf("larry's article = %+v, want article 2", one.Article)
		}

		_, err = kt.articles.Find().Select("Articles.title").Contain("Tags").All(ctx)
		wantKeyNotSelected(t, err, "Tags", "Articles")
		_, err = kt.articles.Find().Select("Articles.title").ContainWithOptions("Tags", orm.ContainOptions{Strategy: orm.StrategySubquery}).AllRows(ctx)
		wantKeyNotSelected(t, err, "Tags", "Articles")
		art, err := kt.articles.Find().Select("Articles.id", "Articles.title").Where(map[string]any{"Articles.id": 1}).Contain("Tags").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(art.Tags) != 2 {
			t.Errorf("article 1 tags = %v, want two", art.Tags)
		}
	})
}
