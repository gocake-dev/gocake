package utility

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// Clean methods for InsertClean (CakePHP's `clean` option of Text::insert).
const (
	// CleanText removes placeholders left in plain text, together with the
	// whitespace and the "and"/"or" joining them to their neighbours.
	CleanText = "text"
	// CleanHTML removes HTML attributes whose value holds only left-over
	// placeholders, then cleans the text as CleanText does unless
	// Clean.SkipText is set.
	CleanHTML = "html"
)

// Clean says how Insert and CleanInsert remove placeholders that no value
// replaced. The zero values of Word and Gap mean CakePHP's defaults; both
// are Go (RE2) regular expressions.
type Clean struct {
	// Method is CleanText or CleanHTML; any other value cleans nothing.
	Method string
	// Word matches a placeholder name; default `[\w,.]+`.
	Word string
	// Gap (CleanText only) matches what joins a placeholder to its
	// neighbour; default whitespace with an optional "and" or "or".
	Gap string
	// Replacement replaces each removed placeholder; default "".
	Replacement string
	// SkipText (CleanHTML only) leaves the plain-text cleaning out
	// (CakePHP's `'andText' => false`).
	SkipText bool
}

// InsertOption configures Insert and CleanInsert.
type InsertOption func(*insertConfig)

type insertConfig struct {
	before, after, escape string
	format                string
	hasFormat             bool
	clean                 *Clean
}

// InsertBefore sets what comes before a placeholder's name (default ":").
func InsertBefore(s string) InsertOption { return func(c *insertConfig) { c.before = s } }

// InsertAfter sets what comes after a placeholder's name (default "").
func InsertAfter(s string) InsertOption { return func(c *insertConfig) { c.after = s } }

// InsertEscape sets what, put in front of the before string, keeps a
// placeholder from being replaced (default `\`). Insert then removes the
// escape.
func InsertEscape(s string) InsertOption { return func(c *insertConfig) { c.escape = s } }

// InsertFormat replaces the before, after and escape strings by a regular
// expression (RE2 syntax) in which `%s` stands for the quoted name of the
// placeholder and `%%` for a percent sign. Escapes are not removed.
func InsertFormat(pattern string) InsertOption {
	return func(c *insertConfig) { c.format, c.hasFormat = pattern, true }
}

// InsertClean removes the placeholders no value replaced, as cl says.
func InsertClean(cl Clean) InsertOption { return func(c *insertConfig) { c.clean = &cl } }

