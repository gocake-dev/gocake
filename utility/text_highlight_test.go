package utility

import (
	"errors"
	"testing"
)

func mustHighlight(t *testing.T, text string, phrases []string, opts ...HighlightOption) string {
	t.Helper()
	got, err := Highlight(text, phrases, opts...)
	if err != nil {
		t.Fatalf("Highlight(%q, %q): %v", text, phrases, err)
	}
	return got
}

var bold = HighlightFormat(`<b>\1</b>`)

// Ports: Utility/TextTest::testHighlight
// Search pages mark the words searched for; a phrase is literal text even
// when it holds regexp characters, and case is ignored in any script.
func TestHighlight(t *testing.T) {
	cases := []struct {
		text    string
		phrases []string
		opts    []HighlightOption
		want    string
	}{
		{"This is a test text", []string{"This", "text"}, []HighlightOption{bold}, "<b>This</b> is a test <b>text</b>"},
		{"This is a test text", []string{"is", "text"}, []HighlightOption{bold, HighlightRegex(`(?i)\b%s\b`)}, "This <b>is</b> a test <b>text</b>"},
		{"This is a test text", []string{""}, []HighlightOption{bold}, "This is a test text"},
		{"This is a (test) text", []string{"(test"}, []HighlightOption{bold}, "This is a <b>(test</b>) text"},
		{"Ich saß in einem Café am Übergang", []string{"saß", "café", "übergang"}, []HighlightOption{bold}, "Ich <b>saß</b> in einem <b>Café</b> am <b>Übergang</b>"},
	}
	for _, c := range cases {
		if got := mustHighlight(t, c.text, c.phrases, c.opts...); got != c.want {
			t.Errorf("Highlight(%q, %q) = %q, want %q", c.text, c.phrases, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testHighlightLimit
// A limit marks only the first occurrences of each phrase.
func TestHighlightLimit(t *testing.T) {
	text := "This is a test text with some more text"
	if got := mustHighlight(t, text, []string{"This", "text"}, bold); got != "<b>This</b> is a test <b>text</b> with some more <b>text</b>" {
		t.Errorf("no limit: %q", got)
	}
	if got := mustHighlight(t, text, []string{"This", "text"}, bold, HighlightLimit(1)); got != "<b>This</b> is a test <b>text</b> with some more text" {
		t.Errorf("limit 1: %q", got)
	}
}

// Ports: Utility/TextTest::testHighlightHtml
// Highlighting HTML must not write markup into attributes or tag names,
// which would break the page.
func TestHighlightHTML(t *testing.T) {
	text1 := "<p>strongbow isn&rsquo;t real cider</p>"
	text2 := "<p>strongbow <strong>isn&rsquo;t</strong> real cider</p>"
	text3 := `<img src="what-a-strong-mouse.png" alt="What a strong mouse!" />`
	text4 := `What a strong mouse: <img src="what-a-strong-mouse.png" alt="What a strong mouse!" />`
	h := HighlightHTML(true)
	cases := []struct {
		text    string
		phrases []string
		want    string
	}{
		{text1, []string{"strong"}, "<p><b>strong</b>bow isn&rsquo;t real cider</p>"},
		{text2, []string{"strong"}, "<p><b>strong</b>bow <strong>isn&rsquo;t</strong> real cider</p>"},
		{text3, []string{"strong"}, text3},
		{text3, []string{"strong", "what"}, text3},
		{text4, []string{"strong", "what"}, `<b>What</b> a <b>strong</b> mouse: <img src="what-a-strong-mouse.png" alt="What a strong mouse!" />`},
	}
	for _, c := range cases {
		if got := mustHighlight(t, c.text, c.phrases, bold, h); got != c.want {
			t.Errorf("Highlight(%q, %q) = %q, want %q", c.text, c.phrases, got, c.want)
		}
	}
}

// Ports: Utility/TextTest::testHighlightMulti
// Each phrase may have its own markup.
func TestHighlightMulti(t *testing.T) {
	got := mustHighlight(t, "This is a test text", []string{"This", "text"}, HighlightFormat(`<b>\1</b>`, `<em>\1</em>`))
	if got != "<b>This</b> is a test <em>text</em>" {
		t.Errorf("got %q", got)
	}
	if _, err := Highlight("x", []string{"a", "b", "c"}, HighlightFormat("1", "2")); !errors.Is(err, ErrHighlightFormat) {
		t.Errorf("two formats for three phrases: err = %v", err)
	}
}

// Ports: Utility/TextTest::testHighlightCaseInsensitivity
// A search for "test" finds "Test" and keeps the text's own case.
func TestHighlightCaseInsensitivity(t *testing.T) {
	for _, phrases := range [][]string{{"test"}} {
		if got := mustHighlight(t, "This is a Test text", phrases, bold); got != "This is a <b>Test</b> text" {
			t.Errorf("got %q", got)
		}
	}
}

// The default markup, PHP's replacement syntax ($1, ${1}, escaped \1) and
// a pattern that does not compile.
func TestHighlightFormatsAndErrors(t *testing.T) {
	if got := mustHighlight(t, "a cat", []string{"cat"}); got != `a <span class="highlight">cat</span>` {
		t.Errorf("default format: %q", got)
	}
	if got := mustHighlight(t, "a cat", []string{"cat"}, HighlightFormat(`[$1|${1}|\\1|\$1|\9]`)); got != `a [cat|cat|\1|$1|]` {
		t.Errorf("replacement syntax: %q", got)
	}
	if got := mustHighlight(t, "a cat", nil); got != "a cat" {
		t.Errorf("no phrases: %q", got)
	}
	if _, err := Highlight("a cat", []string{"cat"}, HighlightRegex("(%s")); err == nil {
		t.Error("an invalid pattern gave no error")
	}
}
