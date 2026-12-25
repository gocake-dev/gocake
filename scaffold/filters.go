package scaffold

import (
	"context"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

// Filter modes for declarative index filters.
const (
	// FilterExact matches column = value (default when Filter.Mode is empty).
	FilterExact = "exact"
	// FilterSearch matches substrings case-insensitively across SQLite,
	// PostgreSQL, and MySQL via LOWER(column) LIKE LOWER('%value%').
	FilterSearch = "search"
)

// Filter declares one query-string filter on the scaffold index action.
type Filter struct {
	// Field is the table column to filter on (must be a visible table column).
	Field string
	// Param is the query parameter name; defaults to Field when empty.
	Param string
	// Label is the filter control label / placeholder; defaults to humanized Field/Param.
	Label string
	// Mode is FilterExact ("exact", default) or FilterSearch ("search").
	Mode string
	// Options restricts FilterExact to an allowlist of values and renders a
	// <select> dropdown in the index filter bar.
	Options []view.Option
	// OptionsFunc optionally computes Options per request (for example,
	// tenant-scoped options).
	OptionsFunc func(ctx context.Context, ctrl controller.Controller) ([]view.Option, error)
}

// FilterControl is one prepared filter control exposed to Scaffolds/index.html
// in the scaffoldFilters view variable.
type FilterControl struct {
	Field   string
	Param   string
	Label   string
	Mode    string
	Value   string
	Options []view.Option
}

// applyFilters evaluates s.Filters against the request query string, applies
// validated WHERE clauses to q, and returns the prepared FilterControl list
// for the index template.
func (s *Scaffold[E]) applyFilters(ctx context.Context, r *request, q *orm.Query[E]) (*orm.Query[E], []FilterControl, bool, error) {
	if len(s.Filters) == 0 {
		return q, nil, false, nil
	}
	controls := make([]FilterControl, 0, len(s.Filters))
	hasActive := false
	invalidSeen := false
	for _, f := range s.Filters {
		col, ok := findVisibleColumn(r.columns, r.hidden, f.Field)
		if !ok {
			continue
		}
		param := f.Param
		if param == "" {
			param = f.Field
		}
		label := f.Label
		if label == "" {
			label = utility.Humanize(f.Field, "_")
		}
		mode := f.Mode
		if mode == "" {
			mode = FilterExact
		}
		opts := f.Options
		if f.OptionsFunc != nil {
			var err error
			opts, err = f.OptionsFunc(ctx, r.ctrl)
			if err != nil {
				return nil, nil, false, err
			}
		}
		raw := strings.TrimSpace(r.c.Request().Query().Get(param))
		appliedVal := ""
		if raw != "" {
			if len(opts) > 0 && !optionContains(opts, raw) {
				invalidSeen = true
			} else {
				switch mode {
				case FilterSearch:
					hasActive = true
					appliedVal = raw
					lowerCol := database.NewFunctionExpression(
						"LOWER",
						[]any{database.NewIdentifierExpression(s.table.AliasField(f.Field))},
						nil,
						"string",
					)
					lowerPattern := database.NewFunctionExpression(
						"LOWER",
						[]any{"%" + raw + "%"},
						[]string{"string"},
						"string",
					)
					q = q.Where(database.NewComparisonExpression(lowerCol, lowerPattern, "string", "LIKE"))
				default:
					val, valid := convertFilterValue(col, raw)
					if valid {
						hasActive = true
						appliedVal = raw
						q = q.Where(map[string]any{s.table.AliasField(f.Field): val})
					} else {
						invalidSeen = true
					}
				}
			}
		}
		controls = append(controls, FilterControl{
			Field:   f.Field,
			Param:   param,
			Label:   label,
			Mode:    mode,
			Value:   appliedVal,
			Options: opts,
		})
	}
	if invalidSeen && !r.json {
		r.c.Flash().Error("Invalid filter parameters.")
	}
	return q, controls, hasActive, nil
}

func convertFilterValue(col schema.Column, raw string) (any, bool) {
	switch col.Type {
	case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInteger, schema.TypeTinyInteger:
		n, err := strconv.ParseInt(raw, 10, 64)
		return n, err == nil
	case schema.TypeBoolean:
		switch strings.ToLower(raw) {
		case "1", "true", "on", "yes":
			return true, true
		case "0", "false", "off", "no":
			return false, true
		default:
			return nil, false
		}
	default:
		return raw, true
	}
}
