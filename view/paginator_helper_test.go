package view_test

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/view"
)

// articlesPage is PaginatorHelperTest's paginated result: page 1 of 7,
// 62 articles.
func articlesPage(change func(*paging.Params)) *paging.PaginatedResultSet[string] {
	p := paging.Params{Alias: "Articles", CurrentPage: 1, Count: 9, TotalCount: 62, HasNextPage: true, PageCount: 7}
	if change != nil {
		change(&p)
	}
	return paging.NewPaginatedResultSet[string](nil, p)
}

// paginatorFor returns the paginator helper of a view rendering for
// target with the paginated result as the view variable "articles".
func paginatorFor(target string, result paging.Paginated) *view.PaginatorHelper {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, target, nil))
	return view.NewBuilder().SetVar("articles", result).Build(nil, req).Paginator()
}

// Ports: View/Helper/PaginatorHelperTest::testHasPrevious, View/Helper/PaginatorHelperTest::testHasNext, View/Helper/PaginatorHelperTest::testCurrent, View/Helper/PaginatorHelperTest::testTotal, View/Helper/PaginatorHelperTest::testHasPage
// The helper answers from the paging parameters of the view's paginated
// variable, which templates use to decide what navigation to show.
func TestPaginatorState(t *testing.T) {
	h := paginatorFor("/", articlesPage(nil))
	if prev, err := h.HasPrev(); prev || err != nil {
		t.Errorf("HasPrev = %v, %v", prev, err)
	}
	if next, err := h.HasNext(); !next || err != nil {
		t.Errorf("HasNext = %v, %v", next, err)
	}
	h.SetPaginated(articlesPage(func(p *paging.Params) { p.HasPrevPage, p.HasNextPage = true, false }))
	if prev, _ := h.HasPrev(); !prev {
		t.Errorf("HasPrev after SetPaginated = false")
	}
	if next, _ := h.HasNext(); next {
		t.Errorf("HasNext after SetPaginated = true")
	}
	params, _ := h.Params()
	if cur, err := h.Current(); cur != params.CurrentPage || err != nil {
		t.Errorf("Current = %d, %v", cur, err)
	}
	if total, err := h.Total(); total != params.PageCount || err != nil {
		t.Errorf("Total = %d, %v", total, err)
	}
	if has, _ := h.HasPage(15); has {
		t.Errorf("HasPage(15) = true")
	}
	if has, _ := h.HasPage(2); !has {
		t.Errorf("HasPage(2) = false")
	}
}

