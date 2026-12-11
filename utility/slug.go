package utility

import (
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Transliterator turns text into other text, as an ICU transliterator
// does for Text::transliterate. Slug uses one before it replaces what is
// not a letter or a digit.
type Transliterator func(string) string

var defaultTransliterator atomic.Pointer[Transliterator]

// SetTransliterator sets the process-wide transliterator that Transliterate
// and Slug use when no SlugTransliterator is given (CakePHP's
// Text::setTransliterator). It is safe to call concurrently with them; nil
// restores AnyLatinASCII.
func SetTransliterator(t Transliterator) {
	if t == nil {
		defaultTransliterator.Store(nil)
		return
	}
	defaultTransliterator.Store(&t)
}

// CurrentTransliterator returns the transliterator installed with
// SetTransliterator, or nil when none is (Text::getTransliterator); then
// AnyLatinASCII is used.
func CurrentTransliterator() Transliterator {
	if t := defaultTransliterator.Load(); t != nil {
		return *t
	}
	return nil
}

// Transliterate applies the default transliterator to s (Text::transliterate
// without an argument): the one installed with SetTransliterator, or
// AnyLatinASCII.
func Transliterate(s string) string {
	if t := CurrentTransliterator(); t != nil {
		return t(s)
	}
	return AnyLatinASCII(s)
}

// AnyLatinASCII is gocake's built-in default transliterator, CakePHP's
// "Any-Latin; Latin-ASCII; [\u0080-\u7fff] remove": Cyrillic becomes
// Latin, Latin letters lose their accents (LatinASCII), and whatever is
// left between U+0080 and U+7FFF is removed. Of ICU's Any-Latin only the
// Cyrillic script is ported; other scripts in that range are removed and
// those above it are kept (see specs/utility.md).
func AnyLatinASCII(s string) string {
	s = LatinASCII(cyrillicLatin(s))
	return strings.Map(func(r rune) rune {
		if r >= 0x80 && r <= 0x7fff {
			return -1
		}
		return r
	}, s)
}

// LatinASCII is ICU's Latin-ASCII transliterator: accented Latin letters
// become their base letter (é → e), ligatures and letters without a
// decomposition get their ASCII spelling (æ → ae, ß → ss, ø → o), and
// typographic punctuation becomes its ASCII form. Other scripts are left
// as they are.
func LatinASCII(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if rep, ok := latinASCIISpecial[r]; ok {
			sb.WriteString(rep)
			continue
		}
		if r < utf8.RuneSelf || !unicode.In(r, unicode.Latin, unicode.Common, unicode.Inherited) {
			sb.WriteRune(r)
			continue
		}
		for _, d := range norm.NFKD.String(string(r)) {
			if !unicode.Is(unicode.Mn, d) {
				sb.WriteRune(d)
			}
		}
	}
	return sb.String()
}

// latinASCIISpecial holds what Latin-ASCII maps without a Unicode
// decomposition.
var latinASCIISpecial = map[rune]string{
	'Æ': "AE", 'æ': "ae", 'Ð': "D", 'ð': "d", 'Ø': "O", 'ø': "o",
	'Þ': "TH", 'þ': "th", 'ß': "ss", 'Đ': "D", 'đ': "d", 'Ħ': "H",
	'ħ': "h", 'ı': "i", 'ĸ': "q", 'Ł': "L", 'ł': "l", 'Ŋ': "N",
	'ŋ': "n", 'Œ': "OE", 'œ': "oe", 'Ŧ': "T", 'ŧ': "t", 'ẞ': "SS",
	'‘': "'", '’': "'", '‚': "'", '‛': "'",
	'“': `"`, '”': `"`, '„': `"`, '‟': `"`,
	'‐': "-", '‑': "-", '‒': "-", '–': "-", '—': "-",
	'―': "-", '«': "<<", '»': ">>", '‹': "<", '›': ">",
}

