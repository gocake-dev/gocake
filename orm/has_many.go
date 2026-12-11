package orm

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
)

// HasManyConfig configures a hasMany association, the options of
// Table::hasMany.
type HasManyConfig struct {
	// Property is the source entity's field that holds the associated
	// entities, a []T; "" is the association's name underscored
	// ("stock_movements" for "StockMovements").
	Property string
	// ForeignKey are the target's columns holding the source's key; nil
	// is the source's table name singularized and underscored, plus "_id"
	// ([]string{"product_id"} for the table "products"),
	// HasMany::getForeignKey. Several columns refer to a binding key of as
	// many, column by column.
	ForeignKey []string
	// BindingKey are the source's columns the foreign key refers to; nil
	// is the source's primary key.
	BindingKey []string
	// Dependent deletes the target rows when the source is deleted
	// (CakePHP's dependent option, false by default as there).
	Dependent bool
	// CascadeCallbacks makes a dependent delete load each target row and
	// delete it with the target table's Delete, so that its rules and its
	// own associations' cascades run; otherwise one DELETE removes them.
	CascadeCallbacks bool
	// SaveStrategy is SaveAppend (""): saving the source saves the
	// entities in the property and leaves the other rows alone; or
	// SaveReplace: the source's rows no longer in the property are
	// unlinked first, their foreign key set to NULL, or deleted when the
	// association is Dependent or the foreign key is NOT NULL (one by one
	// through the target table with CascadeCallbacks).
	SaveStrategy SaveStrategy
	// Sort is the order the targets are read in by Contain, as
	// Query.OrderBy takes it (ContainOptions.Sort replaces it for one
	// contain); nil leaves the order to the database.
	Sort any
	// Conditions are added to every query of the targets through the
	// association, as Where takes them: Contain's query, the joins of
	// Matching, InnerJoinWith, LeftJoinWith and NotMatching, the ExistsIn
	// rule, the dependent delete, the replace strategy's unlinking and the
	// association's Find, Exists, UpdateAll and DeleteAll: rows that do
	// not meet them are not the association's, and are left alone.
	Conditions any
	// Finder is a finder of the target table (Table.AddFinder or a
	// behavior's) those queries go through, CakePHP's 'finder' option;
	// FinderArgs are its arguments. The writes keep only the where clause
	// it adds (Association::updateAll and deleteAll).
	// Finder "" is "all".
	Finder     string
	FinderArgs []any
	// Strategy is how Contain reads the targets: StrategySelect ("") by
	// the sources' keys, or StrategySubquery by joining the sources' query
	// as a subquery. StrategyJoin is a set-up mistake and panics (a hasMany
	// cannot be joined into its source's rows).
	Strategy Strategy
}

// HasMany is the association of a row with the rows of another table
// whose foreign key points to it, CakePHP's HasMany: each S has a []T in
// its property. It is made by AddHasMany and used by name: Query.Contain
// loads it, Table.Save saves the targets after the source with the
// source's key in their foreign key, and a dependent one is deleted with
// the source.
type HasMany[S, T any] struct {
	name     string
	source   *Table[S]
	target   *Table[T]
	property field
	config   HasManyConfig
}

// AddHasMany adds a hasMany association named name (the target's alias,
// "StockMovements") from source to target, Table::hasMany:
//
//	orm.AddHasMany(products.Table, "StockMovements", movements.Table, orm.HasManyConfig{Dependent: true})
//
// The entity S must have a field of type []T for the property, and T a
// column for the foreign key. A missing property or column, a save
// strategy other than append or replace, or a second association with the same name
// are set-up mistakes and panic.
func AddHasMany[S, T any](source *Table[S], name string, target *Table[T], config HasManyConfig) *HasMany[S, T] {
	if config.Property == "" {
		config.Property = utility.Underscore(withoutPlugin(name))
	}
	// The table name without a database or schema prefix, as
	// _modelKey's pluginSplit drops it ("schema.authors").
	table := source.table
	if _, after, ok := strings.Cut(table, "."); ok {
		table = after
	}
	config.ForeignKey, config.BindingKey = associationKeys(withoutPlugin(name), config.ForeignKey, config.BindingKey, false,
		utility.Underscore(utility.Singularize(table))+"_id", source.primaryKey)
	if config.Finder == "" {
		config.Finder = "all"
	}
	config.Strategy = manyStrategy("hasMany", name, config.Strategy)
	switch config.SaveStrategy {
	case "":
		config.SaveStrategy = SaveAppend
	case SaveAppend, SaveReplace:
	default:
		panic(fmt.Sprintf("orm: invalid save strategy `%s`", config.SaveStrategy))
	}
	checkFields(target, config.ForeignKey, func(c string) string {
		return fmt.Sprintf("orm: the hasMany association %s of %s needs the column %q on %s's entity", name, source.alias, c, target.alias)
	})
	checkFields(source, config.BindingKey, func(c string) string {
		return fmt.Sprintf("orm: the hasMany association %s of %s binds to %q, which %s does not have", name, source.alias, c, source.alias)
	})
	a := &HasMany[S, T]{
		name:     withoutPlugin(name),
		source:   source,
		target:   target,
		property: propertyOf[S](config.Property, reflect.TypeFor[[]T]()),
		config:   config,
	}
	source.addAssociation(a)
	return a
}

