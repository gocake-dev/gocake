package paginatortest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

type stubPaginated struct {
	params paging.Params
}

func (s stubPaginated) PagingParams() paging.Params { return s.params }

func newPaginator(target string, p paging.Params, routes *routing.RouteCollection, reqParams map[string]any) (*view.View, *view.PaginatorHelper) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, target, nil))
	if routes != nil {
		req = req.WithAttribute("routes", routes)
	}
	if reqParams != nil {
		req = req.WithAttribute("params", reqParams)
	}
	v := view.NewBuilder().Build(nil, req)
	ph := v.Paginator()
	ph.SetPaginated(stubPaginated{params: p})
	return v, ph
}

func testRoutes() *routing.RouteCollection {
	rc := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(rc, "/", nil)
	b.Prefix("Admin", nil, func(ab *routing.RouteBuilder) {
		ab.Connect("/{controller}/{action}/*", nil, routing.RouteOptions{})
	})
	b.Connect("/posts/page/{page}", map[string]string{"controller": "Posts", "action": "index"}, routing.RouteOptions{})
	b.Connect("/{controller}/{action}/*", nil, routing.RouteOptions{})
	return rc
}

// Ports: View/Helper/PaginatorHelperTest::testParam, View/Helper/PaginatorHelperTest::testParams, View/Helper/PaginatorHelperTest::testCounter, View/Helper/PaginatorHelperTest::testCounterBigNumbers, View/Helper/PaginatorHelperTest::testMeta, View/Helper/PaginatorHelperTest::testMethodsWhenThereIsNoPageCount
func TestPaginatorParamCounterMetaAndNoPageCount(t *testing.T) {
	p := paging.Params{
		Alias:       "Articles",
		CurrentPage: 2,
		PageCount:   5,
		PerPage:     10,
		Count:       10,
		TotalCount:  50,
		Start:       11,
		End:         20,
		HasPrevPage: true,
		HasNextPage: true,
		Limit:       10,
		MaxLimit:    100,
	}
	v, ph := newPaginator("/articles?page=2", p, nil, nil)

	// Params / Param
	gotP, err := ph.Params()
	if err != nil || gotP.CurrentPage != 2 || gotP.PageCount != 5 {
		t.Fatalf("Params = %+v, %v", gotP, err)
	}
	if cur, err := ph.Param("currentPage"); err != nil || cur != 2 {
		t.Fatalf("Param(currentPage) = %v, %v", cur, err)
	}
	if miss, err := ph.Param("nonExistent"); err != nil || miss != nil {
		t.Fatalf("Param(missing) = %v, %v", miss, err)
	}

	// Counter default ("pages"), "range", and custom.
	if c, err := ph.Counter(); err != nil || c != "2 of 5" {
		t.Fatalf("Counter() = %q, %v", c, err)
	}
	if c, err := ph.Counter("range"); err != nil || c != "11 - 20 of 50" {
		t.Fatalf("Counter(range) = %q, %v", c, err)
	}
	if c, err := ph.Counter("Page {{page}} of {{pages}} ({{model}})"); err != nil || c != "Page 2 of 5 (articles)" {
		t.Fatalf("Counter(custom) = %q, %v", c, err)
	}

	// Big numbers formatting.
	_, phBig := newPaginator("/articles", paging.Params{
		CurrentPage: 1000, PageCount: 10000, Count: 1000, TotalCount: 10000000, Start: 999001, End: 1000000,
	}, nil, nil)
	if c, err := phBig.Counter("range"); err != nil || !strings.Contains(c, "999,001") || !strings.Contains(c, "10,000,000") {
		t.Fatalf("CounterBigNumbers = %q, %v", c, err)
	}

	// Meta prev/next/first/last & block.
	metaHTML, err := ph.Meta(map[string]any{"first": true, "last": true})
	if err != nil {
		t.Fatal(err)
	}
	ms := string(metaHTML)
	if !strings.Contains(ms, `rel="prev"`) || !strings.Contains(ms, `rel="next"`) || !strings.Contains(ms, `rel="first"`) || !strings.Contains(ms, `rel="last"`) {
		t.Fatalf("Meta = %q", ms)
	}
	if ret, err := ph.Meta(map[string]any{"block": true}); err != nil || ret != "" || !strings.Contains(v.Fetch("meta"), `rel="next"`) {
		t.Fatalf("Meta block = %q / %q, %v", ret, v.Fetch("meta"), err)
	}

	// No pageCount (PageCount == 0).
	_, phNoPC := newPaginator("/articles", paging.Params{CurrentPage: 1, PageCount: 0, HasPrevPage: false, HasNextPage: true}, nil, nil)
	if nums, err := phNoPC.Numbers(); err != nil || nums != "" {
		t.Fatalf("Numbers no pageCount = %q, %v", nums, err)
	}
	if nxt, err := phNoPC.Next("Next"); err != nil || !strings.Contains(string(nxt), "page=2") {
		t.Fatalf("Next no pageCount = %q, %v", nxt, err)
	}
	if c, err := phNoPC.Counter(); err != nil || c != "1 of 1" {
		t.Fatalf("Counter no pageCount = %q, %v", c, err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testDefaultSortAndNoSort, View/Helper/PaginatorHelperTest::testDefaultSortRemovedFromUrl, View/Helper/PaginatorHelperTest::testDefaultSortRemovedFromUrlWithAliases, View/Helper/PaginatorHelperTest::testSortLinks, View/Helper/PaginatorHelperTest::testSortLinksUsingDirectionOption, View/Helper/PaginatorHelperTest::testSortLinksUsingDotNotation
func TestPaginatorSortCore(t *testing.T) {
	// Default sort removed from URL when matching default.
	_, phDef := newPaginator("/posts", paging.Params{
		Alias: "Posts", CurrentPage: 1, PageCount: 3,
		Sort: "Posts.id", Direction: "asc",
		SortDefault: "Posts.id", DirectionDefault: "asc",
	}, nil, nil)
	if u, err := phDef.GenerateURL(map[string]any{"sort": "id", "direction": "asc", "page": 2}, nil); err != nil || strings.Contains(u, "sort=") {
		t.Fatalf("default sort should be omitted: %q, %v", u, err)
	}
	// With alias explicitly in sort.
	if u, err := phDef.GenerateURL(map[string]any{"sort": "Posts.id", "direction": "asc", "page": 2}, nil); err != nil || strings.Contains(u, "sort=") {
		t.Fatalf("aliased default sort should be omitted: %q, %v", u, err)
	}
	// Default sort & no sort: toggling current default sort switches to desc.
	lnk, err := phDef.Sort("id")
	if err != nil || !strings.Contains(string(lnk), `class="asc"`) || !strings.Contains(string(lnk), "direction=desc") {
		t.Fatalf("Sort current default = %q, %v", lnk, err)
	}

	// Unsorted field with direction option.
	lnk2, err := phDef.Sort("title", "direction", "desc")
	if err != nil || !strings.Contains(string(lnk2), "sort=title") || !strings.Contains(string(lnk2), "direction=desc") {
		t.Fatalf("Sort direction option = %q, %v", lnk2, err)
	}

	// Dot notation sort.
	_, phDot := newPaginator("/posts", paging.Params{
		Alias: "Posts", CurrentPage: 1, PageCount: 2, Sort: "Authors.name", Direction: "asc",
	}, nil, nil)
	dotLnk, err := phDot.Sort("Authors.name")
	if err != nil || !strings.Contains(string(dotLnk), `class="asc"`) || !strings.Contains(string(dotLnk), "sort=Authors.name") {
		t.Fatalf("Sort dot notation = %q, %v", dotLnk, err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testSortLinksCombinedFormat, View/Helper/PaginatorHelperTest::testSortLinksCombinedFormatResetsDirection, View/Helper/PaginatorHelperTest::testSortLinksMultiplePagination, View/Helper/PaginatorHelperTest::testSortLinksWithLockOption, View/Helper/PaginatorHelperTest::testSortEscape, View/Helper/PaginatorHelperTest::testSortLinkWithVirtualField
func TestPaginatorSortAdvanced(t *testing.T) {
	// Combined format & resets direction.
	_, phComb := newPaginator("/posts?direction=desc", paging.Params{
		Alias: "Posts", CurrentPage: 2, PageCount: 5, Sort: "Posts.title", Direction: "asc",
	}, nil, nil)
	phComb.Options(map[string]any{"sortFormat": "combined"})
	lnk, err := phComb.Sort("title")
	if err != nil || !strings.Contains(string(lnk), "sort=title-desc") || strings.Contains(string(lnk), "direction=") {
		t.Fatalf("Sort combined = %q, %v", lnk, err)
	}

	// Multiple pagination scopes.
	_, phMulti := newPaginator("/posts?comments[page]=3", paging.Params{
		Alias: "Articles", Scope: "articles", CurrentPage: 1, PageCount: 3,
	}, nil, nil)
	mlnk, err := phMulti.Sort("title")
	if err != nil || !strings.Contains(string(mlnk), "articles%5Bsort%5D=title") || !strings.Contains(string(mlnk), "comments%5Bpage%5D=3") {
		t.Fatalf("Sort multi scope = %q, %v", mlnk, err)
	}

	// Lock option.
	_, phLock := newPaginator("/posts", paging.Params{
		Alias: "Posts", CurrentPage: 1, PageCount: 2, Sort: "Posts.title", Direction: "desc",
	}, nil, nil)
	llnk, err := phLock.Sort("title", "direction", "desc", "lock", true)
	if err != nil || !strings.Contains(string(llnk), `class="desc locked"`) || !strings.Contains(string(llnk), "direction=desc") {
		t.Fatalf("Sort locked = %q, %v", llnk, err)
	}

	// Escape true/false + map title.
	escLnk, err := phLock.Sort("body", "title", "<b>Body</b>")
	if err != nil || !strings.Contains(string(escLnk), "&lt;b&gt;Body&lt;/b&gt;") {
		t.Fatalf("Sort escape = %q, %v", escLnk, err)
	}
	rawLnk, err := phLock.Sort("body", "title", "<b>Body</b>", "escape", false)
	if err != nil || !strings.Contains(string(rawLnk), "<b>Body</b>") {
		t.Fatalf("Sort escape=false = %q, %v", rawLnk, err)
	}

	// Virtual field name humanized cleanly.
	virtLnk, err := phLock.Sort("full_name")
	if err != nil || !strings.Contains(string(virtLnk), ">Full Name<") {
		t.Fatalf("Sort virtual = %q, %v", virtLnk, err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testSortAdminLinks, View/Helper/PaginatorHelperTest::testFirstFullBaseUrl, View/Helper/PaginatorHelperTest::testGenerateUrlMultiplePagination, View/Helper/PaginatorHelperTest::testGenerateUrlMultiplePaginationQueryStringData, View/Helper/PaginatorHelperTest::testGenerateUrlWithPrefixes, View/Helper/PaginatorHelperTest::testGenerateUrlWithPrefixesLeavePrefix
func TestPaginatorUrlsPrefixesAndFirstFullBase(t *testing.T) {
	rc := testRoutes()

	// Admin sort links with prefix.
	_, phAdmin := newPaginator("/admin/posts/index", paging.Params{
		Alias: "Posts", CurrentPage: 1, PageCount: 3,
	}, rc, map[string]any{"prefix": "Admin", "controller": "Posts", "action": "index"})
	adminSort, err := phAdmin.Sort("title", "url", map[string]any{"controller": "Posts", "action": "index"})
	if err != nil || !strings.Contains(string(adminSort), "/admin/Posts/index") {
		t.Fatalf("Sort admin = %q, %v", adminSort, err)
	}

	// GenerateUrl leaving prefix vs dropping prefix.
	uKeep, err := phAdmin.GenerateURL(map[string]any{"page": 2}, map[string]any{"controller": "Posts", "action": "index"})
	if err != nil || !strings.HasPrefix(uKeep, "/admin/Posts/index") {
		t.Fatalf("GenerateURL keep prefix = %q, %v", uKeep, err)
	}
	uDrop, err := phAdmin.GenerateURL(map[string]any{"page": 2}, map[string]any{"prefix": false, "controller": "Posts", "action": "index"})
	if err != nil || strings.HasPrefix(uDrop, "/admin/") || !strings.Contains(uDrop, "/Posts/index") {
		t.Fatalf("GenerateURL drop prefix = %q, %v", uDrop, err)
	}

	// First fullBase URL.
	savedBase := routing.FullBaseURL()
	_ = routing.SetFullBaseURL("http://example.com")
	t.Cleanup(func() { _ = routing.SetFullBaseURL(savedBase) })
	_, phFirst := newPaginator("/posts?page=4", paging.Params{CurrentPage: 4, PageCount: 5, HasPrevPage: true}, nil, nil)
	fLnk, err := phFirst.First("First", "url", map[string]any{"fullBase": true})
	if err != nil || !strings.Contains(string(fLnk), "http://example.com/posts") {
		t.Fatalf("First fullBase = %q, %v", fLnk, err)
	}

	// Multiple pagination + query string data.
	_, phMulti := newPaginator("/posts?search=go&comments[page]=2", paging.Params{
		Alias: "Articles", Scope: "articles", CurrentPage: 1, PageCount: 4,
	}, nil, nil)
	uMulti, err := phMulti.GenerateURL(map[string]any{"page": 3}, nil, map[string]any{"escape": false})
	if err != nil || !strings.Contains(uMulti, "search=go") || !strings.Contains(uMulti, "comments%5Bpage%5D=2") || !strings.Contains(uMulti, "articles%5Bpage%5D=3") {
		t.Fatalf("GenerateURL multi = %q, %v", uMulti, err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testPrev, View/Helper/PaginatorHelperTest::testPrevWithOptions, View/Helper/PaginatorHelperTest::testNext, View/Helper/PaginatorHelperTest::testNextLinkUsingDotNotation, View/Helper/PaginatorHelperTest::testUrlGeneration, View/Helper/PaginatorHelperTest::testUrlGenerationResetsToPage1
func TestPaginatorPrevNextAndUrlGeneration(t *testing.T) {
	// Prev disabled on page 1.
	_, ph1 := newPaginator("/posts", paging.Params{CurrentPage: 1, PageCount: 3, HasPrevPage: false, HasNextPage: true}, nil, nil)
	prevDis, err := ph1.Prev("Prev", "disabledTitle", "No Prev")
	if err != nil || !strings.Contains(string(prevDis), "disabled") || !strings.Contains(string(prevDis), "No Prev") {
		t.Fatalf("Prev disabled = %q, %v", prevDis, err)
	}
	prevHide, err := ph1.Prev("Prev", "disabledTitle", false)
	if err != nil || prevHide != "" {
		t.Fatalf("Prev disabledTitle=false = %q, %v", prevHide, err)
	}

	// Prev with custom templates option on page 2.
	_, ph2 := newPaginator("/posts?page=2", paging.Params{CurrentPage: 2, PageCount: 3, HasPrevPage: true, HasNextPage: true}, nil, nil)
	prevOpt, err := ph2.Prev("Back", "templates", map[string]string{"prevActive": `<a class="p" href="{{url}}">{{text}}</a>`})
	if err != nil || string(prevOpt) != `<a class="p" href="/posts">Back</a>` {
		t.Fatalf("Prev custom templates = %q, %v", prevOpt, err)
	}

	// Next active & dot-notation sort preserved.
	_, phNext := newPaginator("/posts?page=2&sort=Authors.name&direction=asc", paging.Params{
		Alias: "Posts", CurrentPage: 2, PageCount: 3, HasNextPage: true, Sort: "Authors.name", Direction: "asc",
	}, nil, nil)
	nextLnk, err := phNext.Next("Next")
	if err != nil || !strings.Contains(string(nextLnk), "page=3") || !strings.Contains(string(nextLnk), "sort=Authors.name") {
		t.Fatalf("Next dot notation = %q, %v", nextLnk, err)
	}

	// URL generation & reset to page 1 omits page=1.
	u2, err := phNext.GenerateURL(map[string]any{"page": 2}, nil, map[string]any{"escape": false})
	if err != nil || !strings.Contains(u2, "page=2") {
		t.Fatalf("GenerateURL page=2 = %q, %v", u2, err)
	}
	u1, err := phNext.GenerateURL(map[string]any{"page": 1}, nil, map[string]any{"escape": false})
	if err != nil || strings.Contains(u1, "page=1") {
		t.Fatalf("GenerateURL page=1 should omit page: %q, %v", u1, err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testNumbersModulusMulti, View/Helper/PaginatorHelperTest::testNumbersMulti, View/Helper/PaginatorHelperTest::testNumbersRouting, View/Helper/PaginatorHelperTest::testNumbersWithUrlOptions, View/Helper/PaginatorHelperTest::testPaginationWithPassedParams, View/Helper/PaginatorHelperTest::testPassedArgsMergingWithUrlOptions
func TestPaginatorNumbersRoutingAndPassedArgs(t *testing.T) {
	rc := testRoutes()

	// Numbers with scope (multi).
	_, phMulti := newPaginator("/posts", paging.Params{
		Alias: "Articles", Scope: "art", CurrentPage: 5, PageCount: 15,
	}, nil, nil)
	nm, err := phMulti.Numbers("modulus", 4)
	if err != nil || !strings.Contains(string(nm), "art%5Bpage%5D=3") || !strings.Contains(string(nm), "art%5Bpage%5D=7") {
		t.Fatalf("NumbersModulusMulti = %q, %v", nm, err)
	}
	_, phMultiAll := newPaginator("/posts", paging.Params{
		Alias: "Articles", Scope: "art", CurrentPage: 2, PageCount: 4,
	}, nil, nil)
	nAll, err := phMultiAll.Numbers()
	if err != nil || !strings.Contains(string(nAll), "art%5Bpage%5D=4") {
		t.Fatalf("NumbersMulti = %q, %v", nAll, err)
	}

	// Numbers routing with url options & passed params.
	_, phRoute := newPaginator("/posts/index/cat1", paging.Params{
		Alias: "Posts", CurrentPage: 1, PageCount: 3,
	}, rc, map[string]any{"controller": "Posts", "action": "index", "pass": []string{"cat1"}})
	phRoute.Options(map[string]any{"url": map[string]any{"controller": "Posts", "action": "index"}})

	nr, err := phRoute.Numbers("url", map[string]any{"pass": []string{"cat2"}, "?": map[string]any{"tag": "go"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(nr), "/Posts/index/cat1/cat2") || !strings.Contains(string(nr), "tag=go") || !strings.Contains(string(nr), "page=2") {
		t.Fatalf("Numbers routing + passed args = %q", nr)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testRoutePlaceholder, View/Helper/PaginatorHelperTest::testLimitControl, View/Helper/PaginatorHelperTest::testLimitControlExcludesPaginationParams, View/Helper/PaginatorHelperTest::testLimitControlPreservesQueryStringsOnPageOne, View/Helper/PaginatorHelperTest::testLimitControlQuery, View/Helper/PaginatorHelperTest::testLimitControlUrlWithQuery
func TestPaginatorRoutePlaceholderAndLimitControlBasic(t *testing.T) {
	rc := testRoutes()

	// Route placeholder maps page into /posts/page/{page}.
	_, phPH := newPaginator("/posts/page/1", paging.Params{CurrentPage: 1, PageCount: 5}, rc, map[string]any{"controller": "Posts", "action": "index"})
	phPH.Options(map[string]any{"routePlaceholders": []string{"page"}})
	u, err := phPH.GenerateURL(map[string]any{"page": 3}, map[string]any{"controller": "Posts", "action": "index"})
	if err != nil || u != "/posts/page/3" {
		t.Fatalf("routePlaceholder URL = %q, %v", u, err)
	}

	// LimitControl basic.
	_, phL := newPaginator("/posts?page=2&sort=title&direction=asc&limit=20&search=cake", paging.Params{
		CurrentPage: 2, PageCount: 5, PerPage: 20, MaxLimit: 100,
	}, nil, nil)
	lc, err := phL.LimitControl(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := string(lc)
	if !strings.Contains(s, `method="get"`) || !strings.Contains(s, `name="limit"`) || !strings.Contains(s, `name="search" value="cake"`) {
		t.Fatalf("LimitControl = %q", s)
	}
	// Excludes sort/direction/limit hidden fields, includes page=1 since currentPage=2.
	if strings.Contains(s, `name="sort"`) || strings.Contains(s, `name="direction"`) || !strings.Contains(s, `name="page" value="1"`) {
		t.Fatalf("LimitControl pagination exclusion = %q", s)
	}

	// Preserves query strings on page 1 (and omits page=1 hidden field).
	_, phP1 := newPaginator("/posts?filter=active", paging.Params{CurrentPage: 1, PageCount: 3, PerPage: 20}, nil, nil)
	lc1, err := phP1.LimitControl(nil, nil)
	if err != nil || !strings.Contains(string(lc1), `name="filter" value="active"`) || strings.Contains(string(lc1), `name="page"`) {
		t.Fatalf("LimitControl page 1 = %q, %v", lc1, err)
	}

	// LimitControl with explicit URL containing query string.
	lcURL, err := phP1.LimitControl(nil, nil, map[string]any{"url": "/custom/list?q=hello"})
	if err != nil || !strings.Contains(string(lcURL), `action="/custom/list"`) || !strings.Contains(string(lcURL), `name="q" value="hello"`) {
		t.Fatalf("LimitControl url with query = %q, %v", lcURL, err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testLimitControlUrlWithQueryEscaping, View/Helper/PaginatorHelperTest::testLimitControlWithDeeplyNestedParams, View/Helper/PaginatorHelperTest::testLimitControlWithLowMaxLimit, View/Helper/PaginatorHelperTest::testLimitControlWithMaxLimit, View/Helper/PaginatorHelperTest::testLimitControlWithMaxLimitBelowAllDefaults, View/Helper/PaginatorHelperTest::testLimitControlWithPassedParams
func TestPaginatorLimitControlLimitsAndParams(t *testing.T) {
	// URL query escaping.
	_, ph := newPaginator("/posts", paging.Params{CurrentPage: 1, PageCount: 3, PerPage: 20}, nil, nil)
	lcEsc, err := ph.LimitControl(nil, nil, map[string]any{"url": `/posts?q=%22quoted%22`})
	if err != nil || !strings.Contains(string(lcEsc), `&#34;quoted&#34;`) {
		t.Fatalf("LimitControl query escaping = %q, %v", lcEsc, err)
	}

	// Deeply nested query params converted to bracket names.
	_, phDeep := newPaginator("/posts?filter[date][start]=2024-01-01", paging.Params{CurrentPage: 1, PageCount: 2, PerPage: 20}, nil, nil)
	lcDeep, err := phDeep.LimitControl(nil, nil)
	if err != nil || !strings.Contains(string(lcDeep), `name="filter[date][start]" value="2024-01-01"`) {
		t.Fatalf("LimitControl deep params = %q, %v", lcDeep, err)
	}

	// MaxLimit filtering: 50 keeps 20 and 50, drops 100.
	_, phMax := newPaginator("/posts", paging.Params{CurrentPage: 1, PageCount: 2, PerPage: 20, MaxLimit: 50}, nil, nil)
	lcMax, err := phMax.LimitControl(nil, nil)
	if err != nil || !strings.Contains(string(lcMax), `value="50"`) || strings.Contains(string(lcMax), `value="100"`) {
		t.Fatalf("LimitControl maxLimit=50 = %q, %v", lcMax, err)
	}

	// Low MaxLimit below all defaults (e.g. 10) falls back to single option 10.
	_, phLow := newPaginator("/posts", paging.Params{CurrentPage: 1, PageCount: 2, PerPage: 10, MaxLimit: 10}, nil, nil)
	lcLow, err := phLow.LimitControl(nil, nil)
	if err != nil || !strings.Contains(string(lcLow), `value="10"`) || strings.Contains(string(lcLow), `value="20"`) {
		t.Fatalf("LimitControl low maxLimit = %q, %v", lcLow, err)
	}

	// Passed params in path preserved as form action.
	_, phPass := newPaginator("/posts/index/cat1/sub2", paging.Params{CurrentPage: 1, PageCount: 2, PerPage: 20}, nil, nil)
	lcPass, err := phPass.LimitControl(nil, nil)
	if err != nil || !strings.Contains(string(lcPass), `action="/posts/index/cat1/sub2"`) {
		t.Fatalf("LimitControl passed params = %q, %v", lcPass, err)
	}
}

// Ports: View/Helper/PaginatorHelperTest::testLimitControlWithScope, View/Helper/PaginatorHelperTest::testLimitControlWithSteps, View/Helper/PaginatorHelperTest::testLimitControlWithStepsAndExplicitLimits, View/Helper/PaginatorHelperTest::testLimitControlWithStepsNoMaxLimit, View/Helper/PaginatorHelperTest::testLimitControlWithoutMaxLimit
func TestPaginatorLimitControlScopeAndSteps(t *testing.T) {
	// With scope.
	_, phScope := newPaginator("/posts?articles[page]=2&articles[limit]=50&other=1", paging.Params{
		Scope: "articles", CurrentPage: 2, PageCount: 4, PerPage: 20,
	}, nil, nil)
	lcScope, err := phScope.LimitControl(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := string(lcScope)
	if !strings.Contains(s, `name="articles[limit]"`) || !strings.Contains(s, `name="articles[page]" value="1"`) || !strings.Contains(s, `name="other" value="1"`) {
		t.Fatalf("LimitControl scope = %q", s)
	}

	// With steps + maxLimit.
	_, phSteps := newPaginator("/posts", paging.Params{CurrentPage: 1, PageCount: 2, PerPage: 25, MaxLimit: 75}, nil, nil)
	lcSteps, err := phSteps.LimitControl(nil, nil, map[string]any{"steps": 25})
	if err != nil || !strings.Contains(string(lcSteps), `value="25"`) || !strings.Contains(string(lcSteps), `value="75"`) || strings.Contains(string(lcSteps), `value="100"`) {
		t.Fatalf("LimitControl steps = %q, %v", lcSteps, err)
	}

	// Steps + explicit limits returns error.
	if _, err := phSteps.LimitControl([]view.Option{{Value: "10", Text: "10"}}, nil, map[string]any{"steps": 10}); err == nil {
		t.Fatal("expected error combining steps and explicit limits")
	}

	// Steps with no maxLimit defaults upper bound to 100.
	_, phNoMax := newPaginator("/posts", paging.Params{CurrentPage: 1, PageCount: 2, PerPage: 20}, nil, nil)
	lcStepsDef, err := phNoMax.LimitControl(nil, nil, map[string]any{"steps": 50})
	if err != nil || !strings.Contains(string(lcStepsDef), `value="50"`) || !strings.Contains(string(lcStepsDef), `value="100"`) {
		t.Fatalf("LimitControl steps no maxLimit = %q, %v", lcStepsDef, err)
	}

	// Without maxLimit shows default 20/50/100.
	lcNoMax, err := phNoMax.LimitControl(nil, nil)
	if err != nil || !strings.Contains(string(lcNoMax), `value="20"`) || !strings.Contains(string(lcNoMax), `value="50"`) || !strings.Contains(string(lcNoMax), `value="100"`) {
		t.Fatalf("LimitControl without maxLimit = %q, %v", lcNoMax, err)
	}
}
