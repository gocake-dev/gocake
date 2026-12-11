package paging

import (
	"bytes"
	"encoding/gob"
)

// The gob encodings below are PHP's serialize()/unserialize() of a
// paginated result: the items and every paging parameter survive the
// round trip, so a page can be stored (a cache engine) and read back.
// JSON stays the items alone (MarshalJSON, jsonSerialize).

// resultSetWire is PaginatedResultSet with exported fields for gob.
type resultSetWire[T any] struct {
	Items  []T
	Params Params
}

// GobEncode encodes the items and the paging parameters.
func (r *PaginatedResultSet[T]) GobEncode() ([]byte, error) {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(resultSetWire[T]{Items: r.items, Params: r.params}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// GobDecode replaces r with what GobEncode wrote.
func (r *PaginatedResultSet[T]) GobDecode(data []byte) error {
	var w resultSetWire[T]
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&w); err != nil {
		return err
	}
	r.items, r.params = w.Items, w.Params
	return nil
}

// sortFieldWire is SortField with exported fields for gob.
type sortFieldWire struct {
	Field            string
	DefaultDirection string
	Locked           bool
}

// sortableWire is SortableFields with exported fields for gob.
type sortableWire struct {
	Keys   []string
	Fields map[string][]sortFieldWire
}

// GobEncode encodes the keys in order with their fields.
func (s *SortableFields) GobEncode() ([]byte, error) {
	w := sortableWire{Keys: s.keys, Fields: make(map[string][]sortFieldWire, len(s.fields))}
	for key, fields := range s.fields {
		out := make([]sortFieldWire, len(fields))
		for i, f := range fields {
			out[i] = sortFieldWire{Field: f.field, DefaultDirection: f.defaultDirection, Locked: f.locked}
		}
		w.Fields[key] = out
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(w); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// GobDecode replaces s with what GobEncode wrote.
func (s *SortableFields) GobDecode(data []byte) error {
	var w sortableWire
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&w); err != nil {
		return err
	}
	s.keys = w.Keys
	s.fields = make(map[string][]SortField, len(w.Fields))
	for key, fields := range w.Fields {
		out := make([]SortField, len(fields))
		for i, f := range fields {
			out[i] = SortField{field: f.Field, defaultDirection: f.DefaultDirection, locked: f.Locked}
		}
		s.fields[key] = out
	}
	return nil
}
