package scaffold

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// marshalOptions explicitly opens belongsToMany properties (restricted to
// {"_ids": ...}) as well as any server-owned fields injected or overwritten by
// BeforeMarshal, so entities whose Accessible() omits them still marshal
// cleanly.
func (s *Scaffold[E]) marshalOptions(r *request, beforeKeys, data map[string]any) []orm.MarshalOption {
	access := map[string]bool{}
	var opts []orm.MarshalOption
	addedM2M := map[string]bool{}
	for _, a := range r.assocs {
		if a.Type() == orm.ManyToMany && slices.Contains(r.fieldNames, a.Property()) {
			access[a.Property()] = true
			opts = append(opts, orm.AssociatedWith(a.Name(), orm.OnlyIDs()))
			addedM2M[a.Property()] = true
		}
	}
	if s.BeforeMarshal != nil {
		for k, v := range data {
			prev, existed := beforeKeys[k]
			if !existed || !sameScalarOrRef(prev, v) {
				access[k] = true
				for _, a := range r.assocs {
					if a.Type() == orm.ManyToMany && a.Property() == k && !addedM2M[k] {
						opts = append(opts, orm.AssociatedWith(a.Name(), orm.OnlyIDs()))
						addedM2M[k] = true
					}
				}
			}
		}
	}
	// The custom-fields column is opened for what the client submitted only
	// when the request's field allowlist holds it (formData takes it on the
	// same condition); a value BeforeMarshal set is opened above.
	if r.customWritable() {
		if _, hasCF := data[r.customCol]; hasCF {
			access[r.customCol] = true
		}
	}
	if len(access) == 0 {
		return nil
	}
	return append([]orm.MarshalOption{orm.AccessibleFields(access)}, opts...)
}

func sameScalarOrRef(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case int:
		y, ok := b.(int)
		return ok && x == y
	case int64:
		y, ok := b.(int64)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	default:
		return false
	}
}

// formData is the request data the form can send: the values of the
// form's own controls (inputs), and nothing else. An entity without an
// Accessible map accepts every field (CakePHP's ['*' => true]), the
// marshaller saves nested association data with a key as an update of
// that row, and Table.Save turns a new entity whose key exists into an
// update; so a posted id would make an add overwrite another row, a
// posted supplier[id] change another table, and a field the form left
// out (BeforeScaffold, a hidden password) would still be written. A
// belongsToMany control ("tags._ids") passes only the _ids of its
// property (or, in JSON/form payloads without nested property._ids, a
// flat "<singular>_ids" slice of scalar IDs when no column has that name).
// The custom fields are one more control of the form: their column's value
// passes only when the request's field allowlist holds the column.
func (s *Scaffold[E]) formData(r *request) map[string]any {
	body := r.body
	if body == nil {
		body = r.c.Request().ParsedBody()
	}
	data := map[string]any{}
	for _, in := range s.inputs(r, nil) {
		property, ids := strings.CutSuffix(in.Field, "._ids")
		v, ok := body[property]
		if !ok {
			if ids {
				alt := utility.Singularize(property) + "_ids"
				if alt != property && !hasColumnNamed(r.columns, alt) {
					// A malformed flat list is passed on as it is, for
					// validateAssociations to reject it.
					if rawIDs, hasAlt := body[alt]; hasAlt && rawIDs != nil {
						data[property] = map[string]any{"_ids": rawIDs}
					}
				}
			}
			continue
		}
		if ids {
			nested, isMap := v.(map[string]any)
			if v, ok = nested["_ids"]; !isMap || !ok {
				continue
			}
			v = map[string]any{"_ids": v}
		}
		data[property] = v
	}
	if r.customWritable() {
		if rawCF, ok := body[r.customCol]; ok {
			data[r.customCol] = rawCF
		}
	}
	return data
}

// entityErrorMessages joins all non-empty error messages on entity (in
// field-name order, deduplicated), or returns "" when there are none.
func entityErrorMessages(entity any) string {
	holder, ok := entity.(orm.ErrorHolder)
	if !ok {
		return ""
	}
	errs := holder.Errors()
	if len(errs) == 0 {
		return ""
	}
	var msgs []string
	for _, field := range slices.Sorted(maps.Keys(errs)) {
		for _, fe := range errs[field] {
			if fe.Message != "" && !slices.Contains(msgs, fe.Message) {
				msgs = append(msgs, fe.Message)
			}
		}
	}
	return strings.Join(msgs, " ")
}

// find loads the entity whose key is the first passed argument, with the
// contained associations: a 404
// "Invalid <name>" when there is no argument, when it does not fit the
// key column's type, or when no row has it.
//
// The lookup runs through the scaffold's member scope (ScopeMember, else
// ScopeQuery), so a record outside the scope answers with the same 404 as
// one that does not exist.
func (s *Scaffold[E]) find(ctx context.Context, r *request, name string, contain func(*orm.Query[E]) *orm.Query[E]) (*E, error) {
	notFound := cakehttp.NewNotFoundError("Invalid " + name)
	if len(r.pass) == 0 {
		return nil, notFound
	}
	key, ok := s.key(r, r.pass[0])
	if !ok {
		return nil, notFound
	}
	entity, err := s.lookup(ctx, r.ctrl, r.action, key, contain)
	if _, missing := errors.AsType[*datasource.RecordNotFoundError](err); missing {
		return nil, notFound
	}
	return entity, err
}

// isInvalidKeyError reports PostgreSQL's 22P02: text that cannot be cast to
// a native key type (for example UUID), which the database rejects before a
// missing row can be reported.
func isInvalidKeyError(err error) bool {
	state, ok := errors.AsType[interface {
		error
		SQLState() string
	}](err)
	return ok && state.SQLState() == "22P02"
}

// key converts a passed argument to the primary key column's type: an
// integer column takes decimal integers only.
func (s *Scaffold[E]) key(r *request, arg string) (any, bool) {
	for _, col := range r.columns {
		if col.Name != s.primaryKey {
			continue
		}
		switch col.Type {
		case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInteger, schema.TypeTinyInteger:
			n, err := strconv.ParseInt(arg, 10, 64)
			return n, err == nil
		}
		return arg, arg != ""
	}
	return arg, arg != ""
}

func applyValidationErrors(entity any, errs validation.Errors) {
	if len(errs) == 0 {
		return
	}
	if h, ok := entity.(orm.ErrorHolder); ok {
		h.SetErrors(errs, false)
	}
}
