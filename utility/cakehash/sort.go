package cakehash

import (
	"cmp"
	"fmt"
	"iter"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// Direction is the order Sort puts values in.
type Direction int

const (
	// Asc sorts ascending (PHP's 'asc' and SORT_ASC).
	Asc Direction = iota
	// Desc sorts descending (PHP's 'desc' and SORT_DESC).
	Desc
)

// SortKind is how Sort compares values (PHP's sort types).
type SortKind int

const (
	// SortRegular compares values as PHP's <=> does (SORT_REGULAR).
	SortRegular SortKind = iota
	// SortNumeric compares values as numbers (SORT_NUMERIC).
	SortNumeric
	// SortString compares values as strings, byte by byte (SORT_STRING).
	SortString
	// SortNatural compares values as strings in natural order, so that
	// "img2" sorts before "img10" (SORT_NATURAL).
	SortNatural
	// SortLocale compares values as strings with the collation of
	// SortType.Locale.
	SortLocale
)

// SortType is Sort's type argument: PHP's string or
// ['type' => ..., 'ignoreCase' => ...] array.
type SortType struct {
	Kind SortKind
	// IgnoreCase lower-cases the values before comparing them.
	IgnoreCase bool
	// Locale is the BCP 47 tag whose collation Kind SortLocale uses; "" or a
	// tag that does not parse is the root collation. CakePHP takes it
	// from the process locale (LC_COLLATE), which Go does not have.
	Locale string
}

// Ordered is an array with string keys in a chosen order: what Sort
// returns for data whose keys are not numeric. It is a read-only
// Container, so the other functions of the package read it.
type Ordered struct {
	keys   []string
	values map[string]any
}

// Lookup returns the value under key.
func (o *Ordered) Lookup(key string) (any, bool) {
	v, ok := o.values[key]
	return v, ok
}

// All yields the keys and values in order.
func (o *Ordered) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for _, k := range o.keys {
			if !yield(k, o.values[k]) {
				return
			}
		}
	}
}

// Keys returns the keys in order.
func (o *Ordered) Keys() []string { return slices.Clone(o.keys) }

// Len returns the number of elements.
func (o *Ordered) Len() int { return len(o.keys) }

func (o *Ordered) add(key string, v any) {
	if _, ok := o.values[key]; ok {
		return
	}
	o.keys = append(o.keys, key)
	o.values[key] = v
}

// Sort is Hash::sort: it orders the elements of data by the values path
// extracts from them. Data whose keys are numeric (a list) comes back as
// a []any list; other data as an *Ordered keeping its keys. Elements
// path finds no value for sort as null. An empty value, nil or a scalar
// gives an empty list.
func Sort(data any, path string, dir Direction, typ SortType) any {
	var keys []string
	var rows []any
	for k, v := range each(data) {
		keys = append(keys, k)
		rows = append(rows, v)
	}
	if len(rows) == 0 {
		return []any{}
	}
	numeric := isNumeric(strings.Join(keys, ""))
	listed := data
	if numeric {
		listed = rows
	}

	ids, values := sortValues(listed, rows, path, numeric)
	if typ.IgnoreCase {
		for i, v := range values {
			if !isArray(v) {
				values[i] = strings.ToLower(castString(v))
			}
		}
	}

	order := make([]int, len(ids))
	for i := range order {
		order[i] = i
	}
	if typ.Kind == SortLocale {
		sortLocale(order, ids, values, dir, typ.Locale)
	} else {
		compare := sortComparer(typ.Kind)
		slices.SortStableFunc(order, func(a, b int) int {
			c := compare(values[a], values[b])
			if c == 0 {
				c = compare(ids[a], ids[b])
			}
			if dir == Desc {
				c = -c
			}
			return c
		})
	}

	seen := map[string]bool{}
	if numeric {
		sorted := make([]any, 0, len(rows))
		for _, i := range order {
			k := idKey(ids[i])
			if seen[k] {
				continue
			}
			seen[k] = true
			if n, ok := listIndex(k, len(rows)); ok {
				sorted = append(sorted, rows[n])
			}
		}
		return sorted
	}
	sorted := &Ordered{values: map[string]any{}}
	for _, i := range order {
		k := idKey(ids[i])
		if seen[k] {
			continue
		}
		seen[k] = true
		if n, ok := listIndex(k, len(keys)); ok {
			sorted.add(keys[n], rows[n])
		} else if v, ok := lookup(data, k); ok {
			sorted.add(k, v)
		}
	}
	return sorted
}

