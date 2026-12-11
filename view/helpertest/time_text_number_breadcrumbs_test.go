package helpertest

import (
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/view"
)

// --- TimeHelperTest (28 cases) ---

// Ports: View/Helper/TimeHelperTest::testFormat, View/Helper/TimeHelperTest::testFormatString, View/Helper/TimeHelperTest::testFormatTimeInstance, View/Helper/TimeHelperTest::testFormatOutputTimezone, View/Helper/TimeHelperTest::testI18nFormatOutputTimezone, View/Helper/TimeHelperTest::testNullDateFormat
func TestTimeHelperFormat(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	th := view.NewTimeHelper(v)

	utc := time.Date(2024, 5, 10, 14, 30, 0, 0, time.UTC)
	if got, err := th.Format(utc, "yyyy-MM-dd HH:mm", ""); err != nil || got != "2024-05-10 14:30" {
		t.Fatalf("Format time.Time = %q, %v", got, err)
	}
	if got, err := th.Format("2024-05-10 14:30:00", "yyyy-MM-dd", ""); err != nil || got != "2024-05-10" {
		t.Fatalf("Format string = %q, %v", got, err)
	}
	dt := i18n.DateTimeFromTime(utc)
	if got, err := th.Format(dt, "yyyy-MM-dd", ""); err != nil || got != "2024-05-10" {
		t.Fatalf("Format i18n.DateTime = %q, %v", got, err)
	}
	if got, err := th.Format(nil, "yyyy-MM-dd", "N/A"); err != nil || got != "N/A" {
		t.Fatalf("NullDateFormat = %q, %v", got, err)
	}

	// Output timezone config.
	thNY := view.NewTimeHelper(v, map[string]any{"outputTimezone": "America/New_York"})
	if got, err := thNY.Format(utc, "yyyy-MM-dd HH:mm", ""); err != nil || got != "2024-05-10 10:30" {
		t.Fatalf("Format outputTimezone = %q, %v", got, err)
	}
	if got, err := thNY.I18nFormat(utc, "HH:mm", ""); err != nil || got != "10:30" {
		t.Fatalf("I18nFormat outputTimezone = %q, %v", got, err)
	}
}

// Ports: View/Helper/TimeHelperTest::testNice, View/Helper/TimeHelperTest::testNiceOutputTimezone, View/Helper/TimeHelperTest::testToAtom, View/Helper/TimeHelperTest::testToAtomOutputTimezone, View/Helper/TimeHelperTest::testToRss, View/Helper/TimeHelperTest::testToRssOutputTimezone
func TestTimeHelperNiceAtomRss(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	th := view.NewTimeHelper(v)
	thNY := view.NewTimeHelper(v, map[string]any{"outputTimezone": "America/New_York"})

	utc := time.Date(2024, 1, 15, 18, 0, 0, 0, time.UTC)
	nice, err := th.Nice(utc, "UTC", "en_US")
	if err != nil || !strings.Contains(nice, "2024") {
		t.Fatalf("Nice = %q, %v", nice, err)
	}
	niceNY, err := thNY.Nice(utc, nil, "en_US")
	if err != nil || !strings.Contains(niceNY, "1:00") {
		t.Fatalf("Nice NY = %q, %v", niceNY, err)
	}

	atom, err := th.ToAtom(utc, "UTC")
	if err != nil || atom != "2024-01-15T18:00:00Z" {
		t.Fatalf("ToAtom = %q, %v", atom, err)
	}
	atomNY, err := thNY.ToAtom(utc)
	if err != nil || atomNY != "2024-01-15T13:00:00-05:00" {
		t.Fatalf("ToAtom NY = %q, %v", atomNY, err)
	}

	rss, err := th.ToRss(utc, "UTC")
	if err != nil || rss != "Mon, 15 Jan 2024 18:00:00 +0000" {
		t.Fatalf("ToRss = %q, %v", rss, err)
	}
	rssNY, err := thNY.ToRss(utc)
	if err != nil || rssNY != "Mon, 15 Jan 2024 13:00:00 -0500" {
		t.Fatalf("ToRss NY = %q, %v", rssNY, err)
	}
}