// Name returns the association's name ("StockMovements").
func (a *HasMany[S, T]) Name() string { return a.name }

// Property returns the name of the entity field that holds the associated
// entities ("stock_movements").
func (a *HasMany[S, T]) Property() string { return a.config.Property }

// ForeignKey returns the target's columns that refer to the source
// (["product_id"]).
func (a *HasMany[S, T]) ForeignKey() []string { return slices.Clone(a.config.ForeignKey) }

// BindingKey returns the source's columns the foreign key refers to.
func (a *HasMany[S, T]) BindingKey() []string { return slices.Clone(a.config.BindingKey) }

// Dependent reports whether deleting a source deletes its target rows.
func (a *HasMany[S, T]) Dependent() bool { return a.config.Dependent }

// CascadeCallbacks reports whether a dependent delete deletes the target
// rows one by one through the target table.
func (a *HasMany[S, T]) CascadeCallbacks() bool { return a.config.CascadeCallbacks }

// SaveStrategy returns the save strategy, SaveAppend or SaveReplace.
func (a *HasMany[S, T]) SaveStrategy() SaveStrategy { return a.config.SaveStrategy }

// Target returns the associated table.
func (a *HasMany[S, T]) Target() *Table[T] { return a.target }

// Source returns the table the association was added to.
func (a *HasMany[S, T]) Source() *Table[S] { return a.source }

// Config returns the association's configuration with its defaults
// filled in, what CakePHP's getters (getForeignKey, getConditions,
// getFinder, ...) read. An association does not change once added, so
// there are no setters: the configuration is given to AddHasMany.
func (a *HasMany[S, T]) Config() HasManyConfig { return a.config }

// Strategy returns how Contain reads the targets, StrategySelect or
// StrategySubquery.
func (a *HasMany[S, T]) Strategy() Strategy { return a.config.Strategy }

// slot returns the property field of the source entity src points to.
func (a *HasMany[S, T]) slot(src any) *[]T {
	return reflect.ValueOf(src).Elem().FieldByIndex(a.property.index).Addr().Interface().(*[]T)
}