// sortValues extracts the values to sort by and squashes them into
// parallel id and value lists (Hash::_squash): a non-empty array
// contributes each of its leaves under the id of its top-level key.
func sortValues(listed any, rows []any, path string, numeric bool) (ids, values []any) {
	var found []entry
	switch x := Extract(listed, path).(type) {
	case []any:
		for i, v := range x {
			found = append(found, entry{key: strconv.Itoa(i), value: v})
		}
	default:
		if isArray(x) {
			found = snapshot(x)
		}
	}
	switch {
	case len(found) < len(rows) && numeric:
		// PHP drops the leading "{n}." and reads each row.
		item := ""
		if len(path) > 4 {
			item = path[4:]
		}
		have := map[string]int{}
		for i, e := range found {
			have[e.key] = i
		}
		for i, row := range rows {
			e := entry{key: strconv.Itoa(i), value: Get(row, item, nil)}
			if j, ok := have[e.key]; ok {
				found[j] = e
			} else {
				found = append(found, e)
			}
		}
	case len(found) < len(rows):
		for i := len(found); i < len(rows); i++ {
			found = append(found, entry{key: strconv.Itoa(i)})
		}
	}
	for _, e := range found {
		ids, values = squash(ids, values, phpKeyValue(e.key), e.value)
	}
	return ids, values
}

func squash(ids, values []any, id, v any) ([]any, []any) {
	if isArray(v) && !noElements(v) {
		for _, x := range each(v) {
			ids, values = squash(ids, values, id, x)
		}
		return ids, values
	}
	return append(ids, id), append(values, v)
}

// phpKeyValue is an array key as PHP holds it: an int for an integer key.
func phpKeyValue(key string) any {
	if isIntKey(key) {
		n, _ := strconv.ParseInt(key, 10, 64)
		return n
	}
	return key
}

func idKey(id any) string {
	if n, ok := id.(int64); ok {
		return strconv.FormatInt(n, 10)
	}
	return id.(string)
}

// sortLocale is the locale branch: a stable sort on the values, then the
// ids, compared as strings by the collator, reversed for Desc.
func sortLocale(order []int, ids, values []any, dir Direction, locale string) {
	tag, err := language.Parse(locale)
	if err != nil {
		tag = language.Und
	}
	c := collate.New(tag)
	slices.SortStableFunc(order, func(a, b int) int {
		if r := c.CompareString(castString(values[a]), castString(values[b])); r != 0 {
			return r
		}
		return c.CompareString(castString(ids[a]), castString(ids[b]))
	})
	if dir == Desc {
		slices.Reverse(order)
	}
}

func sortComparer(kind SortKind) func(a, b any) int {
	switch kind {
	case SortNumeric:
		return func(a, b any) int {
			return cmp.Compare(phpFloatval(a), phpFloatval(b))
		}
	case SortString:
		return func(a, b any) int { return strings.Compare(castString(a), castString(b)) }
	case SortNatural:
		return func(a, b any) int { return strnatcmp(castString(a), castString(b)) }
	}
	return phpCompare
}

func isFloat(v any) bool {
	k := reflect.ValueOf(v).Kind()
	return k == reflect.Float32 || k == reflect.Float64
}

// castString is PHP's (string) cast: arrays read "Array", objects their
// String method or their Go formatting.
func castString(v any) string {
	if v = phpfmt.Value(v); v == nil {
		return ""
	}
	if s, ok := phpString(v); ok {
		return s
	}
	if isBool(v) {
		if phpBool(v) {
			return "1"
		}
		return ""
	}
	if i, f, isInt, ok := phpNumber(v); ok {
		if isInt && !isFloat(v) {
			return strconv.FormatInt(i, 10)
		}
		return phpfmt.FloatString(f)
	}
	if isArray(v) {
		return "Array"
	}
	if s, ok := v.(fmt.Stringer); ok {
		return s.String()
	}
	if b, ok := phpfmt.Bytes(v); ok {
		return string(b)
	}
	return fmt.Sprint(v)
}

var floatPrefix = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)

// phpFloatval is PHP's (float) cast: a string reads its leading number,
// an array is 1 when it has elements.
func phpFloatval(v any) float64 {
	if v == nil {
		return 0
	}
	if _, f, _, ok := phpNumber(v); ok {
		return f
	}
	if s, ok := phpString(v); ok {
		f, _ := strconv.ParseFloat(strings.TrimLeft(floatPrefix.FindString(s), " \t\n\r\v\f"), 64)
		return f
	}
	if isBool(v) || isArray(v) {
		if phpBool(v) {
			return 1
		}
		return 0
	}
	return 1
}

