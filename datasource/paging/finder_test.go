package paging_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// PaginatorPost is a row of PaginatorPostsFixture's table.
type PaginatorPost struct {
	ID        int
	AuthorID  int
	Title     string
	Body      string
	Published string
}

// paginatorPosts is PaginatorPostsTable: the fixture's three published
// posts, and a custom finder.
type paginatorPosts struct {
	*orm.Table[PaginatorPost]
	conn *database.Connection
}

// FindPublished is the table's "published" finder: a function of the
// table returning the query, which is how a Go application writes
// CakePHP's findPublished.
func (t paginatorPosts) FindPublished() *orm.Query[PaginatorPost] {
	return t.Find().Where(map[string]any{t.AliasField("published"): "Y"})
}

// insert adds a post as the fixture's rows are added.
func (t paginatorPosts) insert(ctx context.Context, tb testing.TB, authorID int, title, body, published string) {
	tb.Helper()
	q := t.conn.InsertQuery("paginator_posts").Insert("author_id", "title", "body", "published").
		Values(map[string]any{"author_id": authorID, "title": title, "body": body, "published": published})
	if _, err := q.Execute(ctx); err != nil {
		tb.Fatal(err)
	}
}

// paginatorPostsTable creates PaginatorPostsFixture in a fresh database
// of kind.
func paginatorPostsTable(t *testing.T, kind, dsn string) paginatorPosts {
	t.Helper()
	name := fmt.Sprintf("paging_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	ctx := context.Background()
	id := "id INTEGER PRIMARY KEY AUTOINCREMENT"
	switch kind {
	case "mysql":
		id = "id INTEGER PRIMARY KEY AUTO_INCREMENT"
	case "postgres":
		id = "id SERIAL PRIMARY KEY"
	}
	ddl := "CREATE TABLE paginator_posts (" + id + ", author_id INTEGER NOT NULL, title VARCHAR(255) NOT NULL, body TEXT, published CHAR(1) DEFAULT 'N')"
	if _, err := conn.Execute(ctx, ddl); err != nil {
		t.Fatal(err)
	}
	posts := paginatorPosts{
		Table: orm.NewTable[PaginatorPost](orm.TableConfig{Alias: "PaginatorPosts", Connection: name}),
		conn:  conn,
	}
	posts.insert(ctx, t, 1, "First Post", "First Post Body", "Y")
	posts.insert(ctx, t, 3, "Second Post", "Second Post Body", "Y")
	posts.insert(ctx, t, 1, "Third Post", "Third Post Body", "Y")
	return posts
}

// byID is the order the tests read the posts in, the fixture's order.
var byID = []paging.Order{{Field: "PaginatorPosts.id", Direction: paging.Asc}}

func titles(items []PaginatorPost) []string {
	out := make([]string, len(items))
	for i, p := range items {
		out[i] = p.Title
	}
	return out
}

// pageOf is one paginate call's items and parameters, or a failure.
func pageOf(t *testing.T) func(*paging.PaginatedResultSet[PaginatorPost], error) ([]string, paging.Params) {
	return func(r *paging.PaginatedResultSet[PaginatorPost], err error) ([]string, paging.Params) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return titles(r.Items()), r.PagingParams()
	}
}

// Ports: Datasource/Paging/NumericPaginatorTest::testPaginateCustomFind
// A custom finder's conditions limit both the page and the count, so the
// page count and next-page link agree with what the finder returns.
// gocake has no finder setting: the finder's query is what is paginated.
func TestPaginateCustomFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts := paginatorPostsTable(t, kind, dsn)
		ctx := context.Background()
		posts.insert(ctx, t, 3, "Fourth Post", "Article Body, unpublished", "N")

		got, p := pageOf(t)(paging.Paginate(ctx, posts.Find(), nil, paging.Settings{Order: byID}))
		if !slices.Equal(got, []string{"First Post", "Second Post", "Third Post", "Fourth Post"}) || p.Count != 4 || p.TotalCount != 4 {
			t.Errorf("all: %v, %+v", got, p)
		}
		published := []string{"First Post", "Second Post", "Third Post"}
		got, p = pageOf(t)(paging.Paginate(ctx, posts.FindPublished(), nil, paging.Settings{Order: byID}))
		if !slices.Equal(got, published) || p.Count != 3 || p.TotalCount != 3 {
			t.Errorf("published: %v, %+v", got, p)
		}
		got, p = pageOf(t)(paging.Paginate(ctx, posts.FindPublished(), nil, paging.Settings{Order: byID, Limit: 2, Page: 2}))
		if !slices.Equal(got, []string{"Third Post"}) || p.Count != 1 || p.TotalCount != 3 || p.PageCount != 2 {
			t.Errorf("published page 2: %v, %+v", got, p)
		}
		got, p = pageOf(t)(paging.Paginate(ctx, posts.FindPublished(), nil, paging.Settings{Order: byID, Limit: 2}))
		if !slices.Equal(got, published[:2]) || p.Count != 2 || p.TotalCount != 3 || p.PageCount != 2 ||
			!p.HasNextPage || p.HasPrevPage || p.PerPage != 2 || p.Limit != 0 {
			t.Errorf("published limit 2: %v, %+v", got, p)
		}
	})
}

