package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/collection"
	"github.com/gocake-dev/gocake/database/schema"
)

// ErrListField is returned by List and GroupedList for a field the
// entity does not have, and for a GroupField where it does not belong.
var ErrListField = errors.New("orm: unknown list field")

// ListOptions are the arguments of CakePHP's find('list'). Each field is
// a path: a column or virtual field of the entity ("title"), or an
// association property followed by a field of the associated entity
// ("author.name"). A field of more than one path reads each and joins
// them: KeyField with ";", ValueField and GroupField with
// ValueSeparator. For a key or value computed by a function (CakePHP's
// Closure), read the entities with All and build the list in Go.
type ListOptions struct {
	// KeyField is the key of each entry, the primary key when empty.
	KeyField []string
	// ValueField is the value of each entry, the display field when
	// empty.
	ValueField []string
	// GroupField groups the entries (GroupedList only).
	GroupField []string
	// ValueSeparator joins the parts of a ValueField or GroupField of
	// several paths, " " when empty (unless EmptyValueSeparator is true).
	ValueSeparator string
	// EmptyValueSeparator joins multi-path values and groups with ""
	// instead of the default " " (CakePHP's 'valueSeparator' => '').
	EmptyValueSeparator bool
	// Rows reads the query as rows (AllRows) instead of entities,
	// CakePHP's enableHydration(false). The list is the same, but a
	// field the query selects under an alias the entity has no field for
	// can be read only from rows.
	Rows bool
}

// ListGroup is one group of GroupedList: the GroupField's value and the
// entries that have it.
type ListGroup struct {
	Key     any
	Entries []ListEntry
}

// List runs q and returns each entity's KeyField and ValueField,
// Table::findList, in the order the query finds them; when two have the
// same key, the last value is kept at the first one's place (a PHP array
// key assigned twice). When q selects nothing and every field is a
// column of the table's schema, q is narrowed to select just those
// columns first (the change stays on q, as find('list') leaves it). A
// field the entity lacks is an ErrListField; GroupField must be empty:
// GroupedList groups.
func (q *Query[E]) List(ctx context.Context, options ListOptions) ([]ListEntry, error) {
	if len(options.GroupField) > 0 {
		return nil, fmt.Errorf("%w: List has no GroupField; use GroupedList", ErrListField)
	}
	m, err := q.listMatchers(ctx, options)
	if err != nil {
		return nil, err
	}
	records, err := q.listRecords(ctx, options.Rows)
	if err != nil {
		return nil, err
	}
	var l listBuilder
	for _, r := range records {
		k := m.key(r)
		if k == nil {
			return nil, fmt.Errorf("%w: cannot index list by a nil key", ErrListField)
		}
		l.add(k, m.value(r))
	}
	return l.entries, nil
}

// GroupedList is List with the entries grouped by GroupField, which must
// be given: the groups in the order they first appear, each holding its
// entries as List does.
func (q *Query[E]) GroupedList(ctx context.Context, options ListOptions) ([]ListGroup, error) {
	if len(options.GroupField) == 0 {
		return nil, fmt.Errorf("%w: GroupedList needs a GroupField", ErrListField)
	}
	m, err := q.listMatchers(ctx, options)
	if err != nil {
		return nil, err
	}
	records, err := q.listRecords(ctx, options.Rows)
	if err != nil {
		return nil, err
	}
	var groups listBuilder
	var lists []*listBuilder
	for _, r := range records {
		gk := m.group(r)
		if gk == nil {
			return nil, fmt.Errorf("%w: cannot group list by a nil key", ErrListField)
		}
		k := m.key(r)
		if k == nil {
			return nil, fmt.Errorf("%w: cannot index list by a nil key", ErrListField)
		}
		g := groups.add(gk, nil)
		if g == len(lists) {
			lists = append(lists, &listBuilder{})
		}
		lists[g].add(k, m.value(r))
	}
	out := make([]ListGroup, len(groups.entries))
	for i, g := range groups.entries {
		out[i] = ListGroup{Key: g.Key, Entries: lists[i].entries}
	}
	return out, nil
}

// listRecords runs q and returns what it finds as entities (pointers into
// the result) or, with rows, as maps.
func (q *Query[E]) listRecords(ctx context.Context, rows bool) ([]any, error) {
	if rows {
		found, err := q.AllRows(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]any, len(found))
		for i := range found {
			out[i] = found[i]
		}
		return out, nil
	}
	found, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(found))
	for i := range found {
		out[i] = &found[i]
	}
	return out, nil
}

// listMatchers holds a reader for each field of a list.
type listMatchers struct {
	key, value, group func(any) any
}

