package regressiontest

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/QueryRegressionTest::testFindMatchingAndContain, ORM/Query/QueryRegressionTest::testFindMatchingAndContainWithSubquery, ORM/Query/QueryRegressionTest::testFindMatchingOverwrite, ORM/Query/QueryRegressionTest::testFindMatchingOverwrite2, ORM/Query/QueryRegressionTest::testFindMatchingWithContain, ORM/Query/QueryRegressionTest::testDotNotationNotOverride
func TestRegressionMatchingAndContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		// testFindMatchingAndContain
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		a, err := articles.Find().Contain("Authors").Matching("Authors", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Authors.id": 1})
		}).First(ctx)
		if err != nil || a == nil || a.Author == nil || a.Matching.Authors == nil || a.Author.ID != a.Matching.Authors.ID {
			t.Fatalf("FindMatchingAndContain: %#v err=%v", a, err)
		}

		// testFindMatchingAndContainWithSubquery
		auS := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		artS := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tagS := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		atS := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		orm.AddHasMany(auS, "Articles", artS, orm.HasManyConfig{Strategy: orm.StrategySubquery})
		orm.AddBelongsToMany(artS, "Tags", tagS, orm.BelongsToManyConfig{Through: atS})
		auRes, err := auS.Find().Matching("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Tags.id": 2})
		}).Contain("Articles").First(ctx)
		if err != nil || auRes == nil || len(auRes.Articles) != 2 {
			t.Fatalf("FindMatchingAndContainWithSubquery: %#v err=%v", auRes, err)
		}

		// testFindMatchingOverwrite + testFindMatchingOverwrite2
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		artM := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddBelongsTo(comments, "Articles", artM, orm.BelongsToConfig{})
		orm.AddBelongsTo(artM, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsToMany(artM, "Tags", tagS, orm.BelongsToManyConfig{Through: atS})

		c1, err := comments.Find().
			Matching("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Tags.id": 2})
			}).
			Contain("Articles").
			OrderByAsc("Comments.id").
			First(ctx)
		if err != nil || c1 == nil || c1.ID != 1 || c1.Article == nil || c1.Matching.Articles == nil || c1.Matching.Tags == nil ||
			c1.Matching.Articles.ID != 1 || c1.Matching.Tags.ID != 2 || c1.Article.ID != c1.Matching.Articles.ID {
			t.Fatalf("FindMatchingOverwrite: %#v err=%v", c1, err)
		}
		c2, err := comments.Find().
			Matching("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Tags.id": 2})
			}).
			Contain("Articles.Authors").
			OrderByAsc("Comments.id").
			First(ctx)
		if err != nil || c2 == nil || c2.Article == nil || c2.Article.Author == nil {
			t.Fatalf("FindMatchingOverwrite2: %#v err=%v", c2, err)
		}

		// testFindMatchingWithContain
		users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		orm.AddBelongsTo(comments, "Users", users, orm.BelongsToConfig{})
		c3, err := comments.Find().
			Contain("Articles", "Users").
			Matching("Articles", func(q orm.AnyQuery) orm.AnyQuery { return q.Where(map[string]any{"Articles.id >=": 1}) }).
			Matching("Users", func(q orm.AnyQuery) orm.AnyQuery { return q.Where(map[string]any{"Users.id >=": 1}) }).
			OrderByAsc("Comments.id").
			First(ctx)
		if err != nil || c3 == nil || c3.Article == nil || c3.User == nil || c3.User.ID != 2 || c3.Article.ID != 1 {
			t.Fatalf("FindMatchingWithContain: %#v err=%v", c3, err)
		}

		// testDotNotationNotOverride
		comDot := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		artDot := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		stDot := orm.NewTable[SpecialTag](orm.TableConfig{Alias: "SpecialTags", Table: "special_tags", Connection: connName})
		orm.AddBelongsTo(comDot, "Articles", artDot, orm.BelongsToConfig{})
		orm.AddHasMany(artDot, "SpecialTags", stDot, orm.HasManyConfig{})
		orm.AddBelongsTo(stDot, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsTo(stDot, "Tags", tagS, orm.BelongsToConfig{})

		dotRows, err := comDot.Find().
			SelectAs("name", "Authors.name").
			SelectAs("tag", "Tags.name").
			Matching("Articles.SpecialTags.Tags").
			Matching("Articles.SpecialTags.Authors", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Authors.id": 2})
			}).
			Distinct().
			AllRows(ctx)
		if err != nil || len(dotRows) != 1 || dotRows[0]["name"] != "nate" || dotRows[0]["tag"] != "tag1" {
			t.Fatalf("DotNotationNotOverride: %#v err=%v", dotRows, err)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testCountWithBind, ORM/Query/QueryRegressionTest::testCountWithInnerJoinContain, ORM/Query/QueryRegressionTest::testCountWithUnionQuery, ORM/Query/QueryRegressionTest::testCountWithComplexOrderBy, ORM/Query/QueryRegressionTest::testComplexOrderWithUnion, ORM/Query/QueryRegressionTest::testOrConditionsWithExpression
func TestRegressionCountAndUnion(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})

		// testCountWithBind
		cntBind, err := articles.Find().
			Select("title", "id").
			Where("title LIKE :val").
			GroupBy("id", "title").
			Bind(":val", "%Second%").
			Count(ctx)
		if err != nil || cntBind != 1 {
			t.Fatalf("CountWithBind = %d err=%v, want 1", cntBind, err)
		}

		// testOrConditionsWithExpression
		orRes, err := articles.Find().Where(map[string]any{
			"OR": []any{
				database.NewComparisonExpression("id", 1, "integer", ">"),
				database.NewComparisonExpression("id", 3, "integer", "<"),
			},
		}).All(ctx)
		if err != nil || len(orRes) != 3 {
			t.Fatalf("OrConditionsWithExpression len=%d err=%v, want 3", len(orRes), err)
		}

		// testCountWithUnionQuery
		q1 := articles.Find().Where(map[string]any{"id": 1})
		q2 := articles.Find().Where(map[string]any{"id": 2})
		cntUnion, err := q1.Union(q2).Count(ctx)
		if err != nil || cntUnion != 2 {
			t.Fatalf("CountWithUnionQuery = %d err=%v, want 2", cntUnion, err)
		}

		// testCountWithComplexOrderBy
		qOrd := articles.Find()
		caseExpr := database.NewCaseStatementExpression().When(map[string]any{"id": 3}).Then(1).Else(0)
		qOrd.OrderBy(database.NewOrderClauseExpression(caseExpr, "DESC")).OrderBy(map[string]any{"title": "desc"})
		if _, err := qOrd.All(ctx); err != nil {
			t.Fatalf("ComplexOrderBy All: %v", err)
		}
		if cnt, err := qOrd.Count(ctx); err != nil || cnt != 3 {
			t.Fatalf("ComplexOrderBy Count(1) = %d err=%v, want 3", cnt, err)
		}
		qOrd2 := articles.Find().
			OrderBy(database.NewOrderClauseExpression(database.NewCaseStatementExpression().When(map[string]any{"id": 3}).Then(1).Else(0), "DESC")).
			OrderBy(database.NewOrderClauseExpression(database.NewQueryExpression(map[string]any{"id": 3}, nil, "AND"), "DESC"))
		if cnt, err := qOrd2.Count(ctx); err != nil || cnt != 3 {
			t.Fatalf("ComplexOrderBy Count(2) = %d err=%v, want 3", cnt, err)
		}

		// testComplexOrderWithUnion
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		inner := comments.Find().SelectAs("content", "comment").Where(map[string]any{"id >": 3})
		inner2 := comments.Find().SelectAs("content", "comment").Where(map[string]any{"id <": 3})
		innerUnion, err := inner.UnionAll(inner2).DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("innerUnion DatabaseQuery: %v", err)
		}
		fb := database.FunctionsBuilder{}
		orderExpr := fb.Concat([]any{"content", "test"})
		uRows, err := comments.Find().
			Select("Comments.content").
			FromAs("Comments", innerUnion).
			OrderBy(database.NewOrderClauseExpression(orderExpr, "ASC")).
			AllRows(ctx)
		if err != nil || len(uRows) != 5 {
			t.Fatalf("ComplexOrderWithUnion len=%d err=%v, want 5", len(uRows), err)
		}

		// testCountWithInnerJoinContain
		artInner := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddBelongsTo(artInner, "Authors", authors, orm.BelongsToConfig{JoinType: database.JoinInner})
		noAu, _ := artInner.NewEntity(ctx, map[string]any{"author_id": nil, "title": "title", "body": "body", "published": "Y"})
		if ok, err := artInner.Save(ctx, noAu); err != nil || !ok {
			t.Fatalf("Save noAu: ok=%v err=%v", ok, err)
		}
		artInner.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[Article], _ bool) error {
			q.Contain("Authors")
			return nil
		})
		if cnt, err := artInner.Find().Count(ctx); err != nil || cnt != 3 {
			t.Fatalf("CountWithInnerJoinContain = %d err=%v, want 3", cnt, err)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testSelectNoFieldsOnPrimaryAlias, ORM/Query/QueryRegressionTest::testAliasedAggregateFieldTypeConversionSafe, ORM/Query/QueryRegressionTest::testContainWithNoFields, ORM/Query/QueryRegressionTest::testContainWithComputedField, ORM/Query/QueryRegressionTest::testMatchingWithNoFields, ORM/Query/QueryRegressionTest::testMatchingEmptyQuery
func TestRegressionSelectAndContainFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		conn, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		// testSelectNoFieldsOnPrimaryAlias
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		orm.AddBelongsTo(articles, "Users", users, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		resNoPrim, err := articles.Find().SelectAs("Users__id", "id").All(ctx)
		if err != nil || len(resNoPrim) != 3 {
			t.Fatalf("SelectNoFieldsOnPrimaryAlias len=%d err=%v, want 3", len(resNoPrim), err)
		}

		// testAliasedAggregateFieldTypeConversionSafe
		_ = conn
		fb := database.FunctionsBuilder{}
		aggRows, err := articles.Find().SelectAs("sumUsers", fb.Sum("author_id")).AllRows(ctx)
		if err != nil || len(aggRows) == 0 {
			t.Fatalf("AliasedAggregate: %#v err=%v", aggRows, err)
		}
		if _, ok := aggRows[0]["sumUsers"]; !ok {
			t.Fatalf("expected sumUsers key, got %#v", aggRows[0])
		}

		// testContainWithNoFields
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		orm.AddBelongsTo(comments, "Users", users, orm.BelongsToConfig{})
		noFieldsList, err := comments.Find().
			Select("Comments.id", "Comments.user_id").
			Contain("Users").
			Where(map[string]any{"Users.id": 1}).
			OrderByAsc("Comments.id").
			List(ctx, orm.ListOptions{KeyField: []string{"id"}, ValueField: []string{"user_id"}})
		if err != nil || len(noFieldsList) != 3 || noFieldsList[0].Key != int64(3) || noFieldsList[2].Key != int64(5) {
			t.Fatalf("ContainWithNoFields = %#v err=%v", noFieldsList, err)
		}

		// testContainWithComputedField
		orm.AddHasMany(users, "Comments", comments, orm.HasManyConfig{})
		compRes, err := users.Find().
			ContainWith("Comments", func(q orm.AnyQuery) orm.AnyQuery {
				return q.SelectAs("concat", fb.Concat([]any{"red", "blue"})).Select("user_id")
			}).
			Where(map[string]any{"Users.id": 2}).
			All(ctx)
		if err != nil || len(compRes) != 1 || len(compRes[0].Comments) == 0 || compRes[0].Comments[0].Concat != "redblue" {
			t.Fatalf("ContainWithComputedField = %#v err=%v", compRes, err)
		}

		// testMatchingWithNoFields
		mNoFields, err := users.Find().
			Select("Users.id").
			Matching("Comments", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Comments.id": 1})
			}).
			All(ctx)
		if err != nil || len(mNoFields) != 1 || mNoFields[0].ID != 2 {
			t.Fatalf("MatchingWithNoFields = %#v err=%v", mNoFields, err)
		}

		// testMatchingEmptyQuery
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		at := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{Through: at})
		rEmpty1, err := articles.Find().Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{})
		}).All(ctx)
		if err != nil || len(rEmpty1) == 0 {
			t.Fatalf("MatchingEmptyQuery map: len=%d err=%v", len(rEmpty1), err)
		}
		rEmpty2, err := articles.Find().Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(nil)
		}).All(ctx)
		if err != nil || len(rEmpty2) == 0 {
			t.Fatalf("MatchingEmptyQuery nil: len=%d err=%v", len(rEmpty2), err)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testTypemapInFunctions, ORM/Query/QueryRegressionTest::testTypemapInFunctions2, ORM/Query/QueryRegressionTest::testTypemapInFunctions3, ORM/Query/QueryRegressionTest::testFunctionInWhereClause, ORM/Query/QueryRegressionTest::testContainInNestedClosure, ORM/Query/QueryRegressionTest::testBooleanConditionsInContain
func TestRegressionFunctionsAndTypemap(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		fb := database.FunctionsBuilder{}

		// testTypemapInFunctions2 (before updating comments.updated)
		maxRow, err := comments.Find().SelectAs("max", fb.Max("created", "datetime")).FirstRow(ctx)
		if err != nil {
			t.Fatalf("TypemapInFunctions2: %v", err)
		}
		maxTime, ok := maxRow["max"].(time.Time)
		if !ok || maxTime.Format("2006-01-02 15:04:05") != "2007-03-18 10:55:23" {
			t.Fatalf("TypemapInFunctions2 max = %T(%v), want 2007-03-18 10:55:23", maxRow["max"], maxRow["max"])
		}

		// testTypemapInFunctions3
		minFloat, err := comments.Find().SelectAs("id", fb.Min("id")).FirstRow(ctx)
		if err != nil {
			t.Fatalf("TypemapInFunctions3 float: %v", err)
		}
		if v, ok := minFloat["id"].(float64); !ok || v != 1.0 {
			t.Fatalf("TypemapInFunctions3 float = %T(%v), want float64(1.0)", minFloat["id"], minFloat["id"])
		}
		minBool, err := comments.Find().SelectAs("id", fb.Min("id", "boolean")).FirstRow(ctx)
		if err != nil {
			t.Fatalf("TypemapInFunctions3 bool: %v", err)
		}
		if v, ok := minBool["id"].(bool); !ok || !v {
			t.Fatalf("TypemapInFunctions3 bool = %T(%v), want true", minBool["id"], minBool["id"])
		}

		// testFunctionInWhereClause
		future := time.Now().UTC().Add(48 * time.Hour)
		if _, err := comments.UpdateAll(ctx, map[string]any{"updated": future}, map[string]any{"id": 6}); err != nil {
			t.Fatalf("UpdateAll future: %v", err)
		}
		nowRow, err := comments.Find().Where(map[string]any{"updated >": fb.Now("datetime")}).First(ctx)
		if err != nil || nowRow == nil || nowRow.ID != 6 {
			t.Fatalf("FunctionInWhereClause: %#v err=%v", nowRow, err)
		}

		// testTypemapInFunctions
		if _, err := comments.UpdateAll(ctx, map[string]any{"published": nil}, map[string]any{"id >": 0}); err != nil {
			t.Fatalf("UpdateAll published=nil: %v", err)
		}
		coalRow, err := comments.Find().
			Select("id").
			SelectAs("coalesced", fb.Coalesce([]any{database.NewIdentifierExpression("published"), -1}, "integer")).
			FirstRow(ctx)
		if err != nil {
			t.Fatalf("TypemapInFunctions: %v", err)
		}
		if v, ok := coalRow["coalesced"].(int64); !ok || v != -1 {
			t.Fatalf("TypemapInFunctions coalesced = %T(%v), want int64(-1)", coalRow["coalesced"], coalRow["coalesced"])
		}

		// testContainInNestedClosure
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		aut := orm.NewTable[AuthorsTag](orm.TableConfig{Alias: "AuthorsTags", Table: "authors_tags", PrimaryKey: []string{"author_id", "tag_id"}, Connection: connName})
		orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsToMany(authors, "Tags", tags, orm.BelongsToManyConfig{Through: aut})

		nestedC, err := comments.Find().Where(map[string]any{"Comments.id": 5}).
			ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.ContainWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
					return q.Contain("Tags")
				})
			}).First(ctx)
		if err != nil || nestedC == nil || nestedC.Article == nil || nestedC.Article.Author == nil || len(nestedC.Article.Author.Tags) != 2 {
			t.Fatalf("ContainInNestedClosure: %#v err=%v", nestedC, err)
		}

		// testBooleanConditionsInContain
		artB := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tagB := orm.NewTable[TagWithSpecial](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		stB := orm.NewTable[SpecialTag](orm.TableConfig{Alias: "SpecialTags", Table: "special_tags", Connection: connName})
		orm.AddBelongsToMany(artB, "Tags", tagB, orm.BelongsToManyConfig{Through: stB, Property: "special_tag_list"})
		cutoff := time.Date(2014, 6, 1, 0, 0, 0, 0, time.UTC)
		resB, err := artB.Find().
			ContainWith("Tags", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"SpecialTags.highlighted_time >": cutoff})
			}).
			Where(map[string]any{"Articles.id": 2}).
			First(ctx)
		if err != nil || resB == nil || resB.ID != 2 || len(resB.SpecialTagL) == 0 || resB.SpecialTagL[0].JoinData == nil {
			t.Fatalf("BooleanConditionsInContain: %#v err=%v", resB, err)
		}
		_ = slices.Sort[[]int]
	})
}
