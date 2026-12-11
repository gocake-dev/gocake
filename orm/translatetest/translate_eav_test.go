package translatetest

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/internal/ormdb"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

func attachEAV(t *testing.T, tbl orm.AnyTable, cfg *orm.TranslateBehavior) *orm.TranslateBehavior {
	t.Helper()
	cfg.Strategy = orm.TranslateStrategyEAV
	if err := tbl.Behaviors().Load("Translate", cfg); err != nil {
		t.Fatalf("Load Translate behavior: %v", err)
	}
	return cfg
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testCustomTranslationTable, ORM/Behavior/TranslateBehaviorEavTest::testStrategy, ORM/Behavior/TranslateBehaviorEavTest::testComplexLocales, ORM/Behavior/TranslateBehaviorEavTest::testSetGetLocale, ORM/Behavior/TranslateBehaviorEavTest::testAutoReferenceName, ORM/Behavior/TranslateBehaviorEavTest::testChangingReferenceName
func TestEAVConfigAndLocale(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		customConn, _ := ormdb.OpenDB(t, kind+"_custom", dsn)
		ctx := context.Background()

		// testCustomTranslationTable
		execDDL(t, customConn,
			fmt.Sprintf(`CREATE TABLE custom_i18n_table (id %s, locale VARCHAR(6) NOT NULL, model VARCHAR(255) NOT NULL, foreign_key INTEGER NOT NULL, field VARCHAR(255) NOT NULL, content TEXT)`, idColDDL(kind)),
			`INSERT INTO custom_i18n_table (locale, model, foreign_key, field, content) VALUES ('eng', 'Articles', 1, 'title', 'Custom Title')`,
		)
		articles := newArticlesTable(connName)
		tb := attachEAV(t, articles, &orm.TranslateBehavior{
			TranslationTable:      "custom_i18n_table",
			TranslationTableAlias: "CustomI18n",
			TranslationConnection: customConn,
			Fields:                []string{"title", "body"},
		})
		if tb.TranslationTableName() != "custom_i18n_table" || tb.TranslationTableAliasName() != "CustomI18n" {
			t.Fatalf("unexpected custom translation table config: %q / %q", tb.TranslationTableName(), tb.TranslationTableAliasName())
		}
		gotConn, err := tb.TranslationConnectionValue()
		if err != nil || gotConn != customConn {
			t.Fatalf("expected custom connection, got %v (err %v)", gotConn, err)
		}

		// testStrategy
		articles = newArticlesTable(connName)
		tb = attachEAV(t, articles, &orm.TranslateBehavior{
			JoinStrategy: orm.StrategySelect,
			Fields:       []string{"title", "body"},
		})
		if tb.JoinStrategyValue() != orm.StrategySelect {
			t.Fatalf("JoinStrategy = %q, want select", tb.JoinStrategyValue())
		}

		// testComplexLocales
		i18n.SetLocale("en_US@calendar=japanese")
		if got := tb.Locale(); got != "en_US" {
			t.Fatalf("Locale() with @ option = %q, want en_US", got)
		}

		// testSetGetLocale
		i18n.SetLocale("en_US")
		if got := tb.Locale(); got != "en_US" {
			t.Fatalf("default Locale() = %q, want en_US", got)
		}
		tb.SetLocale("fra")
		if got := tb.Locale(); got != "fra" {
			t.Fatalf("SetLocale(fra) = %q, want fra", got)
		}
		tb.SetLocale("")
		if got := tb.Locale(); got != "en_US" {
			t.Fatalf("cleared SetLocale = %q, want en_US", got)
		}

		// testAutoReferenceName
		otherComments := orm.NewTable[Comment](orm.TableConfig{
			Alias:      "OtherComments",
			Table:      "comments",
			Connection: connName,
		})
		tbOther := attachEAV(t, otherComments, &orm.TranslateBehavior{Fields: []string{"comment"}})
		if tbOther.ReferenceNameValue() != "Comments" {
			t.Fatalf("auto ReferenceName = %q, want Comments", tbOther.ReferenceNameValue())
		}
		tbOther.SetLocale("eng")
		c, err := otherComments.Get(ctx, 1)
		if err != nil || c.Comment != "Comment #1" {
			t.Fatalf("OtherComments Get(1) = %#v, err=%v; want Comment #1", c, err)
		}

		// testChangingReferenceName
		otherComments2 := orm.NewTable[Comment](orm.TableConfig{
			Alias:      "OtherComments",
			Table:      "comments",
			Connection: connName,
		})
		tbRef := attachEAV(t, otherComments2, &orm.TranslateBehavior{
			ReferenceName: "Posts",
			Fields:        []string{"comment"},
		})
		if tbRef.ReferenceNameValue() != "Posts" {
			t.Fatalf("custom ReferenceName = %q, want Posts", tbRef.ReferenceNameValue())
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testTranslationFieldForTranslatedFields, ORM/Behavior/TranslateBehaviorEavTest::testTranslationFieldForOtherFields
func TestEAVTranslationField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		articles := newArticlesTable(connName)
		tb := attachEAV(t, articles, &orm.TranslateBehavior{
			Fields:        []string{"title", "body"},
			DefaultLocale: "en_US",
		})

		if got := tb.TranslationField("title"); got != "Articles.title" {
			t.Fatalf("default locale TranslationField(title) = %q, want Articles.title", got)
		}
		i18n.SetLocale("es_ES")
		if got := tb.TranslationField("title"); got != "Articles_title_translation.content" {
			t.Fatalf("es_ES TranslationField(title) = %q", got)
		}
		if got := tb.TranslationField("author_id"); got != "Articles.author_id" {
			t.Fatalf("other field TranslationField(author_id) = %q", got)
		}

		tb.SetLocale("en_US")
		if got := tb.TranslationField("title"); got != "Articles.title" {
			t.Fatalf("explicit en_US TranslationField(title) = %q", got)
		}
		tb.SetLocale("es")
		if got := tb.TranslationField("title"); got != "Articles_title_translation.content" {
			t.Fatalf("explicit es TranslationField(title) = %q", got)
		}
		if got := tb.TranslationField("published"); got != "Articles.published" {
			t.Fatalf("explicit es other field TranslationField(published) = %q", got)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocale, ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocaleWithNullTranslation, ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocaleWithgetConditions, ORM/Behavior/TranslateBehaviorEavTest::testFindList, ORM/Behavior/TranslateBehaviorEavTest::testFindCount, ORM/Behavior/TranslateBehaviorEavTest::testEmptyTranslations
func TestEAVFindSingleLocale(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testFindSingleLocale
		articles := newArticlesTable(connName)
		tb := attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		tb.SetLocale("eng")

		rows, err := articles.Find().OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatalf("Find eng: %v", err)
		}
		if len(rows) != 3 || rows[0].Title != "Title #1" || rows[0].Body != "Content #1" || rows[0].Locale() != "eng" {
			t.Fatalf("unexpected eng rows: %#v", rows)
		}
		if rows[2].Title != "Title #3" || rows[2].Body != "Content #3" {
			t.Fatalf("unexpected row[2]: %#v", rows[2])
		}

		// Subset select only translates selected field
		partial, err := articles.Find().Select("id", "title").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil || partial.Title != "Title #1" || partial.Body != "" || partial.Locale() != "eng" {
			t.Fatalf("partial select = %#v, err=%v", partial, err)
		}

		// testFindSingleLocaleWithNullTranslation (spa has body for #1 but no title -> falls back to First Article)
		tb.SetLocale("spa")
		spa1, err := articles.Get(ctx, 1)
		if err != nil {
			t.Fatalf("Get spa 1: %v", err)
		}
		if spa1.Title != "First Article" || spa1.Body != "Contenido #1" || spa1.Locale() != "spa" {
			t.Fatalf("spa1 = %#v, want title='First Article', body='Contenido #1'", spa1)
		}

		// testFindSingleLocaleWithgetConditions (filtering on translated field)
		tb.SetLocale("eng")
		condRows, err := articles.Find().Where(map[string]any{tb.TranslationField("title"): "Title #2"}).All(ctx)
		if err != nil || len(condRows) != 1 || condRows[0].ID != 2 {
			t.Fatalf("condRows = %#v, err=%v", condRows, err)
		}

		// testFindList
		list, err := articles.Find().OrderByAsc("Articles.id").List(ctx, orm.ListOptions{
			KeyField:   []string{"id"},
			ValueField: []string{"title"},
		})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(list) != 3 || list[0].Value != "Title #1" || list[1].Value != "Title #2" || list[2].Value != "Title #3" {
			t.Fatalf("unexpected list: %#v", list)
		}

		// testFindCount
		cnt, err := articles.Find().Count(ctx)
		if err != nil || cnt != 3 {
			t.Fatalf("Count = %d, err=%v; want 3", cnt, err)
		}

		// testEmptyTranslations (allowEmptyTranslations=false ignores '' description in spa)
		articles2 := newArticlesTable(connName)
		tb2 := attachEAV(t, articles2, &orm.TranslateBehavior{
			Fields:                    []string{"title", "body", "description"},
			DisallowEmptyTranslations: true,
		})
		tb2.SetLocale("spa")
		a1, err := articles2.Find().OrderByAsc("Articles.id").First(ctx)
		if err != nil {
			t.Fatalf("First spa allowEmpty=false: %v", err)
		}
		if a1.Description != nil {
			t.Fatalf("expected nil Description when empty translation ignored, got %q", *a1.Description)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testFindTranslations, ORM/Behavior/TranslateBehaviorEavTest::testFindFilteredTranslations, ORM/Behavior/TranslateBehaviorEavTest::testFindTranslationsList, ORM/Behavior/TranslateBehaviorEavTest::testFindTranslationsWithFieldOverriding, ORM/Behavior/TranslateBehaviorEavTest::testFindTranslationsFormatResultsIteration, ORM/Behavior/TranslateBehaviorEavTest::testUseCountInFindTranslations
func TestEAVFindTranslations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		tb := attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})

		// testFindTranslations
		all, err := articles.Find().Find("translations").OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatalf("Find translations: %v", err)
		}
		if len(all) != 3 {
			t.Fatalf("len = %d, want 3", len(all))
		}
		trs0 := orm.TranslationsOf(&all[0])
		if len(trs0) != 4 || trs0["eng"].Title != "Title #1" || trs0["deu"].Body != "Inhalt #1" || trs0["spa"].Body != "Contenido #1" {
			t.Fatalf("unexpected all[0] translations: %#v", trs0)
		}
		if all[0].Title != "First Article" {
			t.Fatalf("default locale title = %q, want First Article", all[0].Title)
		}
		// New article with no translations gets empty map
		fourth, err := articles.NewEntity(ctx, map[string]any{"title": "Fourth Title"})
		if err != nil {
			t.Fatalf("NewEntity: %v", err)
		}
		if ok, err := articles.Save(ctx, fourth); err != nil || !ok {
			t.Fatalf("Save fourth: ok=%v err=%v", ok, err)
		}
		fRow, err := articles.Find().Find("translations").Where(map[string]any{"Articles.id": fourth.ID}).First(ctx)
		if err != nil {
			t.Fatalf("Find fourth: %v", err)
		}
		if fRow.Title != "Fourth Title" || len(orm.TranslationsOf(fRow)) != 0 {
			t.Fatalf("unexpected fourth row: title=%q trs=%#v", fRow.Title, orm.TranslationsOf(fRow))
		}
		// Remove fourth so subsequent counts stay 3
		_, _ = articles.Delete(ctx, fourth)

		// testFindFilteredTranslations
		filtered, err := articles.Find().Find("translations", []string{"eng", "deu"}).OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatalf("filtered translations: %v", err)
		}
		if len(orm.TranslationsOf(&filtered[0])) != 2 || orm.TranslationsOf(&filtered[0])["cze"] != nil {
			t.Fatalf("unexpected filtered translations: %#v", orm.TranslationsOf(&filtered[0]))
		}

		// testFindTranslationsList
		grouped, err := articles.Find().
			Find("translations", []string{"deu"}).
			OrderByAsc("Articles.id").
			GroupedList(ctx, orm.ListOptions{
				KeyField:   []string{"title"},
				ValueField: []string{"_translations.deu.title"},
				GroupField: []string{"id"},
			})
		if err != nil {
			t.Fatalf("GroupedList translations: %v", err)
		}
		if len(grouped) != 3 || grouped[0].Entries[0].Key != "First Article" || grouped[0].Entries[0].Value != "Titel #1" {
			t.Fatalf("unexpected grouped list: %#v", grouped)
		}

		// testFindTranslationsWithFieldOverriding
		tb.SetLocale("cze")
		over, err := articles.Find().Find("translations", []string{"deu", "cze"}).OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatalf("Find translations cze: %v", err)
		}
		if over[0].Title != "Titulek #1" || over[0].Body != "Obsah #1" || orm.TranslationsOf(&over[0])["deu"].Title != "Titel #1" {
			t.Fatalf("unexpected overridden translations: %#v / %#v", over[0], orm.TranslationsOf(&over[0]))
		}

		// testFindTranslationsFormatResultsIteration
		tb.SetLocale("eng")
		fmtRes, err := articles.Find().Find("translations").OrderByAsc("Articles.id").Limit(1).
			FormatResults(func(rows []Article, _ orm.AnyQuery) []Article {
				for i := range rows {
					rows[i].First = "val"
				}
				for i := range rows {
					rows[i].Second = "loop"
				}
				return rows
			}, orm.FormatAppend).All(ctx)
		if err != nil {
			t.Fatalf("FormatResults: %v", err)
		}
		if len(fmtRes) != 1 || fmtRes[0].Title != "Title #1" || fmtRes[0].First != "val" || fmtRes[0].Second != "loop" || len(orm.TranslationsOf(&fmtRes[0])) == 0 {
			t.Fatalf("unexpected FormatResults output: %#v", fmtRes)
		}

		// testUseCountInFindTranslations
		tb.SetLocale("")
		cnt, err := articles.Find().Find("translations").Count(ctx)
		if err != nil || cnt != 3 {
			t.Fatalf("Count on find(translations) = %d, err=%v; want 3", cnt, err)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testFilterUntranslated, ORM/Behavior/TranslateBehaviorEavTest::testFilterUntranslatedWithFinder, ORM/Behavior/TranslateBehaviorEavTest::testTranslationWithUnionQuery, ORM/Behavior/TranslateBehaviorEavTest::testModifiedEntityNotCleanAfterTranslationMapping
func TestEAVFilterAndUnion(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testFilterUntranslated
		comments := newCommentsTable(connName)
		tb := attachEAV(t, comments, &orm.TranslateBehavior{
			Fields:         []string{"comment"},
			OnlyTranslated: true,
		})
		tb.SetLocale("spa")
		res, err := comments.Find().All(ctx)
		if err != nil {
			t.Fatalf("OnlyTranslated spa: %v", err)
		}
		if len(res) != 1 || res[0].ID != 4 || res[0].Comment != "Comentario #4" {
			t.Fatalf("expected only comment 4 in spa, got %#v", res)
		}
		// Override filterByCurrentLocale=false
		resAll, err := comments.Find().ApplyOptions(orm.FindOptions{Custom: map[string]any{"filterByCurrentLocale": false}}).All(ctx)
		if err != nil || len(resAll) != 6 {
			t.Fatalf("filterByCurrentLocale=false len=%d err=%v, want 6", len(resAll), err)
		}

		// testFilterUntranslatedWithFinder (onlyTranslated=false, filterByCurrentLocale=true)
		comments2 := newCommentsTable(connName)
		tb2 := attachEAV(t, comments2, &orm.TranslateBehavior{Fields: []string{"comment"}})
		tb2.SetLocale("spa")
		resFiltered, err := comments2.Find().ApplyOptions(orm.FindOptions{Custom: map[string]any{"filterByCurrentLocale": true}}).All(ctx)
		if err != nil || len(resFiltered) != 1 || resFiltered[0].ID != 4 {
			t.Fatalf("filterByCurrentLocale=true got %#v, err=%v", resFiltered, err)
		}

		// testTranslationWithUnionQuery
		q1 := comments2.Find().Where(map[string]any{"Comments.id": 6})
		q2 := comments2.Find().Where(map[string]any{"Comments.id": 5})
		unionRes, err := q1.Union(q2).All(ctx)
		if err != nil {
			t.Fatalf("Union: %v", err)
		}
		slices.SortFunc(unionRes, func(a, b Comment) int { return int(a.ID - b.ID) })
		if len(unionRes) != 2 || unionRes[0].Comment != "First Comment for Second Article" || unionRes[1].Comment != "Second Comment for Second Article" {
			t.Fatalf("unexpected union results: %#v", unionRes)
		}

		// testModifiedEntityNotCleanAfterTranslationMapping
		articles := newArticlesTable(connName)
		tbA := attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		tbA.SetLocale("fra")
		arts, err := articles.Find().All(ctx)
		if err != nil || len(arts) == 0 {
			t.Fatalf("Find fra: %v", err)
		}
		for i := range arts {
			arts[i].Published = "N"
			arts[i].SetDirty("published", true)
		}
		if !arts[0].IsDirty("published") {
			t.Fatalf("expected published to stay dirty")
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocaleAssociatedEnv, ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocaleHasMany, ORM/Behavior/TranslateBehaviorEavTest::testTranslationsHasMany, ORM/Behavior/TranslateBehaviorEavTest::testTranslationsHasManyWithOverride, ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocaleBelongsto, ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocaleBelongstoLoadInto
func TestEAVAssociationsFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		comments := newCommentsTable(connName)
		authors := newAuthorsTable(connName)
		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsTo(comments, "Articles", articles, orm.BelongsToConfig{})

		tbA := attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		tbC := attachEAV(t, comments, &orm.TranslateBehavior{Fields: []string{"comment"}})
		attachEAV(t, authors, &orm.TranslateBehavior{Fields: []string{"name"}})

		// testFindSingleLocaleAssociatedEnv
		i18n.SetLocale("eng")
		res, err := articles.Find().Contain("Comments", "Authors").OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatalf("AssociatedEnv: %v", err)
		}
		if res[0].Title != "Title #1" || res[0].Author == nil || res[0].Author.Name != "May-rianoh" {
			t.Fatalf("unexpected article[0]/author: %#v / %#v", res[0], res[0].Author)
		}
		if len(res[0].Comments) != 4 || res[0].Comments[0].Comment != "Comment #1" {
			t.Fatalf("unexpected comments: %#v", res[0].Comments)
		}

		// testFindSingleLocaleHasMany
		i18n.SetLocale("en_US")
		tbC.SetLocale("eng")
		resHM, err := articles.Find().Contain("Comments").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil || resHM.Title != "First Article" || resHM.Comments[0].Comment != "Comment #1" {
			t.Fatalf("HasMany single locale: %#v, err=%v", resHM, err)
		}

		// testTranslationsHasMany
		tbC.SetLocale("")
		resHMTr, err := articles.Find().
			ContainWith("Comments", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Find("translations")
			}).
			Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil {
			t.Fatalf("TranslationsHasMany: %v", err)
		}
		if orm.TranslationsOf(&resHMTr.Comments[0])["eng"].Comment != "Comment #1" {
			t.Fatalf("expected Comment #1 translation on comment[0], got %#v", orm.TranslationsOf(&resHMTr.Comments[0]))
		}

		// testTranslationsHasManyWithOverride
		tbA.SetLocale("deu")
		tbC.SetLocale("spa")
		resHMOver, err := articles.Find().
			ContainWith("Comments", func(q orm.AnyQuery) orm.AnyQuery {
				return q.OrderByAsc("Comments.id").Find("translations")
			}).
			Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil {
			t.Fatalf("TranslationsHasManyWithOverride: %v", err)
		}
		if resHMOver.Title != "Titel #1" || resHMOver.Comments[3].Comment != "Comentario #4" || orm.TranslationsOf(&resHMOver.Comments[3])["eng"].Comment != "Comment #4" {
			t.Fatalf("unexpected override hasMany: title=%q c3=%q tr=%#v", resHMOver.Title, resHMOver.Comments[3].Comment, orm.TranslationsOf(&resHMOver.Comments[3]))
		}

		// testFindSingleLocaleBelongsto
		tbA.SetLocale("eng")
		tbC.SetLocale("")
		c1, err := comments.Find().Contain("Articles").Where(map[string]any{"Comments.id": 1}).First(ctx)
		if err != nil || c1.Article == nil || c1.Article.Title != "Title #1" || c1.Article.Locale() != "eng" {
			t.Fatalf("BelongsTo single locale: %#v, err=%v", c1, err)
		}

		// testFindSingleLocaleBelongstoLoadInto
		cPlain, err := comments.Get(ctx, 1)
		if err != nil {
			t.Fatalf("Get comment 1: %v", err)
		}
		if err := comments.LoadInto(ctx, []*Comment{cPlain}, "Articles"); err != nil {
			t.Fatalf("LoadInto Articles: %v", err)
		}
		if cPlain.Article == nil || cPlain.Article.Title != "Title #1" {
			t.Fatalf("LoadInto translated Article = %#v, want Title #1", cPlain.Article)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testFindSingleLocaleBelongsToMany, ORM/Behavior/TranslateBehaviorEavTest::testGetAssociationNotDirtyBelongsTo, ORM/Behavior/TranslateBehaviorEavTest::testGetAssociationNotDirtyHasOne, ORM/Behavior/TranslateBehaviorEavTest::testDelete
func TestEAVAssociationsMore(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// Add tag translations for EAV
		execDDL(t, conn, `INSERT INTO i18n (locale, model, foreign_key, field, content) VALUES ('eng', 'Tags', 1, 'name', 'Tag #1'), ('eng', 'Tags', 2, 'name', 'Tag #2')`)

		articles := newArticlesTable(connName)
		authors := newAuthorsTable(connName)
		tags := newTagsTable(connName)
		jt := newArticlesTagsTable(connName)
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{Through: jt})

		tbT := attachEAV(t, tags, &orm.TranslateBehavior{Fields: []string{"name"}})
		tbT.SetLocale("eng")

		// testFindSingleLocaleBelongsToMany
		a1, err := articles.Find().Contain("Tags").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil {
			t.Fatalf("Contain Tags: %v", err)
		}
		if len(a1.Tags) != 2 || a1.Tags[0].Name != "Tag #1" || a1.Tags[1].Name != "Tag #2" {
			t.Fatalf("unexpected BTM translated tags: %#v", a1.Tags)
		}

		// testGetAssociationNotDirtyBelongsTo
		tbAu := attachEAV(t, authors, &orm.TranslateBehavior{Fields: []string{"name"}})
		tbAu.SetLocale("eng")
		a2, err := articles.Find().Contain("Authors").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil || a2.Author == nil || a2.Author.IsDirty("name") || len(a2.Author.Dirty()) != 0 {
			t.Fatalf("BelongsTo author dirty = %v, err=%v", a2.Author.Dirty(), err)
		}

		// testGetAssociationNotDirtyHasOne
		articlesHO := newArticlesTable(connName)
		authorsHO := newAuthorsTable(connName)
		orm.AddHasOne(authorsHO, "Articles", articlesHO, orm.HasOneConfig{Property: "article"})
		attachEAV(t, articlesHO, &orm.TranslateBehavior{Fields: []string{"title", "body"}}).SetLocale("eng")
		auHO, err := authorsHO.Find().Contain("Articles").Where(map[string]any{"Authors.id": 1}).First(ctx)
		if err != nil || auHO.Article == nil || len(auHO.Article.Dirty()) != 0 {
			t.Fatalf("HasOne article dirty = %v, err=%v", auHO.Article.Dirty(), err)
		}

		// testDelete
		tbA := attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		tbA.SetLocale("eng")
		aClean, err := articles.Get(ctx, 1)
		if err != nil || len(aClean.Dirty()) != 0 {
			t.Fatalf("translated entity dirty = %v, err=%v", aClean.Dirty(), err)
		}
		if ok, err := articles.Delete(ctx, aClean); err != nil || !ok {
			t.Fatalf("Delete article 1: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"model": "Articles", "foreign_key": 1}); n != 0 {
			t.Fatalf("expected 0 i18n rows for deleted article 1, got %d", n)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testDeepMatchingDoesNotCreateAssociationProperty, ORM/Behavior/TranslateBehaviorEavTest::testLocalePropertyIsSetInMatchingData, ORM/Behavior/TranslateBehaviorEavTest::testLocalePropertyIsSetInMatchingDataWhenUsingDeepMatching, ORM/Behavior/TranslateBehaviorEavTest::testLocalePropertyIsSetInMatchingDataWhenUsingContainedMatching
func TestEAVMatching(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		comments := newCommentsTable(connName)
		authors := newAuthorsTable(connName)
		tags := newTagsTable(connName)
		jt := newArticlesTagsTable(connName)

		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
		orm.AddBelongsTo(comments, "Authors", authors, orm.BelongsToConfig{ForeignKey: []string{"user_id"}})
		orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{Through: jt})

		tbC := attachEAV(t, comments, &orm.TranslateBehavior{Fields: []string{"comment"}})
		tbC.SetLocale("abc")
		tbAu := attachEAV(t, authors, &orm.TranslateBehavior{Fields: []string{"name"}})
		tbAu.SetLocale("xyz")

		// testDeepMatchingDoesNotCreateAssociationProperty
		res, err := articles.Find().Contain("Comments").Matching("Comments.Authors").First(ctx)
		if err != nil {
			t.Fatalf("DeepMatching: %v", err)
		}
		if len(res.Comments) == 0 || res.Comments[0].Author != nil {
			t.Fatalf("expected Comments[0].Author to stay nil, got %#v", res.Comments)
		}

		// testLocalePropertyIsSetInMatchingData
		res2, err := articles.Find().Contain("Comments").Matching("Comments").First(ctx)
		if err != nil {
			t.Fatalf("Matching Comments: %v", err)
		}
		if res2.Matching.Comments == nil || res2.Matching.Comments.Locale() != "abc" {
			t.Fatalf("expected _matchingData.Comments._locale == abc, got %#v", res2.Matching.Comments)
		}

		// testLocalePropertyIsSetInMatchingDataWhenUsingDeepMatching
		res3, err := articles.Find().Contain("Comments.Authors").Matching("Comments.Authors").First(ctx)
		if err != nil {
			t.Fatalf("DeepMatching locale: %v", err)
		}
		if res3.Matching.Comments == nil || res3.Matching.Comments.Locale() != "abc" ||
			res3.Matching.Authors == nil || res3.Matching.Authors.Locale() != "xyz" {
			t.Fatalf("unexpected deep matching locales: comments=%#v authors=%#v", res3.Matching.Comments, res3.Matching.Authors)
		}

		// testLocalePropertyIsSetInMatchingDataWhenUsingContainedMatching
		articles2 := newArticlesTable(connName)
		authors2 := newAuthorsTable(connName)
		tags2 := newTagsTable(connName)
		orm.AddHasMany(authors2, "Articles", articles2, orm.HasManyConfig{})
		orm.AddBelongsToMany(articles2, "Tags", tags2, orm.BelongsToManyConfig{Through: jt})
		attachEAV(t, articles2, &orm.TranslateBehavior{Fields: []string{"title", "body"}}).SetLocale("abc")
		attachEAV(t, tags2, &orm.TranslateBehavior{Fields: []string{"name"}}).SetLocale("xyz")

		au, err := authors2.Find().
			ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Matching("Tags")
			}).
			Contain("Articles.Tags").
			OrderByAsc("Authors.id").
			First(ctx)
		if err != nil {
			t.Fatalf("ContainedMatching: %v", err)
		}
		if len(au.Articles) == 0 || au.Articles[0].Locale() != "abc" {
			t.Fatalf("expected Articles[0]._locale == abc, got %#v", au.Articles)
		}
		if au.Articles[0].Matching.Tags == nil || au.Articles[0].Matching.Tags.Locale() != "xyz" {
			t.Fatalf("expected Articles[0]._matchingData.Tags._locale == xyz, got %#v", au.Articles[0].Matching.Tags)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testUpdateSingleLocale, ORM/Behavior/TranslateBehaviorEavTest::testInsertNewTranslations, ORM/Behavior/TranslateBehaviorEavTest::testUpdateTranslationWithLocaleInEntity, ORM/Behavior/TranslateBehaviorEavTest::testSaveTranslationWithAssociationWhitelist, ORM/Behavior/TranslateBehaviorEavTest::testSaveWithCleanFields, ORM/Behavior/TranslateBehaviorEavTest::testSaveDefaultLocale
func TestEAVSaveSingleLocale(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		comments := newCommentsTable(connName)
		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
		tb := attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})

		// testUpdateSingleLocale
		tb.SetLocale("eng")
		a, err := articles.Get(ctx, 1)
		if err != nil {
			t.Fatalf("Get 1 eng: %v", err)
		}
		a.Title = "New Title #1"
		a.SetDirty("title", true)
		if ok, err := articles.Save(ctx, a); err != nil || !ok {
			t.Fatalf("Save eng: ok=%v err=%v", ok, err)
		}
		aCheck, _ := articles.Get(ctx, 1)
		if aCheck.Title != "New Title #1" {
			t.Fatalf("eng Title = %q, want New Title #1", aCheck.Title)
		}
		tb.SetLocale("en_US")
		aOrig, _ := articles.Get(ctx, 1)
		if aOrig.Title != "First Article" {
			t.Fatalf("default Title was overwritten: %q", aOrig.Title)
		}

		// testInsertNewTranslations
		tb.SetLocale("fra")
		aFra, _ := articles.Get(ctx, 1)
		aFra.Title = "Le titre"
		aFra.SetDirty("title", true)
		if ok, err := articles.Save(ctx, aFra); err != nil || !ok {
			t.Fatalf("Save fra 1: ok=%v err=%v", ok, err)
		}
		if aFra.Locale() != "fra" {
			t.Fatalf("expected _locale == fra, got %q", aFra.Locale())
		}
		aFra, _ = articles.Get(ctx, 1)
		if aFra.Title != "Le titre" || aFra.Body != "First Article Body" {
			t.Fatalf("fra readback = %#v", aFra)
		}
		aFra.Title = "Un autre titre"
		aFra.Body = "Le contenu"
		aFra.SetDirty("title", true)
		aFra.SetDirty("body", true)
		if ok, err := articles.Save(ctx, aFra); err != nil || !ok {
			t.Fatalf("Save fra 2: ok=%v err=%v", ok, err)
		}
		aFra, _ = articles.Get(ctx, 1)
		if aFra.Title != "Un autre titre" || aFra.Body != "Le contenu" {
			t.Fatalf("fra readback 2 = %#v", aFra)
		}

		// testUpdateTranslationWithLocaleInEntity
		tb.SetLocale("")
		aLoc, _ := articles.Get(ctx, 2)
		aLoc.SetLocale("fra")
		aLoc.Title = "Deuxième"
		aLoc.SetDirty("title", true)
		if ok, err := articles.Save(ctx, aLoc); err != nil || !ok {
			t.Fatalf("Save with entity _locale: ok=%v err=%v", ok, err)
		}
		tb.SetLocale("fra")
		a2Fra, _ := articles.Get(ctx, 2)
		if a2Fra.Title != "Deuxième" {
			t.Fatalf("a2Fra.Title = %q, want Deuxième", a2Fra.Title)
		}

		// testSaveTranslationWithAssociationWhitelist
		tb.SetLocale("deu")
		aWL, _ := articles.Get(ctx, 2)
		aWL.Title = "Geändert"
		aWL.SetDirty("title", true)
		if ok, err := articles.Save(ctx, aWL, orm.SaveAssociated("Comments")); err != nil || !ok {
			t.Fatalf("Save with association whitelist: ok=%v err=%v", ok, err)
		}
		aWLCheck, _ := articles.Get(ctx, 2)
		if aWLCheck.Title != "Geändert" {
			t.Fatalf("whitelist Title = %q, want Geändert", aWLCheck.Title)
		}

		// testSaveWithCleanFields
		articlesOnlyTitle := newArticlesTable(connName)
		attachEAV(t, articlesOnlyTitle, &orm.TranslateBehavior{Fields: []string{"title"}}).SetLocale("fra")
		aClean2, _ := articlesOnlyTitle.Get(ctx, 3)
		origTitle := aClean2.Title
		aClean2.Body = "New Body"
		aClean2.SetDirty("body", true)
		if ok, err := articlesOnlyTitle.Save(ctx, aClean2); err != nil || !ok {
			t.Fatalf("Save clean translated field: ok=%v err=%v", ok, err)
		}
		aClean2Check, _ := articlesOnlyTitle.Get(ctx, 3)
		if aClean2Check.Body != "New Body" || aClean2Check.Title != origTitle {
			t.Fatalf("clean fields readback = %#v, want body='New Body', title=%q", aClean2Check, origTitle)
		}

		// testSaveDefaultLocale
		tb.SetLocale("")
		aDef, _ := articles.Get(ctx, 3)
		_ = articles.PatchEntity(ctx, aDef, map[string]any{"title": "Default Title", "body": "Default Body"})
		if ok, err := articles.Save(ctx, aDef); err != nil || !ok {
			t.Fatalf("Save default locale: ok=%v err=%v", ok, err)
		}
		aDefCheck, _ := articles.Get(ctx, 3)
		if aDefCheck.Title != "Default Title" || aDefCheck.Body != "Default Body" {
			t.Fatalf("default locale readback = %#v", aDefCheck)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testAllowEmptyFalse, ORM/Behavior/TranslateBehaviorEavTest::testAllowEmptyFalseWithNull, ORM/Behavior/TranslateBehaviorEavTest::testMixedAllowEmptyFalse, ORM/Behavior/TranslateBehaviorEavTest::testMultipleAllowEmptyFalse
func TestEAVSaveAllowEmptyFalse(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testAllowEmptyFalse
		articles := newArticlesTable(connName)
		attachEAV(t, articles, &orm.TranslateBehavior{
			Fields:                    []string{"title"},
			DisallowEmptyTranslations: true,
		})
		a1, _ := articles.Find().OrderByAsc("Articles.id").First(ctx)
		_ = articles.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{"fra": map[string]any{"title": ""}},
		})
		if ok, err := articles.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save empty fra: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"locale": "fra"}); n != 0 {
			t.Fatalf("expected 0 fra rows, got %d", n)
		}
		a2, _ := articles.Get(ctx, 2)
		_ = articles.PatchEntity(ctx, a2, map[string]any{"title": "Second Article updated"})
		if ok, err := articles.Save(ctx, a2); err != nil || !ok {
			t.Fatalf("Save a2: ok=%v err=%v", ok, err)
		}

		// testAllowEmptyFalseWithNull
		articlesNull := newArticlesTable(connName)
		attachEAV(t, articlesNull, &orm.TranslateBehavior{
			Fields:                    []string{"title", "description"},
			DisallowEmptyTranslations: true,
		})
		a1, _ = articlesNull.Get(ctx, 1)
		_ = articlesNull.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{"fra": map[string]any{"title": "Title"}},
		})
		if ok, err := articlesNull.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save allowEmptyFalseWithNull: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"locale": "fra", "field": "title"}); n != 1 {
			t.Fatalf("expected 1 fra title row, got %d", n)
		}

		// testMixedAllowEmptyFalse
		_, _ = conn.Execute(ctx, `DELETE FROM i18n WHERE locale = 'fra'`)
		articlesMix := newArticlesTable(connName)
		attachEAV(t, articlesMix, &orm.TranslateBehavior{
			Fields:                    []string{"title", "body"},
			DisallowEmptyTranslations: true,
		})
		a1, _ = articlesMix.Get(ctx, 1)
		_ = articlesMix.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{"fra": map[string]any{"title": "", "body": "Bonjour"}},
		})
		if ok, err := articlesMix.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save mixed: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"locale": "fra", "field": "body"}); n != 1 {
			t.Fatalf("expected 1 fra body row, got %d", n)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"locale": "fra", "field": "title"}); n != 0 {
			t.Fatalf("expected 0 fra title rows, got %d", n)
		}

		// testMultipleAllowEmptyFalse
		_, _ = conn.Execute(ctx, `DELETE FROM i18n WHERE locale IN ('fra', 'de')`)
		a1, _ = articlesMix.Get(ctx, 1)
		_ = articlesMix.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{
				"fra": map[string]any{"title": "", "body": "Bonjour"},
				"de":  map[string]any{"title": "Titel", "body": "Hallo"},
			},
		})
		if ok, err := articlesMix.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save multiple: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"locale": "fra", "field": "title"}); n != 0 {
			t.Fatalf("expected 0 fra title rows, got %d", n)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"locale": "de"}); n != 2 {
			t.Fatalf("expected 2 de rows, got %d", n)
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testSaveMultipleTranslations, ORM/Behavior/TranslateBehaviorEavTest::testSaveExistingTranslationDoesNotUpdateOtherModels, ORM/Behavior/TranslateBehaviorEavTest::testSaveMultipleNewTranslations, ORM/Behavior/TranslateBehaviorEavTest::testSavingWithNonDefaultLocale, ORM/Behavior/TranslateBehaviorEavTest::testSaveDefaultLocaleFalse, ORM/Behavior/TranslateBehaviorEavTest::testSaveTranslationDefaultLocale
func TestEAVSaveMultipleAndDefaultFalse(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})

		// testSaveMultipleTranslations
		a, _ := articles.Get(ctx, 1)
		orm.Translation(a, "eng").Title = "Updated Eng"
		orm.Translation(a, "eng").SetDirty("title", true)
		orm.Translation(a, "spa").Title = "Nuevo Esp"
		orm.Translation(a, "spa").SetDirty("title", true)
		if ok, err := articles.Save(ctx, a); err != nil || !ok {
			t.Fatalf("SaveMultipleTranslations: ok=%v err=%v", ok, err)
		}
		aTr, _ := articles.Find().Find("translations").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if orm.TranslationsOf(aTr)["eng"].Title != "Updated Eng" || orm.TranslationsOf(aTr)["spa"].Title != "Nuevo Esp" {
			t.Fatalf("unexpected translations after multi-save: %#v", orm.TranslationsOf(aTr))
		}

		// testSaveExistingTranslationDoesNotUpdateOtherModels
		execDDL(t, conn, `INSERT INTO i18n (locale, model, foreign_key, field, content) VALUES ('eng', 'OtherModel', 1, 'title', 'Keep Me')`)
		a, _ = articles.Get(ctx, 1)
		orm.Translation(a, "eng").Title = "Only Articles"
		orm.Translation(a, "eng").SetDirty("title", true)
		if ok, err := articles.Save(ctx, a); err != nil || !ok {
			t.Fatalf("Save other model check: ok=%v err=%v", ok, err)
		}
		if n := countRows(t, conn, "i18n", map[string]any{"model": "OtherModel", "content": "Keep Me"}); n != 1 {
			t.Fatalf("OtherModel translation was modified!")
		}

		// testSaveMultipleNewTranslations
		newArt, _ := articles.NewEntity(ctx, map[string]any{"title": "Brand New", "body": "Body"})
		orm.Translation(newArt, "fr").Title = "Tout Neuf"
		orm.Translation(newArt, "fr").SetDirty("title", true)
		orm.Translation(newArt, "es").Title = "Nuevo"
		orm.Translation(newArt, "es").SetDirty("title", true)
		if ok, err := articles.Save(ctx, newArt); err != nil || !ok {
			t.Fatalf("SaveMultipleNewTranslations: ok=%v err=%v", ok, err)
		}
		newCheck, _ := articles.Find().Find("translations").Where(map[string]any{"Articles.id": newArt.ID}).First(ctx)
		if orm.TranslationsOf(newCheck)["fr"].Title != "Tout Neuf" || orm.TranslationsOf(newCheck)["es"].Title != "Nuevo" {
			t.Fatalf("unexpected new translations: %#v", orm.TranslationsOf(newCheck))
		}

		// testSavingWithNonDefaultLocale
		i18n.SetLocale("fra")
		aNonDef, _ := articles.Get(ctx, 2)
		orm.Translation(aNonDef, "fra").Title = "Un article"
		orm.Translation(aNonDef, "fra").SetDirty("title", true)
		orm.Translation(aNonDef, "spa").Title = "Un artículo"
		orm.Translation(aNonDef, "spa").SetDirty("title", true)
		if ok, err := articles.Save(ctx, aNonDef); err != nil || !ok {
			t.Fatalf("SaveWithNonDefaultLocale: ok=%v err=%v", ok, err)
		}
		aNonDefCheck, _ := articles.Find().Find("translations").Where(map[string]any{"Articles.id": 2}).First(ctx)
		if orm.Translation(aNonDefCheck, "fra").Title != "Un article" || orm.Translation(aNonDefCheck, "spa").Title != "Un artículo" {
			t.Fatalf("non-default save readback: fra=%q spa=%q", orm.Translation(aNonDefCheck, "fra").Title, orm.Translation(aNonDefCheck, "spa").Title)
		}
		i18n.SetLocale("en_US")

		// testSaveDefaultLocaleFalse
		articlesNoDef := newArticlesTable(connName)
		attachEAV(t, articlesNoDef, &orm.TranslateBehavior{
			NoDefaultLocale: true,
			Fields:          []string{"title", "body"},
		})
		aNoDef, _ := articlesNoDef.NewEntity(ctx, map[string]any{
			"title":     "New title",
			"body":      "New body",
			"published": "Y",
		})
		if ok, err := articlesNoDef.Save(ctx, aNoDef); err != nil || !ok {
			t.Fatalf("Save NoDefaultLocale insert: ok=%v err=%v", ok, err)
		}
		rec, _ := articlesNoDef.Get(ctx, aNoDef.ID)
		if rec.Title != "New title" || rec.Body != "New body" {
			t.Fatalf("NoDefaultLocale readback = %#v", rec)
		}
		_ = articlesNoDef.Behaviors().Unload("Translate")
		rawRec, _ := articlesNoDef.Get(ctx, aNoDef.ID)
		if rawRec.Title != "" || rawRec.Body != "" {
			t.Fatalf("expected empty main table columns with NoDefaultLocale, got title=%q body=%q", rawRec.Title, rawRec.Body)
		}
		attachEAV(t, articlesNoDef, &orm.TranslateBehavior{
			NoDefaultLocale: true,
			Fields:          []string{"title", "body"},
		})
		aNoDef.Title = "updated title"
		aNoDef.SetDirty("title", true)
		if ok, err := articlesNoDef.Save(ctx, aNoDef); err != nil || !ok {
			t.Fatalf("Save NoDefaultLocale update: ok=%v err=%v", ok, err)
		}
		rec2, _ := articlesNoDef.Get(ctx, aNoDef.ID)
		if rec2.Title != "updated title" {
			t.Fatalf("NoDefaultLocale updated title = %q, want updated title", rec2.Title)
		}
		_ = articlesNoDef.Behaviors().Unload("Translate")
		rawRec2, _ := articlesNoDef.Get(ctx, aNoDef.ID)
		if rawRec2.Title != "" {
			t.Fatalf("expected main table title still empty, got %q", rawRec2.Title)
		}

		// testSaveTranslationDefaultLocale
		aDefTr, _ := articles.Get(ctx, 3)
		_ = articles.PatchEntity(ctx, aDefTr, map[string]any{
			"title": "New title 3",
			"body":  "New body 3",
			"_translations": map[string]any{
				"es": map[string]any{"title": "ES title", "body": "ES body"},
			},
		})
		if ok, err := articles.Save(ctx, aDefTr); err != nil || !ok {
			t.Fatalf("SaveTranslationDefaultLocale: ok=%v err=%v", ok, err)
		}
		aDefTrCheck, _ := articles.Find().Find("translations").Where(map[string]any{"Articles.id": 3}).First(ctx)
		if aDefTrCheck.Title != "New title 3" || orm.TranslationsOf(aDefTrCheck)["es"].Title != "ES title" {
			t.Fatalf("unexpected default+translations readback: %#v / %#v", aDefTrCheck, orm.TranslationsOf(aDefTrCheck))
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testSaveNewRecordWithTranslatesField, ORM/Behavior/TranslateBehaviorEavTest::testSaveNewRecordWithOnlyTranslationsNotDefaultLocale, ORM/Behavior/TranslateBehaviorEavTest::testSaveExistingRecordOnlyTranslations, ORM/Behavior/TranslateBehaviorEavTest::testSaveExistingRecordWithTranslatesField
func TestEAVSaveWithTranslationsField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		// testSaveNewRecordWithTranslatesField
		articles := newArticlesTable(connName)
		v := validation.NewValidator().NotBlank("title")
		articles.SetValidator("default", v)
		attachEAV(t, articles, &orm.TranslateBehavior{
			DefaultLocale: "en",
			Fields:        []string{"title"},
		})

		invalid, err := articles.NewEntity(ctx, map[string]any{
			"_translations": map[string]any{"en": map[string]any{"title": ""}},
		})
		if err != nil {
			t.Fatalf("NewEntity invalid: %v", err)
		}
		if len(invalid.Errors()["title"]) == 0 {
			t.Fatalf("expected title validation error when hoisted from default locale _translations")
		}

		ent, err := articles.NewEntity(ctx, map[string]any{
			"author_id": 1,
			"published": "N",
			"_translations": map[string]any{
				"en": map[string]any{"title": "Title EN", "body": "Body EN"},
				"es": map[string]any{"title": "Title ES"},
				"fr": map[string]any{"title": "Title FR"},
			},
		})
		if err != nil {
			t.Fatalf("NewEntity valid: %v", err)
		}
		if ok, err := articles.Save(ctx, ent); err != nil || !ok {
			t.Fatalf("Save new with _translations: ok=%v err=%v errors=%v", ok, err, orm.ErrorsOf(ent))
		}
		loaded, _ := articles.Find().Find("translations").Where(map[string]any{"Articles.id": ent.ID}).First(ctx)
		if loaded.Title != "Title EN" || loaded.Body != "Body EN" {
			t.Fatalf("expected hoisted EN fields on main entity, got title=%q body=%q", loaded.Title, loaded.Body)
		}
		trs := orm.TranslationsOf(loaded)
		if len(trs) != 2 || trs["es"].Title != "Title ES" || trs["fr"].Title != "Title FR" {
			t.Fatalf("unexpected saved translations: %#v", trs)
		}
		// _translations = nil saves cleanly
		entNil, _ := articles.NewEntity(ctx, map[string]any{
			"title": "New title", "author_id": 1, "published": "N", "_translations": nil,
		})
		if ok, err := articles.Save(ctx, entNil); err != nil || !ok {
			t.Fatalf("Save with _translations=nil: ok=%v err=%v", ok, err)
		}

		// testSaveNewRecordWithOnlyTranslationsNotDefaultLocale
		sections := orm.NewTable[Section](orm.TableConfig{
			Alias:      "Sections",
			Table:      "sections",
			Connection: connName,
		})
		sections.SetValidator("default", validation.NewValidator().NotBlank("title"))
		attachEAV(t, sections, &orm.TranslateBehavior{Fields: []string{"title"}})
		sec, err := sections.NewEntity(ctx, map[string]any{
			"_translations": map[string]any{"es": map[string]any{"title": "Title ES"}},
		})
		if err != nil {
			t.Fatalf("NewEntity section: %v", err)
		}
		if ok, err := sections.Save(ctx, sec); err != nil || !ok {
			t.Fatalf("Save section with only _translations: ok=%v err=%v", ok, err)
		}
		secLoaded, _ := sections.Find().Find("translations").Where(map[string]any{"Sections.id": sec.ID}).First(ctx)
		if orm.TranslationsOf(secLoaded)["es"].Title != "Title ES" {
			t.Fatalf("unexpected section translations: %#v", orm.TranslationsOf(secLoaded))
		}

		// testSaveExistingRecordOnlyTranslations
		articles2 := newArticlesTable(connName)
		attachEAV(t, articles2, &orm.TranslateBehavior{Fields: []string{"title", "body"}})
		a1, _ := articles2.Get(ctx, 1)
		_ = articles2.PatchEntity(ctx, a1, map[string]any{
			"_translations": map[string]any{"es": map[string]any{"title": "Spanish Translation"}},
		})
		if ok, err := articles2.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save existing only _translations: ok=%v err=%v", ok, err)
		}
		a1Check, _ := articles2.Find().Find("translations").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if orm.TranslationsOf(a1Check)["es"].Title != "Spanish Translation" || orm.TranslationsOf(a1Check)["eng"] == nil {
			t.Fatalf("unexpected translations after existing only-translations save: %#v", orm.TranslationsOf(a1Check))
		}

		// testSaveExistingRecordWithTranslatesField
		a1, _ = articles2.Get(ctx, 1)
		_ = articles2.PatchEntity(ctx, a1, map[string]any{
			"author_id": 1,
			"published": "Y",
			"_translations": map[string]any{
				"eng": map[string]any{"title": "First Article1", "body": "First Article content has been updated"},
				"spa": map[string]any{"title": "Mi nuevo titulo", "body": "Contenido Actualizado"},
			},
		})
		if ok, err := articles2.Save(ctx, a1); err != nil || !ok {
			t.Fatalf("Save existing with _translations: ok=%v err=%v", ok, err)
		}
		a1Check, _ = articles2.Find().Find("translations").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if orm.TranslationsOf(a1Check)["spa"].Title != "Mi nuevo titulo" ||
			orm.TranslationsOf(a1Check)["eng"].Title != "First Article1" ||
			orm.TranslationsOf(a1Check)["eng"].Description == nil || *orm.TranslationsOf(a1Check)["eng"].Description != "Description #1" {
			t.Fatalf("unexpected translations: %#v", orm.TranslationsOf(a1Check))
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testBuildMarshalMapTranslationsOff, ORM/Behavior/TranslateBehaviorEavTest::testBuildMarshalMapTranslationsOn, ORM/Behavior/TranslateBehaviorEavTest::testBuildMarshalMapNonArrayData, ORM/Behavior/TranslateBehaviorEavTest::testBuildMarshalMapBuildEntities, ORM/Behavior/TranslateBehaviorEavTest::testBuildMarshalMapBuildEntitiesValidationErrors, ORM/Behavior/TranslateBehaviorEavTest::testBuildMarshalMapUpdateExistingEntities
func TestEAVMarshalMap(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		attachEAV(t, articles, &orm.TranslateBehavior{Fields: []string{"title", "body"}})

		// testBuildMarshalMapTranslationsOff
		off, err := articles.NewEntity(ctx, map[string]any{
			"title": "Main",
			"_translations": map[string]any{
				"es": map[string]any{"title": "ES"},
			},
		}, orm.WithoutTranslations())
		if err != nil {
			t.Fatalf("WithoutTranslations: %v", err)
		}
		if len(orm.TranslationsOf(off)) != 0 {
			t.Fatalf("expected no translations when WithoutTranslations set, got %#v", orm.TranslationsOf(off))
		}

		// testBuildMarshalMapTranslationsOn + testBuildMarshalMapBuildEntities
		on, err := articles.NewEntity(ctx, map[string]any{
			"_translations": map[string]any{
				"en": map[string]any{"title": "English Title", "body": "English Content"},
				"es": map[string]any{"title": "Titulo Español", "body": "Contenido Español"},
			},
		})
		if err != nil || !orm.ErrorsOf(on).Empty() {
			t.Fatalf("BuildEntities err=%v errors=%v", err, orm.ErrorsOf(on))
		}
		if len(orm.TranslationsOf(on)) != 2 || orm.TranslationsOf(on)["en"].Title != "English Title" || orm.TranslationsOf(on)["es"].Title != "Titulo Español" {
			t.Fatalf("unexpected BuildEntities translations: %#v", orm.TranslationsOf(on))
		}

		// testBuildMarshalMapNonArrayData
		nonArr, err := articles.NewEntity(ctx, map[string]any{"_translations": "garbage"})
		if err != nil || !orm.ErrorsOf(nonArr).Empty() || len(orm.TranslationsOf(nonArr)) != 0 {
			t.Fatalf("NonArrayData err=%v errors=%v trs=%#v", err, orm.ErrorsOf(nonArr), orm.TranslationsOf(nonArr))
		}

		// testBuildMarshalMapBuildEntitiesValidationErrors
		articlesVal := newArticlesTable(connName)
		articlesVal.SetValidator("custom", validation.NewValidator().NotEmptyString("title"))
		attachEAV(t, articlesVal, &orm.TranslateBehavior{
			Fields:    []string{"title", "body"},
			Validator: "custom",
		})
		bad, err := articlesVal.NewEntity(ctx, map[string]any{
			"_translations": map[string]any{
				"en": map[string]any{"title": "English Title", "body": "English Content"},
				"es": map[string]any{"title": "", "body": "Contenido Español"},
			},
		})
		if err != nil {
			t.Fatalf("BuildEntitiesValidationErrors: %v", err)
		}
		errs := orm.ErrorsOf(bad)
		if errs.Empty() || len(errs.Associated["_translations"].Associated["es"].Fields["title"]) == 0 {
			t.Fatalf("expected validation error under _translations.es.title, got %#v", errs)
		}
		if orm.TranslationsOf(bad)["en"].Title != "English Title" || orm.TranslationsOf(bad)["es"].Title != "" {
			t.Fatalf("unexpected titles after validation failure: %#v", orm.TranslationsOf(bad))
		}

		// testBuildMarshalMapUpdateExistingEntities
		ent := &Article{}
		esEnt, _ := articles.NewEntity(ctx, map[string]any{"title": "Old title", "body": "Old body"})
		enEnt, _ := articles.NewEntity(ctx, map[string]any{"title": "Old title", "body": "Old body"})
		ent.SetTranslations(map[string]any{"es": esEnt, "en": enEnt})
		if err := articles.PatchEntity(ctx, ent, map[string]any{
			"_translations": map[string]any{
				"en": map[string]any{"title": "English Title"},
				"es": map[string]any{"title": "Spanish Title"},
			},
		}); err != nil {
			t.Fatalf("UpdateExistingEntities: %v", err)
		}
		trs := orm.TranslationsOf(ent)
		if trs["en"] != enEnt || trs["es"] != esEnt || trs["en"].Title != "English Title" || trs["en"].Body != "Old body" || trs["es"].Title != "Spanish Title" || trs["es"].Body != "Old body" {
			t.Fatalf("unexpected updated existing entities: en=%#v es=%#v", trs["en"], trs["es"])
		}
	})
}