// listMatchers resolves the default fields of options, narrows what q
// selects (findList) and returns a reader for each field.
func (q *Query[E]) listMatchers(ctx context.Context, options ListOptions) (listMatchers, error) {
	t := q.table
	keyField, valueField := options.KeyField, options.ValueField
	if len(keyField) == 0 {
		keyField = slices.Clone(t.primaryKey)
	}
	if len(valueField) == 0 {
		display, err := t.DisplayField(ctx)
		if err != nil {
			return listMatchers{}, err
		}
		valueField = display
	}
	fields := slices.Concat(keyField, valueField, options.GroupField)
	if !options.Rows {
		for _, f := range fields {
			if err := checkListPath(reflect.TypeFor[E](), f); err != nil {
				return listMatchers{}, err
			}
		}
	}
	if len(q.fields) == 0 {
		columns, err := t.Columns(ctx)
		if err != nil {
			return listMatchers{}, err
		}
		known := func(f string) bool {
			return slices.ContainsFunc(columns, func(c schema.Column) bool { return c.Name == f })
		}
		if !slices.ContainsFunc(fields, func(f string) bool { return !known(f) }) {
			for _, f := range fields {
				q.Select(f)
			}
		}
	}
	separator := options.ValueSeparator
	if separator == "" && !options.EmptyValueSeparator {
		separator = " "
	}
	m := listMatchers{key: fieldMatcher(keyField, ";"), value: fieldMatcher(valueField, separator)}
	if len(options.GroupField) > 0 {
		m.group = fieldMatcher(options.GroupField, separator)
	}
	return m, nil
}

// listBuilder collects list entries, a key assigned again keeping its
// place and taking the new value.
type listBuilder struct {
	entries []ListEntry
	index   map[any]int
}

// add sets key to value and returns the key's position.
func (l *listBuilder) add(key, value any) int {
	if key != nil && !reflect.ValueOf(key).Comparable() {
		l.entries = append(l.entries, ListEntry{Key: key, Value: value})
		return len(l.entries) - 1
	}
	if i, ok := l.index[key]; ok {
		l.entries[i].Value = value
		return i
	}
	if l.index == nil {
		l.index = map[any]int{}
	}
	l.index[key] = len(l.entries)
	l.entries = append(l.entries, ListEntry{Key: key, Value: value})
	return len(l.entries) - 1
}

// checkListPath reports a path whose first part is neither a column, a
// virtual field nor an association property of the entity type t.
func checkListPath(t reflect.Type, path string) error {
	first, _, _ := strings.Cut(path, ".")
	if first == "_locale" || first == "_translations" {
		return nil
	}
	info := infoOf(t)
	if info.err != nil {
		return info.err
	}
	for _, fs := range [][]field{info.columns, info.virtual, info.properties} {
		if slices.ContainsFunc(fs, func(f field) bool { return f.column == first }) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s has no field %q", ErrListField, t, first)
}

// fieldMatcher returns a reader of paths from an entity or a row,
// Table::_setFieldMatchers: one path reads its value, several read each
// and join them with glue (nil as "", bool as "1"/"" as PHP's implode).
func fieldMatcher(paths []string, glue string) func(any) any {
	if len(paths) == 1 {
		return func(record any) any { return pathValue(record, paths[0]) }
	}
	return func(record any) any {
		parts := make([]string, len(paths))
		for i, p := range paths {
			switch v := pathValue(record, p).(type) {
			case nil:
			case bool:
				if v {
					parts[i] = "1"
				}
			default:
				parts[i] = fmt.Sprint(v)
			}
		}
		return strings.Join(parts, glue)
	}
}

// pathValue reads a dotted path from an entity (a struct or a pointer to
// one: a column, a virtual field or an association property per part) or
// from a row (map[string]any); nil when a part is missing or nil.
func pathValue(record any, path string) any {
	for part := range strings.SplitSeq(path, ".") {
		if record == nil {
			return nil
		}
		if m, ok := record.(map[string]any); ok {
			record = m[part]
			continue
		}
		if part == "_locale" || part == "_translations" {
			if tr, ok := record.(Translatable); ok {
				if part == "_locale" {
					record = tr.Locale()
				} else {
					record = tr.Translations()
				}
				continue
			}
		}
		if v, ok := ColumnValue(record, part); ok {
			record = v
			continue
		}
		v, ok := PropertyValue(record, part)
		if !ok {
			return nil
		}
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil
		}
		record = v
	}
	return record
}

// ThreadOptions are the arguments of CakePHP's find('threaded'). The
// fields are paths, as ListOptions' are; several are joined with ";".
type ThreadOptions struct {
	// KeyField identifies an entity, the primary key when empty.
	KeyField []string
	// ParentField holds the key of the parent, "parent_id" when empty.
	ParentField []string
	// NestingKey is the property the children go in, "children" when
	// empty: for Threaded an association property of type []E, for
	// ThreadedRows the key of a []map[string]any entry.
	NestingKey string
}

