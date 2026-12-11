package paging_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Post is a row of the posts table.
type Post struct {
	ID    int
	Title string
}

// postsTable registers a fresh database of kind and fills the posts table
// with 25 posts titled "Post 01".."Post 25", in reverse id order.
func postsTable(t *testing.T, kind, dsn string) *orm.Table[Post] {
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
	if _, err := conn.Execute(ctx, "CREATE TABLE posts (id INTEGER PRIMARY KEY, title VARCHAR(50))"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 25; i++ {
		q := conn.InsertQuery("posts").Insert("id", "title").Values(map[string]any{"id": i, "title": fmt.Sprintf("Post %02d", 26-i)})
		if _, err := q.Execute(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return orm.NewTable[Post](orm.TableConfig{Alias: "Posts", Connection: name})
}

// An orm query is paginated on every database: the default order, a
// requested sort with the default order after it, the last short page,
// the count, and 404 after the last page; an unknown sort field is left
// out of the SQL.
func TestPaginateOrmQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts := postsTable(t, kind, dsn)
		ctx := context.Background()
		settings := paging.Settings{Order: []paging.Order{{Field: "Posts.id", Direction: paging.Desc}}}
		page := func(query string) (*paging.PaginatedResultSet[Post], error) {
			params, err := url.ParseQuery(query)
			if err != nil {
				t.Fatal(err)
			}
			return paging.Paginate(ctx, posts.Find(), params, settings)
		}
		r, err := page("")
		if err != nil {
			t.Fatal(err)
		}
		if items := r.Items(); len(items) != 20 || items[0].ID != 25 || items[19].ID != 6 || r.TotalCount() != 25 || r.PageCount() != 2 || !r.HasNextPage() {
			t.Errorf("page 1: %d items from %v, params %+v", len(items), items[0], r.PagingParams())
		}
		r, err = page("page=2")
		if err != nil || r.Count() != 5 || r.Items()[4].ID != 1 {
			t.Errorf("page 2: %+v, %v", r, err)
		}
		r, err = page("sort=title&direction=asc&limit=3")
		if err != nil || r.Count() != 3 || r.Items()[0].Title != "Post 01" || r.Items()[0].ID != 25 {
			t.Errorf("by title: %+v, %v", r, err)
		}
		r, err = page("sort=password&direction=asc&limit=1")
		if err != nil || r.Items()[0].ID != 25 {
			t.Errorf("unknown sort field: %+v, %v", r, err)
		}
		if _, err := page("page=3"); err == nil {
			t.Errorf("page 3 of 2 should fail")
		}
	})
}
