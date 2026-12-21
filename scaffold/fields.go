package scaffold

import (
	"slices"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
)

// formExcluded are the fields the form leaves out besides the primary
// key, as Scaffolds/form.ctp passes them to FormHelper::inputs.
var formExcluded = []string{"created", "modified", "updated"}

// defaultFields returns the column names offered for action before
// BeforeScaffold runs: action-specific fields when configured (AddFields /
// EditFields fall back to FormFields), otherwise all visible columns minus
// ExcludeFields (and any SoftDeleteBehavior column, plus belongsToMany
// properties on add/edit).
func (s *Scaffold[E]) defaultFields(action string, columns []schema.Column, hidden []string, assocs []association) []string {
	var chosen []string
	switch action {
	case "index":
		chosen = s.IndexFields
	case "view":
		chosen = s.ViewFields
	case "add":
		if len(s.AddFields) > 0 {
			chosen = s.AddFields
		} else {
			chosen = s.FormFields
		}
	case "edit":
		if len(s.EditFields) > 0 {
			chosen = s.EditFields
		} else {
			chosen = s.FormFields
		}
	}
	if len(chosen) > 0 {
		out := make([]string, 0, len(chosen))
		for _, name := range chosen {
			if !slices.Contains(hidden, name) && !slices.Contains(s.ExcludeFields, name) && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		return out
	}
	sdField := s.softDeleteField()
	var fields []string
	for _, col := range visible(columns, hidden) {
		if sdField != "" && col.Name == sdField {
			continue
		}
		if !slices.Contains(s.ExcludeFields, col.Name) {
			fields = append(fields, col.Name)
		}
	}
	if action == "add" || action == "edit" {
		for _, a := range assocs {
			if a.Type() == orm.ManyToMany && !slices.Contains(s.ExcludeFields, a.Property()) && !slices.Contains(fields, a.Property()) {
				fields = append(fields, a.Property())
			}
		}
	}
	return fields
}

func (s *Scaffold[E]) softDeleteField() string {
	if s == nil || s.table == nil {
		return ""
	}
	for _, name := range s.table.Behaviors().Loaded() {
		b, ok := s.table.Behaviors().Get(name)
		if !ok {
			continue
		}
		if sdb, ok := b.(*orm.SoftDeleteBehavior); ok {
			return sdb.FieldName()
		}
	}
	return ""
}

// visible are columns without the hidden ones.
func visible(columns []schema.Column, hidden []string) []schema.Column {
	var out []schema.Column
	for _, col := range columns {
		if !slices.Contains(hidden, col.Name) {
			out = append(out, col)
		}
	}
	return out
}

func findVisibleColumn(columns []schema.Column, hidden []string, name string) (schema.Column, bool) {
	if slices.Contains(hidden, name) {
		return schema.Column{}, false
	}
	for _, col := range columns {
		if col.Name == name {
			return col, true
		}
	}
	return schema.Column{}, false
}

func hasColumnNamed(columns []schema.Column, name string) bool {
	for _, col := range columns {
		if col.Name == name {
			return true
		}
	}
	return false
}
