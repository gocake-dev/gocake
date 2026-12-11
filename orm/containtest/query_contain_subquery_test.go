package containtest

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// subAuthor is CakePHP's Authors fixture with the associations the
// subquery strategy tests load.
type subAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []subArticle
	Tags     []ormtest.JoinTag
}

// subArticle is CakePHP's Articles fixture.
type subArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Author   *subAuthor
	Tags     []ormtest.JoinTag
}

// subTables are the join fixtures read as subAuthor and subArticle, with
// Authors hasMany Articles by the subquery strategy.
type subTables struct {
	authors  *orm.Table[subAuthor]
	articles *orm.Table[subArticle]
	tags     *orm.Table[ormtest.JoinTag]
	conn     *database.Connection
	name     string
}

func seedSubquery(t *testing.T, kind, dsn string) subTables {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	c, _ := datasource.Get(jt.Name)
	st := subTables{
		authors:  orm.NewTable[subAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name}),
		articles: orm.NewTable[subArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name}),
		tags:     jt.Tags,
		conn:     c.(*database.Connection),
		name:     jt.Name,
	}
	orm.AddHasMany(st.authors, "Articles", st.articles, orm.HasManyConfig{Strategy: orm.StrategySubquery})
	return st
}

// authorArticles maps each author's name to the ids of the articles
// loaded into it.
func authorArticles(authors []subAuthor) map[string][]int {
	out := map[string][]int{}
	for _, a := range authors {
		ids := []int{}
		for _, ar := range a.Articles {
			ids = append(ids, ar.ID)
		}
		slices.Sort(ids)
		out[a.Name] = ids
	}
	return out
}

// The subquery strategy loads the same rows as the select strategy, for a
// hasMany and a belongsToMany, as entities and as rows, configured on the
// association or chosen by the contain: only the way the targets are
// matched to the source query differs (SelectQueryTest's strategies
// providers run each eager loading case with both).
func TestContainSubqueryStrategyLoadsAsSelect(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		orm.AddBelongsToMany(st.articles, "Tags", st.tags, orm.BelongsToManyConfig{
			ForeignKey: "article_id", TargetForeignKey: "tag_id", Strategy: orm.StrategySubquery, Sort: "Tags.name",
		})
		ctx := context.Background()
		var log bytes.Buffer
		st.conn.SetLogger(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
		st.conn.EnableQueryLogging()
		authors, err := st.authors.Find().Contain("Articles.Tags").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		st.conn.DisableQueryLogging()
		joined := 0
		for _, line := range strings.Split(log.String(), "\n") {
			if strings.Contains(line, "INNER JOIN (SELECT") {
				joined++
			}
		}
		if n := joined; n != 2 {
			t.Errorf("%d queries joined a subquery, want 2 (articles, tags):\n%s", n, log.String())
		}
		want := map[string][]int{"mariano": {1, 3}, "nate": {}, "larry": {2}, "garrett": {}}
		if got := authorArticles(authors); !mapsEqual(got, want) {
			t.Fatalf("articles = %v, want %v", got, want)
		}
		i := slices.IndexFunc(authors[0].Articles, func(a subArticle) bool { return a.ID == 1 })
		if tags := tagNames(authors[0].Articles[i].Tags); !slices.Equal(tags, []string{"tag1", "tag2"}) {
			t.Errorf("article 1 tags = %v, want tag1, tag2", tags)
		}
		rows, err := st.authors.Find().Where(map[string]any{"Authors.id": 3}).Contain("Articles.Tags").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		articles, _ := rows[0]["articles"].([]map[string]any)
		if len(articles) != 1 || len(articles[0]["tags"].([]map[string]any)) != 2 {
			t.Fatalf("rows = %v, want larry's article 2 with two tags", rows)
		}
		selectAuthors := orm.NewTable[subAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: st.name})
		orm.AddHasMany(selectAuthors, "Articles", st.articles, orm.HasManyConfig{})
		byOption, err := selectAuthors.Find().ContainWithOptions("Articles", orm.ContainOptions{Strategy: orm.StrategySubquery}).
			Where(map[string]any{"Authors.name IN": []string{"mariano", "nate"}}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := authorArticles(byOption); !mapsEqual(got, map[string][]int{"mariano": {1, 3}, "nate": {}}) {
			t.Errorf("articles by the contain's strategy = %v", got)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testStrategyFailure, ORM/Association/BelongsToManyTest::testStrategyFailure
// A hasMany or belongsToMany cannot be joined into its source's rows (one
// source has many targets), so configuring the join strategy is a set-up
// mistake that panics when the association is added.
func TestManyAssociationsRefuseJoinStrategy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		for name, add := range map[string]func(){
			"hasMany": func() {
				orm.AddHasMany(st.authors, "Joined", st.articles, orm.HasManyConfig{Property: "articles", ForeignKey: []string{"author_id"}, Strategy: orm.StrategyJoin})
			},
			"belongsToMany": func() {
				orm.AddBelongsToMany(st.articles, "Tags", st.tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Strategy: orm.StrategyJoin})
			},
		} {
			func() {
				defer func() {
					msg, _ := recover().(string)
					if !strings.Contains(msg, "invalid strategy `join` was provided") {
						t.Errorf("%s: panic %q, want an invalid strategy", name, msg)
					}
				}()
				add()
			}()
		}
	})
}

