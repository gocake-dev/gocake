package cakehash

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// MutableContainer is a Container that Insert and Remove change in place,
// as CakePHP changes an ArrayAccess object.
type MutableContainer interface {
	Container
	// Set stores value at key, adding the key when it is new.
	Set(key string, value any)
	// Delete removes key; a missing key is not an error.
	Delete(key string)
}

// ErrNotArray is returned when Insert, Remove, Combine or Format is given,
// or must write into, something that is neither a slice, array or map nor
// a MutableContainer (PHP's TypeError for a non-array argument).
var ErrNotArray = errors.New("cakehash: not an array or MutableContainer")

// Insert returns data with value stored at path. A plain path
// ("a.b.c") creates the containers it walks through and replaces a
// scalar in the way. A path with {n}/{s}/{*} or [conditions] stores at
// every match: when the path ends at the matched element, value is
// merged into it as PHP's array_merge does.
//
// Slices, arrays and maps are not modified: the containers along the path
// are copied (as plain []any or map[string]any; a list stays a []any while
// its keys are 0, 1, ...) and the rest is shared. A MutableContainer on
// the path is changed in place, a read-only Container is an error.
func Insert(data any, path string, value any) (any, error) {
	noTokens := !strings.Contains(path, "[")
	if noTokens && !strings.Contains(path, ".") {
		w, err := open(data)
		if err != nil {
			return nil, err
		}
		w.set(path, value)
		return w.result(), nil
	}
	tokens := pathTokens(path, noTokens)
	if noTokens && !strings.Contains(path, "{") {
		return insertSimple(data, tokens, value)
	}
	w, err := open(data)
	if err != nil {
		return nil, err
	}
	token, conditions := splitConditions(tokens[0])
	conds := compileConditions(conditions)
	rest := strings.Join(tokens[1:], ".")
	for _, e := range snapshot(data) {
		if !matchToken(e.key, token) {
			continue
		}
		if len(conds) > 0 && (!isContainer(e.value) || !matchesCompiled(e.value, conds)) {
			continue
		}
		var v any
		if truthy(rest) {
			v, err = Insert(e.value, rest, value)
		} else {
			v, err = arrayMerge(e.value, value)
		}
		if err != nil {
			return nil, err
		}
		w.set(e.key, v)
	}
	return w.result(), nil
}

func insertSimple(node any, keys []string, value any) (any, error) {
	type frame struct {
		w   writer
		key string
	}
	frames := make([]frame, 0, len(keys))
	cur := node
	for i, k := range keys {
		w, err := open(cur)
		if err != nil {
			return nil, err
		}
		if i == len(keys)-1 {
			w.set(k, value)
			cur = w.result()
			break
		}
		frames = append(frames, frame{w: w, key: k})
		child, _ := w.lookup(k)
		if !isContainer(child) {
			child = []any{}
		}
		cur = child
	}
	for i := len(frames) - 1; i >= 0; i-- {
		frames[i].w.set(frames[i].key, cur)
		cur = frames[i].w.result()
	}
	return cur, nil
}

// Remove returns data without the values at path. A plain path removes
// one key; a path with {n}/{s}/{*} or [conditions] removes every match,
// and a container left empty by the removal is removed with it.
//
// As with Insert, slices and maps are copied along the path rather than
// modified (data comes back as it is when a plain path finds nothing), and
// a MutableContainer is changed in place. Removing an element from the
// middle of a list leaves a map[string]any with the remaining indexes as
// keys, as PHP's unset leaves a gap.
func Remove(data any, path string) (any, error) {
	if !isContainer(data) {
		return nil, fmt.Errorf("%w: %T", ErrNotArray, data)
	}
	noTokens := !strings.Contains(path, "[")
	if noTokens && !strings.Contains(path, "{") {
		v, _, err := removeSimple(data, pathTokens(path, true))
		return v, err
	}
	w, err := open(data)
	if err != nil {
		return nil, err
	}
	tokens := pathTokens(path, noTokens)
	token, conditions := splitConditions(tokens[0])
	conds := compileConditions(conditions)
	rest := strings.Join(tokens[1:], ".")
	for _, e := range snapshot(data) {
		match := matchToken(e.key, token)
		switch {
		case match && isContainer(e.value):
			if len(conds) == 0 || matchesCompiled(e.value, conds) {
				if conditions != "" && rest == "" {
					w.del(e.key)
				} else {
					v, err := Remove(e.value, rest)
					if err != nil {
						return nil, err
					}
					w.set(e.key, v)
				}
			}
			if v, ok := w.lookup(e.key); ok && isEmptyArray(v) {
				w.del(e.key)
			}
		case match && rest == "":
			w.del(e.key)
		}
	}
	return w.result(), nil
}