// Threaded runs q and returns its entities as trees, Table::findThreaded:
// each entity whose ParentField equals another's KeyField is put in that
// entity's NestingKey property, in the order found, and the result holds
// the roots, those whose parent is empty or not found. Integer keys
// compare by value whatever their Go type. A field the entity lacks, or a
// NestingKey that is not a []E property, is an ErrListField.
func (q *Query[E]) Threaded(ctx context.Context, options ThreadOptions) ([]E, error) {
	key, parent, nesting := q.threadMatchers(options)
	t := reflect.TypeFor[E]()
	for _, f := range slices.Concat(key.paths, parent.paths) {
		if err := checkListPath(t, f); err != nil {
			return nil, err
		}
	}
	children, err := childrenField(t, nesting)
	if err != nil {
		return nil, err
	}
	records, err := q.listRecords(ctx, false)
	if err != nil {
		return nil, err
	}
	roots, kids, err := nestRecords(records, key.read, parent.read)
	if err != nil {
		return nil, err
	}
	built := map[int]reflect.Value{}
	var build func(i int) reflect.Value
	build = func(i int) reflect.Value {
		if v, ok := built[i]; ok {
			return v
		}
		v := reflect.ValueOf(records[i]).Elem()
		list := reflect.MakeSlice(reflect.SliceOf(t), 0, len(kids[i]))
		for _, k := range kids[i] {
			list = reflect.Append(list, build(k))
		}
		v.FieldByIndex(children.index).Set(list)
		built[i] = v
		return v
	}
	out := make([]E, len(roots))
	for n, r := range roots {
		out[n] = build(r).Interface().(E) //nolint:forcetypeassert // records holds *E
	}
	return out, nil
}

// ThreadedRows runs q as AllRows and nests the rows as Threaded nests
// entities (find('threaded') on an unhydrated query): each row gets its
// children, a []map[string]any, under NestingKey.
func (q *Query[E]) ThreadedRows(ctx context.Context, options ThreadOptions) ([]map[string]any, error) {
	key, parent, nesting := q.threadMatchers(options)
	rows, err := q.AllRows(ctx)
	if err != nil {
		return nil, err
	}
	records := make([]any, len(rows))
	for i := range rows {
		records[i] = rows[i]
	}
	roots, kids, err := nestRecords(records, key.read, parent.read)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		list := make([]map[string]any, len(kids[i]))
		for n, k := range kids[i] {
			list[n] = rows[k]
		}
		row[nesting] = list
	}
	out := make([]map[string]any, len(roots))
	for n, r := range roots {
		out[n] = rows[r]
	}
	return out, nil
}

// threadField is a key or parent field of a thread: its paths and a
// reader of them.
type threadField struct {
	paths []string
	read  func(any) any
}

// threadMatchers resolves the defaults of options and returns the key and
// parent fields, integers read as int64 so that an int key matches an
// int64 or *int parent, and the nesting key.
func (q *Query[E]) threadMatchers(options ThreadOptions) (key, parent threadField, nesting string) {
	key.paths, parent.paths = options.KeyField, options.ParentField
	if len(key.paths) == 0 {
		key.paths = slices.Clone(q.table.primaryKey)
	}
	if len(parent.paths) == 0 {
		parent.paths = []string{"parent_id"}
	}
	k, p := fieldMatcher(key.paths, ";"), fieldMatcher(parent.paths, ";")
	key.read = func(r any) any { return widenInt(k(r)) }
	parent.read = func(r any) any { return widenInt(p(r)) }
	nesting = options.NestingKey
	if nesting == "" {
		nesting = "children"
	}
	return key, parent, nesting
}

// nestRecords nests records by key and parent with collection.Nest and
// returns the indexes of the roots and of each record's children (kids
// has an entry for every record that is built into a tree).
func nestRecords(records []any, key, parent func(any) any) (roots []int, kids map[int][]int, err error) {
	kids = map[int][]int{}
	trees, err := collection.Nest(collection.New(indexes(len(records))),
		func(i int) any { return key(records[i]) },
		func(i int) any { return parent(records[i]) },
		func(i int, children []int) int {
			kids[i] = children
			return i
		})
	if err != nil {
		return nil, nil, err
	}
	return trees.ToList(), kids, nil
}

// indexes returns 0, 1, ..., n-1.
func indexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// widenInt returns an integer of any Go type as an int64 (an unsigned
// one that does not fit stays as it is), anything else unchanged.
func widenInt(v any) any {
	rv := reflect.ValueOf(v)
	switch {
	case rv.CanInt():
		return rv.Int()
	case rv.CanUint() && rv.Uint() <= 1<<63-1:
		return int64(rv.Uint()) //nolint:gosec // bounded by the check above
	}
	return v
}

// childrenField returns the association property of t named nesting,
// which must be a []t.
func childrenField(t reflect.Type, nesting string) (field, error) {
	info := infoOf(t)
	if info.err != nil {
		return field{}, info.err
	}
	for _, f := range info.properties {
		if f.column == nesting {
			if t.FieldByIndex(f.index).Type != reflect.SliceOf(t) {
				return field{}, fmt.Errorf("%w: the %s property of %s must be a []%s", ErrListField, nesting, t, t)
			}
			return f, nil
		}
	}
	return field{}, fmt.Errorf("%w: %s has no %s property to nest children in", ErrListField, t, nesting)
}
