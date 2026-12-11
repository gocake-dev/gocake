package orm

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
)

// HasOneConfig configures a hasOne association, the options of
// Table::hasOne.
type HasOneConfig struct {
	// Property is the source entity's field that holds the associated
	// entity, a *T; "" is the association's name singularized and
	// underscored ("product_detail" for "ProductDetails").
	Property string
	// ForeignKey are the target's columns holding the source's key; nil
	// is the source's alias singularized and underscored, plus "_id"
	// ([]string{"product_id"} for "Products"). Several columns refer to a
	// binding key of as many, column by column.
	ForeignKey []string
	// BindingKey are the source's columns the foreign key refers to; nil
	// is the source's primary key.
	BindingKey []string
	// Dependent deletes the target row when the source is deleted
	// (CakePHP's dependent option, false by default as there).
	Dependent bool
	// CascadeCallbacks makes a dependent delete load the target row and
	// delete it through the target table (its rules, events and own
	// cascades run; a refused delete makes the source's Delete return
	// false), instead of with one DELETE statement.
	CascadeCallbacks bool
	// Strategy is how Contain loads the association: StrategyJoin (""
	// too) joins the target table into the source's query, so that the
	// query can select, order and filter by its columns; StrategySelect
	// reads the targets with a query of their own. Another value panics.
	Strategy Strategy
	// JoinType is the join a contain makes with StrategyJoin, LEFT when
	// "" (a source without a target is found, its property nil).
	JoinType database.JoinType
	// Conditions are added to every query of the targets through the
	// association, as Where takes them: Contain's query or join, the joins
	// of Matching, InnerJoinWith, LeftJoinWith and NotMatching, the
	// ExistsIn rule, the dependent delete and the association's Find,
	// Exists, UpdateAll and DeleteAll.
	Conditions any
	// Finder is a finder of the target table (Table.AddFinder or a
	// behavior's) those queries go through, CakePHP's 'finder' option;
	// FinderArgs are its arguments. The writes keep only the where clause
	// it adds (Association::updateAll and deleteAll).
	// Finder "" is "all".
	Finder     string
	FinderArgs []any
	// NoForeignKey joins the target on Conditions alone, without the key
	// condition, CakePHP's 'foreignKey' => false: every source row is
	// joined to the target row the conditions pick. ForeignKey must be
	// "", the strategy StrategyJoin (a query of the targets' own needs a
	// key to match them to the sources) and Dependent false; Save then
	// saves the target without setting a key. Another combination panics.
	NoForeignKey bool
}

// HasOne is the association of a row with the one row of another table
// whose foreign key points to it, CakePHP's HasOne: each S has a *T in its
// property. It is made by AddHasOne and used by name: Query.Contain loads
// it, and Table.Save saves the target after the source, with the source's
// key in the target's foreign key.
type HasOne[S, T any] struct {
	name     string
	source   *Table[S]
	target   *Table[T]
	property field
	config   HasOneConfig
}

// AddHasOne adds a hasOne association named name (the target's alias,
// "ProductDetails") from source to target, Table::hasOne:
//
//	orm.AddHasOne(products.Table, "ProductDetails", details.Table, orm.HasOneConfig{Dependent: true})
//
// The entity S must have a field of type *T for the property, and T a
// column for the foreign key. A missing property or column, or a second
// association with the same name, are set-up mistakes and panic.
func AddHasOne[S, T any](source *Table[S], name string, target *Table[T], config HasOneConfig) *HasOne[S, T] {
	if config.Property == "" {
		config.Property = utility.Underscore(utility.Singularize(withoutPlugin(name)))
	}
	noForeignKey(source.alias, name, config.NoForeignKey, config.ForeignKey, config.Strategy, config.Dependent)
	config.ForeignKey, config.BindingKey = associationKeys(withoutPlugin(name), config.ForeignKey, config.BindingKey, config.NoForeignKey,
		utility.Underscore(utility.Singularize(source.alias))+"_id", source.primaryKey)
	checkFields(target, config.ForeignKey, func(c string) string {
		return fmt.Sprintf("orm: the hasOne association %s of %s needs the column %q on %s's entity", name, source.alias, c, target.alias)
	})
	checkFields(source, config.BindingKey, func(c string) string {
		return fmt.Sprintf("orm: the hasOne association %s of %s binds to %q, which %s does not have", name, source.alias, c, source.alias)
	})
	if config.Finder == "" {
		config.Finder = "all"
	}
	config.Strategy, config.JoinType = joinStrategy("hasOne", name, config.Strategy, config.JoinType)
	a := &HasOne[S, T]{
		name:     withoutPlugin(name),
		source:   source,
		target:   target,
		property: propertyOf[S](config.Property, reflect.TypeFor[*T]()),
		config:   config,
	}
	source.addAssociation(a)
	return a
}

// Name returns the association's name ("ProductDetails").
func (a *HasOne[S, T]) Name() string { return a.name }

// Property returns the name of the entity field that holds the associated
// entity ("product_detail").
func (a *HasOne[S, T]) Property() string { return a.config.Property }

