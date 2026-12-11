package orm

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
)

// BelongsToConfig configures a belongsTo association, the options of
// Table::belongsTo.
type BelongsToConfig struct {
	// Property is the source entity's field that holds the associated
	// entity, a *T; "" is the association's name singularized and
	// underscored ("supplier" for "Suppliers").
	Property string
	// ForeignKey are the source's columns holding the target's key; nil
	// is the target's alias singularized and underscored, plus "_id"
	// ([]string{"supplier_id"}). Several columns refer to a binding key of
	// as many, column by column.
	ForeignKey []string
	// BindingKey are the target's columns the foreign key refers to; nil
	// is the target's primary key.
	BindingKey []string
	// Strategy is how Contain loads the association: StrategyJoin (""
	// too) joins the target table into the source's query, so that the
	// query can select, order and filter by its columns; StrategySelect
	// reads the targets with a query of their own. Another value panics.
	Strategy Strategy
	// JoinType is the join a contain makes with StrategyJoin, LEFT when
	// "" (a source without a target is found, its property nil).
	JoinType database.JoinType
	// Conditions are added to every read of the targets through the
	// association, as Where takes them (a map, SQL text, an Expression or
	// a database.ConditionsFunc): Contain's query or join (where a LEFT
	// join keeps the source with a nil property), the joins of Matching,
	// InnerJoinWith, LeftJoinWith and NotMatching, and the ExistsIn rule.
	Conditions any
	// Finder is a finder of the target table (Table.AddFinder or a
	// behavior's) every Contain, Matching and join of the association
	// goes through, before a contain's own Finder, CakePHP's 'finder'
	// option; FinderArgs are its arguments. The ExistsIn rule uses the
	// conditions the finder adds (Association::exists keeps the where
	// clause of Association::find), not its joins, order or limit.
	// Finder "" is "all".
	Finder     string
	FinderArgs []any
	// NoForeignKey joins the target on Conditions alone, without the key
	// condition, CakePHP's 'foreignKey' => false: every source row is
	// joined to the target row the conditions pick. ForeignKey must be
	// nil and the strategy StrategyJoin (a query of the targets' own
	// needs a key to match them to the sources); Save then saves the
	// target without copying a key. Another combination panics.
	NoForeignKey bool
}

// BelongsTo is the association of a row with the row its foreign key
// points to, CakePHP's BelongsTo: each S has a *T in its property. It is
// made by AddBelongsTo and used by name: Query.Contain loads it, Table.Save
// saves the target first and copies its key into the foreign key, and the
// rule RulesChecker.ExistsIn checks the key.
type BelongsTo[S, T any] struct {
	name     string
	source   *Table[S]
	target   *Table[T]
	property field
	config   BelongsToConfig
}

// AddBelongsTo adds a belongsTo association named name (the target's
// alias, "Suppliers") from source to target, Table::belongsTo:
//
//	orm.AddBelongsTo(products.Table, "Suppliers", suppliers.Table, orm.BelongsToConfig{})
//
// The entity S must have a field of type *T for the property and a column
// for each foreign key column. A missing property or column, a foreign key
// with another number of columns than the binding key, or a second
// association with the same name, are set-up mistakes and panic.
func AddBelongsTo[S, T any](source *Table[S], name string, target *Table[T], config BelongsToConfig) *BelongsTo[S, T] {
	if config.Property == "" {
		config.Property = utility.Underscore(utility.Singularize(withoutPlugin(name)))
	}
	noForeignKey(source.alias, name, config.NoForeignKey, config.ForeignKey, config.Strategy, false)
	config.ForeignKey, config.BindingKey = associationKeys(withoutPlugin(name), config.ForeignKey, config.BindingKey, config.NoForeignKey,
		utility.Underscore(utility.Singularize(target.alias))+"_id", target.primaryKey)
	checkFields(source, config.ForeignKey, func(c string) string {
		return fmt.Sprintf("orm: the belongsTo association %s of %s needs the column %q on the entity", name, source.alias, c)
	})
	checkFields(target, config.BindingKey, func(c string) string {
		return fmt.Sprintf("orm: the belongsTo association %s of %s binds to %q, which %s does not have", name, source.alias, c, target.alias)
	})
	if config.Finder == "" {
		config.Finder = "all"
	}
	config.Strategy, config.JoinType = joinStrategy("belongsTo", name, config.Strategy, config.JoinType)
	a := &BelongsTo[S, T]{
		name:     withoutPlugin(name),
		source:   source,
		target:   target,
		property: propertyOf[S](config.Property, reflect.TypeFor[*T]()),
		config:   config,
	}
	source.addAssociation(a)
	return a
}

