package translatetest

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

func attachShadow(t *testing.T, tbl orm.AnyTable, cfg *orm.TranslateBehavior) *orm.TranslateBehavior {
	t.Helper()
	if err := tbl.Behaviors().Load("Translate", cfg); err != nil {
		t.Fatalf("Load Shadow Translate behavior: %v", err)
	}
	return cfg
}

// Ports: ORM/Behavior/TranslateBehaviorShadowTableTest::testDefaultAliases, ORM/Behavior/TranslateBehaviorShadowTableTest::testDefaultPluginAliases, ORM/Behavior/TranslateBehaviorShadowTableTest::testAutoReferenceName, ORM/Behavior/TranslateBehaviorShadowTableTest::testChangingReferenceName, ORM/Behavior/TranslateBehaviorShadowTableTest::testAutoFieldDetection, ORM/Behavior/TranslateBehaviorShadowTableTest::testTranslationTableConfig
func TestShadowAliasesAndConfig(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testDefaultAliases + testAutoReferenceName + testTranslationTableConfig
		articles := newArticlesTable(connName)
		tb := attachShadow(t, articles, &orm.TranslateBehavior{})
		if tb.TranslationTableAliasName() != "ArticlesTranslations" ||
			tb.MainTableAlias() != "Articles" ||
			tb.HasOneAliasName() != "ArticlesTranslation" ||
			tb.TranslationTableName() != "articles_translations" {
			t.Fatalf("unexpected default aliases: tbl=%q alias=%q main=%q hasOne=%q",
				tb.TranslationTableName(), tb.TranslationTableAliasName(), tb.MainTableAlias(), tb.HasOneAliasName())
		}

		// testAutoFieldDetection
		tb.SetLocale("eng")
		first, err := articles.Find().Select("title").OrderByAsc("Articles.id").First(ctx)
		if err != nil || first.Title != "Title #1" {
			t.Fatalf("auto-detect find: %#v, err=%v", first, err)
		}
		fields, err := tb.TranslatedFields(ctx)
		if err != nil || !slices.Equal(fields, []string{"title", "body"}) {
			t.Fatalf("auto-detected fields = %v, err=%v; want [title body]", fields, err)
		}

		// testDefaultPluginAliases
		pluginArticles := newArticlesTable(connName)
		tbPlugin := attachShadow(t, pluginArticles, &orm.TranslateBehavior{Plugin: "SomeRandomPlugin"})
		if tbPlugin.TranslationTableAliasName() != "SomeRandomPlugin.ArticlesTranslations" ||
			tbPlugin.MainTableAlias() != "Articles" ||
			tbPlugin.HasOneAliasName() != "ArticlesTranslation" {
			t.Fatalf("unexpected plugin aliases: %q / %q / %q",
				tbPlugin.TranslationTableAliasName(), tbPlugin.MainTableAlias(), tbPlugin.HasOneAliasName())
		}
		tbPlugin.SetLocale("eng")
		pRow, err := pluginArticles.Find().OrderByAsc("Articles.id").First(ctx)
		if err != nil || pRow.Title != "Title #1" {
			t.Fatalf("plugin find: %#v, err=%v", pRow, err)
		}

		// testChangingReferenceName
		articlesRef := newArticlesTable(connName)
		tbRef := attachShadow(t, articlesRef, &orm.TranslateBehavior{ReferenceName: "Posts"})
		if tbRef.TranslationTableAliasName() != "PostsTranslations" ||
			tbRef.MainTableAlias() != "Articles" ||
			tbRef.HasOneAliasName() != "ArticlesTranslation" {
			t.Fatalf("unexpected referenceName aliases: %q / %q / %q",
				tbRef.TranslationTableAliasName(), tbRef.MainTableAlias(), tbRef.HasOneAliasName())
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorShadowTableTest::testNoUnnecessaryJoins, ORM/Behavior/TranslateBehaviorShadowTableTest::testNecessaryJoinsSelect, ORM/Behavior/TranslateBehaviorShadowTableTest::testNecessaryJoinsWhere, ORM/Behavior/TranslateBehaviorShadowTableTest::testNecessaryJoinsConfig, ORM/Behavior/TranslateBehaviorShadowTableTest::testTraversingWhereClauseWithNonStringField, ORM/Behavior/TranslateBehaviorShadowTableTest::testNecessaryJoinsOrder
func TestShadowNecessaryJoins(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		tb := attachShadow(t, articles, &orm.TranslateBehavior{})

		// testNoUnnecessaryJoins
		sql, err := articles.Find().SQL(ctx)
		if err != nil || strings.Contains(sql, "articles_translations") {
			t.Fatalf("default locale should not join articles_translations: sql=%s err=%v", sql, err)
		}
		tb.SetLocale("eng")
		sql, err = articles.Find().Select("id").SQL(ctx)
		if err != nil || strings.Contains(sql, "articles_translations") {
			t.Fatalf("select(id) should not join articles_translations: sql=%s err=%v", sql, err)
		}
		sql, err = articles.Find().Select("Other.title").SQL(ctx)
		if err != nil || strings.Contains(sql, "articles_translations") {
			t.Fatalf("select(Other.title) should not join articles_translations: sql=%s err=%v", sql, err)
		}

		// testNecessaryJoinsSelect
		for name, q := range map[string]*orm.Query[Article]{
			"all":            articles.Find(),
			"title":          articles.Find().Select("title"),
			"Articles.title": articles.Find().Select("Articles.title"),
		} {
			s, err := q.SQL(ctx)
			if err != nil || !strings.Contains(s, "articles_translations") {
				t.Fatalf("NecessaryJoinsSelect(%s) should join articles_translations: sql=%s err=%v", name, s, err)
			}
		}

		// testNecessaryJoinsWhere
		sql, err = articles.Find().Select("id").Where(map[string]any{"title": "First Article"}).SQL(ctx)
		if err != nil || !strings.Contains(sql, "articles_translations") {
			t.Fatalf("NecessaryJoinsWhere should join: sql=%s err=%v", sql, err)
		}

		// testNecessaryJoinsConfig
		articlesOnly := newArticlesTable(connName)
		attachShadow(t, articlesOnly, &orm.TranslateBehavior{OnlyTranslated: true}).SetLocale("eng")
		sql, err = articlesOnly.Find().Select("id").EnableAutoFields(false).SQL(ctx)
		if err != nil || !strings.Contains(sql, "articles_translations") {
			t.Fatalf("onlyTranslated should join: sql=%s err=%v", sql, err)
		}
		sql, err = articles.Find().ApplyOptions(orm.FindOptions{Custom: map[string]any{"filterByCurrentLocale": true}}).Select("id").EnableAutoFields(false).SQL(ctx)
		if err != nil || !strings.Contains(sql, "articles_translations") {
			t.Fatalf("filterByCurrentLocale=true should join: sql=%s err=%v", sql, err)
		}

		// testTraversingWhereClauseWithNonStringField
		nonStrCond := database.NewQueryExpression(nil, nil, "AND").Lt(database.NewQueryExpression("1", nil, "AND"), 50)
		sql, err = articles.Find().Where(nonStrCond).SQL(ctx)
		if err != nil || !strings.Contains(sql, "articles_translations") {
			t.Fatalf("non-string field in WHERE failed: sql=%s err=%v", sql, err)
		}

		// testNecessaryJoinsOrder
		sql, err = articles.Find().Select("id").OrderBy(map[string]any{"title": "desc"}).SQL(ctx)
		if err != nil || !strings.Contains(sql, "articles_translations") {
			t.Fatalf("NecessaryJoinsOrder should join: sql=%s err=%v", sql, err)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorShadowTableTest::testNoAmbiguousFields, ORM/Behavior/TranslateBehaviorShadowTableTest::testNoAmbiguousConditions, ORM/Behavior/TranslateBehaviorShadowTableTest::testNoAmbiguousOrderBy, ORM/Behavior/TranslateBehaviorShadowTableTest::testUnhydratedResults, ORM/Behavior/TranslateBehaviorShadowTableTest::testUsingFunctionExpression, ORM/Behavior/TranslateBehaviorShadowTableTest::testVirtualTranslationField
func TestShadowDisambiguationAndQueries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		tb := attachShadow(t, articles, &orm.TranslateBehavior{})
		tb.SetLocale("eng")

		// testNoAmbiguousFields
		if _, err := articles.Find().Select("id").All(ctx); err != nil {
			t.Fatalf("Select(id): %v", err)
		}
		if _, err := articles.Find().Select("title").All(ctx); err != nil {
			t.Fatalf("Select(title): %v", err)
		}

		// testNoAmbiguousConditions
		if res, err := articles.Find().Where(map[string]any{"id": 1}).All(ctx); err != nil || len(res) != 1 {
			t.Fatalf("Where(id: 1): res=%#v err=%v", res, err)
		}
		if res, err := articles.Find().Where(map[string]any{"title": "Title #1"}).All(ctx); err != nil || len(res) != 1 {
			t.Fatalf("Where(title: Title #1): res=%#v err=%v", res, err)
		}

		// testNoAmbiguousOrderBy
		rowsDesc, err := articles.Find().OrderBy(map[string]any{"id": "desc"}).AllRows(ctx)
		if err != nil || len(rowsDesc) != 3 || rowsDesc[0]["id"] != int64(3) || rowsDesc[2]["id"] != int64(1) {
			t.Fatalf("OrderBy(id desc): %#v err=%v", rowsDesc, err)
		}
		rowsTitle, err := articles.Find().OrderBy(map[string]any{"title": "asc"}).AllRows(ctx)
		if err != nil || len(rowsTitle) != 3 || rowsTitle[0]["title"] != "Title #1" || rowsTitle[2]["title"] != "Title #3" {
			t.Fatalf("OrderBy(title asc): %#v err=%v", rowsTitle, err)
		}

		// testUnhydratedResults
		tb.SetLocale("")
		row, err := articles.Find().Find("translations").OrderByAsc("Articles.id").FirstRow(ctx)
		if err != nil {
			t.Fatalf("FirstRow translations: %v", err)
		}
		if _, ok := row["title"]; !ok {
			t.Fatalf("expected title key in unhydrated row, got %#v", row)
		}

		// testUsingFunctionExpression
		tb.SetLocale("eng")
		fb := database.FunctionsBuilder{}
		fnRow, err := articles.Find().
			Select("title", "body").
			SelectAs("function_expression", fb.Concat([]any{
				database.NewIdentifierExpression("ArticlesTranslation.title"),
				" with a suffix",
			})).
			OrderByAsc("Articles.id").
			First(ctx)
		if err != nil {
			t.Fatalf("FunctionExpression: %v", err)
		}
		if fnRow.Title != "Title #1" || fnRow.Body != "Content #1" || fnRow.FuncExpr != "Title #1 with a suffix" || fnRow.Locale() != "eng" {
			t.Fatalf("unexpected FunctionExpression row: %#v", fnRow)
		}

		// testVirtualTranslationField
		articlesMore := newArticlesTable(connName)
		attachShadow(t, articlesMore, &orm.TranslateBehavior{
			TranslationTable:      "articles_more_translations",
			TranslationTableAlias: "ArticlesMoreTranslations",
		}).SetLocale("eng")
		moreRows, err := articlesMore.Find().OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatalf("VirtualTranslationField: %v", err)
		}
		if len(moreRows) != 3 || moreRows[0].Title != "Title #1" || moreRows[0].Subtitle != "SubTitle #1" || moreRows[2].Subtitle != "SubTitle #3" {
			t.Fatalf("unexpected virtual translation rows: %#v", moreRows)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorShadowTableTest::testSelfJoin, ORM/Behavior/TranslateBehaviorShadowTableTest::testFindWithAssociations, ORM/Behavior/TranslateBehaviorShadowTableTest::testFindWithBTMAssociations, ORM/Behavior/TranslateBehaviorShadowTableTest::testFindTranslationsAssociatedContain, ORM/Behavior/TranslateBehaviorShadowTableTest::testFindTranslations
func TestShadowSelfJoinAndAssociations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testSelfJoin
		articles := newArticlesTable(connName)
		copyTable := orm.NewTable[Article](orm.TableConfig{
			Alias:      "Copy",
			Table:      "articles",
			Connection: connName,
		})
		attachShadow(t, articles, &orm.TranslateBehavior{}).SetLocale("eng")
		attachShadow(t, copyTable, &orm.TranslateBehavior{ReferenceName: "Articles"}).SetLocale("deu")
		orm.AddBelongsTo(articles, "Copy", copyTable, orm.BelongsToConfig{
			ForeignKey: []string{"author_id"},
			Property:   "copy",
		})
		selfRow, err := articles.Find().Where(map[string]any{"Articles.id": 3}).Contain("Copy").First(ctx)
		if err != nil {
			t.Fatalf("SelfJoin: %v", err)
		}
		if selfRow.Title != "Title #3" || selfRow.Locale() != "eng" ||
			selfRow.Copy == nil || selfRow.Copy.Title != "Titel #1" || selfRow.Copy.Body != "Inhalt #1" || selfRow.Copy.Locale() != "deu" {
			t.Fatalf("unexpected self-join result: main=%#v copy=%#v", selfRow, selfRow.Copy)
		}

		// testFindWithAssociations
		articlesA := newArticlesTable(connName)
		authorsA := newAuthorsTable(connName)
		orm.AddBelongsTo(articlesA, "Authors", authorsA, orm.BelongsToConfig{})
		attachShadow(t, articlesA, &orm.TranslateBehavior{}).SetLocale("eng")
		resA, err := articlesA.Find().Find("translations").Contain("Authors").OrderByAsc("Articles.id").First(ctx)
		if err != nil || resA.Title != "Title #1" || resA.Author == nil || resA.Author.Name != "mariano" {
			t.Fatalf("FindWithAssociations: %#v, err=%v", resA, err)
		}

		// testFindWithBTMAssociations
		tags := newTagsTable(connName)
		jt := newArticlesTagsTable(connName)
		orm.AddBelongsToMany(articlesA, "Tags", tags, orm.BelongsToManyConfig{Through: jt})
		attachShadow(t, tags, &orm.TranslateBehavior{}).SetLocale("eng")
		resBTM, err := articlesA.Find().Contain("Tags").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil || len(resBTM.Tags) != 2 || resBTM.Tags[0].Name != "Tag #1" || resBTM.Tags[1].Name != "Tag #2" {
			t.Fatalf("FindWithBTMAssociations: %#v, err=%v", resBTM, err)
		}

		// testFindTranslationsAssociatedContain
		articlesAC := newArticlesTable(connName)
		authorsAC := newAuthorsTable(connName)
		orm.AddBelongsTo(articlesAC, "Authors", authorsAC, orm.BelongsToConfig{})
		attachShadow(t, articlesAC, &orm.TranslateBehavior{})
		attachShadow(t, authorsAC, &orm.TranslateBehavior{})
		resAC, err := articlesAC.Find().
			Find("translations").
			ContainWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Find("translations")
			}).
			Where(map[string]any{"Articles.id": 1}).
			First(ctx)
		if err != nil {
			t.Fatalf("FindTranslationsAssociatedContain: %v", err)
		}
		if resAC.Author == nil || orm.TranslationsOf(resAC.Author)["eng"] == nil || orm.TranslationsOf(resAC.Author)["eng"].Name != "May-rianoh" {
			t.Fatalf("expected translated author in contain, got %#v / %#v", resAC.Author, orm.TranslationsOf(resAC.Author))
		}

		// testFindTranslations
		allTr, err := articlesAC.Find().Find("translations", []string{"eng", "deu", "cze", "spa"}).OrderByAsc("Articles.id").All(ctx)
		if err != nil || len(allTr) != 3 {
			t.Fatalf("Shadow FindTranslations: len=%d err=%v", len(allTr), err)
		}
		if orm.TranslationsOf(&allTr[0])["eng"].Title != "Title #1" || orm.TranslationsOf(&allTr[0])["spa"].Body != "Contenido #1" {
			t.Fatalf("unexpected shadow translations: %#v", orm.TranslationsOf(&allTr[0]))
		}
		fourth, _ := articlesAC.NewEntity(ctx, map[string]any{"title": "Fourth Title"})
		_, _ = articlesAC.Save(ctx, fourth)
		fTr, _ := articlesAC.Find().Find("translations").Where(map[string]any{"Articles.id": fourth.ID}).First(ctx)
		if fTr.Title != "Fourth Title" || len(orm.TranslationsOf(fTr)) != 0 {
			t.Fatalf("expected empty translations for fourth, got %#v", orm.TranslationsOf(fTr))
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorShadowTableTest::testEmptyTranslationsDefaultBehavior, ORM/Behavior/TranslateBehaviorShadowTableTest::testEmptyTranslations, ORM/Behavior/TranslateBehaviorShadowTableTest::testTranslationFieldForTranslatedFields, ORM/Behavior/TranslateBehaviorShadowTableTest::testDelete, ORM/Behavior/TranslateBehaviorShadowTableTest::testModifiedEntityNotCleanAfterTranslationMapping
func TestShadowEmptyAndTranslationField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testEmptyTranslationsDefaultBehavior
		articles := newArticlesTable(connName)
		tb := attachShadow(t, articles, &orm.TranslateBehavior{})
		tb.SetLocale("zzz")
		r1, err := articles.Get(ctx, 1)
		if err != nil || r1.Title != "" || r1.Body != "" || r1.Description != nil {
			t.Fatalf("default allowEmpty=true zzz: %#v err=%v", r1, err)
		}

		// testEmptyTranslations (allowEmptyTranslations=false)
		articlesNoEmpty := newArticlesTable(connName)
		attachShadow(t, articlesNoEmpty, &orm.TranslateBehavior{DisallowEmptyTranslations: true}).SetLocale("zzz")
		r2, err := articlesNoEmpty.Get(ctx, 1)
		if err != nil || r2.Title != "First Article" || r2.Body != "First Article Body" || r2.Description != nil {
			t.Fatalf("allowEmpty=false zzz: %#v err=%v", r2, err)
		}

		// testTranslationFieldForTranslatedFields
		articlesTF := newArticlesTable(connName)
		tbTF := attachShadow(t, articlesTF, &orm.TranslateBehavior{
			Fields:        []string{"title", "body"},
			DefaultLocale: "en_US",
		})
		if got := tbTF.TranslationField("title"); got != "Articles.title" {
			t.Fatalf("en_US TranslationField(title) = %q", got)
		}
		i18n.SetLocale("es_ES")
		if got := tbTF.TranslationField("title"); got != "ArticlesTranslation.title" {
			t.Fatalf("es_ES TranslationField(title) = %q", got)
		}
		tbTF.SetLocale("en_US")
		if got := tbTF.TranslationField("title"); got != "Articles.title" {
			t.Fatalf("explicit en_US TranslationField(title) = %q", got)
		}
		tbTF.SetLocale("es")
		if got := tbTF.TranslationField("title"); got != "ArticlesTranslation.title" {
			t.Fatalf("explicit es TranslationField(title) = %q", got)
		}
		i18n.SetLocale("en_US")

		// testModifiedEntityNotCleanAfterTranslationMapping
		tb.SetLocale("fra")
		arts, err := articles.Find().All(ctx)
		if err != nil || len(arts) == 0 {
			t.Fatalf("Find fra: %v", err)
		}
		for i := range arts {
			arts[i].Published = "N"
			arts[i].SetDirty("published", true)
		}
		if !arts[0].IsDirty("published") {
			t.Fatalf("expected published to remain dirty")
		}

		// testDelete
		a1, _ := articles.Get(ctx, 1)
		if ok, err := articles.Delete(ctx, a1); err != nil || !ok {
			t.Fatalf("Delete 1: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "articles_translations", map[string]any{"id": 1}); n != 0 {
			t.Fatalf("expected 0 shadow translation rows for deleted article 1, got %d", n)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorShadowTableTest::testSaveWithAccessibleFalse, ORM/Behavior/TranslateBehaviorShadowTableTest::testSaveExistingRecordWithTranslatesField, ORM/Behavior/TranslateBehaviorShadowTableTest::testSaveNewRecordWithTranslatesField, ORM/Behavior/TranslateBehaviorShadowTableTest::testInsertNewTranslations, ORM/Behavior/TranslateBehaviorShadowTableTest::testBuildMarshalMapBuildEntities
func TestShadowSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testSaveWithAccessibleFalse
		baked := orm.NewTable[BakedArticle](orm.TableConfig{
			Alias:      "Articles",
			Table:      "articles",
			Connection: connName,
		})
		attachShadow(t, baked, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		ba, err := baked.Get(ctx, 1)
		if err != nil {
			t.Fatalf("Get baked 1: %v", err)
		}
		orm.Translation(ba, "xyz").Title = "XYZ title"
		orm.Translation(ba, "xyz").SetDirty("title", true)
		if ok, err := baked.Save(ctx, ba); err != nil || !ok {
			t.Fatalf("Save BakedArticle: ok=%v err=%v", ok, err)
		}

		// testSaveExistingRecordWithTranslatesField
		articles := newArticlesTable(connName)
		attachShadow(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		a1, _ := articles.Get(ctx, 1)
		_ = articles.PatchEntity(ctx, a1, map[string]any{
			"author_id": 1,
			"published": "Y",
			"_translations": map[string]any{
				"eng": map[string]any{"title": "First Article1", "body": "First Article content has been updated"},
				"spa": map[string]any{"title": "Mi nuevo titulo", "body": "Contenido Actualizado"},
			},
		})
		if ok, err := articles.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save existing with _translations: ok=%v err=%v", ok, err)
		}
		a1Tr, _ := articles.Find().Find("translations").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if orm.TranslationsOf(a1Tr)["eng"].Title != "First Article1" || orm.TranslationsOf(a1Tr)["spa"].Title != "Mi nuevo titulo" {
			t.Fatalf("unexpected shadow translations: %#v", orm.TranslationsOf(a1Tr))
		}

		// testSaveNewRecordWithTranslatesField
		articlesNew := newArticlesTable(connName)
		articlesNew.SetValidator("default", validation.NewValidator().NotBlank("title"))
		attachShadow(t, articlesNew, &orm.TranslateBehavior{
			DefaultLocale: "en",
			Fields:        []string{"title"},
		})
		ent, err := articlesNew.NewEntity(ctx, map[string]any{
			"author_id": 1,
			"published": "N",
			"_translations": map[string]any{
				"en": map[string]any{"title": "Title EN", "body": "Body EN"},
				"es": map[string]any{"title": "Title ES"},
				"fr": map[string]any{"title": "Title FR"},
			},
		})
		if err != nil {
			t.Fatalf("NewEntity: %v", err)
		}
		if ok, err := articlesNew.Save(ctx, ent); err != nil || !ok {
			t.Fatalf("Save new shadow with _translations: ok=%v err=%v", ok, err)
		}
		newLoaded, _ := articlesNew.Find().Find("translations").Where(map[string]any{"Articles.id": ent.ID}).First(ctx)
		if newLoaded.Title != "Title EN" || orm.TranslationsOf(newLoaded)["es"].Title != "Title ES" || orm.TranslationsOf(newLoaded)["fr"].Title != "Title FR" {
			t.Fatalf("unexpected saved new shadow article: %#v / %#v", newLoaded, orm.TranslationsOf(newLoaded))
		}

		// testInsertNewTranslations
		articlesIns := newArticlesTable(connName)
		tbIns := attachShadow(t, articlesIns, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		tbIns.SetLocale("fra")
		af, _ := articlesIns.Get(ctx, 2)
		af.Title = "Le titre"
		af.SetDirty("title", true)
		if ok, err := articlesIns.Save(ctx, af); err != nil || !ok {
			t.Fatalf("Insert shadow fra 1: ok=%v err=%v", ok, err)
		}
		af, _ = articlesIns.Get(ctx, 2)
		if af.Title != "Le titre" || af.Body != "Second Article Body" {
			t.Fatalf("shadow fra readback 1 = %#v", af)
		}
		af.Title = "Un autre titre"
		af.Body = "Le contenu"
		af.SetDirty("title", true)
		af.SetDirty("body", true)
		if ok, err := articlesIns.Save(ctx, af); err != nil || !ok {
			t.Fatalf("Insert shadow fra 2: ok=%v err=%v", ok, err)
		}
		af, _ = articlesIns.Get(ctx, 2)
		if af.Title != "Un autre titre" || af.Body != "Le contenu" {
			t.Fatalf("shadow fra readback 2 = %#v", af)
		}

		// testBuildMarshalMapBuildEntities (auto-detects fields when omitted)
		articlesMM := newArticlesTable(connName)
		tbMM := attachShadow(t, articlesMM, &orm.TranslateBehavior{})
		mmEnt, err := articlesMM.NewEntity(ctx, map[string]any{
			"_translations": map[string]any{
				"en": map[string]any{"title": "English Title", "body": "English Content"},
				"es": map[string]any{"title": "Titulo Español", "body": "Contenido Español"},
			},
		})
		if err != nil || len(orm.TranslationsOf(mmEnt)) != 2 {
			t.Fatalf("Shadow BuildMarshalMap: err=%v trs=%#v", err, orm.TranslationsOf(mmEnt))
		}
		detected, err := tbMM.TranslatedFields(ctx)
		if err != nil || !slices.Equal(detected, []string{"title", "body"}) {
			t.Fatalf("expected auto-detected fields after marshal, got %v err=%v", detected, err)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorShadowTableTest::testAllowEmptyFalse, ORM/Behavior/TranslateBehaviorShadowTableTest::testAllowEmptyFalseWithNull, ORM/Behavior/TranslateBehaviorShadowTableTest::testMixedAllowEmptyFalse, ORM/Behavior/TranslateBehaviorShadowTableTest::testMultipleAllowEmptyFalse
func TestShadowSaveAllowEmptyFalse(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testAllowEmptyFalse
		articles := newArticlesTable(connName)
		attachShadow(t, articles, &orm.TranslateBehavior{
			Fields:                    []string{"title"},
			DisallowEmptyTranslations: true,
		})
		a1, _ := articles.Get(ctx, 1)
		_ = articles.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{"fra": map[string]any{"title": ""}},
		})
		if ok, err := articles.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save empty fra shadow: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "articles_translations", map[string]any{"locale": "fra"}); n != 0 {
			t.Fatalf("expected 0 fra shadow rows, got %d", n)
		}

		// testAllowEmptyFalseWithNull
		articlesNull := newArticlesTable(connName)
		attachShadow(t, articlesNull, &orm.TranslateBehavior{
			Fields:                    []string{"title", "body"},
			DisallowEmptyTranslations: true,
		})
		a1, _ = articlesNull.Get(ctx, 1)
		_ = articlesNull.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{"fra": map[string]any{"title": "Title"}},
		})
		if ok, err := articlesNull.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save null shadow: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "articles_translations", map[string]any{"locale": "fra"}); n != 1 {
			t.Fatalf("expected 1 fra shadow row, got %d", n)
		}

		// testMixedAllowEmptyFalse
		_, _ = conn.Execute(ctx, `DELETE FROM articles_translations WHERE locale = 'fra'`)
		a1, _ = articlesNull.Get(ctx, 1)
		_ = articlesNull.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{"fra": map[string]any{"title": "", "body": "Bonjour"}},
		})
		if ok, err := articlesNull.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save mixed shadow: ok=%v err=%v", ok, err)
		}
		articlesNullRead := newArticlesTable(connName)
		attachShadow(t, articlesNullRead, &orm.TranslateBehavior{
			Fields:                    []string{"title", "body"},
			DisallowEmptyTranslations: true,
		}).SetLocale("fra")
		aFra, _ := articlesNullRead.Get(ctx, 1)
		if aFra.Title != "First Article" || aFra.Body != "Bonjour" {
			t.Fatalf("mixed shadow readback = %#v, want title='First Article', body='Bonjour'", aFra)
		}

		// testMultipleAllowEmptyFalse
		_, _ = conn.Execute(ctx, `DELETE FROM articles_translations WHERE locale IN ('fra', 'de')`)
		a1, _ = articlesNull.Get(ctx, 1)
		_ = articlesNull.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{
				"fra": map[string]any{"title": "", "body": "Bonjour"},
				"de":  map[string]any{"title": "Titel", "body": "Hallo"},
			},
		})
		if ok, err := articlesNull.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save multiple shadow: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "articles_translations", map[string]any{"locale": "de"}); n != 1 {
			t.Fatalf("expected 1 de shadow row, got %d", n)
		}
	})
}