// Ports: View/Helper/TimeHelperTest::testIsToday, View/Helper/TimeHelperTest::testIsFuture, View/Helper/TimeHelperTest::testIsPast, View/Helper/TimeHelperTest::testWasYesterday, View/Helper/TimeHelperTest::testIsTomorrow, View/Helper/TimeHelperTest::testIsThisWeek
func TestTimeHelperDayAndWeekPredicates(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	th := view.NewTimeHelper(v)
	now := time.Now().UTC()

	if ok, err := th.IsToday(now, "UTC"); err != nil || !ok {
		t.Fatalf("IsToday = %v, %v", ok, err)
	}
	if ok, err := th.IsFuture(now.Add(2*time.Hour), "UTC"); err != nil || !ok {
		t.Fatalf("IsFuture = %v, %v", ok, err)
	}
	if ok, err := th.IsPast(now.Add(-2*time.Hour), "UTC"); err != nil || !ok {
		t.Fatalf("IsPast = %v, %v", ok, err)
	}
	if ok, err := th.WasYesterday(now.AddDate(0, 0, -1), "UTC"); err != nil || !ok {
		t.Fatalf("WasYesterday = %v, %v", ok, err)
	}
	if ok, err := th.IsTomorrow(now.AddDate(0, 0, 1), "UTC"); err != nil || !ok {
		t.Fatalf("IsTomorrow = %v, %v", ok, err)
	}
	if ok, err := th.IsThisWeek(now, "UTC"); err != nil || !ok {
		t.Fatalf("IsThisWeek = %v, %v", ok, err)
	}
}

// Ports: View/Helper/TimeHelperTest::testIsThisMonth, View/Helper/TimeHelperTest::testIsThisYear, View/Helper/TimeHelperTest::testToQuarter, View/Helper/TimeHelperTest::testToQuarterRange, View/Helper/TimeHelperTest::testToUnix, View/Helper/TimeHelperTest::testGmt
func TestTimeHelperMonthYearQuarterUnixGmt(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	th := view.NewTimeHelper(v)
	now := time.Now().UTC()

	if ok, err := th.IsThisMonth(now, "UTC"); err != nil || !ok {
		t.Fatalf("IsThisMonth = %v, %v", ok, err)
	}
	if ok, err := th.IsThisYear(now, "UTC"); err != nil || !ok {
		t.Fatalf("IsThisYear = %v, %v", ok, err)
	}
	if q, err := th.ToQuarter("2024-08-10"); err != nil || q != 3 {
		t.Fatalf("ToQuarter = %d, %v", q, err)
	}
	if qr, err := th.ToQuarterRange("2024-08-10"); err != nil || qr != [2]string{"2024-07-01", "2024-09-30"} {
		t.Fatalf("ToQuarterRange = %v, %v", qr, err)
	}
	ts := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if u, err := th.ToUnix(ts, "UTC"); err != nil || u != "1704067200" {
		t.Fatalf("ToUnix = %q, %v", u, err)
	}
	if g, err := th.GMT(ts); err != nil || g != "1704067200" {
		t.Fatalf("GMT = %q, %v", g, err)
	}
}

// Ports: View/Helper/TimeHelperTest::testWasWithinLast, View/Helper/TimeHelperTest::testIsWithinNext, View/Helper/TimeHelperTest::testTimeAgoInWords, View/Helper/TimeHelperTest::testTimeAgoInWordsOutputTimezone
func TestTimeHelperIntervalsAndTimeAgo(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	th := view.NewTimeHelper(v)
	now := time.Now().UTC()

	if ok, err := th.WasWithinLast("6 hours", now.Add(-2*time.Hour), "UTC"); err != nil || !ok {
		t.Fatalf("WasWithinLast true = %v, %v", ok, err)
	}
	if ok, err := th.WasWithinLast("1 hour", now.Add(-3*time.Hour), "UTC"); err != nil || ok {
		t.Fatalf("WasWithinLast false = %v, %v", ok, err)
	}
	if ok, err := th.IsWithinNext("6 hours", now.Add(2*time.Hour), "UTC"); err != nil || !ok {
		t.Fatalf("IsWithinNext true = %v, %v", ok, err)
	}
	if ok, err := th.IsWithinNext("1 hour", now.Add(3*time.Hour), "UTC"); err != nil || ok {
		t.Fatalf("IsWithinNext false = %v, %v", ok, err)
	}

	ref := time.Date(2024, 6, 10, 12, 0, 0, 0, time.UTC)
	earlier := ref.Add(-3 * 24 * time.Hour)
	ago, err := th.TimeAgoInWords(earlier, map[string]any{"from": ref, "element": "span"})
	if err != nil || !strings.HasPrefix(ago, "<span ") || !strings.Contains(ago, "3 days ago") {
		t.Fatalf("TimeAgoInWords = %q, %v", ago, err)
	}

	thNY := view.NewTimeHelper(v, map[string]any{"outputTimezone": "America/New_York"})
	old := time.Date(2020, 1, 1, 2, 0, 0, 0, time.UTC) // 2019-12-31 21:00 in NY
	agoNY, err := thNY.TimeAgoInWords(old, map[string]any{"from": ref, "end": "+1 day", "format": "yyyy-MM-dd"})
	if err != nil || !strings.Contains(agoNY, "2019-12-31") {
		t.Fatalf("TimeAgoInWords outputTimezone = %q, %v", agoNY, err)
	}
}

