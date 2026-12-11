package utility

import (
	"testing"
	"unicode/utf8"
)

// Ports: Utility/TextTest::testSlug
// Slugs become URLs and file names: whatever a title holds, the slug may
// only keep letters and digits joined by the replacement, and accented or
// Cyrillic letters must survive as readable ASCII.
func TestSlug(t *testing.T) {
	const fox = "Foo Bar: Not just for breakfast any-more"
	const mixed = "A æ Übérmensch på høyeste nivå! И я люблю PHP! есть. ﬁ ¦"
	for _, c := range []struct {
		in   string
		opts []SlugOption
		want string
	}{
		{fox, nil, "Foo-Bar-Not-just-for-breakfast-any-more"},
		{fox, []SlugOption{SlugReplacement("_")}, "Foo_Bar_Not_just_for_breakfast_any_more"},
		{fox, []SlugOption{SlugReplacement("+")}, "Foo+Bar+Not+just+for+breakfast+any+more"},
		{mixed, nil, "A-ae-Ubermensch-pa-hoyeste-niva-I-a-lublu-PHP-est-fi"},
		{mixed, []SlugOption{SlugTransliterator(LatinASCII)}, "A-ae-Ubermensch-pa-hoyeste-niva-И-я-люблю-PHP-есть-fi"},
		{"Äpfel Über Öl grün ärgert groß öko", nil, "Apfel-Uber-Ol-grun-argert-gross-oko"},
		{"The truth - and- more- news", nil, "The-truth-and-more-news"},
		{"The truth: and more news", nil, "The-truth-and-more-news"},
		{"La langue française est un attribut de souveraineté en France", nil, "La-langue-francaise-est-un-attribut-de-souverainete-en-France"},
		{"!@$#exciting stuff! - what !@-# was that?", nil, "exciting-stuff-what-was-that"},
		{"20% of profits went to me!", nil, "20-of-profits-went-to-me"},
		{"#this melts your face1#2#3", nil, "this-melts-your-face1-2-3"},
		{"controller/action/りんご/1", []SlugOption{SlugTransliterator(nil)}, "controller-action-りんご-1"},
		{"の話が出たので大丈夫かなあと", []SlugOption{SlugTransliterator(nil)}, "の話が出たので大丈夫かなあと"},
		{"posts/view/한국어/page:1/sort:asc", []SlugOption{SlugTransliterator(nil)}, "posts-view-한국어-page-1-sort-asc"},
		{"non breaking space", nil, "non-breaking-space"},
		{fox, []SlugOption{SlugReplacement("")}, "FooBarNotjustforbreakfastanymore"},
		{"clean!_me.tar.gz", []SlugOption{SlugPreserve(".")}, "clean-me.tar.gz"},
		{"cl#ean(me", nil, "cl-ean-me"},
		{"cl#e|an(me.jpg", []SlugOption{SlugPreserve(".")}, "cl-e-an-me.jpg"},
		{fox, []SlugOption{SlugPreserve(" ")}, "Foo Bar- Not just for breakfast any-more"},
		{"Foo Bar: Not just for (breakfast) any-more", []SlugOption{SlugPreserve(" ()")}, "Foo Bar- Not just for (breakfast) any-more"},
	} {
		if got := Slug(c.in, c.opts...); got != c.want {
			t.Errorf("Slug(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Text from a request may not be valid UTF-8; PHP's preg_replace fails on
// it and the slug is empty, never mangled bytes in a URL.
func TestSlugInvalidUTF8(t *testing.T) {
	if got := Slug("ab\xffcd"); got != "" {
		t.Errorf("Slug of invalid UTF-8 = %q, want empty", got)
	}
}

// The default transliterator keeps what ASCII can spell and drops the
// rest of the U+0080..U+7FFF range, so a slug never carries stray
// symbols.
func TestTransliterateLatinAndCyrillic(t *testing.T) {
	for in, want := range map[string]string{
		"A æ Übérmensch på høyeste nivå! И я люблю PHP! ест. ﬁ ¦":       "A ae Ubermensch pa hoyeste niva! I a lublu PHP! est. fi ",
		"La langue française est un attribut de souveraineté en France": "La langue francaise est un attribut de souverainete en France",
		"!@$#exciting stuff! - what !@-# was that?":                     "!@$#exciting stuff! - what !@-# was that?",
		"non breaking space":                       "non breaking space",
		"Crème Brûlée “quoted” – dash":             `Creme Brulee "quoted" - dash`,
		"Foo Bar: Not just for breakfast any-more": "Foo Bar: Not just for breakfast any-more",
	} {
		if got := Transliterate(in); got != want {
			t.Errorf("Transliterate(%q) = %q, want %q", in, got, want)
		}
	}
}

func FuzzSlug(f *testing.F) {
	f.Add("Hello, World! It's 2026", "-")
	f.Add("Crème Brûlée", "_")
	f.Fuzz(func(t *testing.T, s, repl string) {
		got := Slug(s, SlugReplacement(repl))
		if !utf8.ValidString(got) {
			t.Fatalf("Slug(%q) = %q is not valid UTF-8", s, got)
		}
	})
}
