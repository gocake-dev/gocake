package database

import "maps"

// TypeMap maps field names to type names (CakePHP's TypeMap): the types
// set for the conditions being added win over the defaults, which are
// usually the columns of the tables a query reads.
//
// A TypeMap keeps copies of the maps it is given and its getters return
// copies, so a caller's map never aliases it. Expressions share a TypeMap
// by pointer but never change it: QueryExpression.Add copies it before
// adding types (see Add).
type TypeMap struct {
	defaults map[string]string
	types    map[string]string
}

// NewTypeMap returns a type map with a copy of the given defaults (nil for
// none).
func NewTypeMap(defaults map[string]string) *TypeMap {
	return &TypeMap{defaults: maps.Clone(defaults)}
}

// SetDefaults replaces the defaults with a copy of defaults and returns m.
func (m *TypeMap) SetDefaults(defaults map[string]string) *TypeMap {
	m.defaults = maps.Clone(defaults)
	return m
}

// Defaults returns a copy of the defaults.
func (m *TypeMap) Defaults() map[string]string { return maps.Clone(m.defaults) }

// AddDefaults adds the types of fields that have no default yet.
func (m *TypeMap) AddDefaults(types map[string]string) {
	merged := maps.Clone(types)
	if merged == nil {
		merged = map[string]string{}
	}
	maps.Copy(merged, m.defaults)
	m.defaults = merged
}

// SetTypes replaces the types that win over the defaults with a copy of
// types and returns m.
func (m *TypeMap) SetTypes(types map[string]string) *TypeMap {
	m.types = maps.Clone(types)
	return m
}

// Types returns a copy of the types set with SetTypes.
func (m *TypeMap) Types() map[string]string { return maps.Clone(m.types) }

// Type returns the type of field, "" when it has none. A type set to ""
// falls through to the default, as PHP's null does.
func (m *TypeMap) Type(field string) string {
	if t := m.types[field]; t != "" {
		return t
	}
	return m.defaults[field]
}

// ToMap returns every field's type, the types winning over the defaults.
func (m *TypeMap) ToMap() map[string]string {
	out := maps.Clone(m.defaults)
	if out == nil {
		out = map[string]string{}
	}
	maps.Copy(out, m.types)
	return out
}

// Clone returns a copy of m that can be changed without changing m.
func (m *TypeMap) Clone() *TypeMap {
	return &TypeMap{defaults: maps.Clone(m.defaults), types: maps.Clone(m.types)}
}

// withTypes returns m when types change nothing in it, otherwise a copy of
// m whose types are m's with types added (types winning).
func (m *TypeMap) withTypes(types map[string]string) *TypeMap {
	changed := false
	for field, t := range types {
		if cur, ok := m.types[field]; !ok || cur != t {
			changed = true
			break
		}
	}
	if !changed {
		return m
	}
	c := m.Clone()
	if c.types == nil {
		c.types = make(map[string]string, len(types))
	}
	maps.Copy(c.types, types)
	return c
}
