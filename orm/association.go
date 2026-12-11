package orm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// ErrUnknownAssociation is returned when a query contains, or code asks
// for, an association the table does not have.
var ErrUnknownAssociation = errors.New("orm: unknown association")

// association is what a Table and its queries need of one of the table's
// associations, CakePHP's Association. The source entities are values of
// the table's entity type, seen through reflection because the target's
// type is a parameter of the association, not of the table.
type association interface {
	Association
	// eagerLoad loads the associated entities of each source entity
	// into its property; sources are pointers to the entities or rows.
	// load holds the builder of the target query and the contain calls
	// below the association ("Categories" for "Products.Categories"),
	// loaded into the associated entities.
	eagerLoad(ctx context.Context, sources []any, load containLoad) error
	// Strategy is how Contain loads the association unless the contain's
	// options choose another (ContainOptions.Strategy).
	Strategy() Strategy
	// saveAssociated saves the associated entities of source (a pointer
	// to the saved entity), Association::saveAssociated; false means one
	// of them could not be saved. o is the options the associated
	// entities are saved with.
	saveAssociated(ctx context.Context, source any, o *saveOptions) (bool, error)
	// attachJoin joins the association's tables, under its name, to q,
	// a query in which the source's rows are under sourceAlias, for the
	// join tree node n at path (InnerJoinWith, LeftJoinWith,
	// NotMatching), Association::attachTo; n's children are joined onto
	// the target after it (query_join.go).
	attachJoin(ctx context.Context, q *database.SelectQuery, sourceAlias string, n *joinNode, path string, st *joinState) error
	// savesBefore reports whether the associated entities are saved
	// before the source (belongsTo: the source's foreign key needs
	// their key) rather than after it, Association::isOwningSide.
	savesBefore() bool
	// targetExists reports whether a target row has values in columns,
	// the association's binding key or some of its columns, and meets
	// the association's conditions, for RulesChecker.ExistsIn.
	targetExists(ctx context.Context, columns []string, values []any) (bool, error)
	// cascadeDelete removes what depends on source before it is deleted,
	// Association::cascadeDelete.
	cascadeDelete(ctx context.Context, source any, o Options) error
	// cloneProperty replaces the property of source (a pointer to an
	// entity) with a copy that shares nothing with the original, down
	// through the target's own associations.
	cloneProperty(source any)
}

// cloneAssociated gives e copies of the entities in its association
// properties, at every depth. Eager loading hands one loaded target to
// every source that refers to it; each gets its own copy, so that
// changing one source's associated entities, or theirs, leaves the other
// sources alone (in CakePHP they would share one object).
func (t *Table[E]) cloneAssociated(e *E) {
	for _, a := range t.associationList() {
		a.cloneProperty(e)
	}
}

// cloneOne is cloneProperty of an association holding one entity.
func cloneOne[T any](target *Table[T], slot **T) {
	if *slot == nil {
		return
	}
	c := **slot
	cloneEntityState(&c)
	target.cloneAssociated(&c)
	*slot = &c
}

// cloneMany is cloneProperty of an association holding a list.
func cloneMany[T any](target *Table[T], slot *[]T) {
	if *slot == nil {
		return
	}
	c := slices.Clone(*slot)
	for i := range c {
		cloneEntityState(&c[i])
		target.cloneAssociated(&c[i])
	}
	*slot = c
}

// withoutPlugin returns an association name without its plugin prefix
// ("Profiles" for "Contacts.Profiles"), as pluginSplit gives it to
// Association::_propertyName.
func withoutPlugin(name string) string {
	if _, after, ok := strings.Cut(name, "."); ok {
		return after
	}
	return name
}

// propertyMarshaller is an association that sets its property from
// request data, Marshaller::_marshalAssociation and _mergeAssociation.
type propertyMarshaller interface {
	// marshalProperty sets the property of source (a pointer to the
	// entity) from value and reports whether it is dirty; isNew is true
	// for NewEntity, and opts are the options of the association's
	// entities. An error is a failed query.
	marshalProperty(ctx context.Context, source any, value any, isNew bool, opts *marshalOptions) (bool, error)
}

// marshalOne sets *slot from request data: an object is merged into the
// entity *slot holds (PatchEntity) or, when it is nil, made into a new one
// (NewEntity), with opts (by default none of the target's own
// associations); anything else empties the property. It reports whether the
// property is dirty: the entity has dirty fields, or the property was
// emptied when it held one or belongs to a new entity.
func marshalOne[T any](ctx context.Context, target *Table[T], slot **T, value any, isNew bool, opts *marshalOptions) (bool, error) {
	data, ok := value.(map[string]any)
	if !ok {
		dirty := isNew || *slot != nil
		*slot = nil
		return dirty, nil
	}
	if *slot != nil {
		if err := target.patch(ctx, *slot, data, false, opts); err != nil {
			return false, err
		}
	} else {
		e := new(T)
		if err := target.patch(ctx, e, data, true, opts); err != nil {
			return false, err
		}
		*slot = e
	}
	d, ok := any(*slot).(DirtyTracker)
	return !ok || len(d.Dirty()) > 0, nil
}

// addAssociation registers a on the table.
func (t *Table[E]) addAssociation(a association) {
	t.associations.add(a)
}