// phpCompare is PHP 8's <=> (zend_compare) on the values Hash reads.
// Objects compare by their String method when they have one; two other
// objects are equal when deeply equal, else uncomparable (1, as PHP).
func phpCompare(a, b any) int {
	a, b = objectString(phpfmt.Value(a)), objectString(phpfmt.Value(b))
	as, aStr := phpString(a)
	bs, bStr := phpString(b)
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil && bStr:
		return strings.Compare("", bs)
	case b == nil && aStr:
		return strings.Compare(as, "")
	case a == nil || b == nil || isBool(a) || isBool(b):
		return cmpBool(phpBool(a), phpBool(b))
	}
	aArr, bArr := isArray(a), isArray(b)
	switch {
	case aArr && bArr:
		return compareArrays(a, b)
	case aArr:
		return 1
	case bArr:
		return -1
	}
	ai, af, aInt, aNum := phpNumber(a)
	bi, bf, bInt, bNum := phpNumber(b)
	aInt = aInt && !isFloat(a)
	bInt = bInt && !isFloat(b)
	switch {
	case aNum && bNum:
		if aInt && bInt {
			return cmp.Compare(ai, bi)
		}
		return cmp.Compare(af, bf)
	case aStr && bStr:
		return looseCompare(as, bs)
	case aNum && bStr:
		return compareNumberString(a, bs)
	case aStr && bNum:
		return -compareNumberString(b, as)
	}
	if reflect.DeepEqual(a, b) {
		return 0
	}
	return 1
}

// objectString is a fmt.Stringer that PHP would hold as an object (not a
// container and not of a scalar kind) as its String, other values as they
// are.
func objectString(v any) any {
	if s, ok := v.(fmt.Stringer); ok && !isContainer(v) && !isPHPScalarKind(v) {
		return s.String()
	}
	return v
}

// compareNumberString is PHP 8's number <=> string: numerically when the
// string is numeric, else the number as a string against the string.
func compareNumberString(n any, s string) int {
	ns := castString(n)
	if isNumeric(s) {
		return numericCompare(ns, s)
	}
	return strings.Compare(ns, s)
}

// compareArrays is PHP's array <=> array: the shorter is smaller, then
// value by value in the first's order; a key missing from the second
// makes them uncomparable (1).
func compareArrays(a, b any) int {
	na, nb := 0, 0
	for range each(a) {
		na++
	}
	for range each(b) {
		nb++
	}
	if na != nb {
		return cmp.Compare(na, nb)
	}
	for k, x := range each(a) {
		y, ok := lookup(b, k)
		if !ok {
			return 1
		}
		if c := phpCompare(x, y); c != 0 {
			return c
		}
	}
	return 0
}

func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// strnatcmp is PHP's strnatcmp (strnatcmp_ex without case folding):
// runs of digits compare as numbers, leading zeros of the first run are
// skipped, a run starting with 0 compares as a fraction, whitespace is
// skipped.
func strnatcmp(a, b string) int {
	if a == "" || b == "" {
		return cmp.Compare(len(a), len(b))
	}
	at := func(s string, i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	ap, bp := 0, 0
	leading := true
	for {
		ca, cb := at(a, ap), at(b, bp)
		for leading && ca == '0' && ap+1 < len(a) && isDigit(a[ap+1]) {
			ap++
			ca = a[ap]
		}
		for leading && cb == '0' && bp+1 < len(b) && isDigit(b[bp+1]) {
			bp++
			cb = b[bp]
		}
		leading = false
		for isSpace(ca) {
			ap++
			ca = at(a, ap)
		}
		for isSpace(cb) {
			bp++
			cb = at(b, bp)
		}
		if isDigit(ca) && isDigit(cb) {
			var r int
			if ca == '0' || cb == '0' {
				r = compareLeft(a, &ap, b, &bp)
			} else {
				r = compareRight(a, &ap, b, &bp)
			}
			switch {
			case r != 0:
				return r
			case ap == len(a) && bp == len(b):
				return 0
			case ap == len(a):
				return -1
			case bp == len(b):
				return 1
			}
			ca, cb = a[ap], b[bp]
		}
		if ca != cb {
			return cmp.Compare(ca, cb)
		}
		ap++
		bp++
		switch {
		case ap >= len(a) && bp >= len(b):
			return 0
		case ap >= len(a):
			return -1
		case bp >= len(b):
			return 1
		}
	}
}

// compareRight compares two right-aligned digit runs: the longer wins,
// else the first differing digit.
func compareRight(a string, ap *int, b string, bp *int) int {
	bias := 0
	for ; ; *ap, *bp = *ap+1, *bp+1 {
		aEnd := *ap >= len(a) || !isDigit(a[*ap])
		bEnd := *bp >= len(b) || !isDigit(b[*bp])
		switch {
		case aEnd && bEnd:
			return bias
		case aEnd:
			return -1
		case bEnd:
			return 1
		case bias == 0:
			bias = cmp.Compare(a[*ap], b[*bp])
		}
	}
}

// compareLeft compares two left-aligned digit runs (fractions): the
// first differing digit wins.
func compareLeft(a string, ap *int, b string, bp *int) int {
	for ; ; *ap, *bp = *ap+1, *bp+1 {
		aEnd := *ap >= len(a) || !isDigit(a[*ap])
		bEnd := *bp >= len(b) || !isDigit(b[*bp])
		switch {
		case aEnd && bEnd:
			return 0
		case aEnd:
			return -1
		case bEnd:
			return 1
		}
		if c := cmp.Compare(a[*ap], b[*bp]); c != 0 {
			return c
		}
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}
