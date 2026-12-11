package paging_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
)

// posts is a repository of posts in memory, standing for CakePHP's mocked
// PaginatorPosts table: its alias and the fields of its schema.
type posts struct {
	alias  string
	fields []string
}

func (p posts) Alias() string              { return p.alias }
func (p posts) HasField(field string) bool { return slices.Contains(p.fields, field) }

var postsRepo = posts{alias: "PaginatorPosts", fields: []string{"id", "author_id", "title", "body", "published"}}

// recordingQuery is a paging.Query over n numbered items that records the
// order, limit and offset the paginator applies, as the reference tests
// check applyOptions on a mocked query.
type recordingQuery struct {
	repo   datasource.Repository
	n      int
	order  []paging.Order
	limit  int
	offset int
}

func (q *recordingQuery) Repository() datasource.Repository { return q.repo }
func (q *recordingQuery) OrderByAsc(f string) *recordingQuery {
	q.order = append(q.order, paging.Order{Field: f, Direction: "asc"})
	return q
}
func (q *recordingQuery) OrderByDesc(f string) *recordingQuery {
	q.order = append(q.order, paging.Order{Field: f, Direction: "desc"})
	return q
}
func (q *recordingQuery) Limit(n int) *recordingQuery  { q.limit = n; return q }
func (q *recordingQuery) Offset(n int) *recordingQuery { q.offset = n; return q }
func (q *recordingQuery) Count(context.Context) (int, error) {
	return q.n, nil
}
func (q *recordingQuery) All(context.Context) ([]int, error) {
	var out []int
	for i := q.offset; i < q.n && i < q.offset+q.limit && i >= 0; i++ {
		out = append(out, i+1)
	}
	return out, nil
}

// paginate runs the paginator over n items of repo with the request
// parameters given as a query string.
func paginate(t *testing.T, repo datasource.Repository, n int, query string, s paging.Settings) (*paging.PaginatedResultSet[int], *recordingQuery, error) {
	t.Helper()
	params, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	q := &recordingQuery{repo: repo, n: n}
	r, err := paging.Paginate(context.Background(), q, params, s)
	return r, q, err
}

func mustPaginate(t *testing.T, repo datasource.Repository, n int, query string, s paging.Settings) (paging.Params, *recordingQuery) {
	t.Helper()
	r, q, err := paginate(t, repo, n, query, s)
	if err != nil {
		t.Fatal(err)
	}
	return r.PagingParams(), q
}

// The default order's first entry is the sort in effect, with its
// direction as given; the page size defaults to 20 and is held at
// maxLimit (PaginatorTestTrait::testDefaultPaginateParams).
func TestDefaultPaginateParams(t *testing.T) {
	p, q := mustPaginate(t, postsRepo, 3, "", paging.Settings{
		Order:    []paging.Order{{Field: "PaginatorPosts.id", Direction: "DESC"}},
		MaxLimit: 10,
	})
	if q.limit != 10 || q.offset != 0 || !reflect.DeepEqual(q.order, []paging.Order{{"PaginatorPosts.id", "desc"}}) {
		t.Errorf("query got limit %d offset %d order %v", q.limit, q.offset, q.order)
	}
	if p.Sort != "PaginatorPosts.id" || p.Direction != "DESC" || p.SortDefault != "PaginatorPosts.id" || p.DirectionDefault != "DESC" {
		t.Errorf("params = %+v", p)
	}
	if p.CurrentPage != 1 || p.PageCount != 1 || p.Count != 3 || p.TotalCount != 3 || p.Start != 1 || p.End != 3 || p.HasPrevPage || p.HasNextPage {
		t.Errorf("page params = %+v", p)
	}
	if p, _ := mustPaginate(t, postsRepo, 3, "", paging.Settings{}); p.PerPage != 20 || p.MaxLimit != 100 || p.Limit != 0 {
		t.Errorf("defaults = %+v", p)
	}
}

