package cakexml

import (
	"errors"
	"strings"
	"testing"
)

// Ports: Utility/XmlTest::testLoadHtml
//
// Xml::loadHtml reads HTML into the same tree as XML: the paragraph and
// blockquote are found by name with their text, ParseHuge changes
// nothing for a small page, and both the element's XML and the
// document's HTML write the page back byte for byte.
func TestLoadHTML(t *testing.T) {
	page := readFixture(t, "sample.html")
	paragraph := "Browsers usually indent blockquote elements."
	blockquote := `
For 50 years, WWF has been protecting the future of nature.
The world's leading conservation organization,
WWF works in 100 countries and is supported by
1.2 million members in the United States and
close to 5 million globally.
`
	for _, opts := range []HTMLOptions{{}, {ParseHuge: true}} {
		doc, err := LoadHTML(page, opts)
		if err != nil {
			t.Fatalf("%+v: %v", opts, err)
		}
		body := doc.Root().Child("body")
		if body == nil {
			t.Fatalf("%+v: no body", opts)
		}
		if p := body.Child("p"); p == nil || p.Text() != paragraph {
			t.Errorf("%+v: paragraph = %v", opts, p)
		}
		if q := body.Child("blockquote"); q == nil || q.Text() != blockquote {
			t.Errorf("%+v: blockquote = %v", opts, q)
		}
	}
	doc, err := LoadHTML(page, HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := "<!DOCTYPE html>\n" + doc.Root().XML() + "\n"; got != page {
		t.Errorf("asXML:\n%s\nwant:\n%s", got, page)
	}
	if got := doc.HTML(); got != page {
		t.Errorf("saveHTML:\n%s\nwant:\n%s", got, page)
	}
}

// The tree libxml builds from HTML decides what a caller finds in it, so
// LoadHTML follows libxml's rules for implied and auto-closed elements,
// whitespace and output. testdata/html_golden.txt holds inputs with the
// HTML and XML that libxml 2.9 (xmllint --html) writes for them.
func TestLoadHTMLMatchesLibxml(t *testing.T) {
	data := readFixture(t, "html_golden.txt")
	cases := strings.Split(data, "##### end\n")
	cases = cases[:len(cases)-1]
	if len(cases) < 50 {
		t.Fatalf("only %d cases in the golden file", len(cases))
	}
	for i, c := range cases {
		input, rest, _ := strings.Cut(strings.TrimPrefix(c, "##### input\n"), "\n##### html\n")
		wantHTML, wantXML, _ := strings.Cut(rest, "##### xml\n")
		doc, err := LoadHTML(input, HTMLOptions{})
		if err != nil {
			t.Errorf("case %d %q: %v", i, input, err)
			continue
		}
		if got := doc.HTML(); got != wantHTML {
			t.Errorf("case %d %q HTML:\n got %q\nwant %q", i, input, got, wantHTML)
		}
		if got := doc.XML(); got != wantXML {
			t.Errorf("case %d %q XML:\n got %q\nwant %q", i, input, got, wantXML)
		}
	}
}

// Ports: Utility/XmlTest::testLoadHtmlEmptyHtml
//
// Input with no element in it gives no tree to read: an error, never an
// empty document. (PHP's null is a TypeError; a Go string is never nil,
// so the empty string stands in for it.)
func TestLoadHTMLEmpty(t *testing.T) {
	for _, input := range []string{"", "   \n", "<!-- only a comment -->", "<!DOCTYPE html>"} {
		if _, err := LoadHTML(input, HTMLOptions{}); !errors.Is(err, ErrXML) {
			t.Errorf("LoadHTML(%q) = %v, want ErrXML", input, err)
		}
	}
}

// Hostile HTML cannot nest deeper than libxml allows, so the tree and its
// writers stay within bounds; ParseHuge raises the limit.
func TestLoadHTMLLimits(t *testing.T) {
	deep := strings.Repeat("<div>", 300)
	if _, err := LoadHTML(deep, HTMLOptions{}); !errors.Is(err, ErrXML) {
		t.Errorf("depth 300 = %v, want ErrXML", err)
	}
	if _, err := LoadHTML(deep, HTMLOptions{ParseHuge: true}); err != nil {
		t.Errorf("depth 300 with ParseHuge: %v", err)
	}
	if _, err := LoadHTML(strings.Repeat("<div>", 3000), HTMLOptions{ParseHuge: true}); !errors.Is(err, ErrXML) {
		t.Errorf("depth 3000 with ParseHuge = %v, want ErrXML", err)
	}
}

// Text that arrives in many pieces (around ignored end tags, in CDATA
// sections) is joined once: joining at every piece would make a small
// hostile input cost quadratic time.
func TestManyTextPieces(t *testing.T) {
	const pieces = 200_000
	doc, err := LoadHTML("<p>"+strings.Repeat("a</x>", pieces), HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(doc.Root().Child("body").Child("p").Text()); got != pieces {
		t.Errorf("HTML text length %d, want %d", got, pieces)
	}
	xdoc, err := Build("<r>"+strings.Repeat("<![CDATA[a]]>", pieces)+"</r>", BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(xdoc.Root().Text()); got != pieces {
		t.Errorf("XML text length %d, want %d", got, pieces)
	}
}

// libxml writes a document without an encoding in ASCII: the XML of a
// parsed HTML page has other characters, and CR, as hexadecimal
// references. Its HTML is written in UTF-8 (specs/xml.md).
func TestLoadHTMLOutputEncoding(t *testing.T) {
	doc, err := LoadHTML("<p title=\"\u00e9\">\u00e9\r</p>", HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.XML(); !strings.Contains(got, `<p title="&#xE9;">&#xE9;&#xD;</p>`) {
		t.Errorf("XML = %q", got)
	}
	if got := doc.HTML(); !strings.Contains(got, "<p title=\"\u00e9\">\u00e9\r</p>") {
		t.Errorf("HTML = %q", got)
	}
}

// The parsed tree is the package's tree: ToArray reads it like XML, and
// script content is kept unescaped as CDATA.
func TestLoadHTMLTree(t *testing.T) {
	doc, err := LoadHTML(`<p class="intro">Hi &amp; bye</p><script>if (a < b) {}</script>`, HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := mustToArray(t, doc.Root())
	body := got["html"].(map[string]any)["body"].(map[string]any)
	p := body["p"].(map[string]any)
	if p["@class"] != "intro" || p["@"] != "Hi & bye" {
		t.Errorf("p = %#v", p)
	}
	if body["script"] != "if (a < b) {}" {
		t.Errorf("script = %#v", body["script"])
	}
	if got := doc.Root().Child("body").HTML(); got != `<body><p class="intro">Hi &amp; bye</p><script>if (a < b) {}</script></body>` {
		t.Errorf("body HTML = %s", got)
	}
}

// Whatever LoadHTML accepts writes back as HTML it accepts again.
func FuzzLoadHTML(f *testing.F) {
	for _, seed := range []string{
		"<!DOCTYPE html><html><body><p>x</p></body></html>",
		"hi <b>x<p>y</b><table><tr><td>1<td>2</table>",
		"<title>t</title><script>a</b></script><?php x ?><!-- c -->",
		"<a href=' x y' disabled>z</a></div></html>tail",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		doc, err := LoadHTML(input, HTMLOptions{})
		if err != nil {
			return
		}
		_ = doc.XML()
		if _, err := LoadHTML(doc.HTML(), HTMLOptions{}); err != nil {
			t.Fatalf("output does not parse: %v\n%q", err, doc.HTML())
		}
	})
}
