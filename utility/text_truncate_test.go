package utility

import (
	"testing"
	"unicode/utf8"
)

type truncateCase struct {
	text   string
	length int
	opts   []TruncateOption
	want   string
}

func checkTruncate(t *testing.T, cases []truncateCase) {
	t.Helper()
	for i, c := range cases {
		if got := Truncate(c.text, c.length, c.opts...); got != c.want {
			t.Errorf("%d: Truncate(%q, %d) = %q, want %q", i, c.text, c.length, got, c.want)
		}
	}
}

var (
	notExact = TruncateExact(false)
	asHTML   = TruncateHTML(true)
	byWidth  = TruncateTrimWidth(true)
)

func dots(s string) TruncateOption { return TruncateEllipsis(s) }

// Ports: Utility/TextTest::testTruncate
// Truncate shortens titles and teasers on listing pages; with HTML it must
// not count markup, cut entities or leave elements unclosed, or the page
// around the teaser breaks.
func TestTruncate(t *testing.T) {
	text1 := "The quick brown fox jumps over the lazy dog"
	text2 := "Heiz&ouml;lr&uuml;cksto&szlig;abd&auml;mpfung"
	text3 := "<b>&copy; 2005-2007, Cake Software Foundation, Inc.</b><br />written by Alexander Wegener"
	text4 := `<IMG src="mypic.jpg"> This image tag is not XHTML conform!<br><hr/><b>But the following image tag should be conform <img src="mypic.jpg" alt="Me, myself and I" /></b><br />Great, or?`
	text5 := `0<b>1<i>2<span class="myclass">3</span>4<u>5</u>6</i>7</b>8<b>9</b>0`
	text6 := "<p><strong>Extra dates have been announced for this year's tour.</strong></p><p>Tickets for the new shows in</p>"
	text7 := "El moño está en el lugar correcto. Eso fue lo que dijo la niña, ¿habrá dicho la verdad?"
	text8 := "Vive la R\xc3\xa9publique de France"
	text9 := "НОПРСТУФХЦЧШЩЪЫЬЭЮЯабвгдежзийклмнопрстуфхцчшщъыь"
	text10 := "http://example.com/something/foo:bar"
	checkTruncate(t, []truncateCase{
		{"Hello", 2, nil, "H…"},
		{"Hello", 3, []TruncateOption{notExact}, "Hel…"},
		{text1, 15, nil, "The quick brow…"},
		{text1, 15, []TruncateOption{notExact}, "The quick…"},
		{text1, 100, nil, text1},
		{text2, 10, nil, "Heiz&ouml…"},
		{text2, 10, []TruncateOption{notExact}, "Heiz&ouml;…"},
		{text3, 20, nil, "<b>&copy; 2005-2007…"},
		{text4, 15, nil, `<IMG src="mypi…`},
		{text5, 6, []TruncateOption{dots("")}, "0<b>1<"},
		{text1, 15, []TruncateOption{asHTML}, "The quick brow\xe2\x80\xa6"},
		{text1, 15, []TruncateOption{notExact, asHTML}, "The quick\xe2\x80\xa6"},
		{text2, 10, []TruncateOption{asHTML}, "Heiz&ouml;lr&uuml;c\xe2\x80\xa6"},
		{text2, 10, []TruncateOption{notExact, asHTML}, "Heiz&ouml;lr&uuml;ck\xe2\x80\xa6"},
		{text3, 20, []TruncateOption{asHTML}, "<b>&copy; 2005-2007, Cake S\xe2\x80\xa6</b>"},
		{text4, 15, []TruncateOption{asHTML}, "<IMG src=\"mypic.jpg\"> This image ta\xe2\x80\xa6"},
		{text4, 45, []TruncateOption{asHTML}, "<IMG src=\"mypic.jpg\"> This image tag is not XHTML conform!<br><hr/><b>But the\xe2\x80\xa6</b>"},
		{text4, 90, []TruncateOption{asHTML}, `<IMG src="mypic.jpg"> This image tag is not XHTML conform!<br><hr/><b>But the following image tag should be conform <img src="mypic.jpg" alt="Me, myself and I" /></b><br />Great,` + "\xe2\x80\xa6"},
		{text5, 6, []TruncateOption{dots(""), asHTML}, `0<b>1<i>2<span class="myclass">3</span>4<u>5</u></i></b>`},
		{text5, 20, []TruncateOption{dots(""), asHTML}, text5},
		{text6, 48, []TruncateOption{notExact, asHTML}, "<p><strong>Extra dates have been announced for this year's\xe2\x80\xa6</strong></p>"},
		{text7, 255, nil, text7},
		{text7, 15, nil, "El moño está e…"},
		{text8, 15, nil, "Vive la R\xc3\xa9publ…"},
		{text9, 10, nil, "НОПРСТУФХ…"},
		{text10, 30, nil, "http://example.com/something/…"},
		{"1 <b>2 345</b>", 6, []TruncateOption{notExact, asHTML, dots("...")}, "1 <b>2...</b>"},
		{"&amp;", 1, []TruncateOption{asHTML}, "&amp;"},
		{
			`<p><span style="font-size: medium;"><a>Iamatestwithnospacesandhtml</a></span></p>`, 10,
			[]TruncateOption{dots("..."), notExact, asHTML},
			`<p><span style="font-size: medium;"><a>Iamatestwi...</a></span></p>`,
		},
		{
			"<style>text-align: center;</style><script>console.log('test');</script><p>The quick brown fox jumps over the lazy dog</p>", 9,
			[]TruncateOption{asHTML, dots("...")},
			"<style>text-align: center;</style><script>console.log('test');</script><p>The qu...</p>",
		},
	})
}