// association returns the association named name (exactly, as CakePHP 5's
// AssociationCollection keys them), or a dotted path of associations
// ("Articles.Tags": Tags of the Articles target), Table::findAssociation.
func (t *Table[E]) association(name string) (association, error) {
	first, next, nested := strings.Cut(name, ".")
	a := t.associations.find(first)
	if a == nil {
		return nil, fmt.Errorf("%w: %s is not associated with %s", ErrUnknownAssociation, first, t.alias)
	}
	if !nested {
		return a, nil
	}
	inner, err := a.TargetTable().GetAssociation(next)
	if err != nil {
		return nil, err
	}
	return inner.(association), nil
}

// GetAssociation returns the association named name, or at the end of a
// dotted path of associations ("Articles.Tags"), Table::getAssociation:
// an ErrUnknownAssociation error naming the table's associations when it
// has none of that name. Names are compared exactly. Code that holds only
// the source table reaches the target through it, as CakePHP's
// `$this->Articles->Users` does:
//
//	users, err := articles.GetAssociation("Users")
//	list, err := users.TargetTable().FindList(ctx)
func (t *Table[E]) GetAssociation(name string) (Association, error) {
	a, err := t.association(name)
	if err == nil {
		return a, nil
	}
	if strings.Contains(name, ".") && t.associations.Has(strings.SplitN(name, ".", 2)[0]) {
		return nil, err
	}
	msg := fmt.Sprintf("The `%s` association is not defined on `%s`.", name, t.alias)
	if names := t.associations.Keys(); len(names) > 0 {
		msg += "\nValid associations are: " + strings.Join(names, ", ")
	}
	return nil, fmt.Errorf("%w: %s", ErrUnknownAssociation, msg)
}

// HasAssociation reports whether the table has an association named name,
// or at the end of a dotted path, Table::hasAssociation.
func (t *Table[E]) HasAssociation(name string) bool {
	_, err := t.association(name)
	return err == nil
}

// associationList returns the table's associations in the order they were
// added.
func (t *Table[E]) associationList() []association {
	return t.associations.list()
}

// associationNames returns the names of the table's associations in the
// order they were added (AssociationCollection::keys).
func (t *Table[E]) associationNames() []string {
	return t.associations.Keys()
}

// propertyOf returns the association property of the entity type S named
// name, which must hold values of type want. A missing or mistyped field is
// a set-up mistake and panics.
func propertyOf[S any](name string, want reflect.Type) field {
	st := reflect.TypeFor[S]()
	info := infoOf(st)
	if info.err != nil {
		panic(info.err)
	}
	for _, f := range info.properties {
		if f.column != name {
			continue
		}
		if got := st.FieldByIndex(f.index).Type; got != want {
			panic(fmt.Sprintf("orm: the property %q of %s is a %s; the association needs a %s", name, st, got, want))
		}
		return f
	}
	panic(fmt.Sprintf("orm: entity %s has no field for the association property %q (a %s)", st, name, want))
}

// keyOf turns a key value read from an entity or from the database into a
// map key, comparing numeric values by value so that int(1000000),
// int64(1000000), uint64(1000000) and float64(1e6) produce the same key.
func keyOf(v any) string {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case string:
		return x
	case int:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	}
	if rv := reflect.ValueOf(v); rv.IsValid() {
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return strconv.FormatInt(rv.Int(), 10)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			return strconv.FormatUint(rv.Uint(), 10)
		case reflect.Float32, reflect.Float64:
			f := rv.Float()
			if rv.Kind() == reflect.Float32 {
				f, _ = strconv.ParseFloat(strconv.FormatFloat(f, 'g', -1, 32), 64)
			}
			if !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f) && f >= math.MinInt64 && f < math.MaxInt64 {
				return strconv.FormatInt(int64(f), 10)
			}
			return strconv.FormatFloat(f, 'g', -1, 64)
		}
	}
	return fmt.Sprint(normalize(v))
}

// scanEntities reads entities of type E from rows whose first columns go
// to targets; the extra columns after them are returned beside each
// entity.
func scanEntities[E any](stmt *database.Statement, targets []selectTarget, types *columnTypes, extra int, alias string, keepNullJoins bool, overlays []*translateOverlay) ([]E, [][]any, error) {
	defer func() { _ = stmt.Close() }()
	plans, err := planMatching(reflect.TypeFor[E](), targets)
	if err != nil {
		return nil, nil, err
	}
	contained, err := planContained(targets, keepNullJoins)
	if err != nil {
		return nil, nil, err
	}
	var out []E
	var extras [][]any
	for {
		values, err := stmt.FetchNum()
		if err != nil {
			return nil, nil, err
		}
		if values == nil {
			return out, extras, nil
		}
		if len(values) != len(targets)+extra {
			return nil, nil, fmt.Errorf("%s: %d columns read, want %d", alias, len(values), len(targets)+extra)
		}
		var e E
		if err := fillTargets(&e, targets, types, values[:len(targets)]); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", alias, err)
		}
		if err := fillMatching(reflect.ValueOf(&e).Elem(), plans, values); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", alias, err)
		}
		if err := fillContained(reflect.ValueOf(&e).Elem(), contained, values); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", alias, err)
		}
		if len(overlays) > 0 {
			if err := applyTranslateOverlaysEntity(reflect.ValueOf(&e), overlays, values, types); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", alias, err)
			}
		}
		out = append(out, e)
		if extra > 0 {
			extras = append(extras, values[len(targets):])
		}
	}
}
