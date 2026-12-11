package utility

import (
	"math"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Review 150: a HighlightRegex pattern without %s, or one in which the
// phrase group may sit out a match, must not panic in HTML mode: the
// pattern is the developer's, but the text and phrases usually come from a
// search request.
func TestHighlightHTMLCustomPatternNoPanic(t *testing.T) {
	cases := []struct {
		name, text, pattern, want string
	}{
		{"no phrase group", "a foo b", "(?i)foo", `a <b>foo</b> b`},
		{"phrase group sits out", "a foo b", "(?i)foo|%s", `a <b>foo</b> b`},
		{"phrase group still checked", `<a title="x">x</a>`, "(?i)foo|%s", `<a title="x"><b>x</b></a>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Highlight(c.text, []string{"x"}, HighlightRegex(c.pattern), HighlightHTML(true), HighlightFormat(`<b>\0</b>`))
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Review 150: PHP's str_replace leaves the subject alone for an empty
// search string, so an empty delimiter splits only at spaces; strings.ReplaceAll
// put a space between every character.
func TestHumanizeCamelizeEmptyDelimiter(t *testing.T) {
	if got := Humanize("abc def", ""); got != "Abc Def" {
		t.Errorf("Humanize = %q, want %q", got, "Abc Def")
	}
	if got := Camelize("abc", ""); got != "Abc" {
		t.Errorf("Camelize = %q, want %q", got, "Abc")
	}
}

// REV-60: WrapBlock with HardWrap and an indent of Width-1 or more characters
// must not panic.
func TestWrapBlockHardWrapWideIndentNoPanic(t *testing.T) {
	for _, indent := range []string{"   ", "    ", "        "} {
		got := WrapBlock("abcdefghij", WrapOptions{
			Width:    4,
			HardWrap: true,
			Indent:   indent,
		})
		if got == "" {
			t.Errorf("WrapBlock(indent=%q) returned empty string", indent)
		}
		for _, line := range strings.Split(got, "\n") {
			if !strings.HasPrefix(line, indent) {
				t.Errorf("line %q does not start with indent %q", line, indent)
			}
		}
	}
}

// REV-60: Tokenize, WordWrap/Wrap, and Excerpt must run in linear time on 1 MB inputs.
func TestLinearTimeTextOps(t *testing.T) {
	t.Run("Tokenize 1MB commas", func(t *testing.T) {
		in := strings.Repeat(",", 1<<20)
		start := time.Now()
		got := Tokenize(in, ",", "(", ")")
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Tokenize took %v, want < 1s", elapsed)
		}
		if len(got) != (1<<20)+1 {
			t.Fatalf("len(Tokenize) = %d, want %d", len(got), (1<<20)+1)
		}
	})

	t.Run("WordWrap 1MB text", func(t *testing.T) {
		in := strings.Repeat("word ", 200_000) // 1 MB
		start := time.Now()
		got := WordWrap(in, 72, "\n", false)
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("WordWrap took %v, want < 1s", elapsed)
		}
		if len(got) == 0 {
			t.Fatal("WordWrap returned empty string")
		}
	})

	t.Run("WordWrap cut 1MB text", func(t *testing.T) {
		in := strings.Repeat("abcdef", 170_000) // >1 MB
		start := time.Now()
		got := WordWrap(in, 72, "\n", true)
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("WordWrap(cut) took %v, want < 1s", elapsed)
		}
		if len(got) == 0 {
			t.Fatal("WordWrap(cut) returned empty string")
		}
	})

	t.Run("Excerpt worst-case 1MB", func(t *testing.T) {
		in := strings.Repeat("a", 1<<20)
		phrase := strings.Repeat("A", 1<<19) + "b"
		start := time.Now()
		got := Excerpt(in, phrase, 10, "...")
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("Excerpt took %v, want < 1s", elapsed)
		}
		if got != "aaaaaaaaaa..." {
			t.Fatalf("Excerpt = %q, want %q", got, "aaaaaaaaaa...")
		}
	})
}

// REV-60: MaskPartialRegex with leading+trailing overflowing int must not panic.
func TestMaskPartialRegexOverflowNoPanic(t *testing.T) {
	re := regexp.MustCompile(`secret`)
	got, err := MaskPartialRegex("my secret value", []*regexp.Regexp{re}, math.MaxInt, math.MaxInt, "*")
	if err != nil {
		t.Fatal(err)
	}
	if got != "my secret value" {
		t.Errorf("got %q, want unchanged", got)
	}
	got, err = MaskPartialRegex("my secret value", []*regexp.Regexp{re}, math.MaxInt, 1, "*")
	if err != nil {
		t.Fatal(err)
	}
	if got != "my secret value" {
		t.Errorf("got %q, want unchanged", got)
	}
}

// REV-60: InflectorRules returns an error for an invalid pattern or kind and
// quotes uninflected words instead of panicking.
func TestInflectorRulesErrorsAndQuotedUninflected(t *testing.T) {
	t.Cleanup(ResetInflector)

	if err := InflectorRules(InflectPlural, []InflectionRule{{Pattern: "[invalid", Replacement: "x"}}, false); err == nil {
		t.Error("expected error for invalid plural pattern")
	}
	if err := InflectorRules(InflectSingular, []InflectionRule{{Pattern: "(unclosed", Replacement: "x"}}, false); err == nil {
		t.Error("expected error for invalid singular pattern")
	}
	if err := InflectorRules(InflectionKind(99), nil, false); err == nil {
		t.Error("expected error for unknown InflectionKind")
	}
	// Rules remain intact after errors.
	if got := Pluralize("cat"); got != "cats" {
		t.Errorf("Pluralize(cat) = %q, want cats", got)
	}
	// Uninflected words containing regex metacharacters are quoted rather than panicking.
	if err := InflectorRules(InflectUninflected, []InflectionRule{{Pattern: "c++"}, {Pattern: "foo(bar"}}, false); err != nil {
		t.Fatalf("InflectUninflected with metacharacters failed: %v", err)
	}
	if got := Pluralize("c++"); got != "c++" {
		t.Errorf("Pluralize(c++) = %q, want c++", got)
	}
	if got := Pluralize("foo(bar"); got != "foo(bar" {
		t.Errorf("Pluralize(foo(bar) = %q, want foo(bar", got)
	}
}

type nilTestStringer struct{ v string }

func (n *nilTestStringer) String() string { return n.v }

// REV-60: a typed-nil fmt.Stringer value in Insert must not panic.
func TestInsertTypedNilStringer(t *testing.T) {
	var s *nilTestStringer
	got, err := Insert("hello :name!", map[string]any{"name": s})
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello !" {
		t.Errorf("Insert = %q, want %q", got, "hello !")
	}
}