// Ports: Utility/TextTest::testTruncateExactHtml
// Cutting inside a link must still close the link.
func TestTruncateExactHTML(t *testing.T) {
	text := `<a href="http://example.org">hello</a> world`
	checkTruncate(t, []truncateCase{
		{text, 6, []TruncateOption{dots(".."), asHTML}, `<a href="http://example.org">hell..</a>`},
		{text, 6, []TruncateOption{dots(".."), notExact, asHTML}, `<a href="http://example.org">hello..</a>`},
	})
}

// CakePHP's testTruncateLegacy runs these calls with a single-byte
// internal encoding, where the ellipsis counts three; Go strings are
// always UTF-8 (declared in specs/deviations/Utility.tsv), so the exact cut
// keeps two more characters than in that test.
func TestTruncateEntityAtStart(t *testing.T) {
	text := "<b>&copy; 2005-2007, Cake Software Foundation, Inc.</b><br />written by Alexander Wegener"
	checkTruncate(t, []truncateCase{
		{text, 31, []TruncateOption{asHTML, notExact}, "<b>&copy; 2005-2007, Cake Software…</b>"},
		{text, 31, []TruncateOption{asHTML}, "<b>&copy; 2005-2007, Cake Software Fou…</b>"},
	})
}

// Ports: Utility/TextTest::testTruncateTrimWidth
// Japanese characters take two columns; measuring width keeps a truncated
// Japanese title as wide on screen as a truncated English one.
func TestTruncateTrimWidth(t *testing.T) {
	text := "The quick brown fox jumps over the lazy dog"
	ja := "はしこい茶色の狐はのろまな犬を飛び越える"
	mixed := "はしこい茶色の狐 - The quick brown fox"
	jaHTML := `<p>はしこい<font color="brown">茶色</font>の狐はのろまな犬を飛び越える</p>`
	long := "<IMG src=\"mypic.jpg\">このimageタグはXHTMLに準拠していない！<br>\n" +
		"<hr/><b>でも次のimageタグは準拠しているはず <img src=\"mypic.jpg\" alt=\"私の、私自身そして私\" /></b><br />\n" +
		"素晴らしい、でしょ?"
	d := dots("...")
	checkTruncate(t, []truncateCase{
		{text, 18, []TruncateOption{d, TruncateTrimWidth(false)}, "The quick brown..."},
		{text, 18, []TruncateOption{d, byWidth}, "The quick brown..."},
		{ja, 18, []TruncateOption{d, TruncateTrimWidth(false)}, "はしこい茶色の狐はのろまな犬を..."},
		{ja, 18, []TruncateOption{d, byWidth}, "はしこい茶色の..."},
		{mixed, 27, []TruncateOption{d, TruncateTrimWidth(false)}, "はしこい茶色の狐 - The quick bro..."},
		{mixed, 27, []TruncateOption{d, byWidth}, "はしこい茶色の狐 - The q..."},
		{mixed, 27, []TruncateOption{d, byWidth, notExact}, "はしこい茶色の狐 - The..."},
		{jaHTML, 18, []TruncateOption{d, TruncateTrimWidth(false), asHTML}, `<p>はしこい<font color="brown">茶色</font>の狐はのろまな犬を...</p>`},
		{jaHTML, 18, []TruncateOption{d, byWidth, asHTML}, `<p>はしこい<font color="brown">茶色</font>の...</p>`},
		{long, 30, []TruncateOption{asHTML}, "<IMG src=\"mypic.jpg\">このimageタグはXHTMLに準拠していない！<br>\n<hr/><b>でも次の…</b>"},
		{long, 30, []TruncateOption{asHTML, byWidth}, `<IMG src="mypic.jpg">このimageタグはXHTMLに準拠し…`},
	})
}

