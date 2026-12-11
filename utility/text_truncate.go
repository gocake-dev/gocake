package utility

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// Ellipsis is what Truncate, Tail and Excerpt mark a cut with unless told
// otherwise (CakePHP's default '…').
const Ellipsis = "…"

// TruncateOption configures Truncate, TruncateByWidth and Tail.
type TruncateOption func(*truncateConfig)

type truncateConfig struct {
	ellipsis  string
	exact     bool
	html      bool
	trimWidth bool
}

// TruncateEllipsis sets the text that marks the cut; "" marks nothing. The
// default is Ellipsis. It counts towards the length.
func TruncateEllipsis(s string) TruncateOption {
	return func(c *truncateConfig) { c.ellipsis = s }
}

// TruncateExact(false) cuts at a word boundary instead of inside a word
// (the default cuts exactly at the length).
func TruncateExact(exact bool) TruncateOption {
	return func(c *truncateConfig) { c.exact = exact }
}

// TruncateHTML(true) treats the text as HTML: tags do not count towards
// the length, an entity counts as the character it stands for and is never
// cut, and the tags left open by the cut are closed after the ellipsis.
// The text of style and script elements does not count. Tail ignores it.
func TruncateHTML(on bool) TruncateOption {
	return func(c *truncateConfig) { c.html = on }
}

// TruncateTrimWidth(true) measures the length as display width (East
// Asian wide and fullwidth characters count two) instead of characters.
// Tail ignores it.
func TruncateTrimWidth(on bool) TruncateOption {
	return func(c *truncateConfig) { c.trimWidth = on }
}

func newTruncateConfig(opts []TruncateOption) truncateConfig {
	c := truncateConfig{ellipsis: Ellipsis, exact: true}
	for _, o := range opts {
		o(&c)
	}
	return c
}

// StringWidth is the display width of s in a terminal (PHP's
// mb_strwidth): East Asian wide and fullwidth characters count two, every
// other character one.
func StringWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runeWidth(r)
	}
	return n
}

func runeWidth(r rune) int {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	default:
		return 1
	}
}

// Tail cuts text from the start so that it is at most length characters
// long, ellipsis included, and puts the ellipsis in front. With
// TruncateExact(false) it does not start inside a word.
func Tail(text string, length int, opts ...TruncateOption) string {
	c := newTruncateConfig(opts)
	runes := []rune(text)
	if len(runes) <= length {
		return text
	}
	start := len(runes) - length + utf8.RuneCountInString(c.ellipsis)
	truncated := mbSubstr(runes, start, len(runes))
	if !c.exact {
		r := []rune(truncated)
		if at := indexRuneFrom(r, ' ', 0); at >= 0 {
			truncated = phpTrim(string(r[at:]))
		} else {
			truncated = ""
		}
	}
	return c.ellipsis + truncated
}

// TruncateByWidth is Truncate measuring display width
// (TruncateTrimWidth(true)).
func TruncateByWidth(text string, length int, opts ...TruncateOption) string {
	return Truncate(text, length, append([]TruncateOption{TruncateTrimWidth(true)}, opts...)...)
}

var (
	truncateTagPattern  = regexp.MustCompile(`(</?([\w+-]+)[^>]*>)?([^<>]*)`)
	truncateVoidElement = regexp.MustCompile(`(?i)^(area|base|basefont|br|col|embed|frame|hr|img|input|isindex|link|meta|param|source|track|wbr)$`)
	truncateOpenTag     = regexp.MustCompile(`<[\w-]+[^>]*>`)
	truncateCloseTag    = regexp.MustCompile(`</([\w-]+)[^>]*>`)
	truncateHTMLNoCount = []string{"style", "script"}
	textEntityPattern   = regexp.MustCompile(`(?i)&[0-9a-z]{2,8};|&#[0-9]{1,7};|&#x[0-9a-f]{1,6};`)
)

