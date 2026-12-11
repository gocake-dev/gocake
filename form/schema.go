// Package form provides modelless forms, field schemas and form protection.
package form

import (
	"maps"
	"slices"
)

// Schema keeps field names in declaration order. Its zero value is empty.
type Schema struct {
	names  []string
	fields map[string]map[string]any
}

// FieldDefinition describes a named field using a type string or attribute map.
type FieldDefinition struct {
	Name       string
	Attributes any
}

// AddFields adds each field definition to the schema in order.
func (s *Schema) AddFields(fields ...FieldDefinition) *Schema {
	for _, field := range fields {
		s.AddField(field.Name, field.Attributes)
	}
	return s
}

// AddField adds a field to the schema using a type string or attribute map
// (whitelisted to type, length, precision, and default). Replacing an existing
// field updates its attributes without changing its position in Fields.
func (s *Schema) AddField(name string, attributes any) *Schema {
	field := map[string]any{"type": nil, "length": nil, "precision": nil, "default": nil}
	switch attrs := attributes.(type) {
	case string:
		field["type"] = attrs
	case map[string]any:
		for key := range field {
			field[key] = attrs[key]
		}
	}
	if s.fields == nil {
		s.fields = make(map[string]map[string]any)
	}
	if _, exists := s.fields[name]; !exists {
		s.names = append(s.names, name)
	}
	s.fields[name] = field
	return s
}

// RemoveField removes a field from the schema if present.
func (s *Schema) RemoveField(name string) *Schema {
	if index := slices.Index(s.names, name); index >= 0 {
		s.names = slices.Delete(s.names, index, index+1)
		delete(s.fields, name)
	}
	return s
}

// Fields returns the field names in declaration order.
func (s *Schema) Fields() []string { return slices.Clone(s.names) }

// Field returns a copy of the named field's attributes, or nil if absent.
func (s *Schema) Field(name string) map[string]any { return maps.Clone(s.fields[name]) }

// FieldType reports the field's string type and whether one is set.
func (s *Schema) FieldType(name string) (string, bool) {
	t, ok := s.fields[name]["type"].(string)
	return t, ok
}

// DebugInfo returns a printable snapshot of the schema's fields.
func (s *Schema) DebugInfo() map[string]any {
	fields := make(map[string]map[string]any, len(s.fields))
	for name := range s.fields {
		fields[name] = s.Field(name)
	}
	return map[string]any{"_fields": fields}
}
