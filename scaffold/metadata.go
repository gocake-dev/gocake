package scaffold

import (
	"maps"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/controller"
)

// ScaffoldMetadata returns static inspection metadata describing s without
// querying the database. It returns false when s is nil.
func (s *Scaffold[E]) ScaffoldMetadata() (controller.ScaffoldMetadata, bool) {
	if s == nil {
		return controller.ScaffoldMetadata{}, false
	}
	meta := controller.ScaffoldMetadata{
		PrimaryKey:            s.primaryKey,
		JSON:                  s.JSON,
		Actions:               []string{"add", "delete", "edit", "index", "view"},
		IndexFields:           slices.Clone(s.IndexFields),
		ViewFields:            slices.Clone(s.ViewFields),
		FormFields:            slices.Clone(s.FormFields),
		AddFields:             slices.Clone(s.AddFields),
		EditFields:            slices.Clone(s.EditFields),
		ExcludeFields:         slices.Clone(s.ExcludeFields),
		HasScopeQuery:         s.ScopeQuery != nil,
		HasAuthorize:          s.Authorize != nil,
		HasBeforeMarshal:      s.BeforeMarshal != nil,
		HasAfterSave:          s.AfterSave != nil,
		HasAssociationOptions: s.AssociationOptions != nil,
	}
	if s.table != nil {
		meta.TableAlias = s.table.Alias()
		meta.TableName = s.table.TableName()
	}
	if len(s.Prefixes) > 0 {
		meta.Prefixes = maps.Clone(s.Prefixes)
	}
	if len(s.Filters) > 0 {
		meta.Filters = make([]controller.ScaffoldFilterMetadata, 0, len(s.Filters))
		for _, f := range s.Filters {
			param := f.Param
			if param == "" {
				param = f.Field
			}
			mode := f.Mode
			if mode == "" {
				mode = FilterExact
			}
			meta.Filters = append(meta.Filters, controller.ScaffoldFilterMetadata{
				Field: f.Field,
				Param: param,
				Mode:  mode,
			})
		}
		slices.SortFunc(meta.Filters, func(a, b controller.ScaffoldFilterMetadata) int {
			return strings.Compare(a.Field, b.Field)
		})
	}
	return meta, true
}
