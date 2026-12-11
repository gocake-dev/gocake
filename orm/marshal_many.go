package orm

import (
	"context"
	"reflect"
)

// NewEntities returns new entities built from a list of request data,
// Table::newEntities (Marshaller::many): one per element that is an
// object, in order, each as NewEntity builds it with opts; elements that
// are not objects (a CSRF token posted beside the rows) are skipped.
func (t *Table[E]) NewEntities(ctx context.Context, data []any, opts ...MarshalOption) ([]*E, error) {
	return t.many(ctx, data, newMarshalOptions(opts))
}

// many is NewEntities with resolved options, Marshaller::many.
func (t *Table[E]) many(ctx context.Context, data []any, o *marshalOptions) ([]*E, error) {
	out := make([]*E, 0, len(data))
	for _, record := range data {
		row, ok := record.(map[string]any)
		if !ok {
			continue
		}
		e := new(E)
		if err := t.patch(ctx, e, row, true, o); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// PatchEntities merges a list of request data into entities,
// Table::patchEntities (Marshaller::mergeMany). Each object in data is
// matched to an entity by its primary key (single or composite) and patched
// into it as PatchEntity does, with opts; entities no object matches are
// left out of the result. Objects whose key matches none of entities are
// looked up in the table with one query and patched into the stored entity
// found, and the rest (no key, or one no row has) become new entities. The
// result holds the matched entities in the order of entities, then the
// stored ones found, then the new ones in the order of data. When two
// objects have the same key, the first is used. Keys are converted to the
// type of the key fields before they are compared ("02" and " 2" name row
// 2); a key that does not convert is an *IDConversionError. Elements that
// are not objects are skipped. The error is a failed query or one
// PatchEntity returns.
func (t *Table[E]) PatchEntities(ctx context.Context, entities []*E, data []any, opts ...MarshalOption) ([]*E, error) {
	out, _, err := t.mergeMany(ctx, entities, data, newMarshalOptions(opts))
	return out, err
}

// rowKeyValues extracts the raw primary key values from a request data row.
// ok is false when any primary key column is missing or empty.
func (t *Table[E]) rowKeyValues(row map[string]any) ([]any, bool) {
	raws := make([]any, len(t.primaryKey))
	for i, pk := range t.primaryKey {
		v, ok := row[pk]
		if !ok || dataKey(v) == "" {
			return nil, false
		}
		raws[i] = v
	}
	return raws, true
}

// mergeMany is PatchEntities with resolved options, Marshaller::mergeMany.
// It also returns the row of data each entity was patched with, parallel
// to the entities (_mergeJoinData reads the junction data from them).
func (t *Table[E]) mergeMany(ctx context.Context, entities []*E, data []any, o *marshalOptions) ([]*E, []map[string]any, error) {
	keys, err := newRequestKeys(t)
	if err != nil {
		return nil, nil, err
	}
	indexed := map[string]map[string]any{}
	var order []string // keys of indexed in data order
	var news []map[string]any
	for _, record := range data {
		row, ok := record.(map[string]any)
		if !ok {
			continue
		}
		raws, hasKey := t.rowKeyValues(row)
		if !hasKey {
			news = append(news, row)
			continue
		}
		key, err := keys.addTuple(raws)
		if err != nil {
			return nil, nil, err
		}
		if _, seen := indexed[key]; seen {
			continue
		}
		indexed[key] = row
		order = append(order, key)
	}
	out := make([]*E, 0, len(data))
	from := make([]map[string]any, 0, len(data))
	for _, e := range entities {
		if e == nil {
			continue
		}
		key := t.entityKey(e)
		row, ok := indexed[key]
		if !ok {
			continue
		}
		if err := t.patch(ctx, e, row, false, o); err != nil {
			return nil, nil, err
		}
		out = append(out, e)
		from = append(from, row)
		delete(indexed, key)
	}
	pending := keys.query(func(key string) bool { _, ok := indexed[key]; return ok })
	if len(pending) > 0 {
		cols := qualify(t.primaryKey, t.AliasField)
		for _, chunk := range chunkKeys(pending, len(cols)) {
			where, err := keysCondition(cols, chunk)
			if err != nil {
				return nil, nil, err
			}
			found, err := t.Find().Where(where).All(ctx)
			if err != nil {
				return nil, nil, err
			}
			for i := range found {
				e := &found[i]
				key := t.entityKey(e)
				row, ok := indexed[key]
				if !ok {
					continue
				}
				if err := t.patch(ctx, e, row, false, o); err != nil {
					return nil, nil, err
				}
				out = append(out, e)
				from = append(from, row)
				delete(indexed, key)
			}
		}
	}
	var rest []map[string]any
	for _, key := range order {
		if row, ok := indexed[key]; ok {
			rest = append(rest, row)
		}
	}
	for _, row := range append(rest, news...) {
		e := new(E)
		if err := t.patch(ctx, e, row, true, o); err != nil {
			return nil, nil, err
		}
		out = append(out, e)
		from = append(from, row)
	}
	return out, from, nil
}

// entityKey is the primary key of e as mergeMany compares it (the key
// value for a single key, or tupleKey for a composite key); "" when e has
// none.
func (t *Table[E]) entityKey(e *E) string {
	if t.IsNew(e) {
		return ""
	}
	if len(t.primaryKey) == 1 {
		key, _ := ColumnValue(e, t.primaryKey[0])
		return dataKey(key)
	}
	vals := make([]any, len(t.primaryKey))
	for i, pk := range t.primaryKey {
		v, ok := ColumnValue(e, pk)
		if !ok || v == nil {
			return ""
		}
		vals[i] = v
	}
	return tupleKey(vals)
}

// dataKey is a key value of request data as mergeMany compares it: its
// text, "" for none (missing, nil or empty).
func dataKey(v any) string {
	if v == nil {
		return ""
	}
	if p := reflect.ValueOf(v); p.Kind() == reflect.Pointer {
		if p.IsNil() {
			return ""
		}
		v = p.Elem().Interface()
	}
	return keyOf(v)
}