func newInsertConfig(opts []InsertOption) insertConfig {
	c := insertConfig{before: ":", escape: `\`}
	for _, o := range opts {
		o(&c)
	}
	return c
}

// Insert replaces the placeholders in str (":name" by default) by the values
// of data, as CakePHP's Text::insert does: longer names are replaced before
// names they start with, values are inserted as they are (a value holding a
// placeholder is not replaced again), and an escaped placeholder ("\:name")
// is left with its escape removed. A slice, array or map value inserts "";
// nil inserts "", booleans insert "1" and "". The error reports an invalid
// regular expression given in InsertFormat or InsertClean.
func Insert(str string, data map[string]any, opts ...InsertOption) (string, error) {
	c := newInsertConfig(opts)
	if len(data) == 0 {
		return cleanInsert(str, c)
	}
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	tokens := make(map[string]string, len(keys))
	for _, k := range keys {
		sum := sha256.Sum256([]byte(k))
		token := hex.EncodeToString(sum[:16])
		tokens[k] = token
		if c.hasFormat {
			pattern, err := phpfmt.Sprintf(c.format, regexp.QuoteMeta(k))
			if err != nil {
				return "", fmt.Errorf("utility: insert format: %w", err)
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return "", fmt.Errorf("utility: insert format: %w", err)
			}
			str = re.ReplaceAllLiteralString(str, token)
			continue
		}
		str = replaceUnescaped(str, c.before+k+c.after, c.escape, token)
	}
	for _, k := range keys {
		str = strings.ReplaceAll(str, tokens[k], insertValue(data[k]))
	}
	if !c.hasFormat {
		str = strings.ReplaceAll(str, c.escape+c.before, c.before)
	}
	return cleanInsert(str, c)
}

// CleanInsert removes the placeholders Insert left in str, as the
// InsertClean option says; without it str is returned unchanged.
func CleanInsert(str string, opts ...InsertOption) (string, error) {
	return cleanInsert(str, newInsertConfig(opts))
}

const (
	defaultCleanWord = `[\w,.]+`
	defaultCleanGap  = `[\s\v]*(?:(?:and|or)[\s\v]*)?`
)

var (
	defaultCleanHTMLRe = regexp.MustCompile(`(?i)[\s\v]*[a-z]+="(` + regexp.QuoteMeta(":") + defaultCleanWord + `[\s\v]*)+"`)
	defaultCleanTextRe = regexp.MustCompile(`(` + regexp.QuoteMeta(":") + defaultCleanWord + defaultCleanGap + `|` + defaultCleanGap + regexp.QuoteMeta(":") + defaultCleanWord + `)`)
)

func cleanInsert(str string, c insertConfig) (string, error) {
	if c.clean == nil {
		return str, nil
	}
	cl := *c.clean
	if cl.Word == "" {
		cl.Word = defaultCleanWord
	}
	isDefaultBounds := c.before == ":" && c.after == ""
	switch cl.Method {
	case CleanHTML:
		var re *regexp.Regexp
		if isDefaultBounds && cl.Word == defaultCleanWord {
			re = defaultCleanHTMLRe
		} else {
			var err error
			before, after := regexp.QuoteMeta(c.before), regexp.QuoteMeta(c.after)
			re, err = regexp.Compile(`(?i)[\s\v]*[a-z]+="(` + before + cl.Word + after + `[\s\v]*)+"`)
			if err != nil {
				return "", fmt.Errorf("utility: clean insert: %w", err)
			}
		}
		str = re.ReplaceAllLiteralString(str, cl.Replacement)
		if !cl.SkipText {
			c.clean = &Clean{Method: CleanText}
			return cleanInsert(str, c)
		}
	case CleanText:
		if cl.Gap == "" {
			cl.Gap = defaultCleanGap
		}
		var re *regexp.Regexp
		if isDefaultBounds && cl.Word == defaultCleanWord && cl.Gap == defaultCleanGap {
			re = defaultCleanTextRe
		} else {
			var err error
			before, after := regexp.QuoteMeta(c.before), regexp.QuoteMeta(c.after)
			placeholder := before + cl.Word + after
			re, err = regexp.Compile(`(` + placeholder + cl.Gap + `|` + cl.Gap + placeholder + `)`)
			if err != nil {
				return "", fmt.Errorf("utility: clean insert: %w", err)
			}
		}
		str = re.ReplaceAllLiteralString(str, cl.Replacement)
	}
	return str, nil
}

// replaceUnescaped replaces every needle in s that does not directly follow
// escape by repl (PHP's `/(?<!escape)needle/`; RE2 has no look-behind). An
// empty escape matches everywhere, so nothing is replaced, as in PHP.
func replaceUnescaped(s, needle, escape, repl string) string {
	if needle == "" {
		return s
	}
	var b strings.Builder
	last, pos := 0, 0
	for {
		i := strings.Index(s[pos:], needle)
		if i < 0 {
			break
		}
		at := pos + i
		if strings.HasSuffix(s[:at], escape) {
			pos = at + 1
			continue
		}
		b.WriteString(s[last:at])
		b.WriteString(repl)
		last = at + len(needle)
		pos = last
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// insertValue is PHP's (string) cast of an inserted value, with arrays as "".
func insertValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case bool:
		if x {
			return "1"
		}
		return ""
	case fmt.Stringer:
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
			return ""
		}
		return x.String()
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return ""
	}
	return fmt.Sprint(v)
}