// Ports: ORM/Behavior/TranslateBehaviorEavTest::testBuildMarshalMapUpdateEntitiesValidationErrors
func TestEAVMarshalMapUpdateValidation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resetLocale(t)
		conn, connName := seedTranslateFixtures(t, kind, dsn)
		_ = conn
		ctx := context.Background()

		articles := newArticlesTable(connName)
		articles.SetValidator("custom", validation.NewValidator().NotEmptyString("title"))
		attachEAV(t, articles, &orm.TranslateBehavior{
			Fields:    []string{"title", "body"},
			Validator: "custom",
		})

		ent := &Article{}
		esEnt, _ := articles.NewEntity(ctx, map[string]any{"title": "Old title", "body": "Old body"})
		enEnt, _ := articles.NewEntity(ctx, map[string]any{"title": "Old title", "body": "Old body"})
		ent.SetTranslations(map[string]any{"es": esEnt, "en": enEnt})
		if err := articles.PatchEntity(ctx, ent, map[string]any{
			"_translations": map[string]any{
				"en": map[string]any{"title": "English Title", "body": "English Content"},
				"es": map[string]any{"title": "", "body": "Contenido Español"},
			},
		}); err != nil {
			t.Fatalf("PatchEntity: %v", err)
		}
		errs := orm.ErrorsOf(ent)
		if errs.Empty() || len(errs.Associated["_translations"].Associated["es"].Fields["title"]) == 0 {
			t.Fatalf("expected validation error on _translations.es.title, got %#v", errs)
		}
	})
}
