package regressiontest

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type sqlCaptureHandler struct {
	mu      sync.Mutex
	queries []string
}

func (h *sqlCaptureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *sqlCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "query" {
			h.queries = append(h.queries, a.Value.String())
		}
		return true
	})
	if r.Message != "" {
		h.queries = append(h.queries, r.Message)
	}
	return nil
}
func (h *sqlCaptureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *sqlCaptureHandler) WithGroup(string) slog.Handler      { return h }

// Ports: ORM/Query/QueryRegressionTest::testComplexTypesInJoinedWhere, ORM/Query/QueryRegressionTest::testComplexNestedTypesInJoinedWhere, ORM/Query/QueryRegressionTest::testComplexTypesInJoinedWhereWithMatching, ORM/Query/QueryRegressionTest::testComplexTypesInJoinedWhereWithNotMatching, ORM/Query/QueryRegressionTest::testComplexTypesInJoinedWhereWithInnerJoinWith, ORM/Query/QueryRegressionTest::testComplexTypesInJoinedWhereWithLeftJoinWith
func TestRegressionComplexTypesInJoinedWhere(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		articles := orm.NewTable[ArticleWithUserAuthor](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[User](orm.TableConfig{Alias: "Authors", Table: "users", Connection: connName})

		orm.AddHasOne(users, "Comments", comments, orm.HasOneConfig{Property: "comment"})
		orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{Property: "article_u"})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{ForeignKey: []string{"author_id"}, Property: "author"})

		tUpdated := time.Date(2007, 3, 18, 10, 55, 0, 0, time.UTC)
		tCreated := time.Date(2007, 3, 17, 1, 16, 0, 0, time.UTC)

		// testComplexTypesInJoinedWhere
		r1, err := users.Find().Contain("Comments").Where(map[string]any{"Comments.updated >": tUpdated}).First(ctx)
		if err != nil || r1 == nil || r1.Comment == nil || r1.Comment.Updated == nil {
			t.Fatalf("ComplexTypesInJoinedWhere: %#v err=%v", r1, err)
		}

		// testComplexNestedTypesInJoinedWhere
		r2, err := users.Find().Contain("Comments.Articles.Authors").Where(map[string]any{"Authors.created >": tCreated}).First(ctx)
		if err != nil || r2 == nil || r2.Comment == nil || r2.Comment.ArticleU == nil || r2.Comment.ArticleU.Author == nil || r2.Comment.ArticleU.Author.Updated == nil {
			t.Fatalf("ComplexNestedTypesInJoinedWhere: %#v err=%v", r2, err)
		}

		// testComplexTypesInJoinedWhereWithMatching
		r3, err := users.Find().Matching("Comments").Where(map[string]any{"Comments.updated >": tUpdated}).First(ctx)
		if err != nil || r3 == nil || r3.Matching.Comments == nil || r3.Matching.Comments.Updated == nil {
			t.Fatalf("ComplexTypes Matching(Comments): %#v err=%v", r3, err)
		}
		r4, err := users.Find().Matching("Comments.Articles.Authors").Where(map[string]any{"Authors.created >": tCreated}).First(ctx)
		if err != nil || r4 == nil || r4.Matching.Authors == nil || r4.Matching.Authors.Updated == nil {
			t.Fatalf("ComplexTypes Matching(Comments.Articles.Authors): %#v err=%v", r4, err)
		}

		// testComplexTypesInJoinedWhereWithNotMatching
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		artPlain := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		at := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		orm.AddBelongsToMany(tags, "Articles", artPlain, orm.BelongsToManyConfig{Through: at})
		rNM, err := tags.Find().
			NotMatching("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"ArticlesTags.tag_id !=": 3})
			}).
			Where(map[string]any{"Tags.created <": time.Date(2016, 1, 2, 0, 0, 0, 0, time.UTC)}).
			First(ctx)
		if err != nil || rNM == nil || rNM.ID != 3 || rNM.Created == nil {
			t.Fatalf("ComplexTypes NotMatching: %#v err=%v", rNM, err)
		}

		// testComplexTypesInJoinedWhereWithInnerJoinWith
		rIJ1, err := users.Find().InnerJoinWith("Comments").Where(map[string]any{"Comments.updated >": tUpdated}).First(ctx)
		if err != nil || rIJ1 == nil || rIJ1.Updated == nil {
			t.Fatalf("InnerJoinWith(Comments): %#v err=%v", rIJ1, err)
		}
		rIJ2, err := users.Find().InnerJoinWith("Comments.Articles.Authors").Where(map[string]any{"Authors.created >": tCreated}).First(ctx)
		if err != nil || rIJ2 == nil || rIJ2.Updated == nil {
			t.Fatalf("InnerJoinWith(deep): %#v err=%v", rIJ2, err)
		}

		// testComplexTypesInJoinedWhereWithLeftJoinWith
		rLJ1, err := users.Find().LeftJoinWith("Comments").Where(map[string]any{"Comments.updated >": tUpdated}).First(ctx)
		if err != nil || rLJ1 == nil || rLJ1.Updated == nil {
			t.Fatalf("LeftJoinWith(Comments): %#v err=%v", rLJ1, err)
		}
		rLJ2, err := users.Find().LeftJoinWith("Comments.Articles.Authors").Where(map[string]any{"Authors.created >": tCreated}).First(ctx)
		if err != nil || rLJ2 == nil || rLJ2.Updated == nil {
			t.Fatalf("LeftJoinWith(deep): %#v err=%v", rLJ2, err)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testSubqueryBind, ORM/Query/QueryRegressionTest::testSubqueryInSelectExpression, ORM/Query/QueryRegressionTest::testFunctionExpressionWithSubquery, ORM/Query/QueryRegressionTest::testFunctionExpressionWithCorrelatedSubquery, ORM/Query/QueryRegressionTest::testMultiArgumentFunctionExpressionWithSubquery, ORM/Query/QueryRegressionTest::testMultiArgumentFunctionExpressionWithCorrelatedSubquery
func TestRegressionFunctionSubqueries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		conn, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		fb := database.FunctionsBuilder{}

		// testSubqueryBind
		sub, err := articles.Find().Select("id").Where("title LIKE :val").Bind(":val", "Second %").DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("SubqueryBind DatabaseQuery: %v", err)
		}
		resBind, err := articles.Find().Select("title").Where(map[string]any{"id NOT IN": sub}).OrderByAsc("Articles.id").All(ctx)
		if err != nil || len(resBind) != 2 || resBind[0].Title != "First Article" || resBind[1].Title != "Third Article" {
			t.Fatalf("SubqueryBind = %#v err=%v", resBind, err)
		}

		// testSubqueryInSelectExpression
		allCommentsCount, err := comments.Find().Select(fb.Count("*")).DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("Subquery allCommentsCount: %v", err)
		}
		countToFloat := database.NewQueryExpression([]any{fb.Count("*"), "1.0"}, nil, "*")
		ratioExpr := database.NewQueryExpression([]any{countToFloat, allCommentsCount}, nil, "/")
		ratioRow, err := comments.Find().SelectAs("ratio", ratioExpr).Where(map[string]any{"user_id": 1}).FirstRow(ctx)
		if err != nil {
			t.Fatalf("SubqueryInSelectExpression: %v", err)
		}
		var ratioVal float64
		switch v := ratioRow["ratio"].(type) {
		case float64:
			ratioVal = v
		case int64:
			ratioVal = float64(v)
		case string:
			// MariaDB/Postgres decimal returned as string
			if v == "0.5000" || v == "0.5" || strings.HasPrefix(v, "0.50") {
				ratioVal = 0.5
			}
		}
		if math.Abs(ratioVal-0.5) > 0.001 {
			t.Fatalf("SubqueryInSelectExpression ratio = %T(%v), want 0.5", ratioRow["ratio"], ratioRow["ratio"])
		}

		// testFunctionExpressionWithSubquery
		absExpr := fb.Call("ABS", []any{conn.SelectQuery().Select(-1)}, nil, "integer")
		absRow, err := articles.Find().SelectAs("value", absExpr).FirstRow(ctx)
		if err != nil || absRow["value"] != int64(1) {
			t.Fatalf("FunctionExpressionWithSubquery = %#v err=%v, want 1", absRow, err)
		}

		// testFunctionExpressionWithCorrelatedSubquery
		corrSub, err := authors.Find().Select("Authors.name").
			Where(database.NewQueryExpression(nil, nil, "AND").EqualFields("Authors.id", "Articles.author_id")).
			DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("corrSub: %v", err)
		}
		upperRow, err := articles.Find().SelectAs("value", fb.Call("UPPER", []any{corrSub}, nil, "")).OrderByAsc("Articles.id").FirstRow(ctx)
		if err != nil || upperRow["value"] != "MARIANO" {
			t.Fatalf("FunctionExpressionWithCorrelatedSubquery = %#v err=%v, want MARIANO", upperRow, err)
		}

		// testMultiArgumentFunctionExpressionWithSubquery
		roundExpr := fb.Call("ROUND", []any{conn.SelectQuery().Select(1.23456), 2}, []string{"", "integer"}, "float")
		roundRow, err := articles.Find().SelectAs("value", roundExpr).FirstRow(ctx)
		if err != nil {
			t.Fatalf("MultiArgumentFunctionExpressionWithSubquery: %v", err)
		}
		if f, ok := roundRow["value"].(float64); !ok || math.Abs(f-1.23) > 0.0001 {
			t.Fatalf("ROUND subquery = %T(%v), want 1.23", roundRow["value"], roundRow["value"])
		}

		// testMultiArgumentFunctionExpressionWithCorrelatedSubquery
		if _, err := authors.UpdateAll(ctx, map[string]any{"name": nil}, map[string]any{"id": 3}); err != nil {
			t.Fatalf("UpdateAll author 3 name=nil: %v", err)
		}
		corrSub2, err := authors.Find().Select("Authors.name").
			Where(database.NewQueryExpression(nil, nil, "AND").EqualFields("Authors.id", "Articles.author_id")).
			DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("corrSub2: %v", err)
		}
		coalRows, err := articles.Find().SelectAs("value", fb.Coalesce([]any{corrSub2, "1"})).OrderByAsc("Articles.id").AllRows(ctx)
		if err != nil || len(coalRows) != 3 {
			t.Fatalf("MultiArgumentCorrelatedSubquery = %#v err=%v", coalRows, err)
		}
		gotVals := []any{coalRows[0]["value"], coalRows[1]["value"], coalRows[2]["value"]}
		if gotVals[0] != "mariano" || gotVals[1] != "1" || gotVals[2] != "mariano" {
			t.Fatalf("gotVals = %v, want [mariano 1 mariano]", gotVals)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testTranspiledFunctionExpressionWithSubquery, ORM/Query/QueryRegressionTest::testTranspiledFunctionExpressionWithCorrelatedSubquery, ORM/Query/QueryRegressionTest::testAssociationSubQueryNoOffset, ORM/Query/QueryRegressionTest::testDeepHasManyEitherStrategy, ORM/Query/QueryRegressionTest::testEagerLoadOrderAndSubquery, ORM/Query/QueryRegressionTest::testEagerLoadingWithOrderAndLimitPreservation
func TestRegressionTranspiledAndSubqueryStrategy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		fb := database.FunctionsBuilder{}

		// testTranspiledFunctionExpressionWithSubquery
		subAu, err := authors.Find().Select("Authors.name").Where(map[string]any{"Authors.id": 1}).DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("subAu: %v", err)
		}
		concatRow, err := articles.Find().SelectAs("value", fb.Concat([]any{subAu, " appended"})).FirstRow(ctx)
		if err != nil || concatRow["value"] != "mariano appended" {
			t.Fatalf("TranspiledSubquery = %#v err=%v", concatRow, err)
		}

		// testTranspiledFunctionExpressionWithCorrelatedSubquery
		corrAu, err := authors.Find().Select("Authors.name").
			Where(database.NewQueryExpression(nil, nil, "AND").EqualFields("Authors.id", "Articles.author_id")).
			DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("corrAu: %v", err)
		}
		concatCorrRow, err := articles.Find().SelectAs("value", fb.Concat([]any{corrAu, " appended"})).OrderByAsc("Articles.id").FirstRow(ctx)
		if err != nil || concatCorrRow["value"] != "mariano appended" {
			t.Fatalf("TranspiledCorrelatedSubquery = %#v err=%v", concatCorrRow, err)
		}

		// testAssociationSubQueryNoOffset
		artTr := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tb := &orm.TranslateBehavior{Strategy: orm.TranslateStrategyEAV, Fields: []string{"title", "body"}}
		artTr.AddBehavior("Translate", tb)
		tb.SetLocale("eng")
		trOff, err := artTr.Find().Find("translations").OrderByAsc("Articles.id").Limit(10).Offset(1).All(ctx)
		if err != nil || len(trOff) != 2 {
			t.Fatalf("AssociationSubQueryNoOffset len=%d err=%v, want 2", len(trOff), err)
		}

		// testDeepHasManyEitherStrategy
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		featuredTags := orm.NewTable[FeaturedTag](orm.TableConfig{Alias: "FeaturedTags", Table: "featured_tags", PrimaryKey: []string{"tag_id"}, Connection: connName})
		tagsTr := orm.NewTable[TagTranslation](orm.TableConfig{Alias: "TagsTranslations", Table: "tags_translations", PrimaryKey: []string{"id", "locale"}, Connection: connName})
		orm.AddBelongsTo(featuredTags, "Tags", tags, orm.BelongsToConfig{ForeignKey: []string{"tag_id"}})
		hmSel := orm.AddHasMany(tags, "TagsTranslations", tagsTr, orm.HasManyConfig{ForeignKey: []string{"id"}, Strategy: orm.StrategySelect})
		viaSel, err := featuredTags.Find().Where(map[string]any{"FeaturedTags.tag_id": 2}).Contain("Tags.TagsTranslations").All(ctx)
		if err != nil || len(viaSel) != 1 || viaSel[0].Tag == nil || len(viaSel[0].Tag.TagsTranslations) != 1 ||
			viaSel[0].Tag.TagsTranslations[0].Name != "tag 2 translated into en_us" {
			t.Fatalf("DeepHasMany select = %#v err=%v", viaSel, err)
		}
		_ = hmSel
		tagsSub := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		ftSub := orm.NewTable[FeaturedTag](orm.TableConfig{Alias: "FeaturedTags", Table: "featured_tags", PrimaryKey: []string{"tag_id"}, Connection: connName})
		orm.AddBelongsTo(ftSub, "Tags", tagsSub, orm.BelongsToConfig{ForeignKey: []string{"tag_id"}})
		orm.AddHasMany(tagsSub, "TagsTranslations", tagsTr, orm.HasManyConfig{ForeignKey: []string{"id"}, Strategy: orm.StrategySubquery})
		viaSub, err := ftSub.Find().Where(map[string]any{"FeaturedTags.tag_id": 2}).Contain("Tags.TagsTranslations").All(ctx)
		if err != nil || len(viaSub) != 1 || viaSub[0].Tag == nil || len(viaSub[0].Tag.TagsTranslations) != 1 ||
			viaSub[0].Tag.TagsTranslations[0].Name != "tag 2 translated into en_us" {
			t.Fatalf("DeepHasMany subquery = %#v err=%v", viaSub, err)
		}

		// testEagerLoadOrderAndSubquery
		artOrd := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddHasMany(artOrd, "Comments", comments, orm.HasManyConfig{Strategy: orm.StrategySubquery})
		resOrd, err := artOrd.Find().SelectAs("score", 100).EnableAutoFields(true).Contain("Comments").Limit(5).OrderBy(map[string]any{"score": "desc"}).All(ctx)
		if err != nil || len(resOrd) != 3 {
			t.Fatalf("EagerLoadOrderAndSubquery len=%d err=%v, want 3", len(resOrd), err)
		}

		// testEagerLoadingWithOrderAndLimitPreservation
		auLim := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		artLim := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddHasMany(auLim, "Articles", artLim, orm.HasManyConfig{ForeignKey: []string{"author_id"}, Strategy: orm.StrategySubquery})
		for _, title := range []string{"Test Article X", "Test Article Y", "Test Article Z"} {
			e, _ := artLim.NewEntity(ctx, map[string]any{"author_id": 1, "title": title, "body": "Body", "published": "Y"})
			_, _ = artLim.Save(ctx, e)
		}
		au1, err := auLim.Find().
			ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.OrderByDesc("Articles.id").Limit(2)
			}).
			Where(map[string]any{"Authors.id": 1}).
			First(ctx)
		if err != nil || au1 == nil || len(au1.Articles) != 2 || au1.Articles[0].ID <= au1.Articles[1].ID {
			t.Fatalf("OrderAndLimitPreservation(order+limit): %#v err=%v", au1, err)
		}
		au1Ord, err := auLim.Find().
			ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.OrderByAsc("Articles.title")
			}).
			Where(map[string]any{"Authors.id": 1}).
			First(ctx)
		if err != nil || au1Ord == nil || len(au1Ord.Articles) < 5 {
			t.Fatalf("OrderAndLimitPreservation(order only): %#v err=%v", au1Ord, err)
		}
		titles := make([]string, len(au1Ord.Articles))
		for i, ar := range au1Ord.Articles {
			titles[i] = ar.Title
		}
		if !slices.IsSorted(titles) {
			t.Fatalf("expected sorted titles, got %v", titles)
		}
		au1LimOnly, err := auLim.Find().
			ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Limit(1)
			}).
			Where(map[string]any{"Authors.id": 1}).
			First(ctx)
		if err != nil || au1LimOnly == nil || len(au1LimOnly.Articles) != 1 {
			t.Fatalf("OrderAndLimitPreservation(limit only): %#v err=%v", au1LimOnly, err)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testExecutedSubqueryCanBeReused, ORM/Query/QueryRegressionTest::testSubqueryStrategyDoesNotMutateOrder, ORM/Query/QueryRegressionTest::testSubqueryStrategyWithMultipleHasMany, ORM/Query/QueryRegressionTest::testSubqueryStrategyOrderedByNonKeyColumn, ORM/Query/QueryRegressionTest::testSubqueryStrategyOrderedByExpression, ORM/Query/QueryRegressionTest::testSubqueryStrategyDeduplicatesPaginatedResults
func TestRegressionSubqueryPagination(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		conn, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		// testExecutedSubqueryCanBeReused
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		orm.AddBelongsTo(articles, "Users", users, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		sub1 := articles.Find().Select("id").Where(map[string]any{"title LIKE": "%First%", "id >=": 1})
		sub2 := users.Find().Select("id").Where(map[string]any{"username": "mariano"})
		if _, err := sub1.All(ctx); err != nil {
			t.Fatalf("pre-execute sub1: %v", err)
		}
		sub1DB, err := sub1.DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("sub1 DatabaseQuery: %v", err)
		}
		sub2DB, err := sub2.DatabaseQuery(ctx)
		if err != nil {
			t.Fatalf("sub2 DatabaseQuery: %v", err)
		}
		reused, err := articles.Find().Contain("Users").Where(map[string]any{
			"Users.id IN":    sub2DB,
			"Articles.id IN": sub1DB,
		}).All(ctx)
		if err != nil || len(reused) != 1 || reused[0].Title != "First Article" || reused[0].User == nil {
			t.Fatalf("ExecutedSubqueryCanBeReused: %#v err=%v", reused, err)
		}

		// testSubqueryStrategyDoesNotMutateOrder
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		artSub := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		orm.AddHasMany(authors, "Articles", artSub, orm.HasManyConfig{Strategy: orm.StrategySubquery})
		qOrder := authors.Find().Contain("Articles").OrderBy(map[string]any{"Authors.id": "DESC"}).Limit(2)
		sqlBefore, err := qOrder.SQL(ctx)
		if err != nil || !strings.Contains(strings.ToUpper(sqlBefore), "ORDER BY") {
			t.Fatalf("expected ORDER BY before All: sql=%s err=%v", sqlBefore, err)
		}
		if _, err := qOrder.All(ctx); err != nil {
			t.Fatalf("qOrder.All: %v", err)
		}
		sqlAfter, err := qOrder.SQL(ctx)
		if err != nil || !strings.Contains(strings.ToUpper(sqlAfter), "ORDER BY") {
			t.Fatalf("ORDER BY was mutated after All: sql=%s err=%v", sqlAfter, err)
		}

		// testSubqueryStrategyWithMultipleHasMany
		orm.AddHasMany(authors, "Comments", comments, orm.HasManyConfig{ForeignKey: []string{"user_id"}, Strategy: orm.StrategySubquery})
		multiHM, err := authors.Find().Contain("Articles", "Comments").OrderBy(map[string]any{"Authors.id": "DESC"}).Limit(2).All(ctx)
		if err != nil || len(multiHM) != 2 || multiHM[0].ID != 4 || multiHM[1].ID != 3 {
			t.Fatalf("MultipleHasMany: %#v err=%v", multiHM, err)
		}
		if len(multiHM[0].Comments) != 1 || multiHM[0].Comments[0].UserID != 4 || len(multiHM[0].Articles) != 0 {
			t.Fatalf("MultipleHasMany[0] (author 4): articles=%d comments=%#v", len(multiHM[0].Articles), multiHM[0].Comments)
		}
		if len(multiHM[1].Articles) != 1 || multiHM[1].Articles[0].Title != "Second Article" || len(multiHM[1].Comments) != 0 {
			t.Fatalf("MultipleHasMany[1] (author 3): articles=%#v comments=%d", multiHM[1].Articles, len(multiHM[1].Comments))
		}

		// testSubqueryStrategyOrderedByNonKeyColumn
		artNK := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddBelongsTo(artNK, "Authors", authors, orm.BelongsToConfig{})
		orm.AddHasMany(artNK, "Comments", comments, orm.HasManyConfig{Strategy: orm.StrategySubquery})
		nkRes, err := artNK.Find().Contain("Comments").InnerJoinWith("Authors").
			OrderBy(map[string]any{"Authors.name": "ASC"}).
			OrderBy(map[string]any{"Articles.id": "ASC"}).
			Limit(2).All(ctx)
		if err != nil || len(nkRes) != 2 || nkRes[0].ID != 2 || nkRes[1].ID != 1 ||
			len(nkRes[0].Comments) != 2 || len(nkRes[1].Comments) != 4 {
			t.Fatalf("OrderedByNonKeyColumn: %#v err=%v", nkRes, err)
		}

		// testSubqueryStrategyOrderedByExpression
		exprRes, err := artNK.Find().Contain("Comments").InnerJoinWith("Authors").
			OrderByAsc("Authors.name").OrderByAsc("Articles.id").Limit(2).All(ctx)
		if err != nil || len(exprRes) != 2 || exprRes[0].ID != 2 || exprRes[1].ID != 1 ||
			len(exprRes[0].Comments) != 2 || len(exprRes[1].Comments) != 4 {
			t.Fatalf("OrderedByExpression: %#v err=%v", exprRes, err)
		}

		// testSubqueryStrategyDeduplicatesPaginatedResults
		cap1 := &sqlCaptureHandler{}
		conn.SetLogger(database.NewQueryLogger(cap1, connName))
		defer conn.SetLogger(nil)
		dedupRes, err := artNK.Find().Contain("Comments").InnerJoinWith("Authors").
			OrderBy(map[string]any{"Authors.name": "ASC"}).
			OrderBy(map[string]any{"Articles.id": "ASC"}).
			Limit(1).Offset(1).All(ctx)
		if err != nil || len(dedupRes) != 1 || dedupRes[0].ID != 1 || len(dedupRes[0].Comments) != 4 {
			t.Fatalf("DeduplicatesPaginatedResults: %#v err=%v", dedupRes, err)
		}
		var subSQL string
		for _, s := range cap1.queries {
			if strings.Contains(s, "INNER JOIN (SELECT") {
				subSQL = s
			}
		}
		if subSQL == "" {
			t.Fatalf("expected INNER JOIN (SELECT subquery in logged queries: %v", cap1.queries)
		}
		if kind == "mysql" {
			ver, _ := conn.ServerVersion(ctx)
			if m, ok := conn.Driver().(*database.Mysql); ok && m.IsMariadb(ver) {
				if !strings.Contains(subSQL, "INNER JOIN (SELECT DISTINCT") || strings.Contains(subSQL, "GROUP BY") {
					t.Fatalf("MariaDB should use DISTINCT without GROUP BY, got: %s", subSQL)
				}
			}
		} else {
			if strings.Contains(subSQL, "SELECT DISTINCT") || !strings.Contains(subSQL, "GROUP BY") {
				t.Fatalf("non-MariaDB should use GROUP BY without DISTINCT, got: %s", subSQL)
			}
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testNestedMatchingConditionsStayOnTheirOwnJoin, ORM/Query/QueryRegressionTest::testLimitedQueryLoadsNestedAssociationOfJoinedTable
func TestRegressionNestedJoinsAndLimits(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		conn, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		// testNestedMatchingConditionsStayOnTheirOwnJoin
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		profiles := orm.NewTable[Profile](orm.TableConfig{Alias: "Profiles", Table: "profiles", Connection: connName})
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		at := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
		orm.AddBelongsTo(comments, "Profiles", profiles, orm.BelongsToConfig{ForeignKey: []string{"user_id"}})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{Through: at, Strategy: orm.StrategySubquery})

		cap2 := &sqlCaptureHandler{}
		conn.SetLogger(database.NewQueryLogger(cap2, connName))
		_, err := articles.Find().Contain("Tags").InnerJoinWith("Comments", func(q orm.AnyQuery) orm.AnyQuery {
			return q.InnerJoinWith("Profiles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Profiles.last_name": "iglesias"})
			})
		}).All(ctx)
		conn.SetLogger(nil)
		if err != nil {
			t.Fatalf("NestedMatchingConditionsStayOnTheirOwnJoin: %v", err)
		}
		var filterSQL string
		for _, s := range cap2.queries {
			if strings.Contains(s, "INNER JOIN (SELECT") {
				filterSQL = s
			}
		}
		if filterSQL == "" || strings.Count(filterSQL, "last_name") != 1 {
			t.Fatalf("expected last_name exactly once in subquery SQL, got count=%d sql=%s", strings.Count(filterSQL, "last_name"), filterSQL)
		}

		// testLimitedQueryLoadsNestedAssociationOfJoinedTable
		comLim := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		artLim := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddBelongsTo(comLim, "Articles", artLim, orm.BelongsToConfig{})
		orm.AddBelongsToMany(artLim, "Tags", tags, orm.BelongsToManyConfig{Through: at, Strategy: orm.StrategySubquery})

		cLim, err := comLim.Find().
			Contain("Articles.Tags").
			OrderByAsc("Articles.id").
			Limit(1).
			Offset(1).
			First(ctx)
		if err != nil || cLim == nil || cLim.Article == nil || cLim.Article.ID != 1 || len(cLim.Article.Tags) != 2 {
			t.Fatalf("LimitedQueryLoadsNestedAssociationOfJoinedTable: %#v err=%v", cLim, err)
		}
	})
}
