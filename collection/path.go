package collection

import (
	"reflect"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

// Path returns a function that reads the value at a CakePHP property path
// out of an element: keys separated by dots ("author.name"), each read
// from a map, a slice (by index), a cakehash.Container, or a struct
// (see below). A missing key, or nil on the way, reads as nil.
//
// A part "{*}" stands for every element of the sequence reached so far:
// "comments.{*}.id" reads the id of each comment, as a []any. An element
// whose path does not reach a sequence where "{*}" stands reads as nil.
//
// A struct field is found by its `orm` tag, by its name in snake case
// ("author_id" for AuthorID), or by its Go name, so that entities read as
// they do in CakePHP. Pointers are followed.
//
// V cannot be inferred from a string: write Path[Article]("title").
func Path[V any](path string) func(V) any {
	parts := strings.Split(path, ".")
	if !strings.Contains(path, "{*}") {
		return func(v V) any { return simpleExtract(v, parts) }
	}
	return func(v V) any { return wildcardExtract(v, parts) }
}

// simpleExtract follows parts from data, nil when one is missing.
func simpleExtract(data any, parts []string) any {
	for _, key := range parts {
		v, ok := property(data, key)
		if !ok || v == nil {
			return nil
		}
		data = v
	}
	return data
}

// wildcardExtract is CakePHP's ExtractTrait::_extract: plain parts are read
// until a "{*}"; consecutive "{*}" tokens keep collectionTransform true so
// trailing "{*}.{*}" acts like a trailing "{*}" and returns the sequence
// reached before it.
func wildcardExtract(data any, parts []string) any {
	var value any
	collectionTransform := false
	for i, key := range parts {
		if key == "{*}" {
			collectionTransform = true
			continue
		}
		if collectionTransform {
			seq, ok := iterable(data)
			if !ok {
				return nil
			}
			return FromSeq2(seq).Extract(strings.Join(parts[i:], ".")).ToList()
		}
		v, ok := property(data, key)
		if !ok || v == nil {
			return nil
		}
		value, data = v, v
	}
	return value
}

// Extract returns the value at path (see [Path]) of each element, keyed
// as the elements are. A path with "{*}" returns the values of all the
// sequences it reaches, in order and keyed 0, 1, 2, ..., leaving out
// elements where no sequence was reached. Typed code uses [Map].
func (c Collection[K, V]) Extract(path string) Collection[any, any] {
	read := Path[V](path)
	if !strings.Contains(path, "{*}") {
		return Collection[any, any]{seq: func(yield func(any, any) bool) {
			for k, v := range c.All() {
				if !yield(k, read(v)) {
					return
				}
			}
		}, size: c.size}
	}
	unfolded := FromSeq(func(yield func(any) bool) {
		for _, v := range c.All() {
			seq, ok := iterable(read(v))
			if !ok {
				continue
			}
			for _, x := range seq {
				if !yield(x) {
					return
				}
			}
		}
	})
	return Map(unfolded, func(v any, _ int) any { return v }).anyKeys()
}

// anyKeys widens the key type to any.
func (c Collection[K, V]) anyKeys() Collection[any, V] {
	return Collection[any, V]{seq: func(yield func(any, V) bool) {
		for k, v := range c.All() {
			if !yield(k, v) {
				return
			}
		}
	}, size: c.size}
}

// Matcher returns a function that reports whether an element has, at each
// path of conditions (see [Path]), a value equal to the condition's, as
// PHP's == compares them ("10" equals 10). It is CakePHP's match
// conditions for StopWhen and Filter.
func Matcher[K comparable, V any](conditions map[string]any) func(v V, k K) bool {
	type cond struct {
		read  func(V) any
		value any
	}
	conds := make([]cond, 0, len(conditions))
	for path, value := range conditions {
		conds = append(conds, cond{read: Path[V](path), value: value})
	}
	return func(v V, _ K) bool {
		for _, c := range conds {
			if !cakehash.LooseEqual(c.read(v), c.value) {
				return false
			}
		}
		return true
	}
}

// Match returns the elements that satisfy all the conditions (see
// [Matcher]), with their keys.
func (c Collection[K, V]) Match(conditions map[string]any) Collection[K, V] {
	return c.Filter(Matcher[K, V](conditions))
}

// FirstMatch returns the first value that satisfies all the conditions
// (see [Matcher]); ok is false when none does.
func (c Collection[K, V]) FirstMatch(conditions map[string]any) (v V, ok bool) {
	return c.Match(conditions).First()
}

// property reads key out of data: a struct field, or an element of a
// map, slice or cakehash.Container.
func property(data any, key string) (any, bool) {
	if data == nil {
		return nil, false
	}
	if c, ok := data.(cakehash.Container); ok {
		return c.Lookup(key)
	}
	rv := reflect.ValueOf(data)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Struct {
		index, ok := structField(rv.Type(), key)
		if !ok {
			return nil, false
		}
		f, err := rv.FieldByIndexErr(index)
		if err != nil {
			return nil, false
		}
		return f.Interface(), true
	}
	if !cakehash.IsContainer(data) {
		return nil, false
	}
	missing := &struct{}{}
	v := cakehash.GetParts(data, []string{key}, missing)
	if v == missing {
		return nil, false
	}
	return v, true
}

// fieldIndexes caches, per struct type, the field index of each name a
// path may use.
var fieldIndexes sync.Map // reflect.Type -> map[string][]int

// structField finds the exported field of t that key names.
func structField(t reflect.Type, key string) ([]int, bool) {
	cached, ok := fieldIndexes.Load(t)
	if !ok {
		names := map[string][]int{}
		byGoName := map[string][]int{}
		for _, f := range reflect.VisibleFields(t) {
			if !f.IsExported() || f.Anonymous {
				continue
			}
			byGoName[f.Name] = f.Index
			tag, _, _ := strings.Cut(f.Tag.Get("orm"), ",")
			switch {
			case tag == "-":
			case tag != "":
				names[tag] = f.Index
			default:
				names[utility.FieldName(f.Name)] = f.Index
			}
		}
		for name, index := range byGoName {
			if _, taken := names[name]; !taken {
				names[name] = index
			}
		}
		cached, _ = fieldIndexes.LoadOrStore(t, names)
	}
	index, ok := cached.(map[string][]int)[key]
	return index, ok
}