// --- TextHelperTest (12 cases) ---

// Ports: View/Helper/TextHelperTest::testAutoLinkUrls, View/Helper/TextHelperTest::testAutoLinkUrlsEscape, View/Helper/TextHelperTest::testAutoLinkUrlsOptions, View/Helper/TextHelperTest::testAutoLinkUrlsQueryString, View/Helper/TextHelperTest::testAutoLinkEmails, View/Helper/TextHelperTest::testAutoLinkEmailInvalid
func TestTextHelperAutoLinkParts(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	txt := v.Text()

	// URLs: scheme + www + envelope.
	got := txt.AutoLinkUrls("Visit http://cakephp.org and www.example.com.")
	if !strings.Contains(got, `<a href="http://cakephp.org">http://cakephp.org</a>`) ||
		!strings.Contains(got, `<a href="http://www.example.com">www.example.com</a>.`) {
		t.Fatalf("AutoLinkUrls = %q", got)
	}
	// Escape on/off.
	esc := txt.AutoLinkUrls("<b>http://cakephp.org</b>")
	if !strings.Contains(esc, "&lt;b&gt;") {
		t.Fatalf("AutoLinkUrls escape = %q", esc)
	}
	noEsc := txt.AutoLinkUrls("<b>http://cakephp.org</b>", map[string]any{"escape": false})
	if !strings.Contains(noEsc, "<b><a ") {
		t.Fatalf("AutoLinkUrls escape=false = %q", noEsc)
	}
	// Options: stripProtocol, maxLength, target.
	opt := txt.AutoLinkUrls("http://cakephp.org/very/long/path", map[string]any{"stripProtocol": true, "maxLength": 15, "target": "_blank"})
	if !strings.Contains(opt, `target="_blank"`) || !strings.Contains(opt, "…</a>") || strings.Contains(opt, ">http://") {
		t.Fatalf("AutoLinkUrls opts = %q", opt)
	}
	// Query string preserved and escaped.
	qs := txt.AutoLinkUrls("http://example.com/search?a=1&b=2")
	if !strings.Contains(qs, `href="http://example.com/search?a=1&amp;b=2"`) {
		t.Fatalf("AutoLinkUrls query = %q", qs)
	}
	// Emails valid & invalid.
	em := txt.AutoLinkEmails("Mail user@example.com now")
	if !strings.Contains(em, `<a href="mailto:user@example.com">user@example.com</a>`) {
		t.Fatalf("AutoLinkEmails = %q", em)
	}
	inv := txt.AutoLinkEmails("Not an email: foo@localhost or @bar.com")
	if strings.Contains(inv, "mailto:") {
		t.Fatalf("AutoLinkEmailInvalid = %q", inv)
	}
}

// Ports: View/Helper/TextHelperTest::testAutoLink, View/Helper/TextHelperTest::testAutoLinkEscape, View/Helper/TextHelperTest::testAutoLinkMixed, View/Helper/TextHelperTest::testAutoLinkOptions, View/Helper/TextHelperTest::testAutoParagraph, View/Helper/TextHelperTest::testMethodProxying
func TestTextHelperAutoLinkParagraphAndProxy(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	txt := v.Text()

	mixed := txt.AutoLink("Check http://cakephp.org or mail dev@cakephp.org <i>now</i>", map[string]any{"class": "ext"})
	if !strings.Contains(mixed, `href="http://cakephp.org"`) ||
		!strings.Contains(mixed, `href="mailto:dev@cakephp.org"`) ||
		!strings.Contains(mixed, `class="ext"`) ||
		!strings.Contains(mixed, "&lt;i&gt;") {
		t.Fatalf("AutoLink mixed = %q", mixed)
	}
	noEsc := txt.AutoLink("<i>http://cakephp.org</i>", map[string]any{"escape": false})
	if !strings.Contains(noEsc, "<i><a ") {
		t.Fatalf("AutoLink escape=false = %q", noEsc)
	}

	// AutoParagraph.
	ap := txt.AutoParagraph("First line\nSecond line\n\nSecond paragraph")
	wantAP := "<p>First line<br />\nSecond line</p>\n<p>Second paragraph</p>\n"
	if ap != wantAP {
		t.Fatalf("AutoParagraph = %q\nwant %q", ap, wantAP)
	}

	// Method proxying to utility.
	if got := txt.Truncate("Hello world!", 8); got != "Hello w…" {
		t.Fatalf("Truncate = %q", got)
	}
	if got := txt.ToList([]string{"a", "b", "c"}, "and", ", "); got != "a, b and c" {
		t.Fatalf("ToList = %q", got)
	}
	if got := txt.Slug("Hello World"); got != "Hello-World" {
		t.Fatalf("Slug = %q", got)
	}
}

