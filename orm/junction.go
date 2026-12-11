package orm

import (
	"context"
	"fmt"
	"reflect"
	"strings"
)

// JunctionTable is the junction table of a belongsToMany association,
// given as BelongsToManyConfig.Through (CakePHP's 'through' option): a
// *Table[J] whose entity J is a row of the junction table. Only *Table
// implements it.
type JunctionTable interface {
	AnyTable
	// entityType returns the table's entity type J.
	entityType() reflect.Type
	// marshalJunction marshals data into the *J existing, or into a new J
	// when existing is nil, and returns the *J.
	marshalJunction(ctx context.Context, existing any, data map[string]any, o *marshalOptions) (any, error)
	// junctionColumns returns the columns of J, in the order
	// hydrateJunction reads them.
	junctionColumns() ([]string, error)
	// hydrateJunction returns a clean *J read from values, a row of the
	// junctionColumns.
	hydrateJunction(ctx context.Context, values []any) (any, error)
	// junctionRow returns the junction row read from values, a row of the
	// junctionColumns, as a map (AllRows).
	junctionRow(ctx context.Context, values []any) (map[string]any, error)
	// matchingTarget describes the table joined under alias, for the
	// columns a query reads into _matchingData.
	matchingTarget(ctx context.Context, alias string) (*matchingAlias, error)
	// junctionJoin is the junction's side of a belongsToMany eager load,
	// Association::attachTo of the junction association: the ON clause of
	// the junction joined under alias (the dummy query's WHERE, which a
	// Model.beforeFind listener may add to, followed by on) and a function
	// running the dummy's formatters on the junction entities (*J) read.
	junctionJoin(ctx context.Context, alias string, on map[string]any) (any, func(js []any, q AnyQuery) error, error)
	// columnTypes returns the junction table's column types.
	columnTypes(ctx context.Context) (*columnTypes, error)
	// newJunction returns a new *J.
	newJunction() any
	// saveJunction saves the *J j with Save and the options o.
	saveJunction(ctx context.Context, j any, o *saveOptions) (bool, error)
	// findJunctions returns the junction rows (*J) Find reads under
	// conditions.
	findJunctions(ctx context.Context, conditions ...any) ([]any, error)
	// deleteJunction deletes the *J j with Delete.
	deleteJunction(ctx context.Context, j any, o Options) (bool, error)
}

var _ JunctionTable = (*Table[struct{}])(nil)

// entityType implements JunctionTable.
func (t *Table[E]) entityType() reflect.Type { return reflect.TypeFor[E]() }

// marshalJunction implements JunctionTable: PatchEntity into existing, or
// NewEntity, with the resolved options o.
func (t *Table[E]) marshalJunction(ctx context.Context, existing any, data map[string]any, o *marshalOptions) (any, error) {
	if e, ok := existing.(*E); ok && e != nil {
		return e, t.patch(ctx, e, data, false, o)
	}
	e := new(E)
	return e, t.patch(ctx, e, data, true, o)
}

// junctionColumns implements JunctionTable: the columns E has fields for.
func (t *Table[E]) junctionColumns() ([]string, error) {
	fields, err := entityFields[E]()
	if err != nil {
		return nil, err
	}
	columns := make([]string, len(fields))
	for i, f := range fields {
		columns[i] = f.column
	}
	return columns, nil
}

// hydrateJunction implements JunctionTable: a *E read from values through
// the table's column types, clean as an entity Find returns.
func (t *Table[E]) hydrateJunction(ctx context.Context, values []any) (any, error) {
	fields, err := entityFields[E]()
	if err != nil {
		return nil, err
	}
	types, err := t.columnTypes(ctx)
	if err != nil {
		return nil, err
	}
	e := new(E)
	if err := hydrate(e, fields, types, values); err != nil {
		return nil, fmt.Errorf("%s: %w", t.alias, err)
	}
	return e, nil
}

// junctionJoin implements JunctionTable: a dummy query on the junction
// table, marked eager, fires Model.beforeFind; its conditions become the
// junction join's and its formatters are returned to run on the junction
// entities, as _formatAssociationResults does for the junction property.
// They receive q, the target query, and must return as many entities as
// they were given.
func (t *Table[E]) junctionJoin(ctx context.Context, alias string, on map[string]any) (any, func([]any, AnyQuery) error, error) {
	dummy := t.Find().eagerLoaded()
	if err := dummy.triggerBeforeFind(ctx); err != nil {
		return nil, nil, err
	}
	if dummy.err != nil {
		return nil, nil, dummy.err
	}
	all, _, err := targetTypes(ctx, t, alias)
	if err != nil {
		return nil, nil, err
	}
	conditions, err := dummyConditions(t, all, dummy.where, on, alias)
	if err != nil {
		return nil, nil, err
	}
	formatters := dummy.format
	format := func(js []any, q AnyQuery) error {
		var slots []*E
		for _, j := range js {
			if p, ok := j.(*E); ok && p != nil {
				slots = append(slots, p)
			}
		}
		if len(formatters) == 0 || len(slots) == 0 {
			return nil
		}
		list := make([]E, len(slots))
		for i, p := range slots {
			list[i] = *p
		}
		for _, f := range formatters {
			list = f(list, q)
		}
		if len(list) != len(slots) {
			return fmt.Errorf("orm: a formatter of the junction %s returned %d entities for %d", t.alias, len(list), len(slots))
		}
		for i, p := range slots {
			*p = list[i]
		}
		return nil
	}
	return conditions, format, nil
}

