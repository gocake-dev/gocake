package compositekeytest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormdb"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type siteArticle struct {
	orm.Entity
	ID         int
	AuthorID   int
	SiteID     int
	Title      string
	Body       string
	Tags       []siteTag   `orm:"tags"`
	SiteAuthor *siteAuthor `orm:"site_author"`
}

type siteAuthor struct {
	orm.Entity
	ID           int
	Name         string
	SiteID       int
	Articles     []siteArticle `orm:"articles"`
	SiteArticles []siteArticle `orm:"site_articles"`
}

type siteTag struct {
	orm.Entity
	ID       int
	Name     string
	SiteID   int
	JoinData *siteArticlesTag `orm:"_joinData"`
}

type siteArticlesTag struct {
	orm.Entity
	ArticleID int
	TagID     int
	SiteID    int
}

type siteTables struct {
	articles     *orm.Table[siteArticle]
	authors      *orm.Table[siteAuthor]
	tags         *orm.Table[siteTag]
	articlesTags *orm.Table[siteArticlesTag]
	name         string
}

func seedSite(t *testing.T, kind, dsn string) siteTables {
	t.Helper()
	_, name := ormdb.OpenDB(t, kind, dsn,
		`CREATE TABLE site_authors (id INTEGER NOT NULL, name VARCHAR(255), site_id INTEGER NOT NULL, PRIMARY KEY (id, site_id))`,
		`INSERT INTO site_authors (id, name, site_id) VALUES (1, 'mark', 1), (2, 'juan', 2), (3, 'jose', 2), (4, 'andy', 1)`,
		`CREATE TABLE site_articles (id INTEGER NOT NULL, author_id INTEGER, site_id INTEGER NOT NULL, title VARCHAR(255), body TEXT, PRIMARY KEY (id, site_id))`,
		`INSERT INTO site_articles (id, author_id, site_id, title, body) VALUES (1, 1, 1, 'First Article', 'First Article Body'), (2, 3, 2, 'Second Article', 'Second Article Body'), (3, 1, 2, 'Third Article', 'Third Article Body'), (4, 3, 1, 'Fourth Article', 'Fourth Article Body')`,
		`CREATE TABLE site_tags (id INTEGER NOT NULL, name VARCHAR(255), site_id INTEGER NOT NULL, PRIMARY KEY (id, site_id))`,
		`INSERT INTO site_tags (id, name, site_id) VALUES (1, 'tag1', 1), (2, 'tag2', 2), (3, 'tag3', 1), (4, 'tag4', 2)`,
		`CREATE TABLE site_articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, site_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id, site_id))`,
		`INSERT INTO site_articles_tags (article_id, tag_id, site_id) VALUES (1, 1, 1), (1, 3, 1), (2, 4, 2), (4, 1, 1)`,
	)
	return siteTables{
		articles:     orm.NewTable[siteArticle](orm.TableConfig{Alias: "SiteArticles", Table: "site_articles", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
		authors:      orm.NewTable[siteAuthor](orm.TableConfig{Alias: "SiteAuthors", Table: "site_authors", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
		tags:         orm.NewTable[siteTag](orm.TableConfig{Alias: "SiteTags", Table: "site_tags", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
		articlesTags: orm.NewTable[siteArticlesTag](orm.TableConfig{Alias: "SiteArticlesTags", Table: "site_articles_tags", Connection: name, PrimaryKey: []string{"article_id", "tag_id", "site_id"}}),
		name:         name,
	}
}

func addSiteBTM(st siteTables, strategy orm.Strategy) *orm.BelongsToMany[siteArticle, siteTag] {
	return orm.AddBelongsToMany(st.articles, "SiteTags", st.tags, orm.BelongsToManyConfig{
		Strategy:          strategy,
		Property:          "tags",
		Through:           st.articlesTags,
		Sort:              map[string]string{"SiteTags.id": "asc"},
		ForeignKeys:       []string{"article_id", "site_id"},
		TargetForeignKeys: []string{"tag_id", "site_id"},
	})
}

// Ports: ORM/Query/CompositeKeysTest::testBelongsToManyEager
// BelongsToMany eager loading with composite foreign and target keys works
// under both select and subquery strategies, populating _joinData per row.
func TestBelongsToManyEagerCompositeKeys(t *testing.T) {
	for _, strategy := range []orm.Strategy{orm.StrategySelect, orm.StrategySubquery} {
		t.Run(string(strategy), func(t *testing.T) {
			testdb.Run(t, func(t *testing.T, kind, dsn string) {
				ctx := context.Background()
				st := seedSite(t, kind, dsn)
				assoc := addSiteBTM(st, strategy)
				if assoc.Strategy() != strategy {
					t.Fatalf("strategy = %q, want %q", assoc.Strategy(), strategy)
				}

				results, err := st.articles.Find().Contain("SiteTags").OrderByAsc("SiteArticles.id").AllRows(ctx)
				if err != nil {
					t.Fatalf("AllRows: %v", err)
				}
				want := []map[string]any{
					{
						"id": int64(1), "author_id": int64(1), "site_id": int64(1),
						"title": "First Article", "body": "First Article Body",
						"tags": []map[string]any{
							{"id": int64(1), "name": "tag1", "site_id": int64(1), "_joinData": map[string]any{"article_id": int64(1), "tag_id": int64(1), "site_id": int64(1)}},
							{"id": int64(3), "name": "tag3", "site_id": int64(1), "_joinData": map[string]any{"article_id": int64(1), "tag_id": int64(3), "site_id": int64(1)}},
						},
					},
					{
						"id": int64(2), "author_id": int64(3), "site_id": int64(2),
						"title": "Second Article", "body": "Second Article Body",
						"tags": []map[string]any{
							{"id": int64(4), "name": "tag4", "site_id": int64(2), "_joinData": map[string]any{"article_id": int64(2), "tag_id": int64(4), "site_id": int64(2)}},
						},
					},
					{
						"id": int64(3), "author_id": int64(1), "site_id": int64(2),
						"title": "Third Article", "body": "Third Article Body",
						"tags": []map[string]any{},
					},
					{
						"id": int64(4), "author_id": int64(3), "site_id": int64(1),
						"title": "Fourth Article", "body": "Fourth Article Body",
						"tags": []map[string]any{
							{"id": int64(1), "name": "tag1", "site_id": int64(1), "_joinData": map[string]any{"article_id": int64(4), "tag_id": int64(1), "site_id": int64(1)}},
						},
					},
				}
				if !reflect.DeepEqual(results, want) {
					t.Errorf("got  %#v\nwant %#v", results, want)
				}
			})
		})
	}
}

// Ports: ORM/Query/CompositeKeysTest::testHasManySubqueryCompositeKeysWithOrderAlias, ORM/Query/CompositeKeysTest::testBelongsToManySubqueryCompositeKeysWithOrderAlias
// Subquery eager loading with composite keys preserves an ORDER BY alias for
// deterministic limiting while joining only on the composite key columns.
func TestSubqueryCompositeKeysWithOrderAlias(t *testing.T) {
	t.Run("HasMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			st := seedSite(t, kind, dsn)
			orm.AddHasMany(st.authors, "SiteArticles", st.articles, orm.HasManyConfig{
				Property:   "articles",
				Strategy:   orm.StrategySubquery,
				Sort:       map[string]string{"SiteArticles.id": "asc"},
				ForeignKey: []string{"author_id", "site_id"},
			})
			rows, err := st.authors.Find().
				SelectAs("sort_key", "SiteAuthors.name").
				EnableAutoFields(true).
				Contain("SiteArticles").
				OrderByAsc("sort_key").
				Limit(2).
				AllRows(ctx)
			if err != nil {
				t.Fatalf("AllRows: %v", err)
			}
			if len(rows) != 2 || rows[0]["id"] != int64(4) || rows[1]["id"] != int64(3) {
				t.Fatalf("unexpected rows: %#v", rows)
			}
			if got := rows[0]["articles"].([]map[string]any); len(got) != 0 {
				t.Errorf("row 0 articles = %#v, want empty", got)
			}
			if got := rows[1]["articles"].([]map[string]any); len(got) != 1 || got[0]["id"] != int64(2) {
				t.Errorf("row 1 articles = %#v, want [id=2]", got)
			}
		})
	})

	t.Run("BelongsToMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			st := seedSite(t, kind, dsn)
			addSiteBTM(st, orm.StrategySubquery)
			rows, err := st.articles.Find().
				SelectAs("sort_key", "SiteArticles.title").
				EnableAutoFields(true).
				Contain("SiteTags").
				OrderByAsc("sort_key").
				Limit(2).
				AllRows(ctx)
			if err != nil {
				t.Fatalf("AllRows: %v", err)
			}
			if len(rows) != 2 || rows[0]["id"] != int64(1) || rows[1]["id"] != int64(4) {
				t.Fatalf("unexpected rows: %#v", rows)
			}
			tags0 := rows[0]["tags"].([]map[string]any)
			tags1 := rows[1]["tags"].([]map[string]any)
			if len(tags0) != 2 || tags0[0]["id"] != int64(1) || tags0[1]["id"] != int64(3) {
				t.Errorf("row 0 tags = %#v, want [1, 3]", tags0)
			}
			if len(tags1) != 1 || tags1[0]["id"] != int64(1) {
				t.Errorf("row 1 tags = %#v, want [1]", tags1)
			}
		})
	})
}