// removeSimple removes the plain path keys from node and reports whether
// anything was removed; node comes back unchanged when nothing was.
func removeSimple(node any, keys []string) (any, bool, error) {
	type frame struct {
		node any
		key  string
	}
	frames := make([]frame, 0, len(keys))
	cur := node
	for i, k := range keys {
		if !isContainer(cur) {
			return node, false, nil
		}
		child, ok := lookup(cur, k)
		if i == len(keys)-1 {
			if !ok {
				return node, false, nil
			}
			w, err := open(cur)
			if err != nil {
				return nil, false, err
			}
			w.del(k)
			cur = w.result()
			for j := len(frames) - 1; j >= 0; j-- {
				pw, err := open(frames[j].node)
				if err != nil {
					return nil, false, err
				}
				pw.set(frames[j].key, cur)
				cur = pw.result()
			}
			return cur, true, nil
		}
		if !ok || child == nil {
			return node, false, nil
		}
		frames = append(frames, frame{node: cur, key: k})
		cur = child
	}
	return node, false, nil
}

func pathTokens(path string, noTokens bool) []string {
	if noTokens {
		return strings.Split(path, ".")
	}
	return utility.Tokenize(path, ".", "[", "]")
}

type entry struct {
	key   string
	value any
}

// snapshot lists a container's elements before a loop changes it.
func snapshot(data any) []entry {
	var out []entry
	for k, v := range each(data) {
		out = append(out, entry{k, v})
	}
	return out
}

// arrayMerge is PHP's array_merge($v, (array)$values): integer keys are
// renumbered from 0 in order, string keys of values replace those of v.
func arrayMerge(v, values any) (any, error) {
	if _, ok := v.(Container); ok || !isContainer(v) {
		return nil, fmt.Errorf("%w: cannot merge into %T", ErrNotArray, v)
	}
	out := map[string]any{}
	next := 0
	add := func(k string, x any) {
		if isIntKey(k) {
			out[strconv.Itoa(next)] = x
			next++
			return
		}
		out[k] = x
	}
	for k, x := range each(v) {
		add(k, x)
	}
	for k, x := range asArray(values) {
		add(k, x)
	}
	return listOrMap(out, true), nil
}

// listOrMap returns m as a []any when list is set and its keys are 0..n-1.
func listOrMap(m map[string]any, list bool) any {
	if !list {
		return m
	}
	l := make([]any, len(m))
	for i := range l {
		v, ok := m[strconv.Itoa(i)]
		if !ok {
			return m
		}
		l[i] = v
	}
	return l
}

// writer changes one container for Insert and Remove.
type writer interface {
	lookup(key string) (any, bool)
	set(key string, value any)
	del(key string)
	result() any
}

// open returns a writer for data: a copy-on-write one for slices, arrays
// and maps, the container itself for a MutableContainer.
func open(data any) (writer, error) {
	switch x := data.(type) {
	case MutableContainer:
		return mutableWriter{x}, nil
	case Container:
		return nil, fmt.Errorf("%w: %T is a read-only Container", ErrNotArray, data)
	}
	if !isContainer(data) {
		return nil, fmt.Errorf("%w: %T", ErrNotArray, data)
	}
	kind := reflect.ValueOf(data).Kind()
	return &copyWriter{orig: data, list: kind == reflect.Slice || kind == reflect.Array}, nil
}

type mutableWriter struct{ c MutableContainer }

func (w mutableWriter) lookup(key string) (any, bool) { return w.c.Lookup(key) }
func (w mutableWriter) set(key string, value any)     { w.c.Set(key, value) }
func (w mutableWriter) del(key string)                { w.c.Delete(key) }
func (w mutableWriter) result() any                   { return w.c }

// copyWriter copies the original on the first change.
type copyWriter struct {
	orig any
	list bool
	m    map[string]any
}

func (w *copyWriter) lookup(key string) (any, bool) {
	if w.m != nil {
		v, ok := w.m[key]
		return v, ok
	}
	return lookup(w.orig, key)
}

func (w *copyWriter) copy() {
	if w.m != nil {
		return
	}
	w.m = map[string]any{}
	for k, v := range each(w.orig) {
		w.m[k] = v
	}
}

func (w *copyWriter) set(key string, value any) {
	w.copy()
	w.m[key] = value
}

func (w *copyWriter) del(key string) {
	w.copy()
	delete(w.m, key)
}

func (w *copyWriter) result() any {
	if w.m == nil {
		return w.orig
	}
	return listOrMap(w.m, w.list)
}
