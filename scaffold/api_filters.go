package scaffold

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// wantsJSON reports whether this request should be answered with JSON:
// always true when s.JSON is set, otherwise when the route extension is
// "json" (.json) or the Accept header prefers application/json over text/html.
func (s *Scaffold[E]) wantsJSON(req *cakehttp.ServerRequest) bool {
	if s.JSON {
		return true
	}
	if req == nil {
		return false
	}
	if p, ok := routing.RequestParams(req); ok && strings.EqualFold(p.Ext, "json") {
		return true
	}
	if ext, ok := req.Param("_ext").(string); ok && strings.EqualFold(ext, "json") {
		return true
	}
	return cakehttp.PreferredType(req, "application/json", "text/html") == "application/json"
}

// renderJSON encodes payload as JSON onto the controller response with status
// and disables HTML auto-rendering.
func (s *Scaffold[E]) renderJSON(r *request, status int, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp := r.c.Response()
	resp.SetStatus(status)
	resp.Header().Set("Content-Type", "application/json; charset=UTF-8")
	resp.SetBody(string(b))
	r.c.DisableAutoRender()
	return nil
}

func isNotFoundError(err error) bool {
	if sc, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
		return sc.StatusCode() == http.StatusNotFound
	}
	return false
}

// associationOptions returns the scoped options for assoc from
// s.AssociationOptions (cached per request). ok is false when
// AssociationOptions is nil or returns a nil slice (falling back to unscoped
// FindList).
func (s *Scaffold[E]) associationOptions(ctx context.Context, r *request, assoc string) ([]view.Option, bool, error) {
	if s.AssociationOptions == nil {
		return nil, false, nil
	}
	if r.assocOpts != nil {
		if opts, cached := r.assocOpts[assoc]; cached {
			return opts, opts != nil, nil
		}
	}
	opts, err := s.AssociationOptions(ctx, r.ctrl, assoc)
	if err != nil {
		return nil, false, err
	}
	if r.assocOpts == nil {
		r.assocOpts = map[string][]view.Option{}
	}
	r.assocOpts[assoc] = opts
	return opts, opts != nil, nil
}

// validateScopedAssociations validates submitted BelongsTo foreign keys and
// BelongsToMany _ids against any non-nil option lists returned by
// s.AssociationOptions. Disallowed keys are removed from data so cross-tenant
// IDs are never marshalled into the entity, and field errors are returned.
func (s *Scaffold[E]) validateScopedAssociations(ctx context.Context, r *request, data map[string]any) (validation.Errors, error) {
	if s.AssociationOptions == nil {
		return nil, nil
	}
	var errs validation.Errors
	addErr := func(field, msg string) {
		if errs == nil {
			errs = validation.Errors{}
		}
		errs[field] = append(errs[field], validation.RuleError{
			Rule:    "inScope",
			Message: msg,
		})
	}
	for _, a := range r.assocs {
		switch a.Type() {
		case orm.ManyToOne:
			raw, exists := data[a.info.ForeignKey]
			if !exists {
				continue
			}
			opts, scoped, err := s.associationOptions(ctx, r, a.Name())
			if err != nil {
				return nil, err
			}
			if !scoped {
				continue
			}
			val := strings.TrimSpace(scalarString(raw))
			if val == "" {
				continue
			}
			if !optionContains(opts, val) {
				delete(data, a.info.ForeignKey)
				addErr(a.info.ForeignKey, "The selected value is not allowed.")
			}
		case orm.ManyToMany:
			raw, exists := data[a.Property()]
			if !exists {
				continue
			}
			opts, scoped, err := s.associationOptions(ctx, r, a.Name())
			if err != nil {
				return nil, err
			}
			if !scoped {
				continue
			}
			for _, id := range extractSubmittedIDs(raw) {
				if !optionContains(opts, id) {
					delete(data, a.Property())
					addErr(a.Property(), "One or more selected values are not allowed.")
					break
				}
			}
		}
	}
	return errs, nil
}

func applyValidationErrors(entity any, errs validation.Errors) {
	if len(errs) == 0 {
		return
	}
	if h, ok := entity.(orm.ErrorHolder); ok {
		h.SetErrors(errs, false)
	}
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
					q = q.Where(map[string]any{s.table.AliasField(f.Field) + " LIKE": "%" + raw + "%"})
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

func hasColumnNamed(columns []schema.Column, name string) bool {
	for _, col := range columns {
		if col.Name == name {
			return true
		}
	}
	return false
}

func isScalar(v any) bool {
	switch v.(type) {
	case string, json.Number, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, float32, float64:
		return true
	default:
		return false
	}
}

func isScalarOrScalarSlice(v any) bool {
	if isScalar(v) {
		return true
	}
	switch s := v.(type) {
	case []string, []int, []int64:
		return true
	case []any:
		for _, item := range s {
			if item != nil && !isScalar(item) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func scalarString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	default:
		return fmt.Sprint(x)
	}
}

func optionContains(opts []view.Option, val string) bool {
	for _, opt := range opts {
		if opt.Value == val {
			return true
		}
	}
	return false
}

func extractSubmittedIDs(raw any) []string {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	idsVal, ok := m["_ids"]
	if !ok || idsVal == nil {
		return nil
	}
	var out []string
	appendVal := func(v any) {
		if s := strings.TrimSpace(scalarString(v)); s != "" {
			out = append(out, s)
		}
	}
	switch v := idsVal.(type) {
	case []any:
		for _, item := range v {
			appendVal(item)
		}
	case []string:
		for _, item := range v {
			appendVal(item)
		}
	case []int:
		for _, item := range v {
			appendVal(item)
		}
	case []int64:
		for _, item := range v {
			appendVal(item)
		}
	case map[string]any:
		for _, item := range v {
			appendVal(item)
		}
	default:
		appendVal(v)
	}
	return out
}
