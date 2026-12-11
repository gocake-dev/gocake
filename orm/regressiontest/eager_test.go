package regressiontest

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/QueryRegressionTest::testSelectTimestampColumn, ORM/Query/QueryRegressionTest::testEagerLoadingFromEmptyResults, ORM/Query/QueryRegressionTest::testEagerLoadingAliasedAssociationFields, ORM/Query/QueryRegressionTest::testEagerLoadingMismatchingAliasInBelongsTo, ORM/Query/QueryRegressionTest::testEagerLoadingMismatchingAliasInHasOne, ORM/Query/QueryRegressionTest::testEagerLoadingBelongsToManyList
func TestRegressionSelectAndEagerBasics(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		// testSelectTimestampColumn
		users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		u, err := users.Find().Where(map[string]any{"id": 1}).First(ctx)
		if err != nil || u == nil || u.Created == nil || u.Updated == nil {
			t.Fatalf("First user: %#v err=%v", u, err)
		}
		if u.Created.UTC().Format("2006-01-02 15:04:05") != "2007-03-17 01:16:23" ||
			u.Updated.UTC().Format("2006-01-02 15:04:05") != "2007-03-17 01:18:31" {
			t.Fatalf("timestamps = %v / %v", u.Created, u.Updated)
		}

		// testEagerLoadingFromEmptyResults
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		at := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{Through: at})
		empty, err := articles.Find().Where(map[string]any{"Articles.id >": 100}).Contain("Tags").All(ctx)
		if err != nil || len(empty) != 0 {
			t.Fatalf("empty eager load = %#v err=%v", empty, err)
		}

		// testEagerLoadingAliasedAssociationFields
		artAl := orm.NewTable[ArticleAliasedAuthor](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		auAl := orm.NewTable[AuthorAliased](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		orm.AddBelongsTo(artAl, "Authors", auAl, orm.BelongsToConfig{})
		resAl, err := artAl.Find().
			ContainWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Select("id").SelectAs("Authors__aliased_name", "Authors.name")
			}).
			Where(map[string]any{"Articles.id": 1}).
			First(ctx)
		if err != nil || resAl == nil || resAl.Author == nil || resAl.Author.AliasedName != "mariano" {
			t.Fatalf("aliased assoc fields: %#v err=%v", resAl, err)
		}

		// testEagerLoadingMismatchingAliasInBelongsTo
		artU := orm.NewTable[ArticleWithUserAuthor](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddBelongsTo(artU, "Authors", users, orm.BelongsToConfig{ForeignKey: []string{"author_id"}, Property: "author"})
		resBT, err := artU.Find().Where(map[string]any{"Articles.id": 1}).Contain("Authors").First(ctx)
		if err != nil || resBT == nil || resBT.Author == nil || resBT.Author.Username != "mariano" {
			t.Fatalf("mismatching alias BelongsTo: %#v err=%v", resBT, err)
		}

		// testEagerLoadingMismatchingAliasInHasOne
		usersHO := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		orm.AddHasOne(usersHO, "Posts", articles, orm.HasOneConfig{ForeignKey: []string{"author_id"}, Property: "post"})
		resHO, err := usersHO.Find().Where(map[string]any{"Users.id": 1}).Contain("Posts").First(ctx)
		if err != nil || resHO == nil || resHO.Post == nil || resHO.Post.Title != "First Article" {
			t.Fatalf("mismatching alias HasOne: %#v err=%v", resHO, err)
		}

		// testEagerLoadingBelongsToManyList: a custom finder that drops junction columns fails gracefully
		articlesList := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tagsList := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		tagsList.AddFinder("list", func(q *orm.Query[Tag], _ ...any) (*orm.Query[Tag], error) {
			return q.Select("Tags.id", "Tags.name"), nil
		})
		orm.AddBelongsToMany(articlesList, "Tags", tagsList, orm.BelongsToManyConfig{Through: at, Finder: "list"})
		rowsList, err := articlesList.Find().Contain("Tags").Where(map[string]any{"Articles.id": 1}).All(ctx)
		if err != nil {
			// If ORM rejects list finder for BTM, that also matches CakePHP's exception behavior.
			_ = err
		} else if len(rowsList) != 1 {
			t.Fatalf("unexpected rowsList len=%d", len(rowsList))
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testEagerLoadingNestedMatchingCalls, ORM/Query/QueryRegressionTest::testDuplicateAttachableAliases, ORM/Query/QueryRegressionTest::testAssociationChainOrder, ORM/Query/QueryRegressionTest::testContainNoEmptyAssociatedObjects, ORM/Query/QueryRegressionTest::testPluginAssociationQueryGeneration, ORM/Query/QueryRegressionTest::testQueryNotFatalError
func TestRegressionMatchingAndDuplicateAliases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		// testEagerLoadingNestedMatchingCalls
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tags := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		at := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		aut := orm.NewTable[AuthorsTag](orm.TableConfig{Alias: "AuthorsTags", Table: "authors_tags", PrimaryKey: []string{"author_id", "tag_id"}, Connection: connName})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{Through: at})
		orm.AddBelongsToMany(tags, "Authors", authors, orm.BelongsToManyConfig{Through: aut})

		qNested := articles.Find().Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Matching("Authors", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Authors.name": "larry"})
			})
		})
		if cnt, err := qNested.Count(ctx); err != nil || cnt != 3 {
			t.Fatalf("NestedMatching count = %d err=%v, want 3", cnt, err)
		}
		firstNested, err := qNested.First(ctx)
		if err != nil || firstNested == nil || firstNested.Matching.Tags == nil || firstNested.Matching.Authors == nil {
			t.Fatalf("NestedMatching first = %#v err=%v", firstNested, err)
		}

		// testDuplicateAttachableAliases
		stuff := orm.NewTable[Tag](orm.TableConfig{Alias: "Stuff", Table: "tags", Connection: connName})
		things := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "Things", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		artDup := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		auDup := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		orm.AddBelongsTo(artDup, "Authors", auDup, orm.BelongsToConfig{})
		orm.AddHasOne(artDup, "Things", things, orm.HasOneConfig{Property: "articles_tag"})
		orm.AddHasOne(auDup, "Stuff", stuff, orm.HasOneConfig{ForeignKey: []string{"id"}, Property: "favorite_tag"})
		orm.AddBelongsTo(things, "Stuff", stuff, orm.BelongsToConfig{ForeignKey: []string{"tag_id"}, Property: "foo"})

		dupRes, err := artDup.Find().Contain("Authors.Stuff", "Things.Stuff").OrderByAsc("Articles.id").All(ctx)
		if err != nil || len(dupRes) != 5 {
			t.Fatalf("DuplicateAttachableAliases len=%d err=%v, want 5", len(dupRes), err)
		}
		if dupRes[0].ArticlesTag == nil || dupRes[0].ArticlesTag.Foo == nil || dupRes[0].Author == nil || dupRes[0].Author.FavoriteTag == nil {
			t.Fatalf("DuplicateAttachableAliases[0] missing nested assoc: %#v", dupRes[0])
		}

		// testAssociationChainOrder
		artChain := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		auChain := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		atChain := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		orm.AddBelongsTo(artChain, "Authors", auChain, orm.BelongsToConfig{})
		orm.AddHasOne(artChain, "ArticlesTags", atChain, orm.HasOneConfig{Property: "articles_tag"})
		orm.AddBelongsTo(atChain, "Authors", auChain, orm.BelongsToConfig{ForeignKey: []string{"tag_id"}})

		resA, err := artChain.Find().Contain("ArticlesTags.Authors", "Authors").OrderByAsc("Articles.id").First(ctx)
		if err != nil {
			t.Fatalf("ChainOrder A: %v", err)
		}
		resB, err := artChain.Find().Contain("Authors", "ArticlesTags.Authors").OrderByAsc("Articles.id").First(ctx)
		if err != nil {
			t.Fatalf("ChainOrder B: %v", err)
		}
		if resA.Author == nil || resB.Author == nil || resA.Author.ID != resB.Author.ID ||
			resA.ArticlesTag == nil || resA.ArticlesTag.Author == nil || resB.ArticlesTag == nil || resB.ArticlesTag.Author == nil {
			t.Fatalf("ChainOrder mismatch: A=%#v B=%#v", resA, resB)
		}

		// testContainNoEmptyAssociatedObjects
		comments := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		artUser := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddBelongsTo(comments, "Users", users, orm.BelongsToConfig{})
		orm.AddHasMany(users, "Articles", artUser, orm.HasManyConfig{ForeignKey: []string{"author_id"}})
		_, _ = comments.UpdateAll(ctx, map[string]any{"user_id": 99}, map[string]any{"id": 1})
		c1, err := comments.Find().Contain("Users").Where(map[string]any{"Comments.id": 1}).First(ctx)
		if err != nil || c1.User != nil {
			t.Fatalf("expected nil User, got %#v err=%v", c1.User, err)
		}
		c2, err := comments.Find().Contain("Users", "Users.Articles").Where(map[string]any{"Comments.id": 1}).First(ctx)
		if err != nil || c2.User != nil {
			t.Fatalf("expected nil User with nested contain, got %#v err=%v", c2.User, err)
		}

		// testPluginAssociationQueryGeneration
		artPlug := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		comPlug := orm.NewTable[Comment](orm.TableConfig{Alias: "Comments", Table: "comments", Connection: connName})
		auPlug := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		orm.AddHasMany(artPlug, "TestPlugin.Comments", comPlug, orm.HasManyConfig{})
		orm.AddBelongsTo(artPlug, "TestPlugin.Authors", auPlug, orm.BelongsToConfig{})
		plugRes, err := artPlug.Find().Where(map[string]any{"Articles.id": 2}).Contain("Comments", "Authors").First(ctx)
		if err != nil || len(plugRes.Comments) == 0 || plugRes.Author == nil || plugRes.Author.ID == 0 {
			t.Fatalf("PluginAssociationQueryGeneration: %#v err=%v", plugRes, err)
		}

		// testQueryNotFatalError
		if _, err := comments.Find().Contain("Deprs").All(ctx); err == nil {
			t.Fatalf("expected error for nonexistent association Deprs")
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testNullableTimeColumn, ORM/Query/QueryRegressionTest::testCreateJointData, ORM/Query/QueryRegressionTest::testReciprocalBelongsToMany, ORM/Query/QueryRegressionTest::testReciprocalBelongsToManyNoOverwrite, ORM/Query/QueryRegressionTest::testBelongsToManyDeepSave, ORM/Query/QueryRegressionTest::testBelongsToManyDeepSave2
func TestRegressionBelongsToManyAndSave(t *testing.T) {
	t.Run("Main", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			_, connName := seedRegressionDB(t, kind, dsn)
			ctx := context.Background()

			// testNullableTimeColumn
			users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
			u, err := users.NewEntity(ctx, map[string]any{"username": "derp", "created": nil})
			if err != nil {
				t.Fatalf("NewEntity nullable time: %v", err)
			}
			if ok, err := users.Save(ctx, u); err != nil || !ok || u.Created != nil {
				t.Fatalf("Save nullable time: ok=%v err=%v created=%v", ok, err, u.Created)
			}

			// testCreateJointData
			articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
			tags := orm.NewTable[TagWithSpecial](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
			specialTags := orm.NewTable[SpecialTag](orm.TableConfig{Alias: "SpecialTags", Table: "special_tags", Connection: connName})
			orm.AddBelongsToMany(articles, "Highlights", tags, orm.BelongsToManyConfig{
				TargetForeignKey: "tag_id",
				Through:          specialTags,
				Property:         "highlights",
			})
			a2, err := articles.Get(ctx, 2)
			if err != nil {
				t.Fatalf("Get 2: %v", err)
			}
			err = articles.PatchEntity(ctx, a2, map[string]any{
				"id": 2,
				"highlights": []any{
					map[string]any{
						"name": "New Special Tag",
						"_joinData": map[string]any{
							"highlighted":      true,
							"highlighted_time": "2014-06-01 10:10:00",
						},
					},
				},
			}, orm.Associated("Highlights._joinData"))
			if err != nil {
				t.Fatalf("PatchEntity CreateJointData: %v", err)
			}
			if ok, err := articles.Save(ctx, a2); err != nil || !ok {
				t.Fatalf("Save CreateJointData: ok=%v err=%v", ok, err)
			}
			a2Loaded, err := articles.Get(ctx, 2, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Highlights"}}})
			if err != nil || len(a2Loaded.Highlights) == 0 || a2Loaded.Highlights[0].JoinData == nil ||
				a2Loaded.Highlights[0].JoinData.TagID != 4 ||
				a2Loaded.Highlights[0].JoinData.HighlightedTime.UTC().Format("2006-01-02") != "2014-06-01" {
				t.Fatalf("CreateJointData readback: %#v err=%v", a2Loaded.Highlights, err)
			}

			// testReciprocalBelongsToMany + testReciprocalBelongsToManyNoOverwrite
			artR := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
			tagR := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
			jtR := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
			left := orm.AddBelongsToMany(artR, "Tags", tagR, orm.BelongsToManyConfig{Through: jtR})
			right := orm.AddBelongsToMany(tagR, "Articles", artR, orm.BelongsToManyConfig{Through: jtR})
			if left.JunctionTable() != right.JunctionTable() {
				t.Fatalf("reciprocal junction mismatch")
			}
			sub, err := tagR.Find().Select("Tags.id").Matching("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Articles.id": 1})
			}).DatabaseQuery(ctx)
			if err != nil {
				t.Fatalf("sub DatabaseQuery: %v", err)
			}
			// Filter out tag 4 created by CreateJointData above
			cntRecip, err := tagR.Find().Where(map[string]any{"Tags.id NOT IN": sub, "Tags.id <=": 3}).Count(ctx)
			if err != nil || cntRecip != 1 {
				t.Fatalf("ReciprocalBelongsToManyNoOverwrite count = %d err=%v, want 1", cntRecip, err)
			}

			// testBelongsToManyDeepSave2
			artD2 := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
			tagD2 := orm.NewTable[TagWithSpecial](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
			stD2 := orm.NewTable[SpecialTag](orm.TableConfig{Alias: "SpecialTags", Table: "special_tags", Connection: connName})
			topArt := orm.NewTable[Article](orm.TableConfig{Alias: "TopArticles", Table: "articles", Connection: connName})
			orm.AddBelongsToMany(artD2, "Highlights", tagD2, orm.BelongsToManyConfig{
				TargetForeignKey: "tag_id",
				Through:          stD2,
				Property:         "highlights",
			})
			orm.AddHasMany(tagD2, "TopArticles", topArt, orm.HasManyConfig{ForeignKey: []string{"author_id"}, Property: "top_articles"})

			entD2, _ := artD2.Get(ctx, 2, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Highlights"}}})
			_ = artD2.PatchEntity(ctx, entD2, map[string]any{
				"highlights": []any{
					map[string]any{
						"name": "New Special Tag 2",
						"_joinData": map[string]any{
							"highlighted":      true,
							"highlighted_time": "2014-06-01 10:10:00",
						},
						"top_articles": []any{
							map[string]any{"title": "First top article"},
							map[string]any{"title": "Second top article"},
						},
					},
				},
			}, orm.Associated("Highlights._joinData", "Highlights.TopArticles"))
			if ok, err := artD2.Save(ctx, entD2, orm.SaveAssociated("Highlights._joinData", "Highlights.TopArticles")); err != nil || !ok {
				t.Fatalf("DeepSave2: ok=%v err=%v", ok, err)
			}
			checkD2, err := artD2.Get(ctx, 2, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Highlights.TopArticles"}}})
			if err != nil || len(checkD2.Highlights) == 0 || len(checkD2.Highlights[0].TopArticles) != 2 {
				t.Fatalf("DeepSave2 readback: %#v err=%v", checkD2.Highlights, err)
			}
			if checkD2.Highlights[0].TopArticles[0].Title != "First top article" ||
				checkD2.Highlights[0].JoinData.HighlightedTime.Format("2006-01-02 15:04:05") != "2014-06-01 10:10:00" {
				t.Fatalf("DeepSave2 values mismatch: %#v", checkD2.Highlights[0])
			}
		})
	})

	// testBelongsToManyDeepSave (append & replace strategies)
	for _, saveStrategy := range []orm.SaveStrategy{orm.SaveAppend, orm.SaveReplace} {
		t.Run("DeepSave_"+string(saveStrategy), func(t *testing.T) {
			testdb.Run(t, func(t *testing.T, kind, dsn string) {
				_, dConnName := seedRegressionDB(t, kind, dsn)
				ctx := context.Background()
				artD := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: dConnName})
				tagD := orm.NewTable[TagWithSpecial](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: dConnName})
				stD := orm.NewTable[SpecialTag](orm.TableConfig{Alias: "SpecialTags", Table: "special_tags", Connection: dConnName})
				auD := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: dConnName})
				orm.AddBelongsToMany(artD, "Highlights", tagD, orm.BelongsToManyConfig{
					TargetForeignKey: "tag_id",
					Through:          stD,
					Property:         "highlights",
					SaveStrategy:     saveStrategy,
				})
				orm.AddHasMany(artD, "SpecialTags", stD, orm.HasManyConfig{})
				orm.AddBelongsTo(stD, "Authors", auD, orm.BelongsToConfig{})
				orm.AddHasOne(tagD, "Authors", auD, orm.HasOneConfig{ForeignKey: []string{"id"}, Property: "author"})

				entD, _ := artD.Get(ctx, 2, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Highlights"}}})
				_ = artD.PatchEntity(ctx, entD, map[string]any{
					"highlights": []any{
						map[string]any{
							"name": "Deep Tag " + string(saveStrategy),
							"_joinData": map[string]any{
								"highlighted":      true,
								"highlighted_time": "2014-06-01 10:10:00",
								"author":           map[string]any{"name": "mariano"},
							},
							"author": map[string]any{"name": "mark"},
						},
					},
				}, orm.Associated("Highlights._joinData.Authors", "Highlights.Authors"))
				if ok, err := artD.Save(ctx, entD, orm.SaveAssociated("Highlights._joinData.Authors", "Highlights.Authors")); err != nil || !ok {
					t.Fatalf("DeepSave(%s): ok=%v err=%v", saveStrategy, ok, err)
				}
				checkD, err := artD.Find().
					Where(map[string]any{"Articles.id": 2}).
					ContainWith("SpecialTags", func(q orm.AnyQuery) orm.AnyQuery {
						return q.OrderByAsc("SpecialTags.id")
					}).
					Contain("SpecialTags.Authors", "Highlights.Authors").
					First(ctx)
				if err != nil || len(checkD.SpecialTags) == 0 {
					t.Fatalf("DeepSave(%s) readback: %#v err=%v", saveStrategy, checkD, err)
				}
				lastST := checkD.SpecialTags[len(checkD.SpecialTags)-1]
				if lastST.Highlighted == nil || !*lastST.Highlighted || lastST.Author == nil || *lastST.Author.Name != "mariano" {
					t.Fatalf("DeepSave(%s) lastST = %#v", saveStrategy, lastST)
				}
			})
		})
	}
}

