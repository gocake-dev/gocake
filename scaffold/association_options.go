package scaffold

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// errNoAssociationOptions denies (403) a write to an association the
// scaffold has no AssociationOptions for: there is no unscoped fallback.
func errNoAssociationOptions(alias string) error {
	return cakehttp.NewForbiddenError("The " + alias + " association is not available: the scaffold declares no association options.")
}

// writable reports whether the request's field allowlist lets the client
// write a: its foreign key for belongsTo, its property for belongsToMany.
func (r *request) writable(a association) bool {
	switch a.Type() {
	case orm.ManyToOne:
		return slices.Contains(r.fieldNames, a.info.ForeignKey)
	case orm.ManyToMany:
		return slices.Contains(r.fieldNames, a.Property())
	}
	return false
}

// requireAssociationOptions denies add and edit (403) when the request can
// write an association and the scaffold has no AssociationOptions: a
// configuration that would otherwise offer every row of the target table.
func (s *Scaffold[E]) requireAssociationOptions(r *request) error {
	if s.AssociationOptions != nil {
		return nil
	}
	for _, a := range r.assocs {
		if r.writable(a) {
			return errNoAssociationOptions(a.Name())
		}
	}
	return nil
}

// associationOptions returns the choices of assoc from s.AssociationOptions,
// resolved once per request and alias (an empty result included). The result
// is never nil: no options is an empty list, which offers no choice and
// admits no submitted ID. A missing callback is a 403.
func (s *Scaffold[E]) associationOptions(ctx context.Context, r *request, assoc string) ([]view.Option, error) {
	if s.AssociationOptions == nil {
		return nil, errNoAssociationOptions(assoc)
	}
	if opts, cached := r.assocOpts[assoc]; cached {
		return opts, nil
	}
	opts, err := s.AssociationOptions(ctx, r.ctrl, assoc)
	if err != nil {
		return nil, err
	}
	if opts == nil {
		opts = []view.Option{}
	}
	if r.assocOpts == nil {
		r.assocOpts = map[string][]view.Option{}
	}
	r.assocOpts[assoc] = opts
	return opts, nil
}

// validateAssociations validates the BelongsTo foreign keys and
// BelongsToMany _ids in data, as submitted or as BeforeMarshal left them,
// against the choices of s.AssociationOptions. A value outside the choices,
// or a malformed one, removes the whole field from data, so it is never
// marshalled into the entity, and adds an "inScope" field error: a
// belongsToMany list with one bad ID is rejected as a whole. An empty
// foreign key and an empty _ids list pass, clearing the relationship.
//
// The value compared with the choices is the value the ORM marshals,
// character for character: nothing is trimmed, so " 7" is not the choice
// "7" and a key of spaces is not the empty one. An accepted _ids value is
// replaced in data by the list of exactly the IDs that were checked.
//
// Without an AssociationOptions callback a writable association is a 403
// (see requireAssociationOptions); a value only BeforeMarshal can have set,
// for an association the client cannot write, is trusted as it is.
func (s *Scaffold[E]) validateAssociations(ctx context.Context, r *request, data map[string]any) (validation.Errors, error) {
	var errs validation.Errors
	reject := func(field, msg string) {
		if errs == nil {
			errs = validation.Errors{}
		}
		delete(data, field)
		errs[field] = append(errs[field], validation.RuleError{
			Rule:    "inScope",
			Message: msg,
		})
	}
	for _, a := range r.assocs {
		var field string
		switch a.Type() {
		case orm.ManyToOne:
			field = a.info.ForeignKey
		case orm.ManyToMany:
			field = a.Property()
		default:
			continue
		}
		raw, exists := data[field]
		if !exists {
			continue
		}
		if s.AssociationOptions == nil {
			if r.writable(a) {
				return nil, errNoAssociationOptions(a.Name())
			}
			continue
		}
		opts, err := s.associationOptions(ctx, r, a.Name())
		if err != nil {
			return nil, err
		}
		if a.Type() == orm.ManyToOne {
			if raw == nil {
				continue
			}
			if !isScalar(raw) {
				reject(field, "The selected value is not allowed.")
				continue
			}
			// Only the empty string clears the key; any other value,
			// one of spaces included, must be a choice as it is.
			val := scalarString(raw)
			if val != "" && !optionContains(opts, val) {
				reject(field, "The selected value is not allowed.")
				continue
			}
			if val != "" {
				switch raw.(type) {
				case float64, float32, json.Number:
					// Pass the exact validated canonical string so ORM
					// string-key marshaling never diverges from validation.
					data[field] = val
				}
			}
			continue
		}
		ids, ok := submittedIDs(raw)
		if !ok || slices.ContainsFunc(ids, func(id any) bool { return !optionContains(opts, scalarString(id)) }) {
			reject(field, "One or more selected values are not allowed.")
			continue
		}
		for i, id := range ids {
			switch id.(type) {
			case float64, float32, json.Number:
				ids[i] = scalarString(id)
			}
		}
		data[field] = map[string]any{"_ids": ids}
	}
	return errs, nil
}

