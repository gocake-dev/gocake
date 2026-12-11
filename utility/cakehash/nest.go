package cakehash

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// ErrNest is returned by Nest when no row is a root (every row's parent is
// another row, as in a cycle), or when a row would become its own
// ancestor.
var ErrNest = errors.New("cakehash: invalid data array to nest")

// NestOptions configures Nest. The zero value nests rows shaped like
// {"Alias": {"id": …, "parent_id": …}}, where Alias is the first key of the
// first row.
type NestOptions struct {
	// IDPath is the path to a row's id, starting with the {n} that matches
	// the rows: "{n}.id" for flat rows. Default "{n}.<alias>.id".
	IDPath string
	// ParentPath is the path to a row's parent id. Default
	// "{n}.<alias>.parent_id".
	ParentPath string
	// Children is the key each row gets its children under. Default
	// "children". It must not be an integer key.
	Children string
	// Root, when it is not empty (nil, 0, "", false), keeps only the rows
	// whose id or parent id is identical to it. Otherwise only the top-level
	// rows whose id or parent id is identical to the first top-level row's
	// parent id are kept.
	Root any
}

// nestNode is one row of Nest: its own keys (without the children key) and
// the rows that name it as their parent. Rows refer to their children by
// pointer, as PHP's Hash::nest does by reference.
type nestNode struct {
	fields   []entry
	children []*nestNode
}

// Nest turns a flat list of rows that name their parent into a tree: each
// row gets a list of its children under opts.Children, and the rows whose
// parent id is empty or names no row are returned, in order, filtered by
// opts.Root. Parent ids are matched against ids loosely (PHP's ==); the
// root filter compares identically (PHP's ===).
//
// A row that appears twice under the same id is the same node in the tree
// (the first row's keys win), so its map may be shared by several parents.
// Rows must be arrays (nil reads as empty); anything else is an error
// wrapping ErrNotArray. An id that cannot be a key wraps ErrKey; no root,
// or a row that would contain itself, wraps ErrNest.
func Nest(data any, opts NestOptions) ([]any, error) {
	rows := snapshot(data)
	if len(rows) == 0 {
		return []any{}, nil
	}
	if err := nestDefaults(&opts, rows[0].value); err != nil {
		return nil, err
	}
	ids := extractList(data, opts.IDPath)
	idKeys := strings.Split(opts.IDPath, ".")[1:]
	parentKeys := strings.Split(opts.ParentPath, ".")[1:]

	idMap := map[string]*nestNode{}
	var roots []*nestNode
	for _, r := range rows {
		row, err := nestRow(r.value, opts.Children)
		if err != nil {
			return nil, err
		}
		id := GetParts(row, idKeys, nil)
		parentID := GetParts(row, parentKeys, nil)
		key, err := phpKey(id)
		if err != nil {
			return nil, err
		}
		fields := phpArrayMerge(snapshot(row), nil, opts.Children)
		n, ok := idMap[key]
		if ok {
			n.fields = phpArrayMerge(fields, n.fields, opts.Children)
		} else {
			n = &nestNode{fields: fields}
			idMap[key] = n
		}
		if !phpBool(parentID) || !containsLoose(ids, parentID) {
			roots = append(roots, n)
			continue
		}
		pkey, err := phpKey(parentID)
		if err != nil {
			return nil, err
		}
		p, ok := idMap[pkey]
		if !ok {
			p = &nestNode{}
			idMap[pkey] = p
		}
		p.children = append(p.children, n)
	}
	if len(roots) == 0 {
		return nil, ErrNest
	}

	b := nestBuilder{children: opts.Children, idKeys: idKeys, done: map[*nestNode]map[string]any{}, open: map[*nestNode]bool{}}
	tree := make([]map[string]any, len(roots))
	for i, n := range roots {
		m, err := b.build(n)
		if err != nil {
			return nil, err
		}
		tree[i] = m
	}
	root := opts.Root
	if !phpBool(root) {
		root = GetParts(tree[0], parentKeys, nil)
	}
	out := []any{}
	for _, m := range tree {
		if identical(GetParts(m, idKeys, nil), root) || identical(GetParts(m, parentKeys, nil), root) {
			out = append(out, m)
		}
	}
	return out, nil
}

