package containtest

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testContainResultFetchingOneLevel
// A contained belongsTo gives the same rows whether it is joined (the
// default) or read by a query of its own: an application can switch the
// strategy for performance without changing what a page shows.
func TestContainResultFetchingOneLevel(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			articles := orm.NewTable[ormtest.JoinArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
			assoc := orm.AddBelongsTo(articles, "authors", jt.Authors, orm.BelongsToConfig{Strategy: strategy})
			if assoc.Strategy() != strategy {
				t.Errorf("Strategy() = %q, want %q", assoc.Strategy(), strategy)
			}
			rows, err := articles.Find().Contain("authors").OrderBy(map[string]any{"Articles.id": "asc"}).AllRows(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			article := func(id, author int64, title, name string) map[string]any {
				return map[string]any{"id": id, "title": title + " Article", "body": title + " Article Body", "author_id": author,
					"published": "Y", "author": map[string]any{"id": author, "name": name}}
			}
			want := []map[string]any{article(1, 1, "First", "mariano"), article(2, 3, "Second", "larry"), article(3, 1, "Third", "mariano")}
			if !reflect.DeepEqual(rows, want) {
				t.Errorf("%s: rows = %v\nwant %v", strategy, rows, want)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainSelectedFields
// A joined belongsTo can be ordered by and selected from in the main
// query: selecting only the author's id reads just that into each
// article's author, in the author order asked for.
func TestContainSelectedFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		articles, err := jt.Articles.Find().Contain("Authors").OrderByAsc("Authors.id").Select("Authors.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var ids []int
		for _, a := range articles {
			if a.Author == nil {
				t.Fatalf("article %+v has no author", a)
			}
			if a.Author.Name != "" || a.ID != 0 {
				t.Errorf("article %+v: only the author's id should be read", a)
			}
			ids = append(ids, a.Author.ID)
		}
		if want := []int{1, 1, 3}; !reflect.DeepEqual(ids, want) {
			t.Errorf("author ids = %v, want %v", ids, want)
		}
	})
}

// ciLink is an articles_tags row that belongs to its article.
type ciLink struct {
	orm.Entity
	ArticleID int
	TagID     int
	Article   *ormtest.JoinArticle
}

// Ports: ORM/Query/SelectQueryTest::testContainInAssociationQuery
// A contain builder of a joined association may contain the target's
// own belongsTo: both are joined, the main query can order by the first,
// and each row gets its article with the article's author inside.
func TestContainInAssociationQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		links := orm.NewTable[ciLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddBelongsTo(links, "Articles", jt.Articles, orm.BelongsToConfig{})
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		q := links.Find().OrderBy(map[string]any{"Articles.id": "ASC"}).ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Contain("Authors")
		})
		found, err := q.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, l := range found {
			if l.Article == nil || l.Article.Author == nil {
				t.Fatalf("link %+v lacks its article's author", l)
			}
			names = append(names, l.Article.Author.Name)
		}
		if want := []string{"mariano", "mariano", "larry", "larry"}; !reflect.DeepEqual(names, want) {
			t.Errorf("names = %v, want %v", names, want)
		}
		sql, err := q.SQL(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(sql, "LEFT JOIN") != 2 {
			t.Errorf("SQL = %s, want both associations joined", sql)
		}
	})
}

// Ports: ORM/AssociationTest::testInvalidStrategy
// A strategy a belongsTo or hasOne cannot load with is a set-up mistake,
// caught when the association is added.
func TestInvalidStrategy(t *testing.T) {
	articles := orm.NewTable[ormtest.JoinArticle](orm.TableConfig{Alias: "Articles"})
	authors := orm.NewTable[ormtest.JoinAuthor](orm.TableConfig{Alias: "Authors"})
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), `invalid strategy "anotherThing"`) {
			t.Errorf("recover() = %v, want the invalid strategy panic", r)
		}
	}()
	orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{Strategy: "anotherThing"})
}

// A joined belongsTo whose row is missing (a LEFT join of NULLs) leaves
// the property nil, in entities and rows; JoinType INNER drops the
// source instead; a path below a joined association that cannot be
// joined (a belongsToMany) is loaded into the joined targets afterwards.
func TestContainJoinNullsInnerAndNested(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		c, _ := datasource.Get(jt.Name)
		if _, err := c.(*database.Connection).Execute(context.Background(), "INSERT INTO comments (article_id, user_id, comment) VALUES (99, 1, 'Orphan')"); err != nil {
			t.Fatal(err)
		}
		ormtest.TagArticles(jt)
		orm.AddBelongsTo(jt.Comments, "Articles", jt.Articles, orm.BelongsToConfig{Property: "article"})
		ctx := context.Background()
		found, err := jt.Comments.Find().Contain("Articles.Tags").OrderByAsc("Comments.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 3 || found[2].Article != nil {
			t.Fatalf("comments = %+v, want 3 with the orphan's article nil", found)
		}
		var tags []string
		for _, tag := range found[0].Article.Tags {
			tags = append(tags, tag.Name)
		}
		if want := []string{"tag1", "tag2"}; !reflect.DeepEqual(tags, want) {
			t.Errorf("first article's tags = %v, want %v", tags, want)
		}
		rows, err := jt.Comments.Find().Contain("Articles.Tags").OrderByAsc("Comments.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := rows[2]["article"]; !ok || v != nil {
			t.Errorf("orphan row article = %v (present %v), want nil", v, ok)
		}
		if tags := rows[1]["article"].(map[string]any)["tags"].([]map[string]any); len(tags) != 2 {
			t.Errorf("second article's tags = %v, want 2", tags)
		}

		inner := orm.NewTable[ormtest.JoinComment](orm.TableConfig{Alias: "Comments", Connection: jt.Name})
		orm.AddBelongsTo(inner, "Articles", jt.Articles, orm.BelongsToConfig{Property: "article", JoinType: database.JoinInner})
		n, err := inner.Find().Contain("Articles").Count(ctx)
		if err != nil || n != 2 {
			t.Errorf("count with an INNER contain = %d, %v; want 2", n, err)
		}
	})
}

// A hasOne is joined too, and the builder of a join call may contain
// the associations of a belongsTo configured with StrategySelect, which
// is not loaded by joining.
func TestContainJoinHasOneAndSelectStrategyJoin(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := context.Background()
		comment := orm.NewTable[ormtest.JoinComment](orm.TableConfig{Alias: "Comments", Connection: jt.Name})
		type hoAuthor struct {
			orm.Entity
			ID      int
			Name    string
			Comment *ormtest.JoinComment
		}
		authors := orm.NewTable[hoAuthor](orm.TableConfig{Alias: "Authors", Connection: jt.Name})
		orm.AddHasOne(authors, "Comments", comment, orm.HasOneConfig{Property: "comment", ForeignKey: []string{"user_id"}})
		found, err := authors.Find().Contain("Comments").Where(map[string]any{"Comments.id IS NOT": nil}).OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 2 || found[0].Comment.Comment != "First Comment for Second Article" || found[1].Comment.UserID != 2 {
			t.Errorf("authors = %+v, want mariano and nate with their comments", found)
		}

		orm.AddBelongsTo(jt.Comments, "Articles", jt.Articles, orm.BelongsToConfig{Property: "article", Strategy: orm.StrategySelect})
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		got, err := jt.Comments.Find().InnerJoinWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Contain("Authors").Where(map[string]any{"Articles.id": 2})
		}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Article == nil || got[0].Article.Author == nil || got[0].Article.Author.Name != "larry" {
			t.Errorf("comments = %+v, want the second article's comment with its article and author", got)
		}
	})
}