// Name returns the association's name ("Suppliers").
func (a *BelongsTo[S, T]) Name() string { return a.name }

// Property returns the name of the entity field that holds the associated
// entity ("supplier").
func (a *BelongsTo[S, T]) Property() string { return a.config.Property }

// ForeignKey returns the source's columns that refer to the target
// (["supplier_id"]); nil with NoForeignKey.
func (a *BelongsTo[S, T]) ForeignKey() []string { return slices.Clone(a.config.ForeignKey) }

// BindingKey returns the target's columns the foreign key refers to.
func (a *BelongsTo[S, T]) BindingKey() []string { return slices.Clone(a.config.BindingKey) }

// Target returns the associated table.
func (a *BelongsTo[S, T]) Target() *Table[T] { return a.target }

// Source returns the table the association was added to.
func (a *BelongsTo[S, T]) Source() *Table[S] { return a.source }

// Config returns the association's configuration with its defaults
// filled in, what CakePHP's getters (getForeignKey, getConditions,
// getFinder, ...) read. An association does not change once added, so
// there are no setters: the configuration is given to AddBelongsTo.
func (a *BelongsTo[S, T]) Config() BelongsToConfig { return a.config }

// slot returns the property field of the source entity src points to.
func (a *BelongsTo[S, T]) slot(src any) **T {
	return reflect.ValueOf(src).Elem().FieldByIndex(a.property.index).Addr().Interface().(**T)
}

// eagerLoad selects the targets the sources' foreign keys point to in one
// query, loads the nested paths into them, and puts each source's into its
// property; a source whose key is null or points nowhere gets nil.
func (a *BelongsTo[S, T]) eagerLoad(ctx context.Context, sources []any, load containLoad) error {
	if a.config.NoForeignKey {
		return fmt.Errorf("%s: %w", a.name, ErrJoinedOnly)
	}
	var keys []any
	seen := map[string]bool{}
	for _, src := range sources {
		setOne(a.target, src, a.config.Property, a.anySlot, nil, false)
		values, k, ok := keyTuple(src, a.config.ForeignKey)
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, filterValue(values))
	}
	if len(keys) == 0 {
		return nil
	}
	filters, err := load.eagerFilters(ctx, a, a.source.alias, a.target.alias, a.config.ForeignKey, qualify(a.config.BindingKey, a.target.AliasField), keys)
	if err != nil {
		return err
	}
	rows := eagerRows(sources)
	var targets []any
	for _, filter := range filters {
		q, err := eagerQuery(a.target, a.name, load, a.assocFind(), filter, a.config.BindingKey)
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
		if _, k, ok := keyTuple(targets[i], a.config.BindingKey); ok {
			byKey[k] = i
		}
	}
	used := make([]bool, len(targets))
	for _, src := range sources {
		_, k, ok := keyTuple(src, a.config.ForeignKey)
		if i, found := byKey[k]; ok && found {
			setOne(a.target, src, a.config.Property, a.anySlot, targets[i], used[i])
			used[i] = true
		}
	}
	return nil
}

// anySlot is slot for setOne.
func (a *BelongsTo[S, T]) anySlot(src any) **T { return a.slot(src) }

// marshalProperty marshals request data into the property, see
// marshalOne.
func (a *BelongsTo[S, T]) marshalProperty(ctx context.Context, source any, value any, isNew bool, opts *marshalOptions) (bool, error) {
	return marshalOne(ctx, a.target, a.slot(source), value, isNew, opts)
}

// savesBefore is true: the target is saved before the source, whose
// foreign key needs the target's key (Association::isOwningSide).
func (a *BelongsTo[S, T]) savesBefore() bool { return true }

// saveAssociated saves the entity in the source's property and copies its
// binding key into the source's foreign key, BelongsTo::saveAssociated. A
// nil property saves nothing; with NoForeignKey no key is copied.
func (a *BelongsTo[S, T]) saveAssociated(ctx context.Context, source any, o *saveOptions) (bool, error) {
	target := *a.slot(source)
	if target == nil {
		return true, nil
	}
	saved, err := a.target.save(ctx, target, o)
	if err != nil || !saved || a.config.NoForeignKey {
		return saved, err
	}
	if err := setKey(source, a.config.ForeignKey, columnValues(target, a.config.BindingKey)); err != nil {
		return false, fmt.Errorf("%s: %w", a.name, err)
	}
	return true, nil
}