// --- NumberHelperTest (3 cases) ---

// Ports: View/Helper/NumberHelperTest::testCurrencyEmpty, View/Helper/NumberHelperTest::testFormatEmpty, View/Helper/NumberHelperTest::testMethodProxying
func TestNumberHelper(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	nh := v.Number()

	if got := nh.Format(nil); got != "" {
		t.Fatalf("Format(nil) = %q", got)
	}
	if got := nh.Format(nil, map[string]any{"default": "none"}); got != "none" {
		t.Fatalf("Format(nil, default) = %q", got)
	}
	if got := nh.Currency(nil, "USD"); got != "" {
		t.Fatalf("Currency(nil) = %q", got)
	}
	if got := nh.Currency(nil, "USD", map[string]any{"default": "$0"}); got != "$0" {
		t.Fatalf("Currency(nil, default) = %q", got)
	}
	if got := nh.Precision(456.91873645, 2, map[string]any{"locale": "en_US"}); got != "456.92" {
		t.Fatalf("Precision = %q", got)
	}
	if got := nh.ToPercentage(45.69, 1, map[string]any{"locale": "en_US"}); got != "45.7%" {
		t.Fatalf("ToPercentage = %q", got)
	}
	if got := nh.ToReadableSize(1024); !strings.Contains(got, "KB") {
		t.Fatalf("ToReadableSize = %q", got)
	}
	if got := nh.Ordinal(3, map[string]any{"locale": "en_US"}); got != "3rd" {
		t.Fatalf("Ordinal = %q", got)
	}
}

// --- BreadcrumbsHelperTest (19 cases) ---

// Ports: View/Helper/BreadcrumbsHelperTest::testAdd, View/Helper/BreadcrumbsHelperTest::testAddMultiple, View/Helper/BreadcrumbsHelperTest::testAddMany, View/Helper/BreadcrumbsHelperTest::testAddManyWithSharedOptions, View/Helper/BreadcrumbsHelperTest::testAddManyWithSharedOptionsAndOverride, View/Helper/BreadcrumbsHelperTest::testReset
func TestBreadcrumbsAddAndReset(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	bc := v.Breadcrumbs()

	bc.Add("Home", "/").Add("Blog", "/blog", map[string]any{"class": "nav"})
	if len(bc.Crumbs()) != 2 || bc.Crumbs()[1].Title != "Blog" {
		t.Fatalf("Add crumbs = %#v", bc.Crumbs())
	}

	bc.Reset()
	if len(bc.Crumbs()) != 0 {
		t.Fatal("Reset failed")
	}

	bc.AddMany([]view.Crumb{
		{Title: "One", URL: "/1"},
		{Title: "Two", URL: "/2", Options: map[string]any{"class": "override"}},
	}, map[string]any{"class": "shared", "data-x": "1"})

	crumbs := bc.Crumbs()
	if len(crumbs) != 2 {
		t.Fatalf("AddMany len = %d", len(crumbs))
	}
	if crumbs[0].Options["class"] != "shared" || crumbs[0].Options["data-x"] != "1" {
		t.Fatalf("shared opts = %#v", crumbs[0].Options)
	}
	if crumbs[1].Options["class"] != "override" || crumbs[1].Options["data-x"] != "1" {
		t.Fatalf("override opts = %#v", crumbs[1].Options)
	}
}