// ForeignKey returns the target's columns that refer to the source
// (["product_id"]); nil with NoForeignKey.
func (a *HasOne[S, T]) ForeignKey() []string { return slices.Clone(a.config.ForeignKey) }

// BindingKey returns the source's columns the foreign key refers to.
func (a *HasOne[S, T]) BindingKey() []string { return slices.Clone(a.config.BindingKey) }

// Dependent reports whether deleting a source deletes its target row.
func (a *HasOne[S, T]) Dependent() bool { return a.config.Dependent }

// CascadeCallbacks reports whether a dependent delete deletes the target
// row through the target table, with its rules and callbacks.
func (a *HasOne[S, T]) CascadeCallbacks() bool { return a.config.CascadeCallbacks }

// Target returns the associated table.
func (a *HasOne[S, T]) Target() *Table[T] { return a.target }

// Source returns the table the association was added to.
func (a *HasOne[S, T]) Source() *Table[S] { return a.source }

// Config returns the association's configuration with its defaults
// filled in, what CakePHP's getters (getForeignKey, getConditions,
// getFinder, ...) read. An association does not change once added, so
// there are no setters: the configuration is given to AddHasOne.
func (a *HasOne[S, T]) Config() HasOneConfig { return a.config }

// slot returns the property field of the source entity src points to.
func (a *HasOne[S, T]) slot(src any) **T {
	return reflect.ValueOf(src).Elem().FieldByIndex(a.property.index).Addr().Interface().(**T)
}

// eagerLoad selects the targets whose foreign keys hold the sources' keys
// in one query (chunked when the key list exceeds maxBindParams), loads
// the nested paths into them, and puts each source's into its property;
// a source with no target (or a null key) gets nil. Should several rows
// point to one source, the last one read is kept, as SelectLoader's
// resultMap does.
func (a *HasOne[S, T]) eagerLoad(ctx context.Context, sources []any, load containLoad) error {
	if a.config.NoForeignKey {
		return fmt.Errorf("%s: %w", a.name, ErrJoinedOnly)
	}
	var keys []any
	seen := map[string]bool{}
	for _, src := range sources {
		setOne(a.target, src, a.config.Property, a.anySlot, nil, false)
		values, k, ok := keyTuple(src, a.config.BindingKey)
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, filterValue(values))
	}
	if len(keys) == 0 {
		return nil
	}
	filters, err := load.eagerFilters(ctx, a, a.source.alias, a.target.alias, a.config.BindingKey, qualify(a.config.ForeignKey, a.target.AliasField), keys)
	if err != nil {
		return err
	}
	rows := eagerRows(sources)
	var targets []any
	for _, filter := range filters {
		q, err := eagerQuery(a.target, a.name, load, a.assocFind(), filter, a.config.ForeignKey)
		if err != nil {
			return err
		}
		part, _, err := eagerTargets(ctx, q, rows)
		if err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
		targets = append(targets, part...)
	}
	byKey := make(map[string]int, len(targets))
	for i := range targets {
		if _, k, ok := keyTuple(targets[i], a.config.ForeignKey); ok {
			byKey[k] = i
		}
	}
	used := make([]bool, len(targets))
	for _, src := range sources {
		_, k, ok := keyTuple(src, a.config.BindingKey)
		if i, found := byKey[k]; ok && found {
			setOne(a.target, src, a.config.Property, a.anySlot, targets[i], used[i])
			used[i] = true
		}
	}
	return nil
}

// anySlot is slot for setOne.
func (a *HasOne[S, T]) anySlot(src any) **T { return a.slot(src) }

// marshalProperty marshals request data into the property, see
// marshalOne.
func (a *HasOne[S, T]) marshalProperty(ctx context.Context, source any, value any, isNew bool, opts *marshalOptions) (bool, error) {
	if !a.config.NoForeignKey && len(a.config.ForeignKey) > 0 {
		c := *opts
		c.parentForeignKeys = a.config.ForeignKey
		opts = &c
	}
	return marshalOne(ctx, a.target, a.slot(source), value, isNew, opts)
}

// savesBefore is false: the target needs the source's key, so it is saved
// after the source (HasOne::isOwningSide is true for the source).
func (a *HasOne[S, T]) savesBefore() bool { return false }

// saveAssociated copies the source's binding key into the foreign key of
// the entity in the property and saves it, HasOne::saveAssociated. A nil
// property saves nothing. When the target cannot be saved its foreign key
// is unset again, so that a later attempt sets it afresh.
func (a *HasOne[S, T]) saveAssociated(ctx context.Context, source any, o *saveOptions) (bool, error) {
	target := *a.slot(source)
	if target == nil {
		return true, nil
	}
	if a.config.NoForeignKey {
		return a.target.save(ctx, target, o)
	}
	rememberEntity(ctx, target)
	if err := setKey(target, a.config.ForeignKey, columnValues(source, a.config.BindingKey)); err != nil {
		return false, fmt.Errorf("%s: %w", a.name, err)
	}
	saved, err := a.target.save(ctx, target, o)
	if err != nil || !saved {
		for _, c := range a.config.ForeignKey {
			unsetColumn(target, c)
		}
		return false, err
	}
	return true, nil
}