// Truncate cuts text so that it is at most length characters long,
// ellipsis included, and ends it with the ellipsis. A text that fits is
// returned as it is. See the TruncateOption functions for cutting at word
// boundaries, HTML and display width.
func Truncate(text string, length int, opts ...TruncateOption) string {
	c := newTruncateConfig(opts)
	m := textMeasure{html: c.html, trimWidth: c.trimWidth}
	var prefix strings.Builder
	suffix := c.ellipsis
	var ellipsisLength int
	if c.html {
		ellipsisLength = m.strlen(stripTags(c.ellipsis))
		var openTags []string // innermost last
		truncateLength, totalLength := 0, 0
		truncated := ""
		for _, tag := range truncateTagPattern.FindAllStringSubmatch(text, -1) {
			contentLength := 0
			if !slices.Contains(truncateHTMLNoCount, tag[2]) {
				contentLength = m.strlen(tag[3])
			}
			if truncated == "" {
				if !truncateVoidElement.MatchString(tag[2]) {
					if truncateOpenTag.MatchString(tag[0]) {
						openTags = append(openTags, tag[2])
					} else if closing := truncateCloseTag.FindStringSubmatch(tag[0]); closing != nil {
						if at := lastIndexString(openTags, closing[1]); at >= 0 {
							openTags = slices.Delete(openTags, at, at+1)
						}
					}
				}
				prefix.WriteString(tag[1])
				if totalLength+contentLength+ellipsisLength > length {
					truncated = tag[3]
					truncateLength = length - totalLength
				} else {
					prefix.WriteString(tag[3])
				}
			}
			totalLength += contentLength
			if totalLength > length {
				break
			}
		}
		if totalLength <= length {
			return text
		}
		text, length = truncated, truncateLength
		for _, tag := range slices.Backward(openTags) {
			suffix += "</" + tag + ">"
		}
	} else {
		if m.strlen(text) <= length {
			return text
		}
		ellipsisLength = m.strlen(c.ellipsis)
	}

	result := m.substr(text, 0, length-ellipsisLength)
	if !c.exact {
		if m.substr(text, length-ellipsisLength, 1) != " " {
			result = removeLastWord(result)
		}
		// Without a word to keep, the ellipsis is not counted in the cut.
		if result == "" {
			result = m.substr(text, 0, length)
		}
	}
	return prefix.String() + result + suffix
}

func lastIndexString(list []string, s string) int {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i] == s {
			return i
		}
	}
	return -1
}

// removeLastWord drops the text from the last space on, unless that last
// word holds a full-width character (a language written without spaces);
// without a space it gives "".
func removeLastWord(text string) string {
	r := []rune(text)
	at := lastIndexRune(r, ' ')
	if at < 0 {
		return ""
	}
	if last := r[at:]; StringWidth(string(last)) == len(last) {
		return string(r[:at])
	}
	return text
}

// textMeasure counts and cuts text as CakePHP's Text::_strlen and
// Text::_substr do: in characters or in display width, and with HTML
// entities as the characters they stand for.
type textMeasure struct {
	html      bool
	trimWidth bool
}

// toEnd is a substr length that reaches the end of any text (PHP's null).
const toEnd = int(^uint(0) >> 1)

func (m textMeasure) count(s string) int {
	if m.trimWidth {
		return StringWidth(s)
	}
	return utf8.RuneCountInString(s)
}

func (m textMeasure) strlen(s string) int {
	if !m.html {
		return m.count(s)
	}
	return m.count(textEntityPattern.ReplaceAllStringFunc(s, func(entity string) string {
		return strings.Repeat(" ", m.count(decodeEntity(entity)))
	}))
}