// Ports: View/Helper/BreadcrumbsHelperTest::testPrepend, View/Helper/BreadcrumbsHelperTest::testPrependMultiple, View/Helper/BreadcrumbsHelperTest::testPrependMany, View/Helper/BreadcrumbsHelperTest::testPrependManyWithSharedOptions, View/Helper/BreadcrumbsHelperTest::testPrependManyWithSharedOptionsAndOverride
func TestBreadcrumbsPrepend(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	bc := v.Breadcrumbs()

	bc.Add("End", "/end").Prepend("Mid", "/mid").Prepend("Start", "/start")
	if bc.Crumbs()[0].Title != "Start" || bc.Crumbs()[2].Title != "End" {
		t.Fatalf("Prepend = %#v", bc.Crumbs())
	}

	bc.Reset().Add("Last", "/last")
	bc.PrependMany([]view.Crumb{
		{Title: "First", URL: "/1"},
		{Title: "Second", URL: "/2", Options: map[string]any{"class": "custom"}},
	}, map[string]any{"class": "shared", "id": "x"})

	crumbs := bc.Crumbs()
	if len(crumbs) != 3 || crumbs[0].Title != "First" || crumbs[1].Title != "Second" || crumbs[2].Title != "Last" {
		t.Fatalf("PrependMany order = %#v", crumbs)
	}
	if crumbs[0].Options["class"] != "shared" || crumbs[1].Options["class"] != "custom" || crumbs[1].Options["id"] != "x" {
		t.Fatalf("PrependMany opts = %#v", crumbs)
	}
}

// Ports: View/Helper/BreadcrumbsHelperTest::testInsertAt, View/Helper/BreadcrumbsHelperTest::testInsertAtIndexOutOfBounds, View/Helper/BreadcrumbsHelperTest::testInsertBefore, View/Helper/BreadcrumbsHelperTest::testInsertAfter, View/Helper/BreadcrumbsHelperTest::testInsertAfterLastItem
func TestBreadcrumbsInsert(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	bc := v.Breadcrumbs()
	bc.Add("A", "/a").Add("C", "/c")

	if err := bc.InsertAt(1, "B", "/b"); err != nil {
		t.Fatal(err)
	}
	if bc.Crumbs()[1].Title != "B" {
		t.Fatalf("InsertAt = %#v", bc.Crumbs())
	}
	if err := bc.InsertAt(99, "X", "/x"); err == nil {
		t.Fatal("expected out of bounds error")
	}
	if err := bc.InsertBefore("B", "A2", "/a2"); err != nil {
		t.Fatal(err)
	}
	if bc.Crumbs()[1].Title != "A2" {
		t.Fatalf("InsertBefore = %#v", bc.Crumbs())
	}
	if err := bc.InsertAfter("B", "B2", "/b2"); err != nil {
		t.Fatal(err)
	}
	if err := bc.InsertAfter("C", "D", "/d"); err != nil {
		t.Fatal(err)
	}
	crumbs := bc.Crumbs()
	if crumbs[len(crumbs)-1].Title != "D" {
		t.Fatalf("InsertAfterLastItem = %#v", crumbs)
	}
}

// Ports: View/Helper/BreadcrumbsHelperTest::testRender, View/Helper/BreadcrumbsHelperTest::testRenderCustomTemplate, View/Helper/BreadcrumbsHelperTest::testRenderCustomTemplateTemplateVars
func TestBreadcrumbsRender(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	bc := v.Breadcrumbs()

	// Empty renders empty string.
	if out, err := bc.Render(nil); err != nil || out != "" {
		t.Fatalf("empty Render = %q, %v", out, err)
	}

	bc.Add("Home", "/home", map[string]any{"class": "first", "innerAttrs": map[string]any{"title": "go"}}).
		Add("Current", nil)
	out, err := bc.Render(map[string]any{"class": "crumbs"}, map[string]any{"separator": ">"})
	if err != nil {
		t.Fatal(err)
	}
	want := `<ul class="crumbs"><li class="first"><a href="/home" title="go">Home</a></li><li><span>></span></li><li><span>Current</span></li></ul>`
	if string(out) != want {
		t.Fatalf("Render = %q\nwant   %q", out, want)
	}

	// Custom templates + templateVars.
	bc.Reset().SetTemplates(map[string]string{
		"wrapper": `<nav data-v="{{v}}">{{content}}</nav>`,
		"item":    `<a href="{{url}}" data-item="{{iv}}">{{title}}</a>`,
	})
	bc.Add("Docs", "/docs", map[string]any{"templateVars": map[string]any{"iv": "ok"}})
	custom, err := bc.Render(map[string]any{"templateVars": map[string]any{"v": "wrap"}})
	if err != nil || string(custom) != `<nav data-v="wrap"><a href="/docs" data-item="ok">Docs</a></nav>` {
		t.Fatalf("custom Render = %q, %v", custom, err)
	}
}