// eagerLoad selects the targets whose foreign keys hold the sources' keys
// in one query (by the keys, or joined to the source query with the
// subquery strategy), loads the nested paths into them,
// and puts each source's into its property in the order read; a source
// without targets, or with a null key, gets an empty list. Contained with
// NoForeignKey it fails with ErrNoForeignKey.
func (a *HasMany[S, T]) eagerLoad(ctx context.Context, sources []any, load containLoad) error {
	if load.options.NoForeignKey {
		return fmt.Errorf("%s: %w", a.name, ErrNoForeignKey)
	}
	var keys []any
	seen := map[string]bool{}
	for _, src := range sources {
		setMany(src, a.config.Property, a.anySlot, nil, false, nil)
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
	bySource := map[string][]any{}
	for _, t := range targets {
		if _, k, ok := keyTuple(t, a.config.ForeignKey); ok {
			bySource[k] = append(bySource[k], t)
		}
	}
	used := map[string]bool{}
	for _, src := range sources {
		_, k, ok := keyTuple(src, a.config.BindingKey)
		if linked, found := bySource[k]; ok && found {
			setMany(src, a.config.Property, a.anySlot, linked, used[k], a.cloneList)
			used[k] = true
		}
	}
	return nil
}

// assocFind is what the association adds to every query of its targets.
func (a *HasMany[S, T]) assocFind() assocFind {
	return assocFind{conditions: a.config.Conditions, sort: a.config.Sort, finder: a.config.Finder, finderArgs: a.config.FinderArgs}
}

// Find returns a query of the target table with the association's
// Conditions, through its Finder, Association::find: the rows the
// association can link to, whichever source they belong to.
//
//	published, err := authorArticles.Find().Where(map[string]any{"author_id": 1}).All(ctx)
func (a *HasMany[S, T]) Find() *Query[T] { return assocQuery(a.target, a.assocFind()) }

// Exists reports whether a target row meets the association's Conditions
// (and the where clause its Finder adds) and conditions (the form
// Query.Where takes; nil adds none), Association::exists.
func (a *HasMany[S, T]) Exists(ctx context.Context, conditions any) (bool, error) {
	return assocExists(ctx, a.target, a.assocFind(), conditions)
}

// UpdateAll sets fields on the target rows that meet the association's
// Conditions (and its Finder's where clause) and conditions, and returns
// how many changed, Association::updateAll (see Table.UpdateAll).
func (a *HasMany[S, T]) UpdateAll(ctx context.Context, fields map[string]any, conditions any) (int64, error) {
	return assocUpdateAll(ctx, a.target, a.assocFind(), fields, conditions)
}

// DeleteAll deletes the target rows that meet the association's
// Conditions (and its Finder's where clause) and conditions, and returns
// how many went, Association::deleteAll (see Table.DeleteAll).
func (a *HasMany[S, T]) DeleteAll(ctx context.Context, conditions any) (int64, error) {
	return assocDeleteAll(ctx, a.target, a.assocFind(), conditions)
}

// anySlot is slot for setMany.
func (a *HasMany[S, T]) anySlot(src any) *[]T { return a.slot(src) }

// cloneList copies the targets of a list another source holds too.
func (a *HasMany[S, T]) cloneList(slot *[]T) { cloneMany(a.target, slot) }

// marshalProperty sets the property from request data,
// Marshaller::_marshalAssociation and _mergeAssociation for a hasMany. A
// list (or an object, read as a PHP array: its values in key order) of
// objects becomes target entities: with an empty property each object is
// a new entity (Marshaller::many); otherwise the objects are matched by
// primary key to the entities the property holds, patched into them, and
// the rest looked up or made new, as PatchEntities does
// (Marshaller::mergeMany). Elements that are not objects are skipped. An
// object with "_ids" loads the targets with those keys instead (see
// loadByIDs; "_ids" that is not a list or an object loads none), and with
// OnlyIDs data without "_ids" loads none. Anything else (a number, text,
// nil) empties the property. The property is dirty whenever it is set to a
// list, as Entity::set treats any array as a change.
func (a *HasMany[S, T]) marshalProperty(ctx context.Context, source any, value any, isNew bool, opts *marshalOptions) (bool, error) {
	slot := a.slot(source)
	rows, ok := phpArray(value)
	if !ok {
		dirty := isNew || *slot != nil
		*slot = nil
		return dirty, nil
	}
	if object, ok := value.(map[string]any); ok {
		if ids, ok := object["_ids"]; ok {
			loaded, err := loadByIDs(ctx, a.target, a.name, ids)
			if err != nil {
				return false, err
			}
			*slot = loaded
			return true, nil
		}
	}
	if opts.onlyIDs {
		*slot = []T{}
		return true, nil
	}
	if len(a.config.ForeignKey) > 0 {
		c := *opts
		c.parentForeignKeys = a.config.ForeignKey
		opts = &c
	}
	var entities []*T
	var err error
	if len(*slot) == 0 {
		entities, err = a.target.many(ctx, rows, opts)
	} else {
		original := make([]*T, len(*slot))
		for i := range *slot {
			original[i] = &(*slot)[i]
		}
		entities, _, err = a.target.mergeMany(ctx, original, rows, opts)
	}
	if err != nil {
		return false, err
	}
	next := make([]T, len(entities))
	for i, e := range entities {
		next[i] = *e
		cloneEntityState(&next[i])
	}
	*slot = next
	return true, nil
}

// phpArray returns the elements of request data that is a PHP array: a
// list, or an object's values ordered by key (keys that are numbers first,
// in numeric order, as a form's comments[0], comments[1] posts them; then
// the others in text order). ok is false for anything else.
func phpArray(value any) ([]any, bool) {
	switch v := value.(type) {
	case []any:
		return v, true
	case map[string]any:
		keys := slices.Collect(maps.Keys(v))
		slices.SortFunc(keys, func(a, b string) int {
			na, errA := strconv.Atoi(a)
			nb, errB := strconv.Atoi(b)
			switch {
			case errA == nil && errB == nil:
				return cmp.Compare(na, nb)
			case errA == nil:
				return -1
			case errB == nil:
				return 1
			}
			return strings.Compare(a, b)
		})
		out := make([]any, len(keys))
		for i, k := range keys {
			out[i] = v[k]
		}
		return out, true
	}
	return nil, false
}

// savesBefore is false: the targets need the source's key, so they are
// saved after the source.
func (a *HasMany[S, T]) savesBefore() bool { return false }

// saveAssociated copies the source's binding key into the foreign key of
// each entity in the property and saves it, HasMany::saveAssociated. With
// the append strategy an empty property saves nothing and unlinks
// nothing; with the replace strategy the source's other rows are
// unlinked first (unlink), also when the property is empty, unless the
// source was new. The entities are saved in place (CakePHP saves clones
// when atomic; a failed Save restores them instead, see saveJournal),
// and the one that cannot be saved keeps its errors, which ErrorsOf nests
// under the property by index.
func (a *HasMany[S, T]) saveAssociated(ctx context.Context, source any, o *saveOptions) (bool, error) {
	return a.saveTargets(ctx, source, o, a.config.SaveStrategy)
}

// saveTargets is saveAssociated with the save strategy given, as Link
// (append) and Replace (replace) set it for one call.
func (a *HasMany[S, T]) saveTargets(ctx context.Context, source any, o *saveOptions, strategy SaveStrategy) (bool, error) {
	targets := *a.slot(source)
	sourceIsNew := o.sourceIsNew || a.source.IsNew(source.(*S))
	if len(targets) == 0 && (strategy != SaveReplace || sourceIsNew) {
		return true, nil
	}
	key := columnValues(source, a.config.BindingKey)
	// The unlinks and the targets' saves get the source table as their
	// "_sourceTable" option ($options['_sourceTable'] =
	// $this->getSource()), with which the targets' ExistsIn rules skip
	// the source they are saved for (ExistsInRule).
	o = o.withValue("_sourceTable", AnyTable(a.source))
	if strategy == SaveReplace && !sourceIsNew {
		if ok, err := a.unlink(ctx, key, targets, o.eventOptions()); err != nil || !ok {
			return false, err
		}
	}
	for i := range targets {
		rememberEntity(ctx, &targets[i])
		for j, c := range a.config.ForeignKey {
			current, _ := ColumnValue(&targets[i], c)
			if current != nil && key[j] != nil && keyOf(current) == keyOf(key[j]) {
				continue
			}
			if err := SetColumnValue(&targets[i], c, key[j]); err != nil {
				return false, fmt.Errorf("%s: %w", a.name, err)
			}
		}
		saved, err := a.target.save(ctx, &targets[i], o)
		if err != nil {
			return false, err
		}
		// A non-atomic save goes on with the next target; the one not
		// saved keeps its errors and stays new (HasMany::_saveTarget).
		if !saved && o.isAtomic() {
			return false, nil
		}
	}
	return true, nil
}

// unlink detaches the rows of the source key (its binding key's values)
// that are not among the stored entities in keep,
// HasMany::_unlinkAssociated (see unlinkWhere): the rows whose primary
// key is none of theirs (NOT IN, or NOT of an OR of each key's columns
// for a composite one). A source key with a null column has no rows to
// unlink.
func (a *HasMany[S, T]) unlink(ctx context.Context, key []any, keep []T, o Options) (bool, error) {
	if slices.Contains(key, nil) {
		return true, nil
	}
	pk := a.target.primaryKey
	var exclusions [][]any
	for i := range keep {
		values := columnValues(&keep[i], pk)
		if !slices.ContainsFunc(values, func(v any) bool { return v == nil || isZero(v) }) {
			exclusions = append(exclusions, values)
		}
	}
	return a.unlinkWhere(ctx, o, func(field func(string) string) map[string]any {
		c := keyEquals(a.config.ForeignKey, key, field)
		switch {
		case len(exclusions) == 0:
		case len(pk) == 1:
			ids := make([]any, len(exclusions))
			for i, e := range exclusions {
				ids[i] = e[0]
			}
			c[field(pk[0])+" NOT IN"] = ids
		default:
			or := make([]any, len(exclusions))
			for i, e := range exclusions {
				or[i] = keyEquals(pk, e, field)
			}
			c["NOT"] = map[string]any{"OR": or}
		}
		return c
	})
}

// unlinkWhere detaches the target rows that conditions match and that
// meet the association's Conditions (through Find, UpdateAll and
// DeleteAll), HasMany::_unlink: their foreign key is set to NULL, or,
// when the association is dependent or the foreign key is NOT NULL, they
// are deleted (one by one through the target table with
// CascadeCallbacks, Table.DeleteMany, where a row that cannot be deleted
// makes it return false). conditions builds the conditions with field qualifying a
// column name for the query it is used in; o are the deletes' options.
func (a *HasMany[S, T]) unlinkWhere(ctx context.Context, o Options, conditions func(field func(string) string) map[string]any) (bool, error) {
	plain := func(c string) string { return c }
	nullable, err := a.foreignKeyAcceptsNull(ctx)
	if err != nil {
		return false, err
	}
	switch {
	case nullable && !a.config.Dependent:
		nulls := make(map[string]any, len(a.config.ForeignKey))
		for _, c := range a.config.ForeignKey {
			nulls[c] = nil
		}
		_, err = a.UpdateAll(ctx, nulls, conditions(plain))
	case !a.config.CascadeCallbacks:
		_, err = a.DeleteAll(ctx, conditions(plain))
	default:
		var related []T
		if related, err = a.Find().Where(conditions(a.target.AliasField)).All(ctx); err != nil {
			break
		}
		entities := make([]*T, len(related))
		for i := range related {
			entities[i] = &related[i]
		}
		failed, _, err := a.target.deleteMany(ctx, entities, o)
		if err != nil {
			return false, fmt.Errorf("%s: %w", a.name, err)
		}
		if failed != nil {
			return false, nil
		}
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", a.name, err)
	}
	return true, nil
}

// foreignKeyAcceptsNull reports whether every foreign key column of the
// target is nullable, HasMany::_foreignKeyAcceptsNull: read from the
// cached TableSchema (TableSchema::isNullable, where a column missing
// from the schema counts as nullable).
func (a *HasMany[S, T]) foreignKeyAcceptsNull(ctx context.Context) (bool, error) {
	s, err := a.target.Schema(ctx)
	if err != nil {
		return false, fmt.Errorf("%s: %w", a.name, err)
	}
	for _, fk := range a.config.ForeignKey {
		if !s.IsNullable(fk) {
			return false, nil
		}
	}
	return true, nil
}

// cascadeDelete removes the target rows of a dependent association that
// meet its Conditions (through Find and DeleteAll),
// DependentDeleteHelper::cascadeDelete: with CascadeCallbacks each row is
// loaded and deleted through the target table, and one that cannot be
// deleted aborts the source's delete; otherwise one DELETE removes them
// all. A source whose binding key is null or was not
// loaded (columnLoaded) has none.
func (a *HasMany[S, T]) cascadeDelete(ctx context.Context, source any, o Options) error {
	if !a.config.Dependent {
		return nil
	}
	return cascadeDependents(ctx, a.name, a.target, a.assocFind(), a.config.CascadeCallbacks, a.config.ForeignKey, source, a.config.BindingKey, o)
}

// cascadeDependents deletes the rows of target that the association's
// query (assoc) reads and whose foreignKey columns hold source's
// bindingKey, DependentDeleteHelper::cascadeDelete: with one DELETE
// keeping that query's where clause, or with callbacks each row through
// target.Delete, a refused one aborting the source's delete. A source
// with a key column that is null or was not loaded has none.
func cascadeDependents[T any](ctx context.Context, name string, target *Table[T], assoc assocFind, callbacks bool, foreignKey []string, source any, bindingKey []string, o Options) error {
	key := columnValues(source, bindingKey)
	if slices.Contains(key, nil) || slices.ContainsFunc(bindingKey, func(c string) bool { return !columnLoaded(source, c) }) {
		return nil
	}
	where := keyEquals(foreignKey, key, target.AliasField)
	if !callbacks {
		if _, err := assocDeleteAll(ctx, target, assoc, where); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	related, err := assocQuery(target, assoc).Where(where).All(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for i := range related {
		deleted, err := target.delete(ctx, &related[i], o)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if !deleted {
			return errDeleteAborted
		}
	}
	return nil
}

// attachJoin joins the target table on its foreign key, Association::
// _joinCondition (`<source>.<binding key> = <Name>.<foreign key>`, for each
// pair of columns).
func (a *HasMany[S, T]) attachJoin(ctx context.Context, q *database.SelectQuery, sourceAlias string, n *joinNode, path string, st *joinState) error {
	dummy, err := joinDummy(ctx, a.target, a.Name(), n, a.assocFind(), false)
	if err != nil {
		return err
	}
	return joinTarget(ctx, q, a.target, a.Name(), path, n, dummy,
		keyPairs(sourceAlias, a.config.BindingKey, a.Name(), a.config.ForeignKey), st)
}

// targetExists reports whether a target row has values in the
// association's binding key, for the ExistsIn rule; as in CakePHP the
// binding key of a hasMany is the source's column, looked up on the
// target.
func (a *HasMany[S, T]) targetExists(ctx context.Context, columns []string, values []any) (bool, error) {
	return existsByKey(ctx, a.target, a.assocFind(), columns, values)
}

// cloneProperty implements association.
func (a *HasMany[S, T]) cloneProperty(source any) { cloneMany(a.target, a.slot(source)) }