// editPreload returns the containment of the edit lookup. A readable
// belongsToMany is contained as it is. One the request can write but not
// read is contained only as far as the form needs its selected IDs: the
// linked rows among the association's choices, so rows the caller is not
// offered stay unloaded. Anything else is not loaded.
func (s *Scaffold[E]) editPreload(ctx context.Context, r *request) (func(*orm.Query[E]) *orm.Query[E], error) {
	var steps []func(*orm.Query[E]) *orm.Query[E]
	for _, a := range r.assocs {
		if a.Type() != orm.ManyToMany {
			continue
		}
		name := a.Name()
		if s.readable(name) {
			steps = append(steps, func(q *orm.Query[E]) *orm.Query[E] { return q.Contain(name) })
			continue
		}
		if !r.writable(a) {
			continue
		}
		opts, err := s.associationOptions(ctx, r, name)
		if err != nil {
			return nil, err
		}
		keys, err := optionKeys(ctx, a.TargetTable(), opts)
		if err != nil {
			return nil, err
		}
		if len(keys) == 0 {
			continue
		}
		target := a.TargetTable()
		cond := map[string]any{target.AliasField(target.PrimaryKey()[0]) + " IN": keys}
		steps = append(steps, func(q *orm.Query[E]) *orm.Query[E] {
			return q.ContainWith(name, func(tq orm.AnyQuery) orm.AnyQuery { return tq.Where(cond) })
		})
	}
	if len(steps) == 0 {
		return nil, nil
	}
	return func(q *orm.Query[E]) *orm.Query[E] {
		for _, step := range steps {
			q = step(q)
		}
		return q
	}, nil
}

// optionKeys are the values of opts as keys of target's primary key column:
// integers for an integer key, the text otherwise. A value that does not fit
// the key's type names no row and is left out.
func optionKeys(ctx context.Context, target orm.AnyTable, opts []view.Option) ([]any, error) {
	columns, err := target.Columns(ctx)
	if err != nil {
		return nil, err
	}
	integer := false
	for _, col := range columns {
		if col.Name == target.PrimaryKey()[0] {
			integer = slices.Contains([]string{schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInteger, schema.TypeTinyInteger}, col.Type)
		}
	}
	var keys []any
	for _, opt := range opts {
		if opt.Value == "" {
			continue
		}
		if !integer {
			keys = append(keys, opt.Value)
			continue
		}
		if n, err := strconv.ParseInt(opt.Value, 10, 64); err == nil {
			keys = append(keys, n)
		}
	}
	return keys, nil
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

// submittedIDs reads the IDs of a belongsToMany value {"_ids": ...}: a
// list of scalars, or a map of them as a form's indexed inputs parse (read
// in the order of its keys). The IDs are returned as they were submitted,
// untrimmed, for the ORM to marshal the very values that were checked.
// Empty-string and null entries (the hidden input of a multiple select)
// are left out, so an absent, null or empty _ids, and the lone "" of that
// hidden input, are the explicit empty list, which is never nil. ok is
// false for a malformed value: one that is not such a map, holds anything
// but scalars, or whose _ids is a scalar other than "", which names no
// collection and which the ORM would read as no IDs at all, clearing the
// relationship.
func submittedIDs(raw any) (ids []any, ok bool) {
	m, isMap := raw.(map[string]any)
	if !isMap {
		return nil, false
	}
	ids, ok = []any{}, true
	add := func(v any) {
		switch {
		case v == nil:
		case !isScalar(v):
			ok = false
		case scalarString(v) != "":
			ids = append(ids, v)
		}
	}
	switch v := m["_ids"].(type) {
	case nil:
	case []any:
		for _, item := range v {
			add(item)
		}
	case []string:
		for _, item := range v {
			add(item)
		}
	case []int:
		for _, item := range v {
			add(item)
		}
	case []int64:
		for _, item := range v {
			add(item)
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			add(v[key])
		}
	case string:
		ok = v == ""
	default:
		ok = false
	}
	if !ok {
		return nil, false
	}
	return ids, true
}
