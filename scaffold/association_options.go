package scaffold

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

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
