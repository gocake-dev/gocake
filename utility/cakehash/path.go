package cakehash

import (
	"iter"
	"regexp"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/internal/phpfmt"
	"github.com/gocake-dev/gocake/utility"
)

// Get returns the value at a dot-separated path of data, or def when the
// path does not exist, holds nil, or data is empty. It reads plain keys
// only; Extract understands the full path syntax. The empty path reads the
// key "".
func Get(data any, path string, def any) any {
	return GetParts(data, strings.Split(path, "."), def)
}

// GetParts is Get with the path already split into its keys, for keys
// that contain a dot.
func GetParts(data any, parts []string, def any) any {
	if isEmptyArray(data) || len(parts) == 0 {
		return def
	}
	for _, key := range parts {
		v, ok := lookup(data, key)
		if !ok || v == nil {
			return def
		}
		data = v
	}
	return data
}

// Extract returns the values matching a path expression. The path is
// dot-separated; besides plain keys a part may be:
//
//   - {n} any numeric key, {s} any string key, {*} any key,
//   - followed by conditions on the matched values' own keys:
//     [id] (present and not nil), [id=1], [id!=1], [id>1], [id<1],
//     [id>=1], [id<=1] and [name=/pattern/flags].
//
// A path with {…} or […] returns a []any of the matches, in order. A plain
// path returns what Get finds: a container as it is (not copied), any
// other value as a one-element []any, nothing as an empty []any. The
// empty path returns data.
//
// Values compare as PHP compares them: two numeric strings as numbers,
// otherwise as strings. Booleans read as "1"/"0" against a number and as
// "true"/"false" otherwise; a fmt.Stringer is compared by its String.
// Patterns are Go regular expressions (RE2) between slashes, with the
// flags i, m, s, U and u; one RE2 rejects matches nothing.
func Extract(data any, path string) any {
	if path == "" {
		return data
	}
	if !strings.ContainsAny(path, "{[") {
		v := Get(data, path, nil)
		switch {
		case v == nil:
			return []any{}
		case isContainer(v):
			return v
		}
		return []any{v}
	}
	var tokens []string
	if !strings.Contains(path, "[") {
		tokens = strings.Split(path, ".")
	} else {
		tokens = utility.Tokenize(path, ".", "[", "]")
	}
	context := []any{data}
	for _, token := range tokens {
		token, conditions := splitConditions(token)
		next := []any{}
		for _, item := range context {
			for k, v := range asArray(item) {
				if matchToken(k, token) {
					next = append(next, v)
				}
			}
		}
		if conditions != "" {
			conds := compileConditions(conditions)
			filtered := []any{}
			for _, item := range next {
				if isContainer(item) && matchesCompiled(item, conds) {
					filtered = append(filtered, item)
				}
			}
			next = filtered
		}
		context = next
	}
	return context
}

// Check reports whether a path expression matches anything in data. As in
// CakePHP, a plain path that ends at a Container is not a match.
func Check(data any, path string) bool {
	switch r := Extract(data, path).(type) {
	case Container:
		return false
	case nil:
		return false
	default:
		return !isEmptyArray(r)
	}
}

// asArray is PHP's (array)$item: a container's own elements, nothing for
// nil, and any other value as the only element of a list.
func asArray(item any) iter.Seq2[string, any] {
	if item == nil || isContainer(item) {
		return each(item)
	}
	return func(yield func(string, any) bool) { yield("0", item) }
}

func splitConditions(token string) (string, string) {
	if i := strings.IndexByte(token, '['); i >= 0 {
		return token[:i], token[i:]
	}
	return token, ""
}

// matchToken checks a key against one part of a path.
func matchToken(key, token string) bool {
	switch token {
	case "{n}":
		return isNumeric(key)
	case "{s}":
		return !isIntKey(key)
	case "{*}":
		return true
	}
	if isNumeric(token) {
		return isNumeric(key) && numericCompare(key, token) == 0
	}
	return key == token
}

var condition = regexp.MustCompile(`\[(?P<attr>[^=><!]+?)(\s*(?P<op>[><!]?=|[><])\s*(?P<val>(?:/.*?/|[^\]]+)))?\]`)