func (m textMeasure) substr(text string, start, length int) string {
	maxPosition := textMeasure{html: m.html}.strlen(text)
	if start < 0 {
		start = max(start+maxPosition, 0)
	}
	if start >= maxPosition {
		return ""
	}
	if length < 0 {
		text = m.substr(text, start, toEnd)
		start = 0
		length += m.strlen(text)
	}
	if length <= 0 {
		return ""
	}
	if !m.html {
		return m.cut(text, start, length)
	}

	totalOffset, totalLength := 0, 0
	var result strings.Builder
	for _, part := range splitEntities(text) {
		offset := 0
		if totalOffset < start {
			n := textMeasure{html: true}.strlen(part)
			if totalOffset+n <= start {
				totalOffset += n
				continue
			}
			offset = start - totalOffset
			totalOffset = start
		}
		n := m.strlen(part)
		if offset != 0 || totalLength+n > length {
			if textEntityPattern.MatchString(part) && strings.HasPrefix(part, "&") && decodeEntity(part) != part {
				// An entity cannot be cut.
				continue
			}
			part = m.cut(part, offset, length-totalLength)
			n = m.strlen(part)
		}
		result.WriteString(part)
		totalLength += n
		if totalLength >= length {
			break
		}
	}
	return result.String()
}

// cut is mb_substr, or mb_strimwidth when measuring width: length
// characters, or as many as fit in length columns, from character start.
func (m textMeasure) cut(s string, start, length int) string {
	r := []rune(s)
	if start > len(r) {
		return ""
	}
	r = r[start:]
	if !m.trimWidth {
		return string(r[:min(length, len(r))])
	}
	w := 0
	for i, c := range r {
		w += runeWidth(c)
		if w > length {
			return string(r[:i])
		}
	}
	return string(r)
}

// splitEntities splits text into its entities and the text between them,
// leaving out empty pieces (preg_split with DELIM_CAPTURE and NO_EMPTY).
func splitEntities(text string) []string {
	var parts []string
	last := 0
	for _, loc := range textEntityPattern.FindAllStringIndex(text, -1) {
		if loc[0] > last {
			parts = append(parts, text[last:loc[0]])
		}
		parts = append(parts, text[loc[0]:loc[1]])
		last = loc[1]
	}
	if last < len(text) {
		parts = append(parts, text[last:])
	}
	return parts
}

// decodeEntity decodes one entity matched by textEntityPattern as PHP's
// html_entity_decode with ENT_HTML5 | ENT_QUOTES does; an unknown name or
// a code point HTML5 does not allow is left as it is.
func decodeEntity(entity string) string {
	if strings.HasPrefix(entity, "&#") {
		digits, base := entity[2:len(entity)-1], 10
		if digits != "" && (digits[0] == 'x' || digits[0] == 'X') {
			digits, base = digits[1:], 16
		}
		cp, err := strconv.ParseInt(digits, base, 32)
		if err != nil || !html5CodePointAllowed(cp) {
			return entity
		}
		return string(rune(cp))
	}
	decoded := html.UnescapeString(entity)
	// html.UnescapeString also decodes a legacy name that only starts the
	// match ("&ampx;" gives "&x;"); a whole name decodes to one or two
	// characters, a prefix leaves at least three.
	if utf8.RuneCountInString(decoded) > 2 {
		return entity
	}
	return decoded
}

// html5CodePointAllowed is PHP's unicode_cp_is_allowed for HTML5.
func html5CodePointAllowed(cp int64) bool {
	return (cp >= 0x20 && cp <= 0x7E) ||
		(cp >= 0x09 && cp <= 0x0D && cp != 0x0B) ||
		(cp >= 0xA0 && cp <= 0xD7FF) ||
		(cp >= 0xE000 && cp <= 0x10FFFF && cp&0xFFFF < 0xFFFE && (cp < 0xFDD0 || cp > 0xFDEF))
}

// stripTags removes tags, comments and processing instructions from s as
// PHP's strip_tags does without allowed tags: a '<' followed by white
// space is text, quotes inside a tag hide '<' and '>', and '<' inside a tag
// nests.
func stripTags(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '<' {
			b.WriteByte(s[i])
			i++
			continue
		}
		if i+1 < len(s) && isPHPSpace(s[i+1]) {
			b.WriteByte('<')
			i++
			continue
		}
		var end int
		switch {
		case strings.HasPrefix(s[i:], "<!--"):
			end = strings.Index(s[i+4:], "-->")
			if end >= 0 {
				end += i + 4 + 3
			}
		case strings.HasPrefix(s[i:], "<?"):
			end = strings.Index(s[i+2:], "?>")
			if end >= 0 {
				end += i + 2 + 2
			}
		default:
			end = tagEnd(s, i)
		}
		if end < 0 {
			break
		}
		i = end
	}
	return b.String()
}