// junctionRow implements JunctionTable: values keyed by the junction
// columns, converted with the table's column types.
func (t *Table[E]) junctionRow(ctx context.Context, values []any) (map[string]any, error) {
	columns, err := t.junctionColumns()
	if err != nil {
		return nil, err
	}
	types, err := t.columnTypes(ctx)
	if err != nil {
		return nil, err
	}
	return junctionMap(types, columns, values)
}

// junctionMap keys values by columns, converted with types (nil: as the
// driver read them).
func junctionMap(types *columnTypes, columns []string, values []any) (map[string]any, error) {
	row := make(map[string]any, len(columns))
	for i, c := range columns {
		v, err := rowValue(types, c, values[i])
		if err != nil {
			return nil, fmt.Errorf("column %s: %w", c, err)
		}
		row[c] = v
	}
	return row, nil
}

// junctionPrefix is the alias prefix of the junction columns selected by
// eagerLoad, SelectWithPivotLoader's "<alias>_CJoin__<column>".
func (a *BelongsToMany[S, T]) junctionPrefix() string { return a.target.alias + "_CJoin__" }

// setJoinData sets the junction property of each target (an element of
// eagerTargets) from its row of junction columns (extras[i][1:], after
// the source key), as SelectWithPivotLoader hydrates the junction row
// into _joinData: a clean junction entity, or for a row a map keyed by
// the junction columns (the association's keys when it has no junction
// table).
func (a *BelongsToMany[S, T]) setJoinData(ctx context.Context, targets []any, extras [][]any, columns []string, castDisabled bool) error {
	fkCount := len(a.foreignKeys)
	for i, t := range targets {
		if row, ok := t.(map[string]any); ok {
			var j map[string]any
			var err error
			if a.through != nil && !castDisabled {
				j, err = a.through.junctionRow(ctx, extras[i][fkCount:])
			} else {
				j, err = junctionMap(nil, columns, extras[i][fkCount:])
			}
			if err != nil {
				return err
			}
			row[a.config.JunctionProperty] = j
			continue
		}
		j, err := a.through.hydrateJunction(ctx, extras[i][fkCount:])
		if err != nil {
			return err
		}
		reflect.ValueOf(t).Elem().FieldByIndex(a.joinData.index).Set(reflect.ValueOf(j))
	}
	return nil
}

// cloneTargets is cloneMany that also copies each target's junction
// entity, so that no two copies share one.
func (a *BelongsToMany[S, T]) cloneTargets(slot *[]T) {
	cloneMany(a.target, slot)
	if a.joinData == nil {
		return
	}
	for i := range *slot {
		f := reflect.ValueOf(&(*slot)[i]).Elem().FieldByIndex(a.joinData.index)
		if f.IsNil() {
			continue
		}
		c := reflect.New(f.Type().Elem())
		c.Elem().Set(f.Elem())
		cloneEntityState(c.Interface())
		f.Set(c)
	}
}

// junctionField returns the field of the target entity T that holds the
// junction data, the property named property (BelongsToManyConfig's
// JunctionProperty), or nil when T has none. A target with such a field
// needs the junction table as through, and the field must be a pointer to
// its entity: anything else is a set-up mistake and panics.
func junctionField[T any](property string, through JunctionTable, association string) *field {
	tt := reflect.TypeFor[T]()
	info := infoOf(tt)
	if info.err != nil {
		panic(info.err)
	}
	for i, f := range info.properties {
		if f.column != property {
			continue
		}
		if through == nil {
			panic(fmt.Sprintf("orm: %s has the junction property %q, so the belongsToMany association %s needs its junction table as Through", tt, property, association))
		}
		want := reflect.PointerTo(through.entityType())
		if got := tt.FieldByIndex(f.index).Type; got != want {
			panic(fmt.Sprintf("orm: the junction property %q of %s is a %s; the junction table %s needs a %s", property, tt, got, through.Alias(), want))
		}
		return &info.properties[i]
	}
	return nil
}

