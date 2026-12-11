package utility

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// DefaultHighlightFormat is the markup Highlight puts around a phrase
// unless HighlightFormat says otherwise; \1 is the phrase as found.
const DefaultHighlightFormat = `<span class="highlight">\1</span>`

// ErrHighlightFormat is returned by Highlight when it is given several
// formats but not one for each phrase.
var ErrHighlightFormat = errors.New("utility: highlight needs one format, or one per phrase")

// HighlightOption configures Highlight.
type HighlightOption func(*highlightConfig)

type highlightConfig struct {
	formats []string
	html    bool
	regex   string
	limit   int
}

// HighlightFormat sets the markup that replaces a phrase: one format for
// every phrase, or one per phrase in the same order. In a format, \1, $1
// and ${1} stand for the phrase as found (any group of the HighlightRegex
// pattern can be named by number), and a backslash before \ or $ makes it
// literal.
func HighlightFormat(formats ...string) HighlightOption {
	return func(c *highlightConfig) { c.formats = formats }
}

// HighlightHTML(true) leaves the inside of tags alone: a phrase in an
// attribute or a tag name is not highlighted.
func HighlightHTML(on bool) HighlightOption {
	return func(c *highlightConfig) { c.html = on }
}

// HighlightRegex sets the pattern a phrase is searched with, a Go regular
// expression in which %s stands for the quoted phrase (as a group) and %%
// for a percent sign. The default, "(?i)%s", ignores case;
// `(?i)\b%s\b` matches whole words only.
func HighlightRegex(pattern string) HighlightOption {
	return func(c *highlightConfig) { c.regex = pattern }
}

// HighlightLimit highlights at most n occurrences of each phrase; a
// negative n, the default, means all of them.
func HighlightLimit(n int) HighlightOption {
	return func(c *highlightConfig) { c.limit = n }
}

// Highlight puts markup around each occurrence of the phrases in text,
// phrase by phrase in order. Empty phrases are skipped, so no phrases (or
// only empty ones) give text unchanged. The error is ErrHighlightFormat,
// or the regexp error of a HighlightRegex pattern that does not compile.
func Highlight(text string, phrases []string, opts ...HighlightOption) (string, error) {
	c := highlightConfig{formats: []string{DefaultHighlightFormat}, regex: "(?i)%s", limit: -1}
	for _, o := range opts {
		o(&c)
	}
	if len(c.formats) != 1 && len(c.formats) != len(phrases) {
		return "", fmt.Errorf("%w: %d formats for %d phrases", ErrHighlightFormat, len(c.formats), len(phrases))
	}
	for i, phrase := range phrases {
		if phrase == "" {
			continue
		}
		format := c.formats[0]
		if len(c.formats) > 1 {
			format = c.formats[i]
		}
		pattern, err := phpfmt.Sprintf(c.regex, "(?P<gocakephrase>"+regexp.QuoteMeta(phrase)+")")
		if err != nil {
			return "", fmt.Errorf("utility: highlight pattern: %w", err)
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return "", fmt.Errorf("utility: highlight pattern: %w", err)
		}
		text = highlightReplace(text, re, format, c.limit, c.html)
	}
	return text, nil
}

// highlightReplace replaces up to limit matches of re (all when limit is
// negative) with format expanded as a PHP preg_replace replacement. With
// html, a match whose phrase starts or ends inside a tag is passed over
// (CakePHP's (?![^<]+>) around the phrase; RE2 has no look-ahead).
func highlightReplace(text string, re *regexp.Regexp, format string, limit int, html bool) string {
	group := re.SubexpIndex("gocakephrase")
	var b strings.Builder
	last, done := 0, 0
	for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
		if limit >= 0 && done >= limit {
			break
		}
		// CakePHP's look-ahead sits around the phrase only: a pattern
		// without %s, or a match the phrase group took no part in, is
		// not checked.
		if html && group >= 0 && m[2*group] >= 0 &&
			(insideTag(text, m[2*group]) || insideTag(text, m[2*group+1])) {
			continue
		}
		b.WriteString(text[last:m[0]])
		b.WriteString(expandPHPReplacement(format, text, m))
		last = m[1]
		done++
	}
	b.WriteString(text[last:])
	return b.String()
}

// insideTag reports whether `[^<]+>` matches at pos: a '>' follows pos,
// after at least one character, with no '<' before it.
func insideTag(s string, pos int) bool {
	rest := s[pos:]
	if lt := strings.IndexByte(rest, '<'); lt >= 0 {
		rest = rest[:lt]
	}
	return len(rest) > 1 && strings.IndexByte(rest[1:], '>') >= 0
}

// expandPHPReplacement expands a preg_replace replacement: \N, \NN, $N,
// $NN and ${N}/${NN} are the groups of match m in s (a group that did not
// take part, or does not exist, is empty), and a backslash before \ or $
// is dropped and makes that character literal.
func expandPHPReplacement(format, s string, m []int) string {
	var out []byte
	escaped := false
	for i := 0; i < len(format); {
		c := format[i]
		if c == '\\' || c == '$' {
			if escaped {
				out[len(out)-1] = c
				escaped = false
				i++
				continue
			}
			if n, next, ok := phpBackref(format, i); ok {
				if n < len(m)/2 && m[2*n] >= 0 {
					out = append(out, s[m[2*n]:m[2*n+1]]...)
				}
				i = next
				continue
			}
		}
		out = append(out, c)
		escaped = c == '\\'
		i++
	}
	return string(out)
}

// phpBackref is PHP's preg_get_backref: the group number of a reference
// at format[i] and the index after it.
func phpBackref(format string, i int) (n, next int, ok bool) {
	j := i + 1
	braced := false
	if format[i] == '$' && j < len(format) && format[j] == '{' {
		braced = true
		j++
	}
	if j >= len(format) || !isDigit(format[j]) {
		return 0, 0, false
	}
	n = int(format[j] - '0')
	j++
	if j < len(format) && isDigit(format[j]) {
		n = n*10 + int(format[j]-'0')
		j++
	}
	if braced {
		if j >= len(format) || format[j] != '}' {
			return 0, 0, false
		}
		j++
	}
	return n, j, true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