// tagEnd is the index after the '>' closing the tag that opens at s[i],
// or -1 when the tag does not close.
func tagEnd(s string, i int) int {
	depth := 0
	var quote byte
	for j := i + 1; j < len(s); j++ {
		switch c := s[j]; c {
		case '"', '\'':
			switch quote {
			case 0:
				quote = c
			case c:
				quote = 0
			}
		case '<':
			if quote == 0 && (j+1 == len(s) || !isPHPSpace(s[j+1])) {
				depth++
			}
		case '>':
			if depth > 0 {
				depth--
			} else if quote == 0 {
				return j + 1
			}
		}
	}
	return -1
}

func isPHPSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// Excerpt returns the part of text around the first occurrence of phrase
// (compared without case): radius characters on each side, with ellipsis
// where text was cut. A phrase that is not found gives the first radius
// characters and the ellipsis; an empty text or phrase gives text
// truncated to twice the radius.
func Excerpt(text, phrase string, radius int, ellipsis string) string {
	if text == "" || phrase == "" {
		return Truncate(text, radius*2, TruncateEllipsis(ellipsis))
	}
	prepend, appendix := ellipsis, ellipsis
	runes, phraseRunes := []rune(text), []rune(phrase)
	pos := indexFold(runes, phraseRunes)
	if pos < 0 {
		return mbSubstr(runes, 0, radius) + ellipsis
	}
	startPos := pos - radius
	if startPos <= 0 {
		startPos, prepend = 0, ""
	}
	endPos := pos + len(phraseRunes) + radius
	if endPos >= len(runes) {
		endPos, appendix = len(runes), ""
	}
	return prepend + mbSubstr(runes, startPos, endPos-startPos) + appendix
}

// mbSubstr is PHP's mb_substr on runes: a negative start counts from the
// end, a negative length stops that many characters before the end.
func mbSubstr(r []rune, start, length int) string {
	if start < 0 {
		start = max(len(r)+start, 0)
	}
	if start > len(r) {
		return ""
	}
	end := len(r) + length
	if length >= 0 {
		end = start + min(length, len(r)-start)
	}
	if end <= start {
		return ""
	}
	return string(r[start:end])
}

// indexFold is mb_stripos: the rune index of the first occurrence of
// needle in r under simple case folding, or -1. Uses KMP over canonical
// SimpleFold orbit representatives so worst-case time is O(len(r)+len(needle)).
func indexFold(r, needle []rune) int {
	m := len(needle)
	if m == 0 {
		return 0
	}
	if m > len(r) {
		return -1
	}
	pat := make([]rune, m)
	for i, c := range needle {
		pat[i] = canonicalFoldRune(c)
	}
	lps := make([]int, m)
	for i, length := 1, 0; i < m; {
		if pat[i] == pat[length] {
			length++
			lps[i] = length
			i++
		} else if length > 0 {
			length = lps[length-1]
		} else {
			lps[i] = 0
			i++
		}
	}
	for i, j := 0, 0; i < len(r); {
		if canonicalFoldRune(r[i]) == pat[j] {
			i++
			j++
			if j == m {
				return i - m
			}
		} else if j > 0 {
			j = lps[j-1]
		} else {
			i++
		}
	}
	return -1
}

// canonicalFoldRune maps a rune to the smallest rune in its unicode.SimpleFold
// equivalence class, so equalFoldRune(a, b) iff canonicalFoldRune(a) == canonicalFoldRune(b).
func canonicalFoldRune(r rune) rune {
	if r < 128 {
		if r >= 'a' && r <= 'z' {
			return r - ('a' - 'A')
		}
		return r
	}
	minR := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < minR {
			minR = f
		}
	}
	return minR
}