// Ports: ORM/Association/HasManyTest::testValueBinderUpdateOnSubQueryStrategy
// The source query's bound values (a selected expression's and a
// condition's) travel into the subquery the targets are joined to, and
// are bound once in the statement that reads them.
func TestSubqueryStrategyBindsSourceValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		author, err := st.authors.Find().
			Select("id").
			SelectAs("slug", database.FunctionsBuilder{}.Concat([]any{"---", database.NewIdentifierExpression("name")})).
			Contain("Articles").
			Where(map[string]any{"name": "mariano"}).
			First(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if author == nil || len(author.Articles) != 2 {
			t.Fatalf("author = %+v, want mariano with 2 articles", author)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSubqueryWithLimit, ORM/Association/HasManyTest::testSubqueryWithLimitAndOrder
// A limited source query keeps its limit (and order) in the subquery, so
// that the targets read are those of the sources the page shows, not of
// every source.
func TestSubqueryStrategyWithLimit(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		ctx := context.Background()
		first, err := st.authors.Find().Contain("Articles").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if has := len(first.Articles) > 0; has != (first.Name == "mariano" || first.Name == "larry") {
			t.Errorf("%s has %d articles", first.Name, len(first.Articles))
		}
		page, err := st.authors.Find().Contain("Articles").OrderBy(map[string]any{"name": "ASC"}).Limit(2).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != 2 || page[0].Name != "garrett" || len(page[0].Articles) != 0 || page[1].Name != "larry" || len(page[1].Articles) != 1 {
			t.Fatalf("page = %v, want garrett with none and larry with one", authorArticles(page))
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSubqueryWithHavingAliasCollidingWithBindingKey, ORM/Association/HasManyTest::testSubqueryWithHavingOnAggregateAlias
// A grouped source query with HAVING on a selected alias keeps that alias
// in the subquery (an aggregate selected but not grouped by), and an
// alias named like the key column is not selected twice.
func TestSubqueryStrategyWithHavingAggregate(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		ctx := context.Background()
		fb := database.FunctionsBuilder{}
		q := st.authors.Find().
			Select("Authors.id").
			SelectAs("id", fb.Concat([]any{"x"})).
			SelectAs("cnt", fb.Count(database.NewIdentifierExpression("Authors.id"))).
			Contain("Articles").
			GroupBy("Authors.id")
		q.Having(func(exp *database.QueryExpression, _ *database.QueryExpression) any {
			return exp.Gte("cnt", 1, "integer")
		})
		// The alias id holds the text 'x', which an entity's int ID cannot
		// take: the rows are read as rows.
		rows, err := q.AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 {
			t.Fatal("no authors")
		}
		counted := st.authors.Find().
			Select("Authors.id", "Authors.name").
			SelectAs("article_count", fb.Count(database.NewIdentifierExpression("Articles.id"))).
			LeftJoinWith("Articles").
			Contain("Articles").
			GroupBy("Authors.id", "Authors.name")
		counted.Having(func(exp *database.QueryExpression, _ *database.QueryExpression) any {
			return exp.Gt("article_count", 0, "integer")
		})
		withArticles, err := counted.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := authorArticles(withArticles); !mapsEqual(got, map[string][]int{"mariano": {1, 3}, "larry": {2}}) {
			t.Errorf("authors with articles = %v", got)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testSubqueryWithHavingOnSelectAlias, ORM/Association/HasManyTest::testSubqueryWithHavingAndOrderOnSameAlias
// HAVING on a computed select alias filters the sources; the subquery
// keeps the alias so that it filters the same sources, and an alias that
// is both ordered by and named in HAVING is kept once.
func TestSubqueryStrategyWithHavingOnSelectAlias(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		ctx := context.Background()
		length := func() database.Expression {
			return database.FunctionsBuilder{}.Call("LENGTH", []any{database.NewIdentifierExpression("Authors.name")}, nil, "integer")
		}
		having := func(min int) func(*database.QueryExpression, *database.QueryExpression) any {
			return func(exp *database.QueryExpression, _ *database.QueryExpression) any {
				return exp.Gt("name_length", min, "integer")
			}
		}
		authors, err := st.authors.Find().
			SelectAs("name_length", length()).
			EnableAutoFields(true).
			Contain("Articles").
			GroupBy("Authors.id").
			Having(having(5)).
			All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := authorArticles(authors); !mapsEqual(got, map[string][]int{"garrett": {}, "mariano": {1, 3}}) {
			t.Errorf("authors = %v, want garrett and mariano", got)
		}
		ordered, err := st.authors.Find().
			SelectAs("name_length", length()).
			EnableAutoFields(true).
			Contain("Articles").
			GroupBy("Authors.id").
			Having(having(4)).
			OrderBy(map[string]any{"name_length": "DESC"}).
			All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(ordered) == 0 {
			t.Fatal("no authors")
		}
	})
}

// subCategory is CakePHP's Categories fixture.
type subCategory struct {
	orm.Entity
	ID                 int
	ParentID           int
	Name               string
	ChildCategories    []subCategory `orm:"child_categories"`
	CategoriesSubquery []subCategory `orm:"categories_subquery"`
}

// Ports: ORM/Association/HasManyTest::testSubqueryWithSelfReferentialAssociation, ORM/Association/HasManyTest::testSubqueryWithSelfReferentialAssociationAliasAlreadyUsingSubquerySuffix
// A tree read through a self-referential hasMany: where the source and
// the target have the same alias, the derived table is aliased apart
// (even when the alias already ends in _subquery), so that no column
// reference is ambiguous.
func TestSubqueryStrategySelfReferential(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.SeedCategories(t, kind, dsn)
		ctx := context.Background()
		for _, alias := range []string{"ChildCategories", "Categories_subquery"} {
			property := map[string]string{"ChildCategories": "child_categories", "Categories_subquery": "categories_subquery"}[alias]
			categories := orm.NewTable[subCategory](orm.TableConfig{Alias: "Categories", Table: "categories", Connection: name})
			children := orm.NewTable[subCategory](orm.TableConfig{Alias: alias, Table: "categories", Connection: name})
			config := orm.HasManyConfig{Property: property, ForeignKey: []string{"parent_id"}, Strategy: orm.StrategySubquery}
			orm.AddHasMany(categories, alias, children, config)
			orm.AddHasMany(children, alias, children, config)
			roots, err := categories.Find().Where(map[string]any{"Categories.parent_id": 0}).
				Contain(alias + "." + alias).OrderByAsc("Categories.id").All(ctx)
			if err != nil {
				t.Fatalf("%s: %v", alias, err)
			}
			kids := func(c subCategory) []subCategory {
				if alias == "ChildCategories" {
					return c.ChildCategories
				}
				return c.CategoriesSubquery
			}
			var tree []string
			for _, root := range roots {
				for _, child := range kids(root) {
					for _, grandchild := range kids(child) {
						tree = append(tree, child.Name+">"+grandchild.Name)
					}
				}
			}
			slices.Sort(tree)
			if want := []string{"Category 1.1>Category 1.1.1", "Category 1.1>Category 1.1.2"}; !slices.Equal(tree, want) {
				t.Errorf("%s: tree %v, want %v", alias, tree, want)
			}
			if len(roots) != 3 || len(kids(roots[0])) != 2 || len(kids(roots[2])) != 1 {
				t.Errorf("%s: roots %+v", alias, roots)
			}
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testDeepBelongsToManySubqueryStrategy, ORM/Query/QueryRegressionTest::testDeepBelongsToManySubqueryStrategy2
// A belongsToMany below a hasMany is filtered by the hasMany's own query
// (which is filtered by the main one); below a joined belongsTo, by the
// main query with that join in it.
func TestSubqueryStrategyDeepBelongsToMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		ctx := context.Background()
		for _, stmt := range []string{
			"CREATE TABLE authors_tags (author_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (author_id, tag_id))",
			"INSERT INTO authors_tags VALUES (3, 1), (3, 2), (2, 1), (2, 3)",
		} {
			if _, err := st.conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		orm.AddBelongsToMany(st.articles, "Tags", st.tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Strategy: orm.StrategySubquery})
		orm.AddBelongsToMany(st.authors, "Tags", st.tags, orm.BelongsToManyConfig{ForeignKey: "author_id", TargetForeignKey: "tag_id", Strategy: orm.StrategySubquery})
		orm.AddBelongsTo(st.articles, "Authors", st.authors, orm.BelongsToConfig{Property: "author"})
		authors, err := st.authors.Find().Contain("Articles.Tags").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := tagNames(authors[2].Articles[0].Tags); !slices.Equal(got, []string{"tag1", "tag3"}) {
			t.Errorf("larry's article tags = %v, want tag1, tag3", got)
		}
		articles, err := st.articles.Find().Where(map[string]any{"Authors.id >": 1}).Contain("Authors.Tags").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(articles) != 1 || articles[0].Author == nil || articles[0].Author.ID != 3 {
			t.Fatalf("articles = %+v, want article 2 by author 3", articles)
		}
		if got := tagNames(articles[0].Author.Tags); !slices.Equal(got, []string{"tag1", "tag2"}) {
			t.Errorf("author 3 tags = %v, want tag1, tag2", got)
		}
	})
}

// A limited query's subquery would cut the keys of a joined table, not
// the rows read (EagerLoader::correctSubqueryStrategy): an association
// below a joined one is read by its keys instead, and still finds the
// targets of every source read.
func TestSubqueryStrategyUnderJoinWithLimitFallsBack(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		st := seedSubquery(t, kind, dsn)
		ctx := context.Background()
		orm.AddBelongsTo(st.articles, "Authors", st.authors, orm.BelongsToConfig{Property: "author"})
		articles, err := st.articles.Find().Contain("Authors.Articles").OrderByAsc("Articles.id").Limit(2).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(articles) != 2 || articles[0].Author == nil || articles[1].Author == nil {
			t.Fatalf("articles = %+v", articles)
		}
		if n := len(articles[0].Author.Articles); n != 2 {
			t.Errorf("mariano has %d articles, want 2", n)
		}
		if n := len(articles[1].Author.Articles); n != 1 {
			t.Errorf("larry has %d articles, want 1", n)
		}
	})
}

// tagNames returns the tags' names, sorted.
func tagNames(tags []ormtest.JoinTag) []string {
	names := []string{}
	for _, tag := range tags {
		names = append(names, tag.Name)
	}
	slices.Sort(names)
	return names
}

// mapsEqual compares two maps of id lists.
func mapsEqual(a, b map[string][]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !slices.Equal(v, w) {
			return false
		}
	}
	return true
}
