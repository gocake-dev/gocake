package containtest

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testLeftJoinWith
// A LEFT join with an association lets a report count the associated
// rows per entity (zero included) and find the entities with none or
// some, without loading the associated rows.
func TestLeftJoinWith(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		ctx := context.Background()
		if _, err := tables.Articles.DeleteAll(ctx, map[string]any{"author_id": 4}); err != nil {
			t.Fatal(err)
		}
		q := tables.Authors.Find().
			SelectAs("total_articles", database.FunctionsBuilder{}.Count(database.NewIdentifierExpression("Articles.id"))).
			EnableAutoFields(true).
			LeftJoinWith("Articles").
			GroupBy("Authors.id", "Authors.name")
		authors, err := q.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		totals := map[int]int{}
		for _, a := range authors {
			totals[a.ID] = a.TotalArticles
			if a.Articles != nil {
				t.Errorf("author %d has articles loaded: %v", a.ID, a.Articles)
			}
		}
		if want := map[int]int{1: 2, 2: 0, 3: 1, 4: 0}; !reflect.DeepEqual(totals, want) {
			t.Errorf("totals = %v, want %v", totals, want)
		}
		row, err := q.FirstRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if keys := slices.Sorted(maps.Keys(row)); !reflect.DeepEqual(keys, []string{"id", "name", "total_articles"}) {
			t.Errorf("keys = %v", keys)
		}

		q = tables.Authors.Find().LeftJoinWith("Articles").Where(map[string]any{"Articles.id IS": nil}).OrderByAsc("Authors.id")
		rows, err := q.AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ids := ormtest.RowIDs(rows); !reflect.DeepEqual(ids, []int64{2, 4}) {
			t.Errorf("authors without articles = %v, want [2 4]", ids)
		}
		if keys := slices.Sorted(maps.Keys(rows[0])); !reflect.DeepEqual(keys, []string{"id", "name"}) {
			t.Errorf("keys = %v", keys)
		}

		rows, err = tables.Authors.Find().LeftJoinWith("Articles").Where(map[string]any{"Articles.id IS NOT": nil}).
			OrderByAsc("Authors.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ids := ormtest.RowIDs(rows); !reflect.DeepEqual(ids, []int64{1, 1, 3}) {
			t.Errorf("authors with articles = %v, want [1 1 3]", ids)
		}
		if keys := slices.Sorted(maps.Keys(rows[0])); !reflect.DeepEqual(keys, []string{"id", "name"}) {
			t.Errorf("keys = %v", keys)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testLeftJoinWithNested, ORM/Query/SelectQueryTest::testLeftJoinWithAutoFields
// A dotted path joins each step, and the builder's conditions go into the
// last step's ON clause, so that a LEFT join still keeps every author
// while counting only the articles tagged tag3. A builder that only
// changes what the joined query would read changes nothing.
func TestLeftJoinWithNested(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		ormtest.TagArticles(tables)
		ctx := context.Background()
		authors, err := tables.Authors.Find().
			Select("Authors.id").
			SelectAs("tagged_articles", database.FunctionsBuilder{}.Count(database.NewIdentifierExpression("Tags.id"))).
			LeftJoinWith("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Tags.name": "tag3"})
			}).
			GroupBy("Authors.id").
			All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		tagged := map[int]int{}
		for _, a := range authors {
			tagged[a.ID] = a.TaggedArticles
		}
		if want := map[int]int{1: 0, 2: 0, 3: 1, 4: 0}; !reflect.DeepEqual(tagged, want) {
			t.Errorf("tagged = %v, want %v", tagged, want)
		}

		orm.AddBelongsTo(tables.Articles, "Authors", tables.Authors, orm.BelongsToConfig{})
		articles, err := tables.Articles.Find().LeftJoinWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
			return q.EnableAutoFields(true)
		}).All(ctx)
		if err != nil || len(articles) != 3 {
			t.Errorf("articles = %d, %v; want 3", len(articles), err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testLeftJoinWithAndContainOnOptionalAssociation
// Joining and containing the same optional belongsTo keeps the articles
// without an author (author nil) and lets conditions find them; joining
// an association the table does not have is an error.
func TestLeftJoinWithAndContainOptional(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(tables.Articles, "Authors", tables.Authors, orm.BelongsToConfig{})
		ctx := context.Background()
		if saved, err := tables.Articles.Save(ctx, &ormtest.JoinArticle{Title: "Fourth Article", Body: "Fourth Article Body", Published: "N"}); err != nil || !saved {
			t.Fatal(saved, err)
		}
		rows, err := tables.Articles.Find().Contain("Authors").LeftJoinWith("Authors").OrderByAsc("Articles.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		article := func(id int64, author any, title, published string) map[string]any {
			r := map[string]any{"id": id, "author_id": author, "title": title + " Article", "body": title + " Article Body", "published": published}
			if author == nil {
				r["author"] = nil
			} else {
				r["author"] = map[string]any{"id": author, "name": map[int64]string{1: "mariano", 3: "larry"}[author.(int64)]}
			}
			return r
		}
		fourth := article(4, nil, "Fourth", "N")
		want := []map[string]any{article(1, int64(1), "First", "Y"), article(2, int64(3), "Second", "Y"), article(3, int64(1), "Third", "Y"), fourth}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
		rows, err = tables.Articles.Find().Contain("Authors").LeftJoinWith("Authors").
			Where(map[string]any{"Articles.author_id IS": nil}).AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rows, []map[string]any{fourth}) {
			t.Errorf("rows = %#v\nwant %#v", rows, []map[string]any{fourth})
		}
		_, err = tables.Articles.Find().Contain("Tags").LeftJoinWith("Tags").AllRows(ctx)
		if !errors.Is(err, orm.ErrUnknownAssociation) {
			t.Errorf("err = %v, want ErrUnknownAssociation", err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testInnerJoinWith, ORM/Query/SelectQueryTest::testInnerJoinWithNested
// An INNER join with the builder's conditions finds the authors of the
// articles that match, at any depth of the path, and reads only the
// authors' columns.
func TestInnerJoinWithBuilder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		ormtest.TagArticles(tables)
		ctx := context.Background()
		rows, err := tables.Authors.Find().InnerJoinWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Articles.title": "Third Article"})
		}).AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := []map[string]any{{"id": int64(1), "name": "mariano"}}; !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %v, want %v", rows, want)
		}
		rows, err = tables.Authors.Find().InnerJoinWith("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Tags.name": "tag3"})
		}).AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := []map[string]any{{"id": int64(3), "name": "larry"}}; !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %v, want %v", rows, want)
		}
	})
}