// cascadeDelete deletes the target row of a dependent association
// through the association (so only a row that meets its Conditions
// goes), with one DELETE or, with CascadeCallbacks, through the target
// table (cascadeDependents), DependentDeleteHelper::cascadeDelete; a
// source whose binding key is null or was not loaded (columnLoaded) has
// none.
func (a *HasOne[S, T]) cascadeDelete(ctx context.Context, source any, o Options) error {
	if !a.config.Dependent {
		return nil
	}
	return cascadeDependents(ctx, a.name, a.target, a.assocFind(), a.config.CascadeCallbacks, a.config.ForeignKey, source, a.config.BindingKey, o)
}

// assocFind is what the association adds to every query of its targets.
func (a *HasOne[S, T]) assocFind() assocFind {
	return assocFind{conditions: a.config.Conditions, finder: a.config.Finder, finderArgs: a.config.FinderArgs}
}

// Find returns a query of the target table with the association's
// Conditions, through its Finder, Association::find.
func (a *HasOne[S, T]) Find() *Query[T] { return assocQuery(a.target, a.assocFind()) }

// Exists reports whether a target row meets the association's Conditions
// (and the where clause its Finder adds) and conditions (the form
// Query.Where takes; nil adds none), Association::exists.
func (a *HasOne[S, T]) Exists(ctx context.Context, conditions any) (bool, error) {
	return assocExists(ctx, a.target, a.assocFind(), conditions)
}

// UpdateAll sets fields on the target rows that meet the association's
// Conditions (and its Finder's where clause) and conditions, and returns
// how many changed, Association::updateAll (see Table.UpdateAll).
func (a *HasOne[S, T]) UpdateAll(ctx context.Context, fields map[string]any, conditions any) (int64, error) {
	return assocUpdateAll(ctx, a.target, a.assocFind(), fields, conditions)
}

// DeleteAll deletes the target rows that meet the association's
// Conditions (and its Finder's where clause) and conditions, and returns
// how many went, Association::deleteAll (see Table.DeleteAll).
func (a *HasOne[S, T]) DeleteAll(ctx context.Context, conditions any) (int64, error) {
	return assocDeleteAll(ctx, a.target, a.assocFind(), conditions)
}

// attachJoin joins the target table on its foreign key, Association::
// _joinCondition (`<source>.<binding key> = <Name>.<foreign key>`, for each
// pair of columns); with
// StrategyJoin the builder of a join call (not a contain's) cannot
// contain.
func (a *HasOne[S, T]) attachJoin(ctx context.Context, q *database.SelectQuery, sourceAlias string, n *joinNode, path string, st *joinState) error {
	dummy, err := joinDummy(ctx, a.target, a.Name(), n, a.assocFind(), a.config.Strategy == StrategyJoin)
	if err != nil {
		return err
	}
	return joinTarget(ctx, q, a.target, a.Name(), path, n, dummy, joinOn(n, a.config.NoForeignKey,
		keyPairs(sourceAlias, a.config.BindingKey, a.Name(), a.config.ForeignKey)), st)
}

// targetExists reports whether a target row has values in the
// association's binding key, for the ExistsIn rule; as in CakePHP the
// binding key of a hasOne is the source's column, looked up on the
// target.
func (a *HasOne[S, T]) targetExists(ctx context.Context, columns []string, values []any) (bool, error) {
	return existsByKey(ctx, a.target, a.assocFind(), columns, values)
}

// unsetColumn sets the field of entity (a pointer to a struct) for column
// back to its zero value and marks it clean, Entity::unset.
func unsetColumn(entity any, column string) {
	fields, err := attributesOf(reflect.TypeOf(entity).Elem())
	if err != nil {
		return
	}
	for _, f := range fields {
		if f.column == column {
			reflect.ValueOf(entity).Elem().FieldByIndex(f.index).SetZero()
		}
	}
	if d, ok := entity.(DirtyTracker); ok {
		d.SetDirty(column, false)
	}
}

// cloneProperty implements association.
func (a *HasOne[S, T]) cloneProperty(source any) { cloneOne(a.target, a.slot(source)) }

// Strategy returns how Contain loads the association (StrategyJoin
// unless the config chose StrategySelect).
func (a *HasOne[S, T]) Strategy() Strategy { return a.config.Strategy }

// containJoinType implements joinableAssociation.
func (a *HasOne[S, T]) containJoinType() database.JoinType { return a.config.JoinType }

// propertyIndex implements joinableAssociation.
func (a *HasOne[S, T]) propertyIndex() []int { return a.property.index }

// loadNested implements joinableAssociation.
func (a *HasOne[S, T]) loadNested(ctx context.Context, sources []any, calls []containCall, from *containSource) error {
	return loadJoinedNested(ctx, a.target, sources, a.config.Property, a.anySlot, calls, from)
}