// cyrillicLatin is ICU's Cyrillic-Latin, already followed by Latin-ASCII
// (ICU writes ž, č, â, ... which Latin-ASCII reduces to these letters).
// The hard and soft signs become modifier primes that the default
// transliterator removes, so they map to nothing here.
func cyrillicLatin(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if rep, ok := cyrillic[r]; ok {
			sb.WriteString(rep)
			continue
		}
		if lower, ok := cyrillic[unicode.ToLower(r)]; ok && unicode.IsUpper(r) {
			sb.WriteString(strings.ToUpper(lower))
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

var cyrillic = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'ґ': "g", 'ѓ': "g", 'д': "d",
	'ђ': "d", 'е': "e", 'ё': "e", 'є': "e", 'ж': "z", 'з': "z", 'ѕ': "z",
	'и': "i", 'і': "i", 'ї': "i", 'й': "j", 'ј': "j", 'к': "k", 'ќ': "k",
	'л': "l", 'љ': "l", 'м': "m", 'н': "n", 'њ': "n", 'о': "o", 'п': "p",
	'р': "r", 'с': "s", 'т': "t", 'ћ': "c", 'у': "u", 'ў': "u", 'ф': "f",
	'х': "h", 'ц': "c", 'ч': "c", 'џ': "d", 'ш': "s", 'щ': "s", 'ъ': "",
	'ы': "y", 'ь': "", 'э': "e", 'ю': "u", 'я': "a",
}

// SlugOption changes how Slug works.
type SlugOption func(*slugOptions)

type slugOptions struct {
	replacement    string
	transliterator Transliterator
	preserve       string
}

// SlugReplacement sets what replaces each run of other characters; the
// default is "-". An empty replacement removes them.
func SlugReplacement(r string) SlugOption {
	return func(o *slugOptions) { o.replacement = r }
}

// SlugTransliterator sets the transliterator Slug applies first; nil
// turns transliteration off (CakePHP's transliteratorId false).
func SlugTransliterator(t Transliterator) SlugOption {
	return func(o *slugOptions) { o.transliterator = t }
}

// SlugPreserve keeps the given characters as they are ("." for file
// names).
func SlugPreserve(chars string) SlugOption {
	return func(o *slugOptions) { o.preserve = chars }
}

// Slug returns a URL-safe version of s, Text::slug: s is transliterated
// (by Transliterate, the default transliterator, unless SlugTransliterator
// is given), every character that is not a letter, a
// decimal digit or preserved becomes the replacement, runs of the
// replacement collapse to one, and none is left at either end. The case
// is kept. Text or options that are not valid UTF-8 give "", as PHP's
// preg_replace fails on them.
func Slug(s string, opts ...SlugOption) string {
	o := slugOptions{replacement: "-", transliterator: Transliterate}
	for _, opt := range opts {
		opt(&o)
	}
	if !utf8.ValidString(s) || !utf8.ValidString(o.replacement) || !utf8.ValidString(o.preserve) {
		return ""
	}
	if o.transliterator != nil {
		s = o.transliterator(s)
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		if unicode.In(r, unicode.Ll, unicode.Lm, unicode.Lo, unicode.Lt, unicode.Lu, unicode.Nd) || strings.ContainsRune(o.preserve, r) {
			sb.WriteRune(r)
			continue
		}
		sb.WriteString(o.replacement)
	}
	s = sb.String()
	if o.replacement == "" {
		return s
	}
	isRepl := func(r rune) bool { return strings.ContainsRune(o.replacement, r) }
	s = strings.TrimFunc(s, isRepl)
	// Collapse runs of replacement characters.
	sb.Reset()
	inRun := false
	for _, r := range s {
		if isRepl(r) {
			if !inRun {
				sb.WriteString(o.replacement)
			}
			inRun = true
			continue
		}
		inRun = false
		sb.WriteRune(r)
	}
	return sb.String()
}
