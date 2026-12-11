package orm

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/utility"
)

// RowDecoder is a type that builds itself from a row, the DTO
// createFromArray factory of CakePHP: MapDTO and ProjectAs call
// DecodeRow on a new value instead of filling its fields by name. A
// decoder handles the rows nested in the row (contained associations)
// itself.
type RowDecoder interface {
	DecodeRow(row map[string]any) error
}

// MapDTO builds a D, a plain struct (a data transfer object, not an
// entity), from a row as AllRows gives one, DtoMapper::map. When *D is a
// RowDecoder, DecodeRow builds it. Otherwise each exported field takes the
// row's value under its `orm:"name"` tag or else its name in snake case
// (ArticleID <- "article_id"); keys no field names are ignored, and a
// field whose key is missing or nil keeps its zero value, Go's counterpart
// of a constructor parameter's default or null. A field holding a struct
// (or a pointer to one) that is not a column value takes a nested row
// (map[string]any) mapped the same way, a belongsTo or hasOne; a slice of
// them takes a list of rows, a hasMany or belongsToMany (CakePHP's
// #[CollectionOf], here the slice's element type). A value already of
// the field's type, time.Time among them, is set as it is; integers and
// floats convert to the field's width when they fit. A value that cannot
// go into its field is an error, as PHP's TypeError.
func MapDTO[D any](row map[string]any) (D, error) {
	var d D
	err := mapDTOInto(reflect.ValueOf(&d).Elem(), row)
	return d, err
}

// dtoPlan is how a DTO type is filled: by DecodeRow, or field by field.
type dtoPlan struct {
	decoder bool
	fields  []dtoField
	err     error
}

// dtoField is a field of a DTO and the row key it takes.
type dtoField struct {
	index []int
	name  string
	key   string
}

// dtoPlans caches the plan of each DTO type, DtoMapper's class cache;
// a Go type cannot change, so it is never cleared.
var dtoPlans sync.Map

var rowDecoderType = reflect.TypeFor[RowDecoder]()

// planOf returns the plan of the struct type t.
func planOf(t reflect.Type) *dtoPlan {
	if p, ok := dtoPlans.Load(t); ok {
		return p.(*dtoPlan)
	}
	p := &dtoPlan{}
	switch {
	case reflect.PointerTo(t).Implements(rowDecoderType):
		p.decoder = true
	case t.Kind() != reflect.Struct:
		p.err = fmt.Errorf("orm: DTO type %s is not a struct", t)
	default:
		seen := map[string]string{}
		if err := collectDTOFields(t, t, nil, seen, &p.fields); err != nil {
			p.err = err
		}
	}
	actual, _ := dtoPlans.LoadOrStore(t, p)
	return actual.(*dtoPlan)
}

// collectDTOFields walks the fields of cur (at index prefix within root),
// promoting the exported fields of untagged embedded structs (as
// encoding/json does), skipping value types and `orm:"-"`.
func collectDTOFields(root, cur reflect.Type, prefix []int, seen map[string]string, out *[]dtoField) error {
	for i := range cur.NumField() {
		sf := cur.Field(i)
		tag, tagged := sf.Tag.Lookup("orm")
		if tag == "-" {
			continue
		}
		idx := append(slices.Clip(prefix), i)
		if sf.Anonymous && !tagged {
			if sf.Type.Kind() == reflect.Struct && !isValueType(sf.Type) {
				if err := collectDTOFields(root, sf.Type, idx, seen, out); err != nil {
					return err
				}
			}
			continue
		}
		if !sf.IsExported() {
			continue
		}
		key, _, _ := strings.Cut(tag, ",")
		if key == "" {
			key = utility.FieldName(sf.Name)
		}
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("orm: DTO %s maps fields %s and %s to the key %q", root, prev, sf.Name, key)
		}
		seen[key] = sf.Name
		*out = append(*out, dtoField{index: idx, name: sf.Name, key: key})
	}
	return nil
}

// mapDTOInto fills dst, an addressable struct value, from row.
func mapDTOInto(dst reflect.Value, row map[string]any) error {
	p := planOf(dst.Type())
	if p.err != nil {
		return p.err
	}
	if p.decoder {
		return dst.Addr().Interface().(RowDecoder).DecodeRow(row)
	}
	for _, f := range p.fields {
		v, ok := row[f.key]
		if !ok || v == nil {
			continue
		}
		if err := assignDTO(dst.FieldByIndex(f.index), v); err != nil {
			return fmt.Errorf("orm: DTO %s field %s: %w", dst.Type(), f.name, err)
		}
	}
	return nil
}