// Ports: Datasource/Paging/NumericPaginatorTest::testPaginateDefaultDirection
// A default order on another table's field is dropped from the query;
// the sort key still names it, but no direction is in effect.
func TestPaginateDefaultDirection(t *testing.T) {
	p, q := mustPaginate(t, postsRepo, 3, "", paging.Settings{Order: []paging.Order{{Field: "Other.title", Direction: "ASC"}}})
	if p.Sort != "Other.title" || p.Direction != "" || len(q.order) != 0 {
		t.Errorf("sort %q direction %q order %v", p.Sort, p.Direction, q.order)
	}
}

// Ports: Datasource/Paging/NumericPaginatorTest::testBackwardCompatibilityWithoutSortMap, Datasource/Paging/NumericPaginatorTest::testCombinedSortDirectionFormat
// Without sortable fields any column of the table can be sorted on, in
// the separate (sort, direction) and the combined ("title-desc") format,
// and the field reaches the query qualified with the alias.
func TestSortWithoutSortableFields(t *testing.T) {
	for query, want := range map[string][3]string{
		"sort=title&direction=desc": {"title", "desc", "PaginatorPosts.title"},
		"sort=title-asc":            {"title", "asc", "PaginatorPosts.title"},
		"sort=body-desc":            {"body", "desc", "PaginatorPosts.body"},
		"sort=author_id-desc":       {"author_id", "desc", "PaginatorPosts.author_id"},
		"sort=TITLE-DESC":           {"TITLE", "desc", ""},
	} {
		p, q := mustPaginate(t, postsRepo, 3, query, paging.Settings{})
		var complete []paging.Order
		if want[2] != "" {
			complete = []paging.Order{{Field: want[2], Direction: want[1]}}
		}
		if p.Sort != want[0] || p.Direction != want[1] && want[2] != "" || !reflect.DeepEqual(p.CompleteSort, complete) || !reflect.DeepEqual(q.order, complete) {
			t.Errorf("%s: sort %q direction %q complete %v query %v", query, p.Sort, p.Direction, p.CompleteSort, q.order)
		}
	}
}

// Fields the table does not have, fields of other tables and anything
// that is not a plain field name never reach the query: a requested sort
// cannot become SQL. A direction other than asc or desc is asc
// (PaginatorTestTrait::testValidateSortInvalid, testValidateSortInvalidAlias).
func TestUnknownSortFieldsAreDropped(t *testing.T) {
	def := []paging.Order{{Field: "PaginatorPosts.id", Direction: "desc"}}
	for _, query := range []string{
		"sort=password&direction=asc",
		"sort=Users.password",
		"sort=Derp.id",
		"sort=title%3BDROP+TABLE+posts&direction=asc",
		`sort=title"+DESC,+(SELECT+1)--`,
		"sort=",
	} {
		_, q := mustPaginate(t, postsRepo, 3, query, paging.Settings{Order: def})
		if !reflect.DeepEqual(q.order, []paging.Order{{"PaginatorPosts.id", "desc"}}) {
			t.Errorf("%s: order = %v", query, q.order)
		}
	}
	p, q := mustPaginate(t, postsRepo, 3, "page=1&sort=id&direction=herp", paging.Settings{})
	if p.Sort != "id" || p.Direction != "asc" || !reflect.DeepEqual(q.order, []paging.Order{{"PaginatorPosts.id", "asc"}}) {
		t.Errorf("invalid direction: sort %q direction %q order %v", p.Sort, p.Direction, q.order)
	}
}