// Without a paginated variable (or with two, which a Go map cannot
// order) the helper says what is missing instead of guessing.
func TestPaginatorWithoutResult(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	h := view.NewBuilder().SetVar("title", "x").Build(nil, req).Paginator()
	if _, err := h.Sort("title"); !errors.Is(err, view.ErrNoPaginated) {
		t.Errorf("no result: %v", err)
	}
	h = view.NewBuilder().SetVar("a", articlesPage(nil)).SetVar("b", articlesPage(nil)).Build(nil, req).Paginator()
	if _, err := h.Next("Next"); !errors.Is(err, view.ErrNoPaginated) {
		t.Errorf("two results: %v", err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testNextDisabled
// On the last page Next writes the disabled item with the escaped title,
// or the disabledTitle, or nothing at all when disabledTitle is false.
func TestPaginatorNextDisabled(t *testing.T) {
	h := paginatorFor("/", articlesPage(func(p *paging.Params) {
		*p = paging.Params{CurrentPage: 5, Count: 3, TotalCount: 13, HasPrevPage: true, PageCount: 5}
	}))
	for _, tc := range []struct {
		opts []any
		want template.HTML
	}{
		{nil, `<li class="next disabled"><a>Next &gt;&gt;</a></li>`},
		{[]any{"disabledTitle", "Next"}, `<li class="next disabled"><a>Next</a></li>`},
		{[]any{"disabledTitle", false}, ``},
	} {
		got, err := h.Next("Next >>", tc.opts...)
		if err != nil || got != tc.want {
			t.Errorf("Next(%v) = %q, %v; want %q", tc.opts, got, err, tc.want)
		}
	}
}

// Prev and Next link to the neighbouring pages of the request's path,
// keeping its other query parameters and the sort in effect; page 1 is
// written without a page parameter (PaginatorHelperTest::testPrev).
func TestPaginatorPrevNextLinks(t *testing.T) {
	h := paginatorFor("/", articlesPage(nil))
	if got, _ := h.Prev("<< Previous"); got != `<li class="prev disabled"><a>&lt;&lt; Previous</a></li>` {
		t.Errorf("Prev on page 1 = %s", got)
	}
	h.SetPaginated(articlesPage(func(p *paging.Params) { p.CurrentPage, p.HasPrevPage = 2, true }))
	if got, _ := h.Prev("<< Previous"); got != `<li class="prev"><a rel="prev" href="/">&lt;&lt; Previous</a></li>` {
		t.Errorf("Prev on page 2 = %s", got)
	}
	h = paginatorFor("/articles?q=go+web&page=3&sort=title", articlesPage(func(p *paging.Params) {
		p.CurrentPage, p.Sort, p.Direction, p.Limit = 3, "Articles.title", "desc", 5
	}))
	want := `<li class="next"><a rel="next" href="/articles?q=go+web&amp;page=4&amp;limit=5&amp;sort=Articles.title&amp;direction=desc">next</a></li>`
	if got, err := h.Next("next"); err != nil || got != template.HTML(want) {
		t.Errorf("Next = %s, %v\nwant  %s", got, err, want)
	}
}

// The default sort is left out of page links, so the first page of the
// default order has one URL (PaginatorHelperTest::testDefaultSortRemovedFromUrl).
func TestPaginatorDefaultSortRemovedFromURL(t *testing.T) {
	h := paginatorFor("/articles", articlesPage(func(p *paging.Params) {
		p.Sort, p.Direction, p.SortDefault, p.DirectionDefault = "Articles.created", "desc", "Articles.created", "DESC"
	}))
	if got, _ := h.Next("Next"); got != `<li class="next"><a rel="next" href="/articles?page=2">Next</a></li>` {
		t.Errorf("Next = %s", got)
	}
}

// Sort links sort ascending by a field, reverse the direction of the
// field in effect (marking the link with its current direction), go back
// to page 1 and humanize the key for the default title
// (PaginatorHelperTest::testSortLinks without the url option, which
// needs reverse routing).
func TestPaginatorSortLinks(t *testing.T) {
	h := paginatorFor("/accounts/?page=4", articlesPage(func(p *paging.Params) {
		p.CurrentPage, p.Sort, p.Direction = 4, "date", "asc"
	}))
	for _, tc := range []struct {
		key  string
		opts []any
		want string
	}{
		{"title", nil, `<a href="/accounts/?sort=title&amp;direction=asc">Title</a>`},
		{"date", nil, `<a class="asc" href="/accounts/?sort=date&amp;direction=desc">Date</a>`},
		{"title", []any{"title", "TestTitle"}, `<a href="/accounts/?sort=title&amp;direction=asc">TestTitle</a>`},
		{"author_id", nil, `<a href="/accounts/?sort=author_id&amp;direction=asc">Author</a>`},
		{"Articles.title", nil, `<a href="/accounts/?sort=Articles.title&amp;direction=asc">Articles Title</a>`},
		{"title", []any{"direction", "DESC"}, `<a href="/accounts/?sort=title&amp;direction=desc">Title</a>`},
		{"date", []any{"direction", "desc", "lock", true}, `<a class="desc locked" href="/accounts/?sort=date&amp;direction=desc">Date</a>`},
		{"title", []any{"title", "<b>T</b>"}, `<a href="/accounts/?sort=title&amp;direction=asc">&lt;b&gt;T&lt;/b&gt;</a>`},
		{"title", []any{"title", "<b>T</b>", "escape", false}, `<a href="/accounts/?sort=title&amp;direction=asc"><b>T</b></a>`},
	} {
		got, err := h.Sort(tc.key, tc.opts...)
		if err != nil || string(got) != tc.want {
			t.Errorf("Sort(%q, %v) = %s, %v\nwant  %s", tc.key, tc.opts, got, err, tc.want)
		}
	}
	h.SetPaginated(articlesPage(func(p *paging.Params) { p.Sort, p.Direction = "Articles.title", "desc" }))
	if got, _ := h.Sort("title"); got != `<a class="desc" href="/accounts/?sort=title&amp;direction=asc">Title</a>` {
		t.Errorf("descending: %s", got)
	}
	if _, err := h.Sort("title", "title"); err == nil {
		t.Errorf("an odd option list should fail")
	}
	if _, err := h.Sort("title", "bogus", 1); err == nil {
		t.Errorf("an unknown option should fail")
	}
}

// A template reaches the helper as `paginator` and ranges over the items
// of the paginated variable.
func TestPaginatorInTemplate(t *testing.T) {
	set := view.NewTemplates(fstest.MapFS{
		"Articles/index.html": {Data: []byte(`{{(paginator).Sort "title"}}|{{range .articles.Items}}{{.}},{{end}}|{{(paginator).Next "next"}}`)},
	}, false)
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles", nil))
	result := paging.NewPaginatedResultSet([]string{"a", "b"}, paging.Params{Alias: "Articles", CurrentPage: 1, PageCount: 2, HasNextPage: true})
	v := view.NewBuilder().SetTemplatePath("Articles").SetTemplate("index").DisableAutoLayout().SetVar("articles", result).Build(set, req)
	got, err := v.Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := `<a href="/articles?sort=title&amp;direction=asc">Title</a>|a,b,|<li class="next"><a rel="next" href="/articles?page=2">next</a></li>`
	if strings.TrimSpace(got) != want {
		t.Errorf("render = %s\nwant     %s", got, want)
	}
}

// A scoped paginated result writes its links' paging parameters under
// the scope, keeps the request's other parameters under the scope after
// them and drops the scoped paging parameters the request had, so two
// lists on one page page independently (PaginatorHelperTest's
// testGenerateUrlMultiplePagination and
// testGenerateUrlMultiplePaginationQueryStringData through the link
// methods; gocake has no generateUrl).
func TestPaginatorScopedLinks(t *testing.T) {
	scoped := func(p *paging.Params) { p.Alias, p.Scope, p.CurrentPage, p.HasPrevPage = "Article", "article", 3, true }
	h := paginatorFor("/Posts/index", articlesPage(scoped))
	for _, tc := range []struct {
		name string
		got  func() (template.HTML, error)
		want string
	}{
		{"sort", func() (template.HTML, error) { return h.Sort("name") }, `<a href="/Posts/index?article%5Bsort%5D=name&amp;article%5Bdirection%5D=asc">Name</a>`},
		{"next", func() (template.HTML, error) { return h.Next("next") }, `<li class="next"><a rel="next" href="/Posts/index?article%5Bpage%5D=4">next</a></li>`},
		{"prev", func() (template.HTML, error) { return h.Prev("prev") }, `<li class="prev"><a rel="prev" href="/Posts/index?article%5Bpage%5D=2">prev</a></li>`},
	} {
		if got, err := tc.got(); err != nil || got != template.HTML(tc.want) {
			t.Errorf("%s = %s, %v\nwant %s", tc.name, got, err, tc.want)
		}
	}
	h = paginatorFor("/Posts/index?q=go&article%5Bpuppy%5D=no&article%5Bpage%5D=3&page=7", articlesPage(scoped))
	want := `<li class="next"><a rel="next" href="/Posts/index?q=go&amp;page=7&amp;article%5Bpage%5D=4&amp;article%5Bpuppy%5D=no">next</a></li>`
	if got, err := h.Next("next"); err != nil || got != template.HTML(want) {
		t.Errorf("Next = %s, %v\nwant %s", got, err, want)
	}
}
