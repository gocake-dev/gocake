package cakehttp

import (
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// FormLimits bounds what ParseForm builds from untrusted input. The zero
// value of a field means its default.
type FormLimits struct {
	// MaxInputVars is the largest number of name=value pairs read; the
	// rest are ignored, as PHP's max_input_vars cuts them off.
	MaxInputVars int
	// MaxNestingLevel is the deepest bracket nesting a name may have; a
	// name nested deeper drops its whole top-level variable, as PHP's
	// max_input_nesting_level does.
	MaxNestingLevel int
}

// The defaults of FormLimits, PHP's defaults for max_input_vars and
// max_input_nesting_level.
const (
	DefaultMaxInputVars    = 1000
	DefaultMaxNestingLevel = 64
)

func (l FormLimits) withDefaults() FormLimits {
	if l.MaxInputVars <= 0 {
		l.MaxInputVars = DefaultMaxInputVars
	}
	if l.MaxNestingLevel <= 0 {
		l.MaxNestingLevel = DefaultMaxNestingLevel
	}
	return l
}

// ParseForm parses an application/x-www-form-urlencoded string (a request
// body or a query string) the way PHP fills $_POST and $_GET: names with
// brackets build nested arrays ("a[b][]=1"), "[]" appends, the last value
// of a plain name wins, spaces and dots in the top-level name become
// underscores, and keys that are canonical integers are integer keys.
//
// The result holds string values, nested map[string]any for arrays with
// named keys and []any for arrays whose keys are 0..n-1 in order (a PHP
// list). Malformed escapes are kept as they are rather than refused, so
// that parsing never fails.
func ParseForm(s string, limits FormLimits) map[string]any {
	limits = limits.withDefaults()
	root := newPHPArray()
	formPairs(s, limits.MaxInputVars, func(name, value string) {
		registerVariable(root, name, value, limits.MaxNestingLevel)
	})
	m, _ := root.export().(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// formPairs is the pair splitting of PHP's php_default_treat_data, shared
// by ParseForm and the query of a ServerRequest: it calls yield with the
// decoded name and value of each non-empty "&"-separated pair, at most
// maxVars of them. Unlike net/url it keeps pairs holding ";" and
// malformed escapes, as PHP's $_GET and $_POST do.
func formPairs(s string, maxVars int, yield func(name, value string)) {
	count := 0
	for pair := range strings.SplitSeq(s, "&") {
		if pair == "" {
			continue
		}
		count++
		if count > maxVars {
			return
		}
		name, value, _ := strings.Cut(pair, "=")
		yield(utility.URLDecode(name), utility.URLDecode(value))
	}
}

// registerVariable is php_register_variable_ex: it stores value under the
// bracketed name in root.
func registerVariable(root *phpArray, name, value string, maxNesting int) {
	// A variable name is a C string in PHP: it ends at the first NUL.
	if i := strings.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	name = strings.TrimLeft(name, " ")
	// The top-level name: spaces and dots become underscores up to the
	// first "[".
	open := strings.IndexByte(name, '[')
	base := name
	rest := ""
	if open >= 0 {
		base, rest = name[:open], name[open:]
	}
	base = strings.NewReplacer(" ", "_", ".", "_").Replace(base)
	if base == "" {
		return
	}
	if rest != "" && !strings.Contains(rest[1:], "]") {
		// An unclosed "[" is not an index: it becomes "_" and the rest
		// of the name is kept as it is.
		root.set(base+"_"+rest[1:], value)
		return
	}

	array := root
	key := base
	appendKey := false
	nesting := 0
	for rest != "" && rest[0] == '[' {
		nesting++
		if nesting > maxNesting {
			root.remove(base)
			return
		}
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			// An unclosed bracket after the first ends the name.
			break
		}
		// key names an array in array: create it, or replace a value
		// that is not one.
		var child *phpArray
		if appendKey {
			child = newPHPArray()
			array.append(child)
		} else if existing, ok := array.get(key).(*phpArray); ok {
			child = existing
		} else {
			child = newPHPArray()
			array.set(key, child)
		}
		array = child
		index := rest[1:end]
		appendKey = index == ""
		key = index
		rest = rest[end+1:]
	}
	if appendKey {
		array.append(value)
		return
	}
	array.set(key, value)
}

// phpArray is an ordered PHP array while it is being built.
type phpArray struct {
	keys   []string
	values map[string]any
	next   int64 // the key "[]" appends with
}

func newPHPArray() *phpArray { return &phpArray{values: map[string]any{}} }

func (a *phpArray) get(key string) any { return a.values[key] }

// set stores v under key. Keys are kept as strings: PHP's integer key 5
// and string key "5" are one key, and "05" is another, as here. A
// canonical integer key moves the position "[]" appends at.
func (a *phpArray) set(key string, v any) {
	if _, ok := a.values[key]; !ok {
		a.keys = append(a.keys, key)
	}
	a.values[key] = v
	if n, err := strconv.ParseInt(key, 10, 64); err == nil && strconv.FormatInt(n, 10) == key && n >= a.next && n < 1<<62 {
		a.next = n + 1
	}
}

func (a *phpArray) append(v any) { a.set(strconv.FormatInt(a.next, 10), v) }

func (a *phpArray) remove(key string) {
	if _, ok := a.values[key]; !ok {
		return
	}
	delete(a.values, key)
	for i, k := range a.keys {
		if k == key {
			a.keys = append(a.keys[:i], a.keys[i+1:]...)
			break
		}
	}
}

// export converts the array to map[string]any, or to []any when its keys
// are 0..n-1 in insertion order.
func (a *phpArray) export() any {
	list := true
	for i, k := range a.keys {
		if k != strconv.Itoa(i) {
			list = false
			break
		}
	}
	if list && len(a.keys) > 0 {
		out := make([]any, len(a.keys))
		for i, k := range a.keys {
			out[i] = exportValue(a.values[k])
		}
		return out
	}
	out := make(map[string]any, len(a.keys))
	for _, k := range a.keys {
		out[k] = exportValue(a.values[k])
	}
	return out
}

func exportValue(v any) any {
	if a, ok := v.(*phpArray); ok {
		return a.export()
	}
	return v
}