// assignDTO sets dst, an addressable value at its zero value, from v,
// which is not nil.
func assignDTO(dst reflect.Value, v any) error {
	t := dst.Type()
	rv := reflect.ValueOf(v)
	if rv.Type().AssignableTo(t) {
		dst.Set(rv)
		return nil
	}
	if t.Kind() != reflect.Pointer && dst.CanAddr() && dst.Addr().Type().Implements(scannerType) {
		src := v
		if b, ok := src.([]byte); ok {
			src = append([]byte(nil), b...)
		} else {
			src = normalize(src)
		}
		if err := dst.Addr().Interface().(sql.Scanner).Scan(src); err != nil {
			return fmt.Errorf("cannot scan %T into %s: %w", v, t, err)
		}
		return nil
	}
	switch {
	case t.Kind() == reflect.Pointer:
		elem := reflect.New(t.Elem())
		if err := assignDTO(elem.Elem(), v); err != nil {
			return err
		}
		dst.Set(elem)
		return nil
	case t.Kind() == reflect.Struct && !isValueType(t):
		if row, ok := v.(map[string]any); ok {
			return mapDTOInto(dst, row)
		}
	case t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Uint8:
		if rv.Kind() == reflect.Slice {
			list := reflect.MakeSlice(t, rv.Len(), rv.Len())
			for i := range rv.Len() {
				item := rv.Index(i)
				if item.Kind() == reflect.Interface {
					if item.IsNil() {
						continue
					}
					item = item.Elem()
				}
				if err := assignDTO(list.Index(i), item.Interface()); err != nil {
					return fmt.Errorf("item %d: %w", i, err)
				}
			}
			dst.Set(list)
			return nil
		}
	default:
		if ok, err := convertNumber(dst, rv); ok || err != nil {
			return err
		}
		if rv.Kind() == reflect.String && t.Kind() == reflect.String {
			dst.SetString(rv.String())
			return nil
		}
	}
	return fmt.Errorf("cannot use %T as %s", v, t)
}

// convertNumber sets dst from the number rv when both are integers or
// dst is a float, reporting whether it did; a value that does not fit is
// an error.
func convertNumber(dst, rv reflect.Value) (bool, error) {
	overflow := func() error { return fmt.Errorf("%v overflows %s", rv.Interface(), dst.Type()) }
	switch {
	case isInt(rv.Kind()) && isInt(dst.Kind()):
		if dst.OverflowInt(rv.Int()) {
			return true, overflow()
		}
		dst.SetInt(rv.Int())
	case isInt(rv.Kind()) && isUint(dst.Kind()):
		if rv.Int() < 0 {
			return true, overflow()
		}
		u := uint64(rv.Int()) //nolint:gosec // not negative, checked above
		if dst.OverflowUint(u) {
			return true, overflow()
		}
		dst.SetUint(u)
	case isUint(rv.Kind()) && isUint(dst.Kind()):
		if dst.OverflowUint(rv.Uint()) {
			return true, overflow()
		}
		dst.SetUint(rv.Uint())
	case isUint(rv.Kind()) && isInt(dst.Kind()):
		if rv.Uint() > math.MaxInt64 {
			return true, overflow()
		}
		n := int64(rv.Uint()) //nolint:gosec // at most MaxInt64, checked above
		if dst.OverflowInt(n) {
			return true, overflow()
		}
		dst.SetInt(n)
	case isFloat(dst.Kind()) && isFloat(rv.Kind()):
		if dst.OverflowFloat(rv.Float()) {
			return true, overflow()
		}
		dst.SetFloat(rv.Float())
	case isFloat(dst.Kind()) && isInt(rv.Kind()):
		dst.SetFloat(float64(rv.Int()))
	case isFloat(dst.Kind()) && isUint(rv.Kind()):
		dst.SetFloat(float64(rv.Uint()))
	default:
		return false, nil
	}
	return true, nil
}

func isInt(k reflect.Kind) bool { return k >= reflect.Int && k <= reflect.Int64 }

func isUint(k reflect.Kind) bool { return k >= reflect.Uint && k <= reflect.Uintptr }

func isFloat(k reflect.Kind) bool { return k == reflect.Float32 || k == reflect.Float64 }

// Projected is a query whose rows are returned as DTOs of type D instead
// of entities, SelectQuery::projectAs. Build one with ProjectAs. It does
// not copy the query: changing the query changes what it finds.
type Projected[E, D any] struct {
	q *Query[E]
}

// ProjectAs returns q projecting its rows into D, SelectQuery::projectAs:
// the query runs as AllRows does (contained associations nested as rows)
// and MapDTO builds a D from each row. As with AllRows, the query's
// FormatResults formatters, which work on entities, do not run.
//
//	summaries, err := orm.ProjectAs[ArticleSummary](articles.Find().Contain("Authors")).All(ctx)
func ProjectAs[D, E any](q *Query[E]) *Projected[E, D] {
	return &Projected[E, D]{q: q}
}

// Query returns the query p projects the rows of.
func (p *Projected[E, D]) Query() *Query[E] { return p.q }

// All runs the query and returns a D for each row.
func (p *Projected[E, D]) All(ctx context.Context) ([]D, error) {
	rows, err := p.q.AllRows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]D, len(rows))
	for i, row := range rows {
		if out[i], err = MapDTO[D](row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// First returns a D for the first row the query finds, or nil when it
// finds none; like FirstRow it sets Limit(1) on the query.
func (p *Projected[E, D]) First(ctx context.Context) (*D, error) {
	row, err := p.q.FirstRow(ctx)
	if err != nil || row == nil {
		return nil, err
	}
	d, err := MapDTO[D](row)
	if err != nil {
		return nil, err
	}
	return &d, nil
}
