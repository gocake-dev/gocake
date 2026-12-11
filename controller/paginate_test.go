package controller_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
)

// postsTable is the Posts repository: three posts, in memory.
type postsTable struct{}

func (postsTable) Alias() string                        { return "Posts" }
func (postsTable) HasField(f string) bool               { return f == "id" || f == "title" }
func (postsTable) find() *postsQuery                    { return &postsQuery{} }
func (postsTable) titles() []string                     { return []string{"First Post", "Second Post", "Third Post"} }
func (q *postsQuery) Repository() datasource.Repository { return postsTable{} }

// postsQuery pages through postsTable.
type postsQuery struct{ limit, offset int }

func (q *postsQuery) OrderByAsc(string) *postsQuery      { return q }
func (q *postsQuery) OrderByDesc(string) *postsQuery     { return q }
func (q *postsQuery) Limit(n int) *postsQuery            { q.limit = n; return q }
func (q *postsQuery) Offset(n int) *postsQuery           { q.offset = n; return q }
func (q *postsQuery) Count(context.Context) (int, error) { return len(postsTable{}.titles()), nil }
func (q *postsQuery) All(context.Context) ([]string, error) {
	all := postsTable{}.titles()
	return all[min(q.offset, len(all)):min(q.offset+q.limit, len(all))], nil
}

func postsController(target string) *PostsController {
	c := &PostsController{}
	c.SetRequest(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, target, nil)))
	return c
}

// Ports: Controller/ControllerTest::testPaginate
// Paginate reads the page the request's query parameters ask for: all
// three posts on one page by default, the second of two pages of two
// with page=2&limit=2. (The scope and className settings of the
// reference case are not ported; see specs/controller.md.)
func TestPaginate(t *testing.T) {
	ctx := context.Background()
	r, err := controller.Paginate(ctx, postsController("/posts"), postsTable{}.find(), paging.Settings{})
	if err != nil || r.Count() != 3 || r.CurrentPage() != 1 || r.PageCount() != 1 || r.HasPrevPage() || r.HasNextPage() {
		t.Fatalf("default page = %+v, %v", r, err)
	}
	r, err = controller.Paginate(ctx, postsController("/posts?page=2&limit=2"), postsTable{}.find(), paging.Settings{})
	if err != nil || r.Count() != 1 || r.CurrentPage() != 2 || r.PageCount() != 2 || !r.HasPrevPage() || r.HasNextPage() {
		t.Fatalf("page 2 = %+v, %v", r, err)
	}
	if r.Items()[0] != "Third Post" {
		t.Errorf("items = %v", r.Items())
	}
}

// Ports: Controller/ControllerTest::testPaginateException
// A page after the last is a page that does not exist: 404, as
// NotFoundException.
func TestPaginateException(t *testing.T) {
	_, err := controller.Paginate(context.Background(), postsController("/posts?page=2&limit=100"), postsTable{}.find(), paging.Settings{})
	if got := cakehttp.ErrorStatus(err); got != http.StatusNotFound {
		t.Errorf("status = %d (%v), want 404", got, err)
	}
}
