package containtest

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testMatchingDotNotation
// Matching a dotted path reads every table it joins into _matchingData:
// the article, the tag and the junction row that linked them, so that a
// page listing authors by tag can show which article and tag matched.
func TestMatchingDotNotation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		rows, err := m.Authors.Find().Matching("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Tags.id": 2})
		}).AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{{
			"id": int64(1), "name": "mariano",
			"_matchingData": map[string]any{
				"Tags":         map[string]any{"id": int64(2), "name": "tag2"},
				"Articles":     map[string]any{"id": int64(1), "author_id": int64(1), "title": "First Article", "body": "First Article Body", "published": "Y"},
				"ArticlesTags": map[string]any{"article_id": int64(1), "tag_id": int64(2)},
			},
		}}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testMatchingWithContain
// Matching and Contain on the same association do not disturb each
// other: the author found through a tag still has all its articles, and
// the matched tag and junction row (an entity of the Through table) are
// in its _matchingData field.
func TestMatchingWithContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, true)
		author, err := m.Authors.Find().Matching("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Tags.id": 2})
		}).Contain("Articles").First(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if author == nil || author.ID != 1 || len(author.Articles) != 2 {
			t.Fatalf("author = %+v", author)
		}
		md := author.Matching
		if md.Tags == nil || md.Tags.ID != 2 || md.Tags.Name != "tag2" {
			t.Errorf("matched tag = %+v", md.Tags)
		}
		if md.Articles == nil || md.Articles.ID != 1 || md.Articles.Title != "First Article" {
			t.Errorf("matched article = %+v", md.Articles)
		}
		if md.ArticlesTags == nil || md.ArticlesTags.ArticleID != 1 || md.ArticlesTags.TagID != 2 {
			t.Errorf("matched link = %+v", md.ArticlesTags)
		}
		if md.Tags != nil && len(md.Tags.Dirty()) > 0 {
			t.Error("the matched tag is dirty; read entities are clean")
		}
		data := orm.ToArray(author)["_matchingData"].(map[string]any)
		if keys := slices.Sorted(maps.Keys(data)); !reflect.DeepEqual(keys, []string{"Articles", "ArticlesTags", "Tags"}) {
			t.Errorf("ToArray _matchingData keys = %v", keys)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testMatchingConflictingAliases
// Matching joins under the association's name like the other joins, so a
// second path joining the same alias fails instead of silently replacing
// the first join.
func TestMatchingConflictingAliases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(tables.Comments, "Authors", tables.Authors, orm.BelongsToConfig{ForeignKey: []string{"user_id"}})
		orm.AddBelongsTo(tables.Comments, "Articles", tables.Articles, orm.BelongsToConfig{ForeignKey: []string{"article_id"}})
		orm.AddBelongsTo(tables.Articles, "Authors", tables.Authors, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		_, err := tables.Comments.Find().
			LeftJoinWith("Authors").
			Matching("Articles", func(q orm.AnyQuery) orm.AnyQuery { return q.LeftJoinWith("Authors") }).
			Where(map[string]any{"Comments.id": 1}).
			AllRows(context.Background())
		if !errors.Is(err, orm.ErrJoinConflict) || err.Error() != "orm: conflicting association join: You cannot join with `Articles.Authors` because it conflicts with the existing `Authors` join" {
			t.Errorf("err = %v, want ErrJoinConflict", err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testInnerJoinWithSelect
// InnerJoinWith reads nothing of the joined table unless its builder
// selects columns; then they land in _matchingData exactly as Matching
// would read them.
func TestInnerJoinWithSelect(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		ctx := context.Background()
		joined, err := m.Authors.Find().EnableAutoFields(true).InnerJoinWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Select("id", "author_id", "title", "body", "published")
		}).OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		matched, err := m.Authors.Find().Matching("Articles").OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(joined) != 3 || joined[0].Matching.Articles == nil || joined[0].Matching.Articles.Title != "First Article" {
			t.Fatalf("joined = %+v", joined)
		}
		for i := range joined {
			if a, b := orm.ToArray(&joined[i]), orm.ToArray(&matched[i]); !reflect.DeepEqual(a, b) {
				t.Errorf("author %d: InnerJoinWith with Select = %v, Matching = %v", i, a, b)
			}
		}
		rows, err := m.Authors.Find().InnerJoinWith("Articles").FirstRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := rows["_matchingData"]; ok {
			t.Errorf("InnerJoinWith without Select read the articles: %v", rows)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testLeftJoinWithSelect
// A builder of a dotted path may select columns of any table on the
// path; each goes into _matchingData under its own alias, and the
// primary key is not added when a selected name already ends with it.
func TestLeftJoinWithSelect(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		ctx := context.Background()
		q := m.Authors.Find().LeftJoinWith("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Select("Articles.id", "Articles.title", "Tags.name").Where(map[string]any{"Tags.name": "tag3"})
		}).EnableAutoFields(true).Where(map[string]any{"ArticlesTags.tag_id": 3})
		rows, err := q.AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"Articles": map[string]any{"id": int64(2), "title": "Second Article"},
			"Tags":     map[string]any{"name": "tag3"},
		}
		if len(rows) != 1 || !reflect.DeepEqual(rows[0]["_matchingData"], want) {
			t.Errorf("rows = %#v\nwant _matchingData %#v", rows, want)
		}
		authors, err := q.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		md := authors[0].Matching
		if md.Articles == nil || md.Articles.ID != 2 || md.Articles.Title != "Second Article" || md.Articles.Body != "" {
			t.Errorf("matched article = %+v", md.Articles)
		}
		if md.Tags == nil || md.Tags.Name != "tag3" || md.Tags.ID != 0 || md.ArticlesTags != nil {
			t.Errorf("matched tag = %+v, link = %+v", md.Tags, md.ArticlesTags)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testNotMatchingDeep
// NotMatching at the end of a dotted path LEFT joins the steps before it,
// so authors without articles are kept; a later Matching of the first
// step makes it an INNER join but, as in CakePHP, keeps it reading no
// columns. DistinctOn folds the authors joined several times.
func TestNotMatchingDeep(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		ctx := context.Background()
		notTag3 := func(q orm.AnyQuery) orm.AnyQuery { return q.Where(map[string]any{"Tags.name": "tag3"}) }
		rows, err := m.Authors.Find().Select("Authors.id").NotMatching("Articles.Tags", notTag3).
			DistinctOn("Authors.id").OrderByAsc("Authors.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ids := ormtest.RowIDs(rows); !reflect.DeepEqual(ids, []int64{1, 2, 4}) {
			t.Errorf("ids = %v, want [1 2 4]", ids)
		}
		rows, err = m.Authors.Find().NotMatching("Articles.Tags", notTag3).Matching("Articles").
			DistinctOn("Authors.id").OrderByAsc("Authors.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := []map[string]any{{"id": int64(1), "name": "mariano"}}; !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %v, want %v", rows, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testNotMatchingNested
// A NotMatching inside a Matching builder filters the matched articles
// (none tagged tag3) and adds nothing to _matchingData: only the article
// that matched is read.
func TestNotMatchingNested(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		row, err := m.Authors.Find().Matching("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.NotMatching("Tags", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Tags.name": "tag3"})
			})
		}).OrderByAsc("Authors.id").OrderByAsc("Articles.id").FirstRow(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"id": int64(1), "name": "mariano",
			"_matchingData": map[string]any{
				"Articles": map[string]any{"id": int64(1), "author_id": int64(1), "title": "First Article", "body": "First Article Body", "published": "Y"},
			},
		}
		if !reflect.DeepEqual(row, want) {
			t.Errorf("row = %#v\nwant %#v", row, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testFilteringByHasManyHydration, ORM/Query/SelectQueryTest::testFilteringByHasManyNoHydration
// Filtering articles by a comment's author gives each article with the
// comment that matched, typed by the comments' columns (an integer key, a
// time), as an entity or as a row.
func TestFilteringByHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		ctx := context.Background()
		c, _ := datasource.Get(m.Name)
		if _, err := c.(*database.Connection).Execute(ctx, "INSERT INTO comments (article_id, user_id, comment, created) VALUES (1, 4, 'Second Comment for First Article', '2007-03-18 10:47:23')"); err != nil {
			t.Fatal(err)
		}
		orm.AddHasMany(m.Articles, "Comments", m.Comments, orm.HasManyConfig{})
		byUser4 := func(q orm.AnyQuery) orm.AnyQuery { return q.Where(map[string]any{"Comments.user_id": 4}) }
		created := time.Date(2007, 3, 18, 10, 47, 23, 0, time.UTC)

		article, err := m.Articles.Find().Matching("Comments", byUser4).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		comment := article.Matching.Comments
		if article.ID != 1 || comment == nil || comment.ID != 3 || comment.UserID != 4 || !comment.Created.Equal(created) {
			t.Fatalf("article = %+v, comment = %+v", article, comment)
		}

		rows, err := m.Articles.Find().Matching("Comments", byUser4).AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("rows = %v", rows)
		}
		data := rows[0]["_matchingData"].(map[string]any)["Comments"].(map[string]any)
		if at, ok := data["created"].(time.Time); !ok || !at.Equal(created) {
			t.Errorf("created = %#v, want %v", data["created"], created)
		}
		delete(data, "created")
		want := []map[string]any{{
			"id": int64(1), "author_id": int64(1), "title": "First Article", "body": "First Article Body", "published": "Y",
			"_matchingData": map[string]any{"Comments": map[string]any{"id": int64(3), "article_id": int64(1), "user_id": int64(4), "comment": "Second Comment for First Article"}},
		}}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testFilteringByBelongsToManyNoHydration
// Filtering articles by a tag reads the tag and the junction row that
// links them; without Through the junction row holds its two keys.
func TestFilteringByBelongsToManyNoHydration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		ctx := context.Background()
		for _, c := range []struct {
			where   map[string]any
			article map[string]any
			tag     map[string]any
		}{
			{map[string]any{"Tags.id": 3},
				map[string]any{"id": int64(2), "author_id": int64(3), "title": "Second Article", "body": "Second Article Body", "published": "Y"},
				map[string]any{"id": int64(3), "name": "tag3"}},
			{map[string]any{"Tags.name": "tag2"},
				map[string]any{"id": int64(1), "author_id": int64(1), "title": "First Article", "body": "First Article Body", "published": "Y"},
				map[string]any{"id": int64(2), "name": "tag2"}},
		} {
			rows, err := m.Articles.Find().Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery { return q.Where(c.where) }).AllRows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			want := maps.Clone(c.article)
			want["_matchingData"] = map[string]any{
				"Tags":         c.tag,
				"ArticlesTags": map[string]any{"article_id": c.article["id"], "tag_id": c.tag["id"]},
			}
			if !reflect.DeepEqual(rows, []map[string]any{want}) {
				t.Errorf("rows = %#v\nwant %#v", rows, want)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCountWithSubselect
// A query selecting a correlated subquery (an ORM query as a field) and
// filtered by Matching counts its rows: the subquery is built in place,
// and the matched author's columns are not read since the query selects
// its own.
func TestCountWithSubselect(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		orm.AddBelongsTo(m.Articles, "Authors", m.Authors, orm.BelongsToConfig{})
		counter := m.ArticlesTags.Find().
			SelectAs("total", database.FunctionsBuilder{}.Count("*")).
			Where(map[string]any{"ArticlesTags.tag_id": 1, "ArticlesTags.article_id": database.NewIdentifierExpression("Articles.id")})
		q := m.Articles.Find().Select("Articles.title").SelectAs("tag_count", counter).
			Matching("Authors", func(q orm.AnyQuery) orm.AnyQuery { return q.Where(map[string]any{"Authors.id": 1}) })
		n, err := q.Count(context.Background())
		if err != nil || n != 2 {
			t.Errorf("count = %d, %v; want 2", n, err)
		}
		rows, err := q.OrderByAsc("Articles.id").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0]["title"] != "First Article" || rows[0]["_matchingData"] != nil {
			t.Errorf("rows = %v", rows)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testMatchingWithNoFields, ORM/Query/QueryRegressionTest::testMatchingEmptyQuery
// A query selecting only its own key still filters by Matching, reading
// nothing of the joined table; a builder adding no conditions matches
// every linked row.
func TestMatchingWithNoFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		ctx := context.Background()
		orm.AddHasMany(m.Authors, "Comments", m.Comments, orm.HasManyConfig{ForeignKey: []string{"user_id"}})
		rows, err := m.Authors.Find().Select("Authors.id").Matching("Comments", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Comments.id": 1})
		}).AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := []map[string]any{{"id": int64(2)}}; !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %v, want %v", rows, want)
		}
		ormtest.TagArticles(m.JoinTables)
		for _, where := range []any{map[string]any{}, nil} {
			articles, err := m.JoinTables.Articles.Find().Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery { return q.Where(where) }).All(ctx)
			if err != nil || len(articles) != 4 {
				t.Errorf("Where(%v): %d articles, %v; want 4 (one per link)", where, len(articles), err)
			}
		}
	})
}

// A _matchingData field for a joined table must hold that table's entity:
// a junction table without Through has none, so asking for it fails
// rather than leaving the field silently empty.
func TestMatchingWrongSlot(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		m := ormtest.SeedMatching(t, kind, dsn, false)
		_, err := m.Articles.Find().Matching("Tags").All(context.Background())
		if err == nil || err.Error() != "orm: the _matchingData field ArticlesTags of ormtest.MatchArticle is a *ormtest.MatchArticleTag; the ArticlesTags join reads no entity (give the belongsToMany association its junction table as Through)" {
			t.Errorf("err = %v", err)
		}
	})
}