// A requested sort comes first and the default order follows it, so ties
// keep a stable order; the default's entry for the same field (with or
// without the alias) is replaced, not repeated.
func TestRequestedSortPrecedesDefaultOrder(t *testing.T) {
	def := []paging.Order{{Field: "PaginatorPosts.created", Direction: "desc"}, {Field: "PaginatorPosts.id", Direction: "desc"}}
	repo := posts{alias: "PaginatorPosts", fields: []string{"id", "title", "created"}}
	_, q := mustPaginate(t, repo, 3, "sort=title&direction=asc", paging.Settings{Order: def})
	want := []paging.Order{{"PaginatorPosts.title", "asc"}, {"PaginatorPosts.created", "desc"}, {"PaginatorPosts.id", "desc"}}
	if !reflect.DeepEqual(q.order, want) {
		t.Errorf("order = %v, want %v", q.order, want)
	}
	_, q = mustPaginate(t, repo, 3, "sort=id&direction=asc", paging.Settings{Order: def})
	want = []paging.Order{{"PaginatorPosts.id", "asc"}, {"PaginatorPosts.created", "desc"}}
	if !reflect.DeepEqual(q.order, want) {
		t.Errorf("order = %v, want %v", q.order, want)
	}
}

// Sortable fields are the only keys a request may sort by; a key outside
// them clears the order, an empty list turns sorting off, and a listed
// key the table lacks is trusted as it is
// (PaginatorTestTrait::testValidateAllowedSortFailure,
// testValidateAllowedSortEmpty, testValidateAllowedSortNotInSchema).
func TestSortableFields(t *testing.T) {
	p, q := mustPaginate(t, postsRepo, 3, "sort=body&direction=asc", paging.Settings{SortableFields: paging.SortableFieldsOf("title", "id")})
	if len(q.order) != 0 || p.Sort != "" || p.Direction != "" {
		t.Errorf("unlisted key: sort %q order %v", p.Sort, q.order)
	}
	_, q = mustPaginate(t, postsRepo, 3, "sort=body&direction=asc", paging.Settings{
		SortableFields: paging.NewSortableFields(),
		Order:          []paging.Order{{Field: "body", Direction: "asc"}, {Field: "foo.bar", Direction: "asc"}},
	})
	if len(q.order) != 0 {
		t.Errorf("sorting off: order %v", q.order)
	}
	repo := posts{alias: "model"}
	p, q = mustPaginate(t, repo, 3, "sort=score&direction=asc", paging.Settings{SortableFields: paging.SortableFieldsOf("score")})
	if !reflect.DeepEqual(q.order, []paging.Order{{"score", "asc"}}) || p.Direction != "asc" {
		t.Errorf("trusted key: direction %q order %v", p.Direction, q.order)
	}
	_, q = mustPaginate(t, postsRepo, 3, "sort=title&direction=desc", paging.Settings{SortableFields: paging.SortableFieldsOf("title")})
	if !reflect.DeepEqual(q.order, []paging.Order{{"PaginatorPosts.title", "desc"}}) {
		t.Errorf("listed key: order %v", q.order)
	}
}

// Request values are read as PHP's (int) cast reads them, so markup in a
// page number cannot reach a page link; the limit is held between 1 and
// maxLimit (PaginatorTestTrait::testPageParamCasting, testCheckLimit).
func TestPageAndLimitCasting(t *testing.T) {
	for query, want := range map[string][2]int{
		`page=1+"+onclick="alert('xss')%3B">`: {1, 1},
		"limit=0":                             {1, 1},
		"limit=-5":                            {1, 1},
		"limit=abc":                           {1, 1},
		"limit=5x":                            {1, 5},
		"limit=2.9":                           {1, 2},
		"limit=1000":                          {1, 10},
		"page=0&limit=3":                      {1, 3},
		"page=-1":                             {1, 1},
		"page=%201":                           {1, 1},
	} {
		p, q := mustPaginate(t, postsRepo, 3, query, paging.Settings{Limit: 1, MaxLimit: 10})
		if p.CurrentPage != want[0] || p.PerPage != want[1] || q.limit != want[1] {
			t.Errorf("%s: page %d perPage %d limit %d, want %v", query, p.CurrentPage, p.PerPage, q.limit, want)
		}
	}
	if p, _ := mustPaginate(t, postsRepo, 3, "limit=5", paging.Settings{}); p.Limit != 5 {
		t.Errorf("a limit other than the default is a paging param: %+v", p)
	}
	if p, _ := mustPaginate(t, postsRepo, 3, "limit=5", paging.Settings{AllowedParameters: []string{"page"}}); p.PerPage != 20 {
		t.Errorf("a parameter that is not allowed is ignored: %+v", p)
	}
}