// Joining an association again without a builder keeps the builder the
// first join gave, as CakePHP's EagerLoader merges the options of a
// repeated path: otherwise a later helper that only wants the join would
// drop the first one's conditions and widen what the query finds (an
// access filter, say).
func TestRepeatedJoinKeepsBuilder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		ctx := context.Background()
		third := func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Articles.title": "Third Article"})
		}
		for _, c := range []struct {
			name string
			q    *orm.Query[ormtest.JoinAuthor]
			want []int64
		}{
			{"InnerJoinWith", tables.Authors.Find().InnerJoinWith("Articles", third).InnerJoinWith("Articles"), []int64{1}},
			{"LeftJoinWith", tables.Authors.Find().LeftJoinWith("Articles", third).LeftJoinWith("Articles").
				Where(map[string]any{"Articles.id IS NOT": nil}), []int64{1}},
			{"Matching", tables.Authors.Find().Matching("Articles", third).Matching("Articles"), []int64{1}},
			{"NotMatching", tables.Authors.Find().NotMatching("Articles", third).NotMatching("Articles"), []int64{2, 3, 4}},
		} {
			rows, err := c.q.OrderByAsc("Authors.id").AllRows(ctx)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if ids := ormtest.RowIDs(rows); !reflect.DeepEqual(ids, c.want) {
				t.Errorf("%s: ids = %v, want %v", c.name, ids, c.want)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testInnerJoinWithContain
// A belongsTo is itself read by joining, so a builder that contains
// associations of its target cannot be honoured: building the query
// fails rather than silently dropping the contain.
func TestInnerJoinWithContainFails(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(tables.Comments, "Articles", tables.Articles, orm.BelongsToConfig{})
		translations := orm.NewTable[ormtest.JoinTranslation](orm.TableConfig{Alias: "ArticlesTranslations", Connection: tables.Name})
		orm.AddHasOne(tables.Articles, "ArticlesTranslations", translations, orm.HasOneConfig{Property: "translation", ForeignKey: []string{"id"}})
		_, err := tables.Comments.Find().InnerJoinWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Contain("ArticlesTranslations").Where(map[string]any{"ArticlesTranslations.title": "Titel #1"})
		}).SQL(context.Background())
		if !errors.Is(err, orm.ErrJoinContain) || err.Error() != "orm: association joined with the JOIN strategy cannot contain associations: `Articles` association cannot contain() associations when using JOIN strategy" {
			t.Errorf("err = %v, want ErrJoinContain", err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testNotMatching, ORM/Query/SelectQueryTest::testNotMatchingBelongsToMany
// NotMatching finds the entities with no associated row matching the
// builder (all their associated rows, without one): the authors without
// articles, or without articles by mariano; the articles not tagged tag2,
// each once although they have several tags.
func TestNotMatching(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		ormtest.TagArticles(tables)
		ctx := context.Background()
		rows, err := tables.Authors.Find().NotMatching("Articles").OrderByAsc("Authors.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := []map[string]any{{"id": int64(2), "name": "nate"}, {"id": int64(4), "name": "garrett"}}; !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %v, want %v", rows, want)
		}
		rows, err = tables.Authors.Find().NotMatching("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Articles.author_id": 1})
		}).OrderByAsc("Authors.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ids := ormtest.RowIDs(rows); !reflect.DeepEqual(ids, []int64{2, 3, 4}) {
			t.Errorf("ids = %v, want [2 3 4]", ids)
		}

		rows, err = tables.Articles.Find().NotMatching("Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Tags.name": "tag2"})
		}).OrderByAsc("Articles.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			{"id": int64(2), "author_id": int64(3), "title": "Second Article", "body": "Second Article Body", "published": "Y"},
			{"id": int64(3), "author_id": int64(1), "title": "Third Article", "body": "Third Article Body", "published": "Y"},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testJoinWithConflictingAliases
// Two paths that join tables under the same alias (the comment's author
// and the article's author) would make one join replace the other and
// conditions silently apply to the wrong table: the query fails instead.
func TestJoinWithConflictingAliases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(tables.Comments, "Authors", tables.Authors, orm.BelongsToConfig{ForeignKey: []string{"user_id"}})
		orm.AddBelongsTo(tables.Comments, "Articles", tables.Articles, orm.BelongsToConfig{ForeignKey: []string{"article_id"}})
		orm.AddBelongsTo(tables.Articles, "Authors", tables.Authors, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		_, err := tables.Comments.Find().
			LeftJoinWith("Authors").
			LeftJoinWith("Articles", func(q orm.AnyQuery) orm.AnyQuery { return q.LeftJoinWith("Authors") }).
			Where(map[string]any{"Comments.id": 1}).
			AllRows(context.Background())
		if !errors.Is(err, orm.ErrJoinConflict) || err.Error() != "orm: conflicting association join: You cannot join with `Articles.Authors` because it conflicts with the existing `Authors` join" {
			t.Errorf("err = %v, want ErrJoinConflict", err)
		}
	})
}