// marshalJoinData sets the junction property of each target in records
// from the row of request data it was marshalled from (rows, parallel to
// records): Marshaller::_belongsToMany's loop over the junction property,
// or with merge (PatchEntity) _mergeJoinData. The data under the property
// goes through the junction table's marshaller with the options the
// 'associated' option gives the property ("Tags._joinData" or
// AssociatedWith), none by default. On merge it is merged into the
// junction entity a target already holds, and it is not marshalled at all
// when the targets' options name associations but not the property
// (_mergeBelongsToMany then calls mergeMany only). A row without the
// property leaves the target's junction entity as it is; one whose value
// is not an object (scalar data cannot be marshalled) clears it, as
// _mergeJoinData unsets it. A set junction entity makes the property
// dirty.
func (a *BelongsToMany[S, T]) marshalJoinData(ctx context.Context, records []*T, rows []map[string]any, opts *marshalOptions, merge bool) error {
	if a.joinData == nil {
		return nil
	}
	property := a.config.JunctionProperty
	nested := nestedOptions()
	named := false
	for _, entry := range opts.associated {
		if strings.EqualFold(entry.name, property) {
			nested, named = entry.options, true
		}
	}
	if merge && len(opts.associated) > 0 && !named {
		return nil
	}
	for i, e := range records {
		value, ok := rows[i][property]
		if !ok {
			continue
		}
		slot := reflect.ValueOf(e).Elem().FieldByIndex(a.joinData.index)
		d, tracked := any(e).(DirtyTracker)
		data, isObject := value.(map[string]any)
		if !isObject {
			slot.SetZero()
			if tracked {
				d.SetDirty(property, false)
			}
			continue
		}
		var existing any
		if merge && !slot.IsNil() {
			existing = slot.Interface()
		}
		j, err := a.through.marshalJunction(ctx, existing, data, nested)
		if err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
		slot.Set(reflect.ValueOf(j))
		if tracked {
			d.SetDirty(property, true)
		}
	}
	return nil
}

// newJunction implements JunctionTable.
func (t *Table[E]) newJunction() any { return new(E) }

// saveJunction implements JunctionTable: Save on the *E j with o.
func (t *Table[E]) saveJunction(ctx context.Context, j any, o *saveOptions) (bool, error) {
	return t.save(ctx, j.(*E), o)
}

// joint returns the junction entity (a *J) the target e holds in its
// junction property, or nil when it holds none or T has no such property.
func (a *BelongsToMany[S, T]) joint(e *T) any {
	if a.joinData == nil {
		return nil
	}
	f := reflect.ValueOf(e).Elem().FieldByIndex(a.joinData.index)
	if f.IsNil() {
		return nil
	}
	return f.Interface()
}

// jointLinks reports whether the junction entity j holds the keys of the
// link between the source key and the target key tk.
func (a *BelongsToMany[S, T]) jointLinks(j any, key, tk []any) bool {
	fkVals, fkKey, fkOK := keyTuple(j, a.foreignKeys)
	tfkVals, tfkKey, tfkOK := keyTuple(j, a.targetForeignKeys)
	return fkOK && tfkOK && len(fkVals) == len(key) && len(tfkVals) == len(tk) &&
		fkKey == tupleKey(key) && tfkKey == tupleKey(tk)
}

// saveLink writes the link between the source key and the saved target
// e through the junction table, BelongsToMany::_saveLinks: the junction
// entity is the one e holds, or a new one. When its keys are not the
// link's, the row it stands for may not exist, so its primary key is
// cleared and both keys are set: Save then inserts it. Otherwise Save
// writes what changed in it. The junction table's rules and events run;
// false from its Save is returned. A target with a junction property then
// holds the saved junction entity, and the property is clean. A failed
// source save restores both (saveJournal).
func (a *BelongsToMany[S, T]) saveLink(ctx context.Context, e *T, key, tk []any, o *saveOptions) (bool, error) {
	j := a.joint(e)
	if j == nil {
		j = a.through.newJunction()
	}
	rememberEntity(ctx, j)
	if !a.jointLinks(j, key, tk) {
		for _, column := range a.through.PrimaryKey() {
			if err := SetColumnValue(j, column, nil); err != nil {
				return false, fmt.Errorf("%s: %w", a.name, err)
			}
		}
		_, row := a.junctionRowMap(key, tk)
		for column, value := range row {
			if err := SetColumnValue(j, column, value); err != nil {
				return false, fmt.Errorf("%s: %w", a.name, err)
			}
		}
	}
	saved, err := a.through.saveJunction(ctx, j, o)
	if err != nil || (!saved && o.isAtomic()) {
		return false, err
	}
	// A non-atomic save puts the junction entity on the target even when
	// it was not saved, with its errors, as _saveLinks sets it.
	if a.joinData != nil {
		slot := reflect.ValueOf(e).Elem().FieldByIndex(a.joinData.index)
		rememberValue(ctx, slot)
		slot.Set(reflect.ValueOf(j))
		if d, ok := any(e).(DirtyTracker); ok {
			d.SetDirty(a.config.JunctionProperty, false)
		}
	}
	return saved, nil
}
