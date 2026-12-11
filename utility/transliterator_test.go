package utility

import (
	"strings"
	"sync"
	"testing"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// starLatinASCII is the Go form of the test's ICU rules
// "$nonletter = [:^Letter:]; $nonletter → '*'; ::Latin-ASCII;".
func starLatinASCII(s string) string {
	return LatinASCII(strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) {
			return '*'
		}
		return r
	}, s))
}

// Ports: Utility/TextTest::testGetSetTransliterator
// An application sets one transliterator for every slug it makes (a
// language's own spelling rules, say) instead of passing it at each call;
// until it does, none is set and the built-in Any-Latin one applies.
func TestGetSetTransliterator(t *testing.T) {
	t.Cleanup(func() { SetTransliterator(nil) })
	if CurrentTransliterator() != nil {
		t.Fatal("CurrentTransliterator() is set before SetTransliterator")
	}
	if got := Slug("Crème brûlée"); got != "Creme-brulee" {
		t.Errorf("Slug with the built-in transliterator = %q", got)
	}

	SetTransliterator(starLatinASCII)
	cur := CurrentTransliterator()
	if cur == nil {
		t.Fatal("CurrentTransliterator() is nil after SetTransliterator")
	}
	if got := cur("a b"); got != "a*b" {
		t.Errorf("CurrentTransliterator()(%q) = %q, want the one set", "a b", got)
	}
	if got := Transliterate("Crème brûlée!"); got != "Creme*brulee*" {
		t.Errorf("Transliterate after SetTransliterator = %q", got)
	}
	// "*" is not a letter, so Slug's replacement takes its place.
	if got := Slug("Crème brûlée"); got != "Creme-brulee" {
		t.Errorf("Slug after SetTransliterator = %q", got)
	}
	// The one set replaces the built-in one: Cyrillic is no longer romanized.
	if got := Slug("И я"); got != "И-я" {
		t.Errorf("Slug(%q) after SetTransliterator = %q, want %q", "И я", got, "И-я")
	}
	// An explicit option still wins over the default.
	if got := Slug("И я", SlugTransliterator(AnyLatinASCII)); got != "I-a" {
		t.Errorf("Slug with SlugTransliterator(AnyLatinASCII) = %q", got)
	}

	SetTransliterator(nil)
	if CurrentTransliterator() != nil {
		t.Error("SetTransliterator(nil) did not restore the built-in transliterator")
	}
	if got := Transliterate("И я"); got != "I a" {
		t.Errorf("Transliterate after reset = %q, want %q", got, "I a")
	}
}

// The default is process-wide state read by every request that makes a
// slug, so setting it while slugs are being made must not race (go test
// -race checks this).
func TestSetTransliteratorConcurrent(t *testing.T) {
	t.Cleanup(func() { SetTransliterator(nil) })
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if i%2 == 0 {
					SetTransliterator(LatinASCII)
				} else {
					_ = Slug("Übermensch")
				}
			}
		}()
	}
	wg.Wait()
}

// germanUmlauts is the Go form of the ICU rules of testTransliterate's
// German row: ä, ö and ü (composed or with a combining diaeresis) become
// ae, oe and ue; a capital one is Ae before a lower-case letter and AE
// otherwise; then Latin-ASCII.
func germanUmlauts(s string) string {
	lower := map[rune]string{'ä': "ae", 'ö': "oe", 'ü': "ue"}
	upper := map[rune]string{'Ä': "AE", 'Ö': "OE", 'Ü': "UE"}
	runes := []rune(norm.NFC.String(s))
	var sb strings.Builder
	for i, r := range runes {
		if rep, ok := lower[r]; ok {
			sb.WriteString(rep)
			continue
		}
		if rep, ok := upper[r]; ok {
			if i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
				rep = rep[:1] + strings.ToLower(rep[1:])
			}
			sb.WriteString(rep)
			continue
		}
		sb.WriteRune(r)
	}
	return LatinASCII(sb.String())
}

// German readers expect Äpfel as Aepfel, not Apfel: a language's own
// rules are a Transliterator, given per call or as the default. This is
// the rules row of TextTest::testTransliterate (its Han, Kana and Hangul
// rows need ICU and are declared in specs/deviations/Utility.tsv).
func TestTransliterateGermanRules(t *testing.T) {
	t.Cleanup(func() { SetTransliterator(nil) })
	const in = "Äpfel Über Öl grün ärgert groß öko"
	const want = "Aepfel Ueber Oel gruen aergert gross oeko"
	if got := germanUmlauts(in); got != want {
		t.Errorf("germanUmlauts(%q) = %q, want %q", in, got, want)
	}
	// Decomposed umlauts (a + U+0308) follow the same rules.
	if got := germanUmlauts(norm.NFD.String(in)); got != want {
		t.Errorf("germanUmlauts(NFD) = %q, want %q", got, want)
	}
	if got := germanUmlauts("ÄÖÜ"); got != "AEOEUE" {
		t.Errorf("germanUmlauts(%q) = %q, want %q", "ÄÖÜ", got, "AEOEUE")
	}
	if got := Slug(in, SlugTransliterator(germanUmlauts)); got != "Aepfel-Ueber-Oel-gruen-aergert-gross-oeko" {
		t.Errorf("Slug with the German rules = %q", got)
	}
	SetTransliterator(germanUmlauts)
	if got := Transliterate(in); got != want {
		t.Errorf("Transliterate with the German rules as default = %q, want %q", got, want)
	}
}