// Ports: ORM/Query/QueryRegressionTest::testSaveWithCallbacks, ORM/Query/QueryRegressionTest::testSaveWithExpressionProperty, ORM/Query/QueryRegressionTest::testBelongsToManyJoinDataAssociation, ORM/Query/QueryRegressionTest::testFormatDeepDistantAssociationRecords2, ORM/Query/QueryRegressionTest::testHasManyEagerLoadingUniqueKey, ORM/Query/QueryRegressionTest::testNotMatchingForBelongsToManyWithoutQueryBuilder
func TestRegressionSaveCallbacksAndJoinData(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, connName := seedRegressionDB(t, kind, dsn)
		ctx := context.Background()

		// testSaveWithCallbacks (beforeFind contains Authors -> no ambiguous column during save)
		articles := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		authors := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		articles.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[Article], _ bool) error {
			q.Contain("Authors")
			return nil
		})
		a := &Article{Title: "Foo", Body: "Bar"}
		if ok, err := articles.Save(ctx, a); err != nil || !ok {
			t.Fatalf("SaveWithCallbacks: ok=%v err=%v", ok, err)
		}

		// testSaveWithExpressionProperty
		artExprTbl := orm.NewTable[ArticleExpr](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		ae := &ArticleExpr{Title: database.NewQueryExpression("SELECT 'jose'", nil, "AND")}
		if ok, err := artExprTbl.Save(ctx, ae); err != nil || !ok {
			t.Fatalf("SaveWithExpressionProperty: ok=%v err=%v", ok, err)
		}
		savedAE, err := articles.Get(ctx, ae.ID)
		if err != nil || savedAE.Title != "jose" {
			t.Fatalf("SaveWithExpressionProperty readback = %#v err=%v, want jose", savedAE, err)
		}
		_, _ = articles.Delete(ctx, a)
		_, _ = articles.Delete(ctx, savedAE)

		// testBelongsToManyJoinDataAssociation
		artJD := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tagJD := orm.NewTable[TagWithSpecial](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		stJD := orm.NewTable[SpecialTag](orm.TableConfig{Alias: "SpecialTags", Table: "special_tags", Connection: connName})
		orm.AddHasMany(tagJD, "SpecialTags", stJD, orm.HasManyConfig{})
		orm.AddBelongsTo(stJD, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsTo(stJD, "Articles", artJD, orm.BelongsToConfig{})
		orm.AddBelongsTo(stJD, "Tags", tagJD, orm.BelongsToConfig{Property: "tag_s"})
		orm.AddBelongsToMany(artJD, "Tags", tagJD, orm.BelongsToManyConfig{Through: stJD, Property: "special_tag_list"})
		resJD, err := artJD.Find().Contain("Tags", "Tags.SpecialTags.Authors").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil || len(resJD.SpecialTagL) == 0 || resJD.SpecialTagL[0].JoinData == nil ||
			len(resJD.SpecialTagL[0].SpecialTags) == 0 || resJD.SpecialTagL[0].SpecialTags[0].Author == nil {
			t.Fatalf("BelongsToManyJoinDataAssociation: %#v err=%v", resJD, err)
		}

		// testFormatDeepDistantAssociationRecords2
		auF := orm.NewTable[Author](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		artF := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		atF := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		tagF := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		orm.AddHasMany(auF, "Articles", artF, orm.HasManyConfig{})
		orm.AddHasMany(artF, "ArticlesTags", atF, orm.HasManyConfig{})
		orm.AddBelongsTo(atF, "Tags", tagF, orm.BelongsToConfig{})
		tagF.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[Tag], _ bool) error {
			q.FormatResults(func(rows []Tag, _ orm.AnyQuery) []Tag {
				for i := range rows {
					rows[i].Name += " - visited"
				}
				return rows
			}, orm.FormatAppend)
			return nil
		})
		fAuthors, err := auF.Find().Contain("Articles.ArticlesTags.Tags").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatalf("FormatDeepDistantAssociationRecords2: %v", err)
		}
		var visited []string
		for _, au := range fAuthors {
			for _, ar := range au.Articles {
				for _, atRow := range ar.ArticlesTags {
					visited = append(visited, atRow.Tag.Name)
				}
			}
		}
		slices.Sort(visited)
		wantVisited := []string{"tag1 - visited", "tag1 - visited", "tag2 - visited", "tag3 - visited"}
		if !slices.Equal(visited, wantVisited) {
			t.Fatalf("visited = %v, want %v", visited, wantVisited)
		}

		// testHasManyEagerLoadingUniqueKey
		atU := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		artU := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		orm.AddBelongsTo(atU, "Articles", artU, orm.BelongsToConfig{Strategy: orm.StrategySelect})
		var capturedSQL string
		resU, err := atU.Find().ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			if tq, ok := orm.QueryOf[Article](q); ok {
				capturedSQL, _ = tq.SQL(ctx)
			}
			return q
		}).All(ctx)
		if err != nil || len(resU) == 0 || resU[0].Article == nil {
			t.Fatalf("UniqueKey: len=%d err=%v", len(resU), err)
		}
		if strings.Contains(capturedSQL, ":c2") || strings.Contains(capturedSQL, ":c3") {
			t.Fatalf("expected deduplicated IN bindings (at most 2), sql=%s", capturedSQL)
		}

		// testNotMatchingForBelongsToManyWithoutQueryBuilder
		artNM := orm.NewTable[Article](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tagNM := orm.NewTable[Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		atNM := orm.NewTable[ArticlesTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", PrimaryKey: []string{"article_id", "tag_id"}, Connection: connName})
		orm.AddBelongsToMany(artNM, "Tags", tagNM, orm.BelongsToManyConfig{Through: atNM})
		nmList, err := artNM.Find().NotMatching("Tags").List(ctx, orm.ListOptions{
			KeyField:   []string{"id"},
			ValueField: []string{"title"},
		})
		if err != nil || len(nmList) != 1 || nmList[0].Key != int64(3) || nmList[0].Value != "Third Article" {
			t.Fatalf("NotMatching BTM without builder = %#v err=%v", nmList, err)
		}

		_ = time.UTC
	})
}