// nestDefaults fills in the options PHP's += would, taking the alias from
// the first key of the first row.
func nestDefaults(opts *NestOptions, first any) error {
	if opts.Children == "" {
		opts.Children = "children"
	}
	if isIntKey(opts.Children) {
		return fmt.Errorf("%w: Nest children key %q is an integer key", ErrKey, opts.Children)
	}
	if opts.IDPath != "" && opts.ParentPath != "" {
		return nil
	}
	if !isArray(first) {
		return fmt.Errorf("%w: Nest cannot take an alias from %T", ErrNotArray, first)
	}
	alias := ""
	for k := range each(first) {
		alias = k
		break
	}
	if opts.IDPath == "" {
		opts.IDPath = "{n}." + alias + ".id"
	}
	if opts.ParentPath == "" {
		opts.ParentPath = "{n}." + alias + ".parent_id"
	}
	return nil
}

// nestRow copies a row with an empty children list set, as PHP's
// $result[$children] = [] does (nil and false become an empty array).
func nestRow(v any, children string) (map[string]any, error) {
	if v == nil || v == false {
		return map[string]any{children: []any{}}, nil
	}
	if !isArray(v) {
		return nil, fmt.Errorf("%w: Nest row is %T", ErrNotArray, v)
	}
	row := toMap(v)
	row[children] = []any{}
	return row, nil
}

// phpArrayMerge is PHP's array_merge($a, $b) on ordered entries: integer
// keys are renumbered from 0, a string key of b replaces a's value in its
// place. The children key is dropped: a node keeps its children apart.
func phpArrayMerge(a, b []entry, children string) []entry {
	out := make([]entry, 0, len(a)+len(b))
	at := map[string]int{}
	next := 0
	for _, list := range [][]entry{a, b} {
		for _, e := range list {
			switch {
			case e.key == children:
			case isIntKey(e.key):
				out = append(out, entry{strconv.Itoa(next), e.value})
				next++
			default:
				if i, ok := at[e.key]; ok {
					out[i].value = e.value
					continue
				}
				at[e.key] = len(out)
				out = append(out, e)
			}
		}
	}
	return out
}

// containsLoose is PHP's in_array($v, $list) without strict.
func containsLoose(list []any, v any) bool {
	for _, x := range list {
		if looseEqual(x, v) {
			return true
		}
	}
	return false
}

// identical is PHP's ===: the same type (all Go integer kinds are PHP's
// int, both float kinds its float) and the same value; arrays and other
// values compare with reflect.DeepEqual.
func identical(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ai, af, aInt, aNum := phpNumber(a)
	bi, bf, bInt, bNum := phpNumber(b)
	if aNum || bNum {
		if !aNum || !bNum || aInt != bInt {
			return false
		}
		if aInt {
			return ai == bi
		}
		return af == bf
	}
	if as, ok := phpString(a); ok {
		bs, ok := phpString(b)
		return ok && as == bs
	}
	if isBool(a) || isBool(b) {
		return isBool(a) && isBool(b) && phpBool(a) == phpBool(b)
	}
	return reflect.DeepEqual(a, b)
}

// nestBuilder turns nodes into maps once each, so that a node reached
// twice is the same map (PHP's reference) and the result stays as large as
// the input.
type nestBuilder struct {
	children string
	idKeys   []string
	done     map[*nestNode]map[string]any
	open     map[*nestNode]bool
}

func (b *nestBuilder) build(n *nestNode) (map[string]any, error) {
	if m, ok := b.done[n]; ok {
		return m, nil
	}
	m := make(map[string]any, len(n.fields)+1)
	for _, e := range n.fields {
		m[e.key] = e.value
	}
	if b.open[n] {
		return nil, fmt.Errorf("%w: row %v is its own ancestor", ErrNest, GetParts(m, b.idKeys, nil))
	}
	b.open[n] = true
	kids := make([]any, len(n.children))
	for i, c := range n.children {
		cm, err := b.build(c)
		if err != nil {
			return nil, err
		}
		kids[i] = cm
	}
	m[b.children] = kids
	delete(b.open, n)
	b.done[n] = m
	return m, nil
}