// A page after the last is an error that answers 404 and carries the
// requested page; an absurdly large page number neither overflows nor
// reads anything (PaginatorTestTrait::testOutOfRangePageNumberGetsClamped,
// testOutOfVeryBigPageNumberGetsClamped).
func TestPageOutOfBounds(t *testing.T) {
	_, _, err := paginate(t, postsRepo, 3, "page=3000", paging.Settings{})
	var oob *paging.PageOutOfBoundsError
	if !errors.As(err, &oob) || oob.RequestedPage != 3000 || oob.Error() != "page number `3000` could not be found" || oob.StatusCode() != 404 {
		t.Fatalf("err = %v", err)
	}
	if oob.Params.CurrentPage != 1 || oob.Params.PageCount != 1 {
		t.Errorf("params = %+v", oob.Params)
	}
	_, q, err := paginate(t, postsRepo, 3, "page=3000000000000000000", paging.Settings{})
	if !errors.As(err, &oob) || q.offset <= 0 {
		t.Errorf("very big page: %v, offset %d", err, q.offset)
	}
	_, q, err = paginate(t, postsRepo, 3, "page=99999999999999999999999", paging.Settings{})
	if !errors.As(err, &oob) || oob.RequestedPage != math.MaxInt || q.offset != math.MaxInt {
		t.Errorf("page beyond int: %v, offset %d", err, q.offset)
	}
	// An empty table has one, empty, page.
	p, _ := mustPaginate(t, postsRepo, 0, "", paging.Settings{})
	if p.PageCount != 1 || p.CurrentPage != 1 || p.Start != 0 || p.End != 0 || p.HasNextPage {
		t.Errorf("empty = %+v", p)
	}
}

// The second of three pages knows both its neighbours and numbers its
// items from 21.
func TestMiddlePageParams(t *testing.T) {
	p, q := mustPaginate(t, postsRepo, 45, "page=2", paging.Settings{})
	if q.offset != 20 || q.limit != 20 || p.Start != 21 || p.End != 40 || p.PageCount != 3 || !p.HasPrevPage || !p.HasNextPage {
		t.Errorf("params = %+v, offset %d", p, q.offset)
	}
	p, _ = mustPaginate(t, postsRepo, 45, "page=3", paging.Settings{})
	if p.Count != 5 || p.Start != 41 || p.End != 45 || p.HasNextPage {
		t.Errorf("last page = %+v", p)
	}
}

// Ports: Datasource/Paging/PaginatedResultSetTest::testItems, Datasource/Paging/PaginatedResultSetTest::testJsonEncode
// The result set hands out its items, and encodes to JSON as the items
// alone, so a JSON view of a paginated list is the list.
func TestPaginatedResultSet(t *testing.T) {
	r := paging.NewPaginatedResultSet([]string{"a", "b"}, paging.Params{TotalCount: 2, PerPage: 20, PageCount: 1, CurrentPage: 1})
	if !slices.Equal(r.Items(), []string{"a", "b"}) || r.Count() != 2 || r.TotalCount() != 2 || r.PerPage() != 20 || r.PageCount() != 1 || r.CurrentPage() != 1 || r.HasPrevPage() || r.HasNextPage() {
		t.Errorf("result set = %+v", r)
	}
	b, err := json.Marshal(r)
	if err != nil || string(b) != `["a","b"]` {
		t.Errorf("json = %s, %v", b, err)
	}
	b, _ = json.Marshal(paging.NewPaginatedResultSet[string](nil, paging.Params{}))
	if string(b) != "[]" {
		t.Errorf("empty json = %s", b)
	}
}