// Ports: ORM/Query/CompositeKeysTest::testHasManySubqueryCompositeKeysWithHavingAlias, ORM/Query/CompositeKeysTest::testBelongsToManySubqueryCompositeKeysWithHavingAlias
// Subquery eager loading with composite keys preserves a HAVING-referenced
// alias in the reduced subquery while joining only on the composite key columns.
func TestSubqueryCompositeKeysWithHavingAlias(t *testing.T) {
	t.Run("HasMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			st := seedSite(t, kind, dsn)
			orm.AddHasMany(st.authors, "SiteArticles", st.articles, orm.HasManyConfig{
				Property:   "articles",
				Strategy:   orm.StrategySubquery,
				Sort:       map[string]string{"SiteArticles.id": "asc"},
				ForeignKey: []string{"author_id", "site_id"},
			})
			q := st.authors.Find()
			lengthExpr := q.Func().Call("LENGTH", []any{"SiteAuthors.name"}, []string{"identifier"}, "integer")
			rows, err := q.
				SelectAs("name_length", lengthExpr).
				EnableAutoFields(true).
				Contain("SiteArticles").
				GroupBy("SiteAuthors.id", "SiteAuthors.site_id", "SiteAuthors.name").
				Having(map[string]any{"name_length >": 3}, map[string]string{"name_length": "integer"}).
				AllRows(ctx)
			if err != nil {
				t.Fatalf("AllRows: %v", err)
			}
			if len(rows) != 4 {
				t.Fatalf("len(rows) = %d, want 4", len(rows))
			}
			got := map[[2]int64][]int64{}
			for _, r := range rows {
				k := [2]int64{r["id"].(int64), r["site_id"].(int64)}
				var ids []int64
				for _, a := range r["articles"].([]map[string]any) {
					ids = append(ids, a["id"].(int64))
				}
				got[k] = ids
			}
			want := map[[2]int64][]int64{
				{1, 1}: {1},
				{2, 2}: nil,
				{3, 2}: {2},
				{4, 1}: nil,
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %#v, want %#v", got, want)
			}
		})
	})

	t.Run("BelongsToMany", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			st := seedSite(t, kind, dsn)
			addSiteBTM(st, orm.StrategySubquery)
			q := st.articles.Find()
			lengthExpr := q.Func().Call("LENGTH", []any{"SiteArticles.title"}, []string{"identifier"}, "integer")
			rows, err := q.
				SelectAs("title_length", lengthExpr).
				EnableAutoFields(true).
				Contain("SiteTags").
				GroupBy("SiteArticles.id", "SiteArticles.site_id", "SiteArticles.author_id", "SiteArticles.title", "SiteArticles.body").
				Having(map[string]any{"title_length >": 0}, map[string]string{"title_length": "integer"}).
				AllRows(ctx)
			if err != nil {
				t.Fatalf("AllRows: %v", err)
			}
			if len(rows) != 4 {
				t.Fatalf("len(rows) = %d, want 4", len(rows))
			}
			got := map[[2]int64][]int64{}
			for _, r := range rows {
				k := [2]int64{r["id"].(int64), r["site_id"].(int64)}
				var ids []int64
				for _, tg := range r["tags"].([]map[string]any) {
					ids = append(ids, tg["id"].(int64))
				}
				got[k] = ids
			}
			want := map[[2]int64][]int64{
				{1, 1}: {1, 3},
				{2, 2}: {4},
				{3, 2}: nil,
				{4, 1}: {1},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %#v, want %#v", got, want)
			}
		})
	})
}