// A builder of a hasMany join may contain the target's associations: they
// load as the main query's contain under the joined path (CakePHP's
// _bindNewAssociations), so the authors found come with their articles
// and the articles' tags. A builder answering with another table's query
// is a programming mistake the query reports.
func TestJoinBuilderContainAndWrongQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		ormtest.TagArticles(tables)
		ctx := context.Background()
		authors, err := tables.Authors.Find().Distinct().InnerJoinWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Contain("Tags").Where(map[string]any{"Articles.title": "Second Article"})
		}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(authors) != 1 || authors[0].Name != "larry" || len(authors[0].Articles) != 1 {
			t.Fatalf("authors = %+v", authors)
		}
		if ids := ormtest.TagIDs(toTags(authors[0].Articles[0].Tags)); !reflect.DeepEqual(ids, []int{1, 3}) {
			t.Errorf("tags = %v, want [1 3]", ids)
		}
		_, err = tables.Authors.Find().InnerJoinWith("Articles", func(orm.AnyQuery) orm.AnyQuery {
			return tables.Tags.FindAny("")
		}).All(ctx)
		if !errors.Is(err, orm.ErrQueryBuilder) {
			t.Errorf("err = %v, want ErrQueryBuilder", err)
		}
	})
}

// The ContainOptions a join builder gives its own contain are kept when
// the contain moves to the main query under the joined path (CakePHP's
// _bindNewAssociations copies each contain's options): dropping them
// would load rows the conditions or a scoping finder exclude. Each of
// Matching, InnerJoinWith and LeftJoinWith is checked, with conditions,
// a sort and the subquery strategy.
func TestJoinBuilderContainOptionsKept(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		ormtest.TagArticles(tables)
		ctx := context.Background()
		builder := func(options orm.ContainOptions) orm.QueryBuilder {
			return func(q orm.AnyQuery) orm.AnyQuery {
				return q.ContainWithOptions("Tags", options).Where(map[string]any{"Articles.title": "Second Article"})
			}
		}
		cases := []struct {
			name    string
			join    func(*orm.Query[ormtest.JoinAuthor], orm.QueryBuilder) *orm.Query[ormtest.JoinAuthor]
			options orm.ContainOptions
			want    []int
		}{
			{"Matching", func(q *orm.Query[ormtest.JoinAuthor], b orm.QueryBuilder) *orm.Query[ormtest.JoinAuthor] {
				return q.Matching("Articles", b)
			},
				orm.ContainOptions{Conditions: map[string]any{"Tags.id": 3}}, []int{3}},
			{"InnerJoinWith", func(q *orm.Query[ormtest.JoinAuthor], b orm.QueryBuilder) *orm.Query[ormtest.JoinAuthor] {
				return q.InnerJoinWith("Articles", b)
			},
				orm.ContainOptions{Sort: map[string]string{"Tags.id": "DESC"}}, []int{3, 1}},
			{"LeftJoinWith", func(q *orm.Query[ormtest.JoinAuthor], b orm.QueryBuilder) *orm.Query[ormtest.JoinAuthor] {
				return q.LeftJoinWith("Articles", b)
			},
				orm.ContainOptions{Conditions: map[string]any{"Tags.id": 1}, Strategy: orm.StrategySubquery}, []int{1}},
		}
		for _, c := range cases {
			authors, err := c.join(tables.Authors.Find().Distinct(), builder(c.options)).Contain("Articles").All(ctx)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			var article *ormtest.JoinArticle
			for i := range authors {
				for j := range authors[i].Articles {
					if authors[i].Articles[j].Title == "Second Article" {
						article = &authors[i].Articles[j]
					}
				}
			}
			if article == nil {
				t.Fatalf("%s: no second article in %+v", c.name, authors)
			}
			got := []int{}
			for _, tag := range article.Tags {
				got = append(got, tag.ID)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: tags = %v, want %v", c.name, got, c.want)
			}
		}
	})
}

// toTags converts join test tags to Tag for tagIDs.
func toTags(tags []ormtest.JoinTag) []ormtest.Tag {
	out := make([]ormtest.Tag, len(tags))
	for i, tag := range tags {
		out[i] = ormtest.Tag{ID: tag.ID, Name: tag.Name}
	}
	return out
}