// Ports: Datasource/Paging/NumericPaginatorTest::testPaginateCustomFinder
// Settings for the table's alias replace the general settings, and the
// finder's conditions decide the numbering of the page.
func TestPaginateCustomFinderByAlias(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts := paginatorPostsTable(t, kind, dsn)
		ctx := context.Background()
		if n, err := posts.FindPublished().Count(ctx); n != 3 || err != nil {
			t.Fatalf("published count = %d, %v", n, err)
		}
		if _, err := posts.conn.UpdateQuery("paginator_posts").Set("published", "N").Where(map[string]any{"id": 2}).Execute(ctx); err != nil {
			t.Fatal(err)
		}
		settings := paging.Settings{Limit: 1, ByAlias: map[string]paging.Settings{
			"PaginatorPosts": {MaxLimit: 10, Order: byID},
		}}
		_, p := pageOf(t)(paging.Paginate(ctx, posts.FindPublished(), nil, settings))
		if p.Start != 1 || p.End != 2 || p.TotalCount != 2 || p.HasNextPage || p.MaxLimit != 10 || p.PerPage != 10 {
			t.Errorf("params = %+v", p)
		}
	})
}

// Ports: Datasource/Paging/SimplePaginatorTest::testPaginateCustomFind
// The simple paginator never counts: it reads one row more than the page
// to know whether a next page exists, and leaves the total and the page
// count unknown (0).
func TestPaginateSimpleCustomFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts := paginatorPostsTable(t, kind, dsn)
		ctx := context.Background()
		posts.insert(ctx, t, 3, "Fourth Post", "Article Body, unpublished", "N")

		got, p := pageOf(t)(paging.PaginateSimple(ctx, posts.Find(), nil, paging.Settings{Order: byID}))
		if !slices.Equal(got, []string{"First Post", "Second Post", "Third Post", "Fourth Post"}) || p.CurrentPage != 1 || p.TotalCount != 0 {
			t.Errorf("all: %v, %+v", got, p)
		}
		published := []string{"First Post", "Second Post", "Third Post"}
		got, p = pageOf(t)(paging.PaginateSimple(ctx, posts.FindPublished(), nil, paging.Settings{Order: byID}))
		if !slices.Equal(got, published) || p.CurrentPage != 1 || p.TotalCount != 0 {
			t.Errorf("published: %v, %+v", got, p)
		}
		got, p = pageOf(t)(paging.PaginateSimple(ctx, posts.FindPublished(), nil, paging.Settings{Order: byID, Limit: 2, Page: 2}))
		if !slices.Equal(got, []string{"Third Post"}) || p.CurrentPage != 2 || p.TotalCount != 0 || p.PageCount != 0 || p.HasNextPage {
			t.Errorf("published page 2: %v, %+v", got, p)
		}
		got, p = pageOf(t)(paging.PaginateSimple(ctx, posts.FindPublished(), nil, paging.Settings{Order: byID, Limit: 2}))
		if !slices.Equal(got, published[:2]) || p.CurrentPage != 1 || p.TotalCount != 0 || p.PageCount != 0 ||
			!p.HasNextPage || p.HasPrevPage || p.PerPage != 2 || p.Limit != 0 || p.Count != 2 || p.End != 2 {
			t.Errorf("published limit 2: %v, %+v", got, p)
		}
	})
}

