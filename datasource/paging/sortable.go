package paging

import (
	"fmt"
	"strings"
)

// SortField is one field of a sort key with its direction rules,
// CakePHP's SortField: a default direction used when the request names
// none, and a lock that keeps the default whatever the request says.
//
//	paging.SortDesc("created")        // desc unless the request toggles it
//	paging.SortDesc("score").Lock()   // always desc
//	paging.SortBy("author")           // follows the requested direction
type SortField struct {
	field            string
	defaultDirection string
	locked           bool
}

// NewSortField returns a sort field on field with a default direction
// ("asc", "desc", or "" for none; case is ignored) that locked keeps
// whatever the request asks for. It panics if defaultDirection is not
// one of those values.
func NewSortField(field, defaultDirection string, locked bool) SortField {
	dir := strings.ToLower(defaultDirection)
	if dir != "" && dir != Asc && dir != Desc {
		panic(fmt.Sprintf("paging: invalid default sort direction %q (must be %q, %q, or \"\")", defaultDirection, Asc, Desc))
	}
	return SortField{field: field, defaultDirection: dir, locked: locked}
}

// SortBy returns a sort field without a default direction: it sorts the
// way the request asks, as a plain field name does in CakePHP's map.
func SortBy(field string) SortField { return SortField{field: field} }

// SortAsc returns a sort field that sorts ascending unless the request
// names a direction, SortField::asc.
func SortAsc(field string) SortField { return SortField{field: field, defaultDirection: Asc} }

// SortDesc returns a sort field that sorts descending unless the request
// names a direction; a requested direction toggles it, so asking for desc
// sorts it ascending, SortField::desc.
func SortDesc(field string) SortField { return SortField{field: field, defaultDirection: Desc} }

// Lock returns f with its direction locked to its default (asc when it has
// none), CakePHP's `locked: true`.
func (f SortField) Lock() SortField {
	f.locked = true
	return f
}

// Field returns the field name.
func (f SortField) Field() string { return f.field }

// DefaultDirection returns the default direction, "" when there is none.
func (f SortField) DefaultDirection() string { return f.defaultDirection }

// IsLocked reports whether the direction is locked.
func (f SortField) IsLocked() bool { return f.locked }

// Direction returns the direction to sort f in when the request asked for
// requested, specified saying whether it named a direction at all,
// SortField::getDirection. A locked field keeps its default; a field with
// a default uses it when no direction was named; a descending default is
// toggled by the request (asc keeps it desc, desc turns it asc); anything
// else follows the request.
func (f SortField) Direction(requested string, specified bool) string {
	if f.locked {
		if f.defaultDirection == "" {
			return Asc
		}
		return f.defaultDirection
	}
	if !specified && f.defaultDirection != "" {
		return f.defaultDirection
	}
	if f.defaultDirection == Desc {
		if requested == Desc {
			return Asc
		}
		return Desc
	}
	return requested
}

// SortableFields maps the sort keys a request may use to the fields they
// sort, CakePHP's SortableFieldsBuilder. A key may stand for itself, for
// another field ("name" sorting "Users.name") or for several fields with
// their own direction rules:
//
//	sortable := paging.NewSortableFields().
//		Add("title").
//		Add("name", paging.SortBy("Users.name")).
//		Add("newest", paging.SortDesc("created"), paging.SortAsc("title"))
//
// The keys keep the order they were added in.
type SortableFields struct {
	keys   []string
	fields map[string][]SortField
}

// NewSortableFields returns an empty set of sortable fields.
func NewSortableFields() *SortableFields {
	return &SortableFields{fields: map[string][]SortField{}}
}

// SortableFieldsOf returns sortable fields in which each key stands for
// itself, CakePHP's simple-array form (['title', 'created']).
func SortableFieldsOf(keys ...string) *SortableFields {
	s := NewSortableFields()
	for _, k := range keys {
		s.Add(k)
	}
	return s
}

// Add maps key to fields, or to the field key itself when fields is empty,
// replacing an earlier mapping of key, SortableFieldsBuilder::add. It
// returns s for chaining.
func (s *SortableFields) Add(key string, fields ...SortField) *SortableFields {
	if len(fields) == 0 {
		fields = []SortField{SortBy(key)}
	}
	if _, ok := s.fields[key]; !ok {
		s.keys = append(s.keys, key)
	}
	s.fields[key] = append([]SortField(nil), fields...)
	return s
}

// Keys returns the sort keys in the order they were added.
func (s *SortableFields) Keys() []string {
	return append([]string(nil), s.keys...)
}

// Fields returns the fields key sorts, and whether key is sortable.
func (s *SortableFields) Fields(key string) ([]SortField, bool) {
	f, ok := s.fields[key]
	return append([]SortField(nil), f...), ok
}

// Resolve returns the order a request for key in direction stands for,
// specified saying whether the request named the direction, or false when
// key is not sortable, SortableFieldsBuilder::resolve. Each field takes
// the direction its rules give (see SortField.Direction); a field named
// twice keeps its first place and its last direction.
func (s *SortableFields) Resolve(key, direction string, specified bool) ([]Order, bool) {
	fields, ok := s.fields[key]
	if !ok {
		return nil, false
	}
	var order []Order
	for _, f := range fields {
		order = set(order, Order{Field: f.field, Direction: f.Direction(direction, specified)})
	}
	return order, true
}

// clone returns a deep copy of s, or nil when s is nil.
func (s *SortableFields) clone() *SortableFields {
	if s == nil {
		return nil
	}
	cp := &SortableFields{
		keys:   append([]string(nil), s.keys...),
		fields: make(map[string][]SortField, len(s.fields)),
	}
	for k, v := range s.fields {
		cp.fields[k] = append([]SortField(nil), v...)
	}
	return cp
}