type compiledCondition struct {
	attr      string
	op        string
	val       string
	isPattern bool
	re        *regexp.Regexp
}

// compileConditions parses selector and compiles any /pattern/flags regular
// expressions once so they are reused for every candidate element.
func compileConditions(selector string) []compiledCondition {
	if selector == "" {
		return nil
	}
	raw := condition.FindAllStringSubmatch(selector, -1)
	out := make([]compiledCondition, 0, len(raw))
	for _, m := range raw {
		c := compiledCondition{attr: m[1], op: m[3], val: m[4]}
		if c.op == "=" && truthy(c.val) && c.val[0] == '/' {
			c.isPattern = true
			c.re = compilePattern(c.val)
		}
		out = append(out, c)
	}
	return out
}

// matchesCompiled checks precompiled conditions against data.
func matchesCompiled(data any, conds []compiledCondition) bool {
	for _, cond := range conds {
		value, present := lookup(data, cond.attr)
		if cond.op == "" && !truthy(cond.val) && (!present || value == nil) {
			return false
		}
		if !present {
			return false
		}
		if value = phpfmt.Value(value); value == nil {
			value = ""
		}
		prop, comparable := propString(value, cond.val)
		if cond.isPattern {
			if !comparable || cond.re == nil || !cond.re.MatchString(prop) {
				return false
			}
			continue
		}
		c := 1 // a value that is not a string is greater than any string
		if comparable {
			c = looseCompare(prop, cond.val)
		}
		eq := comparable && c == 0
		if (cond.op == "=" && !eq) ||
			(cond.op == "!=" && eq) ||
			(cond.op == ">" && (eq || c < 0)) ||
			(cond.op == "<" && (eq || c > 0)) ||
			(cond.op == ">=" && !eq && c < 0) ||
			(cond.op == "<=" && !eq && c > 0) {
			return false
		}
	}
	return true
}

// truthy is PHP's truthiness of a string.
func truthy(s string) bool { return s != "" && s != "0" }

// propString is the string a condition compares value as, and false when
// PHP would compare it as an array or object (never equal to a string).
func propString(value any, val string) (string, bool) {
	if isBool(value) {
		x := phpBool(value)
		switch {
		case isNumeric(val) && x:
			return "1", true
		case isNumeric(val):
			return "0", true
		case x:
			return "true", true
		}
		return "false", true
	}
	if isScalar(value) {
		return castString(value), true
	}
	return "", false
}

// looseCompare is PHP 8's comparison of two strings: numerically when
// both are numeric, otherwise byte by byte.
func looseCompare(a, b string) int {
	if isNumeric(a) && isNumeric(b) {
		return numericCompare(a, b)
	}
	return strings.Compare(a, b)
}

var numericString = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

// isNumeric is PHP 8's is_numeric of a string.
func isNumeric(s string) bool { return numericString.MatchString(s) }

// numericCompare compares two numeric strings as numbers, exactly when
// both are integers.
func numericCompare(a, b string) int {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	x, errX := strconv.ParseInt(strings.TrimPrefix(a, "+"), 10, 64)
	y, errY := strconv.ParseInt(strings.TrimPrefix(b, "+"), 10, 64)
	if errX == nil && errY == nil {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	f, _ := strconv.ParseFloat(a, 64)
	g, _ := strconv.ParseFloat(b, 64)
	switch {
	case f < g:
		return -1
	case f > g:
		return 1
	}
	return 0
}

// compilePattern compiles a /pattern/flags value as RE2, or returns nil when
// malformed or containing unsupported flags.
func compilePattern(val string) *regexp.Regexp {
	end := strings.LastIndexByte(val, '/')
	if end <= 0 {
		return nil
	}
	var flags strings.Builder
	for _, f := range val[end+1:] {
		switch f {
		case 'i', 'm', 's', 'U':
			flags.WriteRune(f)
		case 'u':
		default:
			return nil
		}
	}
	expr := val[1:end]
	if flags.Len() > 0 {
		expr = "(?" + flags.String() + ")" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil
	}
	return re
}