// Ports: Datasource/Paging/SimplePaginatorTest::testPaginateCustomFinder
// A page that holds the last rows has no next page, and the extra row
// read to find out is not counted.
func TestPaginateSimpleCustomFinderByAlias(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts := paginatorPostsTable(t, kind, dsn)
		ctx := context.Background()
		if _, err := posts.conn.UpdateQuery("paginator_posts").Set("published", "N").Where(map[string]any{"id": 2}).Execute(ctx); err != nil {
			t.Fatal(err)
		}
		settings := paging.Settings{ByAlias: map[string]paging.Settings{
			"PaginatorPosts": {MaxLimit: 10, Order: byID},
		}}
		got, p := pageOf(t)(paging.PaginateSimple(ctx, posts.FindPublished(), nil, settings))
		if len(got) != 2 || p.Start != 1 || p.End != 2 || p.Count != 2 || p.HasNextPage {
			t.Errorf("%v, params = %+v", got, p)
		}
		// One more row than the page holds: the page is full, the next
		// one exists, and the extra row is dropped.
		got, p = pageOf(t)(paging.PaginateSimple(ctx, posts.FindPublished(), nil, paging.Settings{Order: byID, Limit: 1}))
		if !slices.Equal(got, []string{"First Post"}) || p.Count != 1 || !p.HasNextPage {
			t.Errorf("limit 1: %v, %+v", got, p)
		}
	})
}

// An empty page after the first has no rows to tell it from a page past
// the end, so the simple paginator reports it out of bounds, as
// SimplePaginator does (its current page becomes 1).
func TestPaginateSimpleOutOfBounds(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts := paginatorPostsTable(t, kind, dsn)
		ctx := context.Background()
		_, err := paging.PaginateSimple(ctx, posts.Find(), url.Values{"page": {"3"}}, paging.Settings{Order: byID, Limit: 2})
		oob, ok := errors.AsType[*paging.PageOutOfBoundsError](err)
		if !ok || oob.RequestedPage != 3 || oob.Params.CurrentPage != 1 {
			t.Fatalf("err = %v", err)
		}
		got, p := pageOf(t)(paging.PaginateSimple(ctx, posts.Find(), url.Values{"page": {"2"}}, paging.Settings{Order: byID, Limit: 2}))
		if !slices.Equal(got, []string{"Third Post"}) || !p.HasPrevPage || p.HasNextPage || p.Start != 3 {
			t.Errorf("page 2: %v, %+v", got, p)
		}
	})
}

// A scope makes the paginator read its parameters under the scope's
// name, so two lists on one page page independently; a scope the request
// does not name leaves the settings alone (PaginatorTestTrait's
// testMergeOptionsCustomScope, which the fidelity tool does not count).
func TestPaginateScope(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts := paginatorPostsTable(t, kind, dsn)
		ctx := context.Background()
		params := url.Values{"page": {"10"}, "limit": {"10"}, "scope[page]": {"2"}, "scope[limit]": {"1"}}
		got, p := pageOf(t)(paging.Paginate(ctx, posts.Find(), params, paging.Settings{Order: byID, Scope: "scope"}))
		if !slices.Equal(got, []string{"Second Post"}) || p.CurrentPage != 2 || p.PerPage != 1 || p.Limit != 1 || p.Scope != "scope" {
			t.Errorf("scoped: %v, %+v", got, p)
		}
		got, p = pageOf(t)(paging.Paginate(ctx, posts.Find(), params, paging.Settings{Order: byID, Scope: "nonexistent"}))
		if len(got) != 3 || p.CurrentPage != 1 || p.PerPage != 20 || p.Scope != "nonexistent" {
			t.Errorf("nonexistent scope: %v, %+v", got, p)
		}
	})
}

// Ports: Datasource/Paging/PaginatedResultSetTest::testToArray
// The items of a page are the result set's array form.
func TestPaginatedResultSetToArray(t *testing.T) {
	r := paging.NewPaginatedResultSet([]int{1, 2, 3}, paging.Params{})
	if got := r.Items(); !slices.Equal(got, []int{1, 2, 3}) {
		t.Errorf("Items = %v", got)
	}
}
