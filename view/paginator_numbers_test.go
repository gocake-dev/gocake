package view_test

import (
	"fmt"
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

// htmlhelperTags is the test app's htmlhelper_tags template file as a
// template set (load(file) is a named set in gocake).
const htmlhelperTags = "test-htmlhelper-tags"

func init() {
	view.RegisterTemplateSet(htmlhelperTags, view.TemplateSet{Paginator: map[string]string{
		"number":  `<a href="{{url}}">{{text}}</a>`,
		"current": `<span class="active">{{text}}</span>`,
	}})
}

// pageOf returns a paginated result on page current of count pages, as
// setPaginatedResult without merging the defaults.
func pageOf(current, count int) *paging.PaginatedResultSet[string] {
	return paging.NewPaginatedResultSet[string](nil, paging.Params{
		CurrentPage: current, PageCount: count, HasPrevPage: current > 1, HasNextPage: current < count,
	})
}

// pageItems writes the default templates' items named by tokens: "…" an
// ellipsis, "*T" the current page T, "first:U=T" and "last:U=T" the
// first/last links, "U=T" a page link. currentURL says whether the
// current page's template carries its URL (testNumbersModulus sets one
// that does).
func pageItems(tokens string, currentURL bool) template.HTML {
	var b strings.Builder
	for tok := range strings.FieldsSeq(tokens) {
		switch {
		case tok == "…":
			b.WriteString(`<li class="ellipsis">&hellip;</li>`)
		case strings.HasPrefix(tok, "*"):
			text := tok[1:]
			href := ""
			if currentURL {
				href = "/?page=" + strings.ReplaceAll(text, ",", "")
				if href == "/?page=1" {
					href = "/"
				}
			}
			fmt.Fprintf(&b, `<li class="active"><a href="%s">%s</a></li>`, href, text)
		default:
			class, rest, ok := strings.Cut(tok, ":")
			if !ok || strings.HasPrefix(class, "/") {
				class, rest = "", tok
			}
			i := strings.LastIndex(rest, "=")
			u, text := rest[:i], rest[i+1:]
			if class != "" {
				class = ` class="` + class + `"`
			}
			fmt.Fprintf(&b, `<li%s><a href="%s">%s</a></li>`, class, u, text)
		}
	}
	return template.HTML(b.String())
}

// Numbers shows a window of modulus+1 pages around the current one, and
// first/last links or page counts with an ellipsis where pages are
// skipped: the numbered pager readers move through a long listing with.
//
// Ports: View/Helper/PaginatorHelperTest::testNumbers
func TestPaginatorNumbers(t *testing.T) {
	cases := []struct {
		current, count int
		opts           []any
		want           string
	}{
		{8, 15, nil, "/?page=4=4 /?page=5=5 /?page=6=6 /?page=7=7 *8 /?page=9=9 /?page=10=10 /?page=11=11 /?page=12=12"},
		{8, 15, []any{"first", "first", "last", "last"}, "first:/=first … /?page=4=4 /?page=5=5 /?page=6=6 /?page=7=7 *8 /?page=9=9 /?page=10=10 /?page=11=11 /?page=12=12 … last:/?page=15=last"},
		{8, 15, []any{"first", "2", "last", "8"}, "first:/=2 … /?page=4=4 /?page=5=5 /?page=6=6 /?page=7=7 *8 /?page=9=9 /?page=10=10 /?page=11=11 /?page=12=12 … last:/?page=15=8"},
		{8, 15, []any{"first", "8", "last", "8"}, "first:/=8 … /?page=4=4 /?page=5=5 /?page=6=6 /?page=7=7 *8 /?page=9=9 /?page=10=10 /?page=11=11 /?page=12=12 … last:/?page=15=8"},
		{1, 15, nil, "*1 /?page=2=2 /?page=3=3 /?page=4=4 /?page=5=5 /?page=6=6 /?page=7=7 /?page=8=8 /?page=9=9"},
		{14, 15, nil, "/?page=7=7 /?page=8=8 /?page=9=9 /?page=10=10 /?page=11=11 /?page=12=12 /?page=13=13 *14 /?page=15=15"},
		{2, 9, []any{"first", 1}, "/=1 *2 /?page=3=3 /?page=4=4 /?page=5=5 /?page=6=6 /?page=7=7 /?page=8=8 /?page=9=9"},
		{2, 9, []any{"last", 1}, "/=1 *2 /?page=3=3 /?page=4=4 /?page=5=5 /?page=6=6 /?page=7=7 /?page=8=8 /?page=9=9"},
		{15, 15, []any{"first", 1}, "/=1 … /?page=7=7 /?page=8=8 /?page=9=9 /?page=10=10 /?page=11=11 /?page=12=12 /?page=13=13 /?page=14=14 *15"},
		{10, 15, []any{"first", 1, "last", 1}, "/=1 … /?page=6=6 /?page=7=7 /?page=8=8 /?page=9=9 *10 /?page=11=11 /?page=12=12 /?page=13=13 /?page=14=14 /?page=15=15"},
		{6, 42, []any{"first", 1, "last", 1}, "/=1 /?page=2=2 /?page=3=3 /?page=4=4 /?page=5=5 *6 /?page=7=7 /?page=8=8 /?page=9=9 /?page=10=10 … /?page=42=42"},
		{37, 42, []any{"first", 1, "last", 1}, "/=1 … /?page=33=33 /?page=34=34 /?page=35=35 /?page=36=36 *37 /?page=38=38 /?page=39=39 /?page=40=40 /?page=41=41 /?page=42=42"},
	}
	for _, c := range cases {
		h := paginatorFor("/", pageOf(c.current, c.count))
		got, err := h.Numbers(c.opts...)
		if want := pageItems(c.want, false); err != nil || got != want {
			t.Errorf("page %d of %d, Numbers(%v) = %s, %v\nwant %s", c.current, c.count, c.opts, got, err, want)
		}
	}
}

// The modulus sizes the window; first/last page counts merge into it when
// they would leave a gap of one page, and numbers are grouped by
// thousands as NumberHelper::format writes them.
//
// Ports: View/Helper/PaginatorHelperTest::testNumbersModulus, View/Helper/PaginatorHelperTest::testModulusDisabled
func TestPaginatorNumbersModulus(t *testing.T) {
	cases := []struct {
		current, count int
		opts           []any
		want           string
	}{
		{1, 3, []any{"modulus", 10}, "*1 /?page=2=2 /?page=3=3"},
		{1, 3, []any{"modulus", 3}, "*1 /?page=2=2 /?page=3=3"},
		{4895, 4897, []any{"first", 2, "modulus", 2, "last", 2}, "/=1 /?page=2=2 … /?page=4894=4,894 *4,895 /?page=4896=4,896 /?page=4897=4,897"},
		{3, 4897, []any{"first", 2, "modulus", 2, "last", 2}, "/=1 /?page=2=2 *3 /?page=4=4 … /?page=4896=4,896 /?page=4897=4,897"},
		{3, 4897, []any{"first", 5, "modulus", 5, "last", 5}, "/=1 /?page=2=2 *3 /?page=4=4 /?page=5=5 /?page=6=6 … /?page=4893=4,893 /?page=4894=4,894 /?page=4895=4,895 /?page=4896=4,896 /?page=4897=4,897"},
		{4893, 4897, []any{"first", 5, "modulus", 4, "last", 5}, "/=1 /?page=2=2 /?page=3=3 /?page=4=4 /?page=5=5 … /?page=4891=4,891 /?page=4892=4,892 *4,893 /?page=4894=4,894 /?page=4895=4,895 /?page=4896=4,896 /?page=4897=4,897"},
		{58, 4897, []any{"first", 5, "modulus", 4, "last", 5}, "/=1 /?page=2=2 /?page=3=3 /?page=4=4 /?page=5=5 … /?page=56=56 /?page=57=57 *58 /?page=59=59 /?page=60=60 … /?page=4893=4,893 /?page=4894=4,894 /?page=4895=4,895 /?page=4896=4,896 /?page=4897=4,897"},
		{5, 4897, []any{"first", 5, "modulus", 4, "last", 5}, "/=1 /?page=2=2 /?page=3=3 /?page=4=4 *5 /?page=6=6 /?page=7=7 … /?page=4893=4,893 /?page=4894=4,894 /?page=4895=4,895 /?page=4896=4,896 /?page=4897=4,897"},
		{3, 4897, []any{"first", 2, "modulus", 0, "last", 2}, "/=1 /?page=2=2 *3 … /?page=4896=4,896 /?page=4897=4,897"},
	}
	for _, c := range cases {
		h := paginatorFor("/", pageOf(c.current, c.count)).
			SetTemplates(map[string]string{"current": `<li class="active"><a href="{{url}}">{{text}}</a></li>`})
		got, err := h.Numbers(c.opts...)
		if want := pageItems(c.want, true); err != nil || got != want {
			t.Errorf("page %d of %d, Numbers(%v) = %s, %v\nwant %s", c.current, c.count, c.opts, got, err, want)
		}
	}
	// modulus false lists every page, with the default current template.
	got, err := paginatorFor("/", pageOf(4, 6)).Numbers("modulus", false)
	if want := pageItems("/=1 /?page=2=2 /?page=3=3 *4 /?page=5=5 /?page=6=6", false); err != nil || got != want {
		t.Errorf("Numbers(modulus false) = %s, %v\nwant %s", got, err, want)
	}
}

// A templates option changes the markup of one call only; the helper's
// templates are back afterwards.
//
// Ports: View/Helper/PaginatorHelperTest::testNumbersTemplates
func TestPaginatorNumbersTemplates(t *testing.T) {
	h := paginatorFor("/", pageOf(8, 15))
	got, err := h.Numbers("templates", htmlhelperTags)
	want := `<a href="/?page=4">4</a><a href="/?page=5">5</a><a href="/?page=6">6</a><a href="/?page=7">7</a>` +
		`<span class="active">8</span><a href="/?page=9">9</a><a href="/?page=10">10</a><a href="/?page=11">11</a><a href="/?page=12">12</a>`
	if err != nil || got != template.HTML(want) {
		t.Errorf("Numbers(templates) = %s, %v\nwant %s", got, err, want)
	}
	if !strings.Contains(h.Template("current"), "<li") {
		t.Errorf("templates were not restored: current = %q", h.Template("current"))
	}
	got, err = h.Numbers("templates", map[string]string{"number": `<b>{{text}}</b>`}, "modulus", 2)
	if err != nil || got != `<b>7</b><li class="active"><a href="">8</a></li><b>9</b>` {
		t.Errorf("Numbers(templates map) = %s, %v", got, err)
	}
	if _, err := h.Numbers("templates", "no-such-set"); err == nil {
		t.Error("Numbers with an unknown template set: want an error")
	}
}

// First and Last link to the ends of the listing by text, or list the
// first or last few pages by count; neither writes a link to where the
// reader already is. (The url option needs reverse routing, not ported.)
//
// Ports: View/Helper/PaginatorHelperTest::testFirstAndLastTag, View/Helper/PaginatorHelperTest::testFirstBoundaries, View/Helper/PaginatorHelperTest::testFirstEmpty, View/Helper/PaginatorHelperTest::testLast, View/Helper/PaginatorHelperTest::testLastNoOutput
func TestPaginatorFirstLast(t *testing.T) {
	check := func(name string, got template.HTML, err error, want string) {
		t.Helper()
		if err != nil || got != template.HTML(want) {
			t.Errorf("%s = %s, %v\nwant %s", name, got, err, want)
		}
	}
	h := paginatorFor("/", articlesPage(func(p *paging.Params) { p.CurrentPage = 2 }))
	got, err := h.First("<<")
	check(`First("<<")`, got, err, `<li class="first"><a href="/">&lt;&lt;</a></li>`)
	got, err = h.First("5")
	check(`First("5")`, got, err, `<li class="first"><a href="/">5</a></li>`)
	got, err = h.Last(2)
	check("Last(2)", got, err, `<li><a href="/?page=6">6</a></li><li><a href="/?page=7">7</a></li>`)
	got, err = h.Last("9")
	check(`Last("9")`, got, err, `<li class="last"><a href="/?page=7">9</a></li>`)

	h = paginatorFor("/", articlesPage(func(p *paging.Params) { p.CurrentPage = 3 }))
	got, err = h.First(nil)
	check("First()", got, err, `<li class="first"><a href="/">&lt;&lt; first</a></li>`)
	got, err = h.First(2)
	check("First(2)", got, err, `<li><a href="/">1</a></li><li><a href="/?page=2">2</a></li>`)
	h.SetPaginated(articlesPage(func(p *paging.Params) { p.CurrentPage = 2 }))
	got, err = h.First(3)
	check("First(3) inside the range", got, err, "")

	h = paginatorFor("/", articlesPage(nil))
	got, err = h.First(nil)
	check("First() on page 1", got, err, "")
	got, err = h.Last(nil)
	check("Last()", got, err, `<li class="last"><a href="/?page=7">last &gt;&gt;</a></li>`)
	got, err = h.Last(1)
	check("Last(1)", got, err, `<li><a href="/?page=7">7</a></li>`)
	h.SetPaginated(articlesPage(func(p *paging.Params) { p.CurrentPage = 6 }))
	got, err = h.Last(2)
	check("Last(2) on page 6", got, err, `<li><a href="/?page=6">6</a></li><li><a href="/?page=7">7</a></li>`)
	got, err = h.Last(3)
	check("Last(3) inside the range", got, err, "")
	got, err = h.Last("<b>end</b>", "escape", false)
	check("Last escape false", got, err, `<li class="last"><a href="/?page=7"><b>end</b></a></li>`)

	h = paginatorFor("/", articlesPage(func(p *paging.Params) { p.CurrentPage, p.PageCount = 15, 15 }))
	got, err = h.Last(nil)
	check("Last() on the last page", got, err, "")
	if _, err := h.First(1.5); err == nil {
		t.Error("First(1.5): want an error")
	}
}

// Last keeps the sort in effect in its links.
//
// Ports: View/Helper/PaginatorHelperTest::testLastOptions
func TestPaginatorLastOptions(t *testing.T) {
	h := paginatorFor("/", articlesPage(func(p *paging.Params) {
		p.CurrentPage, p.Count, p.TotalCount, p.PageCount, p.Sort, p.Direction = 4, 3, 30, 15, "Client.name", "DESC"
	}))
	const q = "sort=Client.name&amp;direction=DESC"
	for _, c := range []struct {
		last any
		want string
	}{
		{nil, `<li class="last"><a href="/?page=15&amp;` + q + `">last &gt;&gt;</a></li>`},
		{1, `<li><a href="/?page=15&amp;` + q + `">15</a></li>`},
		{2, `<li><a href="/?page=14&amp;` + q + `">14</a></li><li><a href="/?page=15&amp;` + q + `">15</a></li>`},
	} {
		if got, err := h.Last(c.last); err != nil || got != template.HTML(c.want) {
			t.Errorf("Last(%v) = %s, %v\nwant %s", c.last, got, err, c.want)
		}
	}
}

// With a single page there is nothing to page through.
//
// Ports: View/Helper/PaginatorHelperTest::testWithOnePage
func TestPaginatorWithOnePage(t *testing.T) {
	h := paginatorFor("/", pageOf(1, 1))
	n, err1 := h.Numbers()
	f, err2 := h.First(nil)
	l, err3 := h.Last(nil)
	if n != "" || f != "" || l != "" || err1 != nil || err2 != nil || err3 != nil {
		t.Errorf("one page: Numbers %q, First %q, Last %q (%v %v %v)", n, f, l, err1, err2, err3)
	}
}

// A helper's own templates change that helper only, not the set the
// application's other views share.
//
// Ports: View/Helper/PaginatorHelperTest::testTemplates, View/Helper/PaginatorHelperTest::testGetTemplate
func TestPaginatorSetTemplates(t *testing.T) {
	h := paginatorFor("/", pageOf(1, 2))
	if got := h.SetTemplates(map[string]string{"test": "val"}); got != h {
		t.Error("SetTemplates should return the helper")
	}
	if h.Templates()["test"] != "val" || h.Template("test") != "val" {
		t.Errorf("templates = %v", h.Templates())
	}
	if other := paginatorFor("/", pageOf(1, 2)); other.Template("test") != "" {
		t.Error("SetTemplates changed another view's templates")
	}
}

// The bootstrap set writes Bootstrap's pagination component: page-item
// and page-link, the current page active with aria-current, the
// disabled previous link and the ellipsis disabled.
func TestPaginatorBootstrapSet(t *testing.T) {
	templates := view.NewTemplates(fstest.MapFS{}, false).UseTemplateSet(view.TemplateSetBootstrap)
	h := paginatorWith(templates, pageOf(1, 12))
	prev, err := h.Prev("Previous")
	if want := `<li class="page-item disabled"><a class="page-link" aria-disabled="true">Previous</a></li>`; err != nil || prev != template.HTML(want) {
		t.Errorf("Prev = %s, %v\nwant %s", prev, err, want)
	}
	next, err := h.Next("Next")
	if want := `<li class="page-item"><a class="page-link" rel="next" href="/articles?page=2">Next</a></li>`; err != nil || next != template.HTML(want) {
		t.Errorf("Next = %s, %v\nwant %s", next, err, want)
	}
	nums, err := h.Numbers("modulus", 2, "last", 1)
	want := `<li class="page-item active" aria-current="page"><a class="page-link" href="/articles">1</a></li>` +
		`<li class="page-item"><a class="page-link" href="/articles?page=2">2</a></li>` +
		`<li class="page-item"><a class="page-link" href="/articles?page=3">3</a></li>` +
		`<li class="page-item disabled"><span class="page-link">&hellip;</span></li>` +
		`<li class="page-item"><a class="page-link" href="/articles?page=12">12</a></li>`
	if err != nil || nums != template.HTML(want) {
		t.Errorf("Numbers = %s, %v\nwant %s", nums, err, want)
	}
	first, err := paginatorWith(templates, pageOf(5, 12)).First("First")
	if want := `<li class="page-item"><a class="page-link" href="/articles">First</a></li>`; err != nil || first != template.HTML(want) {
		t.Errorf("First = %s, %v\nwant %s", first, err, want)
	}
	// The default set is unchanged by the bootstrap one.
	if got, _ := paginatorFor("/", pageOf(1, 2)).Prev("p"); got != `<li class="prev disabled"><a>p</a></li>` {
		t.Errorf("default Prev = %s", got)
	}
}

// paginatorWith returns the paginator of a view of /articles rendered
// with templates.
func paginatorWith(templates *view.Templates, result paging.Paginated) *view.PaginatorHelper {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles", nil))
	return view.NewBuilder().SetVar("articles", result).Build(templates, req).Paginator()
}