// cascadeDelete does nothing: deleting a row never deletes the row it
// belongs to, BelongsTo::cascadeDelete.
func (a *BelongsTo[S, T]) cascadeDelete(context.Context, any, Options) error { return nil }

// attachJoin joins the target table on its binding key, BelongsTo's
// join condition (`<Name>.<binding key> = <source>.<foreign key>`, for
// each pair of columns); with
// StrategyJoin the builder of a join call (not a contain's) cannot
// contain.
func (a *BelongsTo[S, T]) attachJoin(ctx context.Context, q *database.SelectQuery, sourceAlias string, n *joinNode, path string, st *joinState) error {
	dummy, err := joinDummy(ctx, a.target, a.Name(), n, a.assocFind(), a.config.Strategy == StrategyJoin)
	if err != nil {
		return err
	}
	return joinTarget(ctx, q, a.target, a.Name(), path, n, dummy, joinOn(n, a.config.NoForeignKey,
		keyPairs(a.Name(), a.config.BindingKey, sourceAlias, a.config.ForeignKey)), st)
}

// targetExists reports whether a target row has values in its binding
// key, for the ExistsIn rule.
func (a *BelongsTo[S, T]) targetExists(ctx context.Context, columns []string, values []any) (bool, error) {
	return existsByKey(ctx, a.target, a.assocFind(), columns, values)
}

// existsByKey reports whether a row of t has values in columns, compared
// with IS so that a NULL matches a NULL (ExistsIn's conditions), and meets
// the where clause of the association's query (assocQuery: its conditions
// and what its finder adds), Association::exists: only that clause is
// kept, so a finder's joins, order and limit do not apply.
func existsByKey[T any](ctx context.Context, t *Table[T], assoc assocFind, columns []string, values []any) (bool, error) {
	if len(columns) != len(values) {
		return false, fmt.Errorf("orm: %d values for the %d key columns of %s", len(values), len(columns), t.alias)
	}
	conditions := make(map[string]any, len(columns))
	for i, c := range columns {
		conditions[t.AliasField(c)+" IS"] = values[i]
	}
	return assocExists(ctx, t, assoc, conditions)
}

// assocFind is what the association adds to every query of its targets.
func (a *BelongsTo[S, T]) assocFind() assocFind {
	return assocFind{conditions: a.config.Conditions, finder: a.config.Finder, finderArgs: a.config.FinderArgs}
}

// Find returns a query of the target table with the association's
// Conditions, through its Finder, Association::find: the rows the
// association can link to.
func (a *BelongsTo[S, T]) Find() *Query[T] { return assocQuery(a.target, a.assocFind()) }

// Exists reports whether a target row meets the association's Conditions
// (and the where clause its Finder adds) and conditions (the form
// Query.Where takes; nil adds none), Association::exists.
func (a *BelongsTo[S, T]) Exists(ctx context.Context, conditions any) (bool, error) {
	return assocExists(ctx, a.target, a.assocFind(), conditions)
}

// UpdateAll sets fields on the target rows that meet the association's
// Conditions (and its Finder's where clause) and conditions, and returns
// how many changed, Association::updateAll (see Table.UpdateAll).
func (a *BelongsTo[S, T]) UpdateAll(ctx context.Context, fields map[string]any, conditions any) (int64, error) {
	return assocUpdateAll(ctx, a.target, a.assocFind(), fields, conditions)
}

// DeleteAll deletes the target rows that meet the association's
// Conditions (and its Finder's where clause) and conditions, and returns
// how many went, Association::deleteAll (see Table.DeleteAll).
func (a *BelongsTo[S, T]) DeleteAll(ctx context.Context, conditions any) (int64, error) {
	return assocDeleteAll(ctx, a.target, a.assocFind(), conditions)
}

// cloneProperty implements association.
func (a *BelongsTo[S, T]) cloneProperty(source any) { cloneOne(a.target, a.slot(source)) }

// Strategy returns how Contain loads the association (StrategyJoin
// unless the config chose StrategySelect).
func (a *BelongsTo[S, T]) Strategy() Strategy { return a.config.Strategy }

// containJoinType implements joinableAssociation.
func (a *BelongsTo[S, T]) containJoinType() database.JoinType { return a.config.JoinType }

// propertyIndex implements joinableAssociation.
func (a *BelongsTo[S, T]) propertyIndex() []int { return a.property.index }

// loadNested implements joinableAssociation.
func (a *BelongsTo[S, T]) loadNested(ctx context.Context, sources []any, calls []containCall, from *containSource) error {
	return loadJoinedNested(ctx, a.target, sources, a.config.Property, a.anySlot, calls, from)
}
