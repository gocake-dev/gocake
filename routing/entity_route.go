package routing

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// EntityRoute fills missing placeholders from an entity's columns or a string-keyed map.
type EntityRoute struct{ *Route }

// EntityRouteClass constructs a route that accepts URLArray.Entity during reverse routing.
func EntityRouteClass(template string, d map[string]string, o RouteOptions) (RouteParser, error) {
	r, err := NewRoute(template, d, o)
	if err != nil {
		return nil, err
	}
	return &EntityRoute{r}, nil
}

// Parse preserves the concrete route for subsequent reverse routing.
func (r *EntityRoute) Parse(path, method string) (*Params, error) {
	p, err := r.Route.Parse(path, method)
	if p != nil {
		p.Route = r
	}
	return p, err
}

// Match reports whether the entity and explicit URL fields fill the template.
// Invalid entity values panic with MatchEntity's error (call MatchEntity or
// RouteCollection.Match to receive the error).
func (r *EntityRoute) Match(u URLArray, ctx MatchContext) (string, bool) {
	path, ok, err := r.MatchEntity(u, ctx)
	if err != nil {
		panic(err)
	}
	return path, ok
}

// MatchEntity also reports an invalid entity type to callers that support errors.
func (r *EntityRoute) MatchEntity(u URLArray, ctx MatchContext) (string, bool, error) {
	m := newMatchURL(u)
	if u.Entity != nil {
		v := reflect.ValueOf(u.Entity)
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return "", false, fmt.Errorf("%w: route %q expects _entity to be a struct or string-keyed map, got nil %T", ErrInvalidRoute, r.template, u.Entity)
			}
			v = v.Elem()
		}
		isMap := v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String
		if !isMap && v.Kind() != reflect.Struct {
			return "", false, fmt.Errorf("%w: route %q expects _entity to be a struct or string-keyed map, got %T", ErrInvalidRoute, r.template, u.Entity)
		}
		for _, key := range r.keys {
			if m.isset(key) {
				continue
			}
			var field any
			if isMap {
				entry := v.MapIndex(reflect.ValueOf(key).Convert(v.Type().Key()))
				if entry.IsValid() {
					field = entry.Interface()
				}
			} else {
				field, _ = entityFieldValue(v, key)
			}
			if field != nil {
				m.vals[key] = fmt.Sprint(field)
			}
		}
	}
	path, ok := r.match(m, u, ctx, r.defaults)
	return path, ok, nil
}

// entityFieldValue looks up a column on a struct value by its `orm` tag name
// or snake-cased Go field name, matching orm.ColumnValue without importing orm.
func entityFieldValue(v reflect.Value, column string) (any, bool) {
	t := v.Type()
	for i := range t.NumField() {
		sf := t.Field(i)
		tag, tagged := sf.Tag.Lookup("orm")
		if !sf.IsExported() || tag == "-" || (sf.Anonymous && !tagged) {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "" {
			name = utility.FieldName(sf.Name)
		}
		if name != column {
			continue
		}
		fv := v.Field(i)
		if fv.Kind() == reflect.Pointer && fv.IsNil() {
			return nil, true
		}
		return reflect.Indirect(fv).Interface(), true
	}
	return nil, false
}