// Ports: Utility/TextTest::testTruncateHtmlOpenTags
// Only the elements the cut leaves open are closed: void elements and
// names that merely contain a void name (textarea, iframe, abbr) are told
// apart.
func TestTruncateHTMLOpenTags(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"name containing br", `<p>The <abbr title="x">HyperText</abbr></p>`, `<p>The <abbr title="x">Hyp…</abbr></p>`},
		{"name containing area", "<textarea>hello world</textarea>", "<textarea>hello w…</textarea>"},
		{"name containing frame", "<iframe>hello world</iframe>", "<iframe>hello w…</iframe>"},
		{"custom element", "<my-element>hello world</my-element>", "<my-element>hello w…</my-element>"},
		{"closed custom element", "<my-element>hello</my-element> world", "<my-element>hello</my-element> w…"},
		{"void elements", `<p><img src="a"><BR><wbr><embed src="b">hello world</p>`, `<p><img src="a"><BR><wbr><embed src="b">hello w…</p>`},
		{"void elements of media", `<video><source src="a"><track src="b">hello world</video>`, `<video><source src="a"><track src="b">hello w…</video>`},
	}
	for _, c := range cases {
		if got := Truncate(c.text, 8, asHTML); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testTruncateByWidth
// TruncateByWidth is the width-measuring Truncate, HTML or not.
func TestTruncateByWidth(t *testing.T) {
	if got := TruncateByWidth("<p>あいうえお</p>", 8); got != "<p>あい…" {
		t.Errorf("plain: got %q", got)
	}
	if got := TruncateByWidth("<p>あいうえお</p>", 8, asHTML, dots("...")); got != "<p>あい...</p>" {
		t.Errorf("html: got %q", got)
	}
}

// Ports: Utility/TextTest::testStrlen
// Lengths count an entity as its character and a wide character as two
// columns when asked; an unknown entity is plain text.
func TestTextStrlen(t *testing.T) {
	cases := []struct {
		text string
		m    textMeasure
		want int
	}{
		{"データベースアクセス &amp; ORM", textMeasure{}, 20},
		{"データベースアクセス &amp; ORM", textMeasure{html: true}, 16},
		{"データベースアクセス &amp; ORM", textMeasure{trimWidth: true}, 30},
		{"データベースアクセス &amp; ORM", textMeasure{html: true, trimWidth: true}, 26},
		{"&undefined;", textMeasure{}, 11},
		{"&undefined;", textMeasure{trimWidth: true}, 11},
		{"&undefined;", textMeasure{html: true}, 11},
		{"&undefined;", textMeasure{html: true, trimWidth: true}, 11},
	}
	for _, c := range cases {
		if got := c.m.strlen(c.text); got != c.want {
			t.Errorf("strlen(%q, %+v) = %d, want %d", c.text, c.m, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testSubstr
// The cut behind Truncate: negative starts and lengths count from the end,
// widths and entities are respected, and an entity is never split.
func TestTextSubstr(t *testing.T) {
	text := "データベースアクセス &amp; ORM"
	plain, wide, ent, entWide := textMeasure{}, textMeasure{trimWidth: true}, textMeasure{html: true}, textMeasure{html: true, trimWidth: true}
	cases := []struct {
		text          string
		start, length int
		m             textMeasure
		want          string
	}{
		{text, 6, 4, plain, "アクセス"},
		{text, 6, 8, wide, "アクセス"},
		{text, 6, 4, ent, "アクセス"},
		{text, 10, 7, plain, " &amp; "},
		{text, 10, 7, wide, " &amp; "},
		{text, 10, 3, ent, " &amp; "},
		{text, -10, 7, plain, " &amp; "},
		{text, -10, 7, wide, " &amp; "},
		{text, -6, 3, ent, " &amp; "},
		{text, -10, -3, plain, " &amp; "},
		{text, -10, -3, wide, " &amp; "},
		{text, -6, -3, ent, " &amp; "},
		{text, -3, 1000, plain, "ORM"},
		{text, -3, 1000, wide, "ORM"},
		{text, -3, 1000, ent, "ORM"},
		{text, -3, toEnd, plain, "ORM"},
		{text, -3, toEnd, wide, "ORM"},
		{text, -3, toEnd, ent, "ORM"},
		{text, -1000, 3, plain, "データ"},
		{text, -1000, 6, wide, "データ"},
		{text, -1000, 3, ent, "データ"},
		{text, 0, 0, plain, ""},
		{text, 0, 0, wide, ""},
		{text, 0, 0, ent, ""},
		{text, 1000, 1, plain, ""},
		{text, 1000, 1, wide, ""},
		{text, 1000, 1, ent, ""},
		{text, 0, -1000, plain, ""},
		{text, 0, -1000, wide, ""},
		{text, 0, -1000, ent, ""},
		{"&#65;&#66;&#67;&#68;&#69;", 1, 3, ent, "&#66;&#67;&#68;"},
		{"&#65;&#66;&#67;&#68;&#69;", 1, 3, entWide, "&#66;&#67;&#68;"},
		{"&#65;&#66;&#67;&#68;&#69;", -4, -1, ent, "&#66;&#67;&#68;"},
		{"&#65;&#66;&#67;&#68;&#69;", -4, -1, entWide, "&#66;&#67;&#68;"},
		{"&#x3042;&#x3044;&#x3046;&#x3048;&#x304a;", 1, 3, ent, "&#x3044;&#x3046;&#x3048;"},
		{"&#x3042;&#x3044;&#x3046;&#x3048;&#x304a;", 1, 6, entWide, "&#x3044;&#x3046;&#x3048;"},
		{"&#x3042;&#x3044;&#x3046;&#x3048;&#x304a;", -4, -1, ent, "&#x3044;&#x3046;&#x3048;"},
		{"&#x3042;&#x3044;&#x3046;&#x3048;&#x304a;", -4, -1, entWide, "&#x3044;&#x3046;&#x3048;"},
		{"&#x3042;&#x3044;&#x3046;&#x3048;&#x304a;", -4, -2, entWide, "&#x3044;&#x3046;&#x3048;"},
	}
	for _, c := range cases {
		if got := c.m.substr(c.text, c.start, c.length); got != c.want {
			t.Errorf("substr(%q, %d, %d, %+v) = %q, want %q", c.text, c.start, c.length, c.m, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testTail
// Tail keeps the end of a text, such as the file name of a long path.
func TestTail(t *testing.T) {
	text1 := "The quick brown fox jumps over the lazy dog"
	text2 := "Heiz&ouml;lr&uuml;cksto&szlig;abd&auml;mpfung"
	text3 := "El moño está en el lugar correcto. Eso fue lo que dijo la niña, ¿habrá dicho la verdad?"
	text4 := "Vive la R\xc3\xa9publique de France"
	text5 := "НОПРСТУФХЦЧШЩЪЫЬЭЮЯабвгдежзийклмнопрстуфхцчшщъыь"
	cases := []truncateCase{
		{text1, 13, nil, "…the lazy dog"},
		{text1, 13, []TruncateOption{notExact}, "…lazy dog"},
		{text1, 100, nil, text1},
		{text2, 10, nil, "…ml;mpfung"},
		{text2, 10, []TruncateOption{notExact}, "…"},
		{text3, 255, nil, text3},
		{text3, 21, nil, "…brá dicho la verdad?"},
		{text4, 25, nil, "… la R\xc3\xa9publique de France"},
		{text5, 10, nil, "…фхцчшщъыь"},
		{text5, 6, []TruncateOption{dots("")}, "чшщъыь"},
	}
	for i, c := range cases {
		if got := Tail(c.text, c.length, c.opts...); got != c.want {
			t.Errorf("%d: Tail(%q, %d) = %q, want %q", i, c.text, c.length, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testExcerpt, Utility/TextTest::testExcerptCaseInsensitivity
// Search results show the text around the match, found whatever its case.
func TestExcerpt(t *testing.T) {
	text := "This is a phrase with test text to play with"
	cases := []struct {
		text, phrase string
		radius       int
		ellipsis     string
		want         string
	}{
		{text, "test", 9, "...", "...ase with test text to ..."},
		{text, "not_found", 9, "...", "This is a..."},
		{text, "", 9, "...", "This is a phras..."},
		{text, "", 200, "...", text},
		{text, "phrase", 2, "...", "...a phrase w..."},
		{text, "This is a phrase with test text", 13, "...", text},
		{"aaaaaaaaaaaaaaaaaaaaaaaabbbbbbbbaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbb", 10, Ellipsis, "…aaaaaaaaaabbbbbbbbaaaaaaaaaa…"},
		{text, "TEST", 9, "...", "...ase with test text to ..."},
		{text, "NOT_FOUND", 9, "...", "This is a..."},
	}
	for _, c := range cases {
		if got := Excerpt(c.text, c.phrase, c.radius, c.ellipsis); got != c.want {
			t.Errorf("Excerpt(%q, %q, %d) = %q, want %q", c.text, c.phrase, c.radius, got, c.want)
		}
	}
}

// The entity decoding behind HTML lengths follows PHP's
// html_entity_decode: unknown names, legacy prefixes and code points HTML5
// does not allow stay as written.
func TestDecodeEntity(t *testing.T) {
	cases := map[string]string{
		"&amp;": "&", "&AMP;": "&", "&rsquo;": "’", "&#65;": "A", "&#x3042;": "あ", "&#X41;": "A",
		"&ampxy;": "&ampxy;", "&nosuch;": "&nosuch;", "&#0;": "&#0;", "&#x110000;": "&#x110000;",
		"&#128;": "&#128;", "&#xFFFE;": "&#xFFFE;", "&#xD800;": "&#xD800;",
	}
	for in, want := range cases {
		if got := decodeEntity(in); got != want {
			t.Errorf("decodeEntity(%q) = %q, want %q", in, got, want)
		}
	}
}

// strip_tags is what measures an HTML ellipsis: markup, comments and
// quoted '>' inside tags vanish, a '<' before a space stays.
func TestStripTags(t *testing.T) {
	cases := map[string]string{
		"<b>…</b>":                     "…",
		`<a title="x>y">more</a>`:      "more",
		"a < b":                        "a < b",
		"x<!-- c > d -->y":             "xy",
		"open <b":                      "open ",
		"<span><<i>>nested</i></span>": "nested",
	}
	for in, want := range cases {
		if got := stripTags(in); got != want {
			t.Errorf("stripTags(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Truncate("<p>one two three four</p>", 10, asHTML, dots("<b>…</b>")); got != "<p>one two t<b>…</b></p>" {
		t.Errorf("HTML ellipsis counted with its tags: %q", got)
	}
}

// Truncate and Highlight see user text (titles, search terms): no input
// may panic, valid UTF-8 stays valid, and a plain cut to a length of zero or more
// never grows the text.
func FuzzTruncate(f *testing.F) {
	f.Add("<p>The <abbr title=\"x\">HyperText</abbr> &amp; more</p>", 8, "strong")
	f.Add("はしこい茶色の狐 - The quick brown fox", 27, "<")
	f.Add("&#x3042;&#65;< b >&nosuch;", -3, "$1")
	f.Fuzz(func(t *testing.T, s string, n int, phrase string) {
		for _, opts := range [][]TruncateOption{nil, {notExact}, {asHTML}, {asHTML, notExact, byWidth}} {
			got := Truncate(s, n, opts...)
			if utf8.ValidString(s) && !utf8.ValidString(got) {
				t.Fatalf("Truncate(%q, %d) = %q is not valid UTF-8", s, n, got)
			}
			if opts == nil && n >= 0 && len([]rune(got)) > max(n, len([]rune(s))) {
				t.Fatalf("Truncate(%q, %d) = %q grew", s, n, got)
			}
		}
		_ = Tail(s, n, notExact)
		_ = Excerpt(s, phrase, n, Ellipsis)
		if _, err := Highlight(s, []string{phrase}, HighlightHTML(true), HighlightFormat(phrase)); err != nil && utf8.ValidString(phrase) {
			t.Fatal(err)
		}
	})
}