// Ports: ORM/Query/CompositeKeysTest::testOneGenerateBelongsToManyEntitiesFromIds
// Marshalling a belongsToMany association with composite target keys loads
// targets from composite _ids tuples and ignores scalar IDs.
func TestOneGenerateBelongsToManyEntitiesFromCompositeIds(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		st := seedSite(t, kind, dsn)
		addSiteBTM(st, orm.StrategySelect)

		e, err := st.articles.NewEntity(ctx, map[string]any{
			"title": "Haz tags",
			"body":  "Some content here",
			"tags":  map[string]any{"_ids": []any{[]any{1, 1}, []any{2, 2}, []any{3, 1}}},
		}, orm.Associated("SiteTags"))
		if err != nil {
			t.Fatalf("NewEntity(composite _ids): %v", err)
		}
		if len(e.Tags) != 3 {
			t.Fatalf("len(Tags) = %d, want 3", len(e.Tags))
		}

		e2, err := st.articles.NewEntity(ctx, map[string]any{
			"title": "Haz tags",
			"body":  "Some content here",
			"tags":  map[string]any{"_ids": []any{1, 2, 3}},
		}, orm.Associated("SiteTags"))
		if err != nil {
			t.Fatalf("NewEntity(scalar _ids): %v", err)
		}
		if len(e2.Tags) != 0 {
			t.Errorf("len(Tags) = %d, want 0 for scalar IDs on composite key", len(e2.Tags))
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testFindListCompositeKeys
// Query.List and Query.GroupedList join composite primary keys with ";" and
// multi-column display/group fields with ValueSeparator (" ").
func TestFindListCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		st := seedSite(t, kind, dsn)

		t1 := orm.NewTable[siteAuthor](orm.TableConfig{
			Alias:        "SiteAuthors",
			Table:        "site_authors",
			Connection:   st.name,
			PrimaryKey:   []string{"id", "site_id"},
			DisplayField: []string{"name"},
		})
		list1, err := t1.Find().OrderByAsc("id").List(ctx, orm.ListOptions{Rows: true})
		if err != nil {
			t.Fatalf("List(1): %v", err)
		}
		want1 := []orm.ListEntry{
			{Key: "1;1", Value: "mark"},
			{Key: "2;2", Value: "juan"},
			{Key: "3;2", Value: "jose"},
			{Key: "4;1", Value: "andy"},
		}
		if !reflect.DeepEqual(list1, want1) {
			t.Errorf("list1 = %#v, want %#v", list1, want1)
		}

		t2 := orm.NewTable[siteAuthor](orm.TableConfig{
			Alias:        "SiteAuthors",
			Table:        "site_authors",
			Connection:   st.name,
			PrimaryKey:   []string{"id", "site_id"},
			DisplayField: []string{"name", "site_id"},
		})
		list2, err := t2.Find().OrderByAsc("id").List(ctx, orm.ListOptions{Rows: true})
		if err != nil {
			t.Fatalf("List(2): %v", err)
		}
		want2 := []orm.ListEntry{
			{Key: "1;1", Value: "mark 1"},
			{Key: "2;2", Value: "juan 2"},
			{Key: "3;2", Value: "jose 2"},
			{Key: "4;1", Value: "andy 1"},
		}
		if !reflect.DeepEqual(list2, want2) {
			t.Errorf("list2 = %#v, want %#v", list2, want2)
		}

		grouped, err := t2.Find().OrderByAsc("id").GroupedList(ctx, orm.ListOptions{
			GroupField: []string{"site_id", "site_id"},
			Rows:       true,
		})
		if err != nil {
			t.Fatalf("GroupedList: %v", err)
		}
		wantGrouped := []orm.ListGroup{
			{Key: "1 1", Entries: []orm.ListEntry{{Key: "1;1", Value: "mark 1"}, {Key: "4;1", Value: "andy 1"}}},
			{Key: "2 2", Entries: []orm.ListEntry{{Key: "2;2", Value: "juan 2"}, {Key: "3;2", Value: "jose 2"}}},
		}
		if !reflect.DeepEqual(grouped, wantGrouped) {
			t.Errorf("grouped = %#v, want %#v", grouped, wantGrouped)
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testLoadInto, ORM/Query/CompositeKeysTest::testLoadIntoWithBelongsTo, ORM/Query/CompositeKeysTest::testLoadIntoMany
// Table.LoadInto works for single and multiple entities with composite primary
// keys across both HasMany and BelongsTo associations.
func TestLoadIntoCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		st := seedSite(t, kind, dsn)
		orm.AddHasMany(st.authors, "SiteArticles", st.articles, orm.HasManyConfig{
			ForeignKey: []string{"author_id", "site_id"},
		})
		orm.AddBelongsTo(st.articles, "SiteAuthors", st.authors, orm.BelongsToConfig{
			ForeignKey: []string{"author_id", "site_id"},
		})

		// Single HasMany
		author, err := st.authors.Get(ctx, []any{1, 1})
		if err != nil {
			t.Fatalf("Get([1,1]): %v", err)
		}
		if err := st.authors.LoadInto(ctx, []*siteAuthor{author}, "SiteArticles"); err != nil {
			t.Fatalf("LoadInto(HasMany): %v", err)
		}
		if len(author.SiteArticles) != 1 || author.SiteArticles[0].ID != 1 {
			t.Errorf("SiteArticles = %+v, want [id=1]", author.SiteArticles)
		}

		// Single BelongsTo
		article, err := st.articles.Get(ctx, []any{2, 2})
		if err != nil {
			t.Fatalf("Get([2,2]): %v", err)
		}
		if err := st.articles.LoadInto(ctx, []*siteArticle{article}, "SiteAuthors"); err != nil {
			t.Fatalf("LoadInto(BelongsTo): %v", err)
		}
		if article.SiteAuthor == nil || article.SiteAuthor.ID != 3 || article.SiteAuthor.SiteID != 2 {
			t.Errorf("SiteAuthor = %+v, want {ID:3 SiteID:2}", article.SiteAuthor)
		}

		// Many entities
		all, err := st.authors.Find().OrderByAsc("SiteAuthors.id").All(ctx)
		if err != nil {
			t.Fatalf("All: %v", err)
		}
		ptrs := make([]*siteAuthor, len(all))
		for i := range all {
			ptrs[i] = &all[i]
		}
		if err := st.authors.LoadInto(ctx, ptrs, "SiteArticles"); err != nil {
			t.Fatalf("LoadInto(many): %v", err)
		}
		wantAll, err := st.authors.Find().Contain("SiteArticles").OrderByAsc("SiteAuthors.id").All(ctx)
		if err != nil {
			t.Fatalf("Contain: %v", err)
		}
		for i := range all {
			if len(all[i].SiteArticles) != len(wantAll[i].SiteArticles) {
				t.Errorf("author %d: got %d articles, want %d", i, len(all[i].SiteArticles), len(wantAll[i].SiteArticles))
			}
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testNotMatchingBelongsToMany
// Query.NotMatching on a BelongsToMany association with composite keys uses a
// tuple NOT IN subquery and returns only unlinked source rows.
func TestNotMatchingBelongsToManyCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		st := seedSite(t, kind, dsn)
		addSiteBTM(st, orm.StrategySelect)

		rows, err := st.articles.Find().NotMatching("SiteTags").AllRows(ctx)
		if err != nil {
			t.Fatalf("AllRows: %v", err)
		}
		want := []map[string]any{
			{
				"id":        int64(3),
				"author_id": int64(1),
				"site_id":   int64(2),
				"title":     "Third Article",
				"body":      "Third Article Body",
			},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant   %#v", rows, want)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testReplaceLinksComplexTypeForeignKey
// Replacing BelongsToMany links on a source with a composite key containing a
// TIMESTAMP column binds and matches the complex key type across saves.
func TestReplaceLinksComplexTypeForeignKey(t *testing.T) {
	type ckTag struct {
		orm.Entity
		ID   int
		Name string
	}
	type ckArticle struct {
		orm.Entity
		AuthorID int
		Body     string
		Created  time.Time
		Tags     []ckTag `orm:"tags"`
	}

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, name := ormdb.OpenDB(t, kind, dsn,
			`CREATE TABLE composite_key_articles (author_id INTEGER NOT NULL, body TEXT, created TIMESTAMP NOT NULL, PRIMARY KEY (author_id, created))`,
			`CREATE TABLE tags (id INTEGER PRIMARY KEY, name VARCHAR(255))`,
			`INSERT INTO tags (id, name) VALUES (1, 'tag1'), (2, 'tag2')`,
			`CREATE TABLE composite_key_articles_tags (author_id INTEGER NOT NULL, created TIMESTAMP NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (author_id, created, tag_id))`,
		)
		articles := orm.NewTable[ckArticle](orm.TableConfig{
			Alias:      "CompositeKeyArticles",
			Table:      "composite_key_articles",
			Connection: name,
			PrimaryKey: []string{"author_id", "created"},
		})
		tags := orm.NewTable[ckTag](orm.TableConfig{
			Alias:      "Tags",
			Table:      "tags",
			Connection: name,
		})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{
			ForeignKeys:      []string{"author_id", "created"},
			TargetForeignKey: "tag_id",
			Sort:             "Tags.id",
		})

		created := time.Date(2025, 5, 1, 12, 30, 0, 0, time.UTC)
		article := &ckArticle{AuthorID: 1, Body: "First post", Created: created}
		if err := articles.SaveOrFail(ctx, article); err != nil {
			t.Fatalf("SaveOrFail: %v", err)
		}

		findArticle := func() *ckArticle {
			a, err := articles.Find().Where(map[string]any{"CompositeKeyArticles.author_id": 1}).Contain("Tags").FirstOrFail(ctx)
			if err != nil {
				t.Fatalf("FirstOrFail: %v", err)
			}
			return a
		}

		loaded := findArticle()
		if len(loaded.Tags) != 0 {
			t.Fatalf("expected no tags initially, got %+v", loaded.Tags)
		}

		// Create first link.
		if err := articles.PatchEntity(ctx, loaded, map[string]any{"tags": map[string]any{"_ids": []any{1}}}, orm.Associated("Tags")); err != nil {
			t.Fatalf("PatchEntity(1): %v", err)
		}
		if ok, err := articles.Save(ctx, loaded, orm.SaveAssociated("Tags")); err != nil || !ok {
			t.Fatalf("Save(1) = (%v, %v)", ok, err)
		}
		if len(loaded.Tags) != 1 || loaded.Tags[0].ID != 1 {
			t.Fatalf("after first save: tags = %+v", loaded.Tags)
		}

		// Add second tag after reloading (fresh time.Time instance).
		loaded = findArticle()
		if err := articles.PatchEntity(ctx, loaded, map[string]any{"tags": map[string]any{"_ids": []any{1, 2}}}, orm.Associated("Tags")); err != nil {
			t.Fatalf("PatchEntity(2): %v", err)
		}
		if ok, err := articles.Save(ctx, loaded, orm.SaveAssociated("Tags")); err != nil || !ok {
			t.Fatalf("Save(2) = (%v, %v)", ok, err)
		}
		if len(loaded.Tags) != 2 || loaded.Tags[0].Name != "tag1" || loaded.Tags[1].Name != "tag2" {
			t.Errorf("in-memory tags = %+v", loaded.Tags)
		}

		reloaded := findArticle()
		if len(reloaded.Tags) != 2 || reloaded.Tags[0].Name != "tag1" || reloaded.Tags[1].Name != "tag2" {
			t.Errorf("persisted tags = %+v", reloaded.Tags)
		}
	})
}
