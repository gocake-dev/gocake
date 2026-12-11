package orm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
)

// SaveStrategy says how saving a hasMany or belongsToMany association
// treats the links or target rows that already exist,
// HasMany::setSaveStrategy and BelongsToMany::setSaveStrategy.
type SaveStrategy string

const (
	// SaveReplace makes the links or target rows match the entities in the
	// property: links or rows no longer there are unlinked or deleted.
	// The default for BelongsToMany.
	SaveReplace SaveStrategy = "replace"
	// SaveAppend only adds or saves entities in the property; existing
	// links or rows stay. The default for HasMany.
	SaveAppend SaveStrategy = "append"
)

// ErrNoSourceKey is returned when links are saved for a source entity that
// has no primary key value.
var ErrNoSourceKey = errors.New("orm: could not find primary key value for source entity")

// BelongsToManyConfig configures a belongsToMany association, the options
// of Table::belongsToMany.
type BelongsToManyConfig struct {
	// Property is the source entity's field that holds the associated
	// entities, a []T; "" is the association's name underscored ("tags").
	Property string
	// JoinTable is the junction table; "" is the two table names sorted
	// and joined by "_" ("articles_tags").
	JoinTable string
	// ForeignKey is the junction's column holding the source's key, ""
	// the source's table name (without a schema prefix) singularized and
	// underscored plus "_id" ("article_id"); TargetForeignKey the one
	// holding the target's, "" the target's alias singularized and
	// underscored plus "_id" ("tag_id"), as BelongsToMany::getForeignKey
	// and ::getTargetForeignKey derive them. For composite keys set
	// ForeignKeys and TargetForeignKeys instead.
	ForeignKey, TargetForeignKey string
	// ForeignKeys and TargetForeignKeys are the multi-column forms of
	// ForeignKey and TargetForeignKey when either side has a composite key.
	ForeignKeys, TargetForeignKeys []string
	// BindingKey is the source's column that ForeignKey holds, "" its
	// primary key (Association::setBindingKey); BindingKeys is its
	// multi-column form for a composite key. The target's columns that
	// TargetForeignKey(s) hold are the binding key of Through's belongsTo
	// association named like the target, when it has one, else the
	// target's primary key, as CakePHP reads it from the junction's
	// association.
	BindingKey  string
	BindingKeys []string
	// SaveStrategy is SaveReplace ("") or SaveAppend.
	SaveStrategy SaveStrategy
	// KeepJunctionRows leaves the junction rows of a deleted source
	// entity alone (CakePHP's dependent = false); by default deleting
	// the entity deletes its links.
	KeepJunctionRows bool
	// CascadeCallbacks makes deleting a source entity load its junction
	// rows and delete each through Through's Delete, so that the
	// junction table's events, delete rules and behaviors run; a refused
	// delete makes the source's Delete return false (CakePHP's
	// cascadeCallbacks). Without it one DELETE removes them. It needs
	// Through: without a junction table of its own nothing could listen.
	CascadeCallbacks bool
	// Through is the junction table as a table of its own, CakePHP's
	// 'through': a *Table[J] whose entity J is a junction row. Its table
	// name and alias are the junction's (JoinTable, if given, must be the
	// same). It is required when the target entity has a junction
	// property, a *J field that holds the junction data of a request.
	Through JunctionTable
	// JunctionProperty is the name of the target entity's field holding
	// its junction row, BelongsToMany::setJunctionProperty; "" is
	// "_joinData" (a field tagged `orm:"_joinData"`).
	JunctionProperty string
	// Sort is the order the targets are read in by Contain (it may name the junction's columns, which the
	// read joins), as
	// Query.OrderBy takes it (ContainOptions.Sort replaces it for one
	// contain); nil leaves the order to the database.
	Sort any
	// Strategy is how Contain reads the targets: StrategySelect ("") by
	// the sources' keys, or StrategySubquery by joining the sources' query
	// as a subquery. StrategyJoin is a set-up mistake and panics.
	Strategy Strategy
	// Conditions limit the links the association covers. They are split
	// as CakePHP splits them: in a map, the entries keyed by the
	// association's name ("Tags.name"), by a position, or holding an
	// Expression filter the targets; those keyed by the junction's alias
	// ("ArticlesTags.starred") or by OR, NOT, AND or XOR join the junction
	// (an entry may do both, and an entry that does neither is dropped). A
	// list filters the targets, and so does any other form Where takes (a
	// string, an Expression, a database.ConditionsFunc). The target
	// conditions apply wherever the targets are read: Contain, the join
	// calls, ExistsIn, Find and the other proxy methods. The junction
	// conditions go into the junction's join: Contain, the join calls,
	// Find, and the links a SaveReplace save compares with, so that it
	// leaves the links they do not cover alone.
	Conditions any
	// Finder is a finder of the target table that every read of the
	// targets goes through (CakePHP's 'finder' option, applied before a
	// contain's own Finder); FinderArgs are its arguments. Only its where
	// clause applies to UpdateAll, DeleteAll and Exists.
	// Finder "" is "all".
	Finder     string
	FinderArgs []any
}

// BelongsToMany is a many-to-many association through a junction table,
// CakePHP's BelongsToMany: each S has a []T in its property. It is made by
// AddBelongsToMany and used by name: Query.Contain loads it and
// Table.Save saves it.
type BelongsToMany[S, T any] struct {
	name              string
	source            *Table[S]
	target            *Table[T]
	property          field
	config            BelongsToManyConfig
	foreignKeys       []string
	targetForeignKeys []string
	bindingKeys       []string
	junction          string
	alias             string
	through           JunctionTable
	// joinData is the target's junction property field, nil when T has
	// none (junction data in a request is then ignored).
	joinData *field
	// targetConditions and junctionConditions are Conditions split
	// between the target and the junction (BelongsToMany::
	// targetConditions and ::junctionConditions).
	targetConditions   any
	junctionConditions map[string]any
	// types are the implicit junction table's column types, reflected
	// the first time they are needed (junctionTypes), guarded by mu.
	mu    sync.Mutex
	types *columnTypes
}

// AddBelongsToMany adds a belongsToMany association named name (the
// target's alias, "Tags") from source to target, Table::belongsToMany:
//
//	orm.AddBelongsToMany(articles.Table, "Tags", tags.Table, orm.BelongsToManyConfig{})
//
// The entity S must have a field of type []T for the property. A missing
// property, a target with the source's alias, an unknown save strategy,
// or a second association with the same name are set-up mistakes and
// panic.
func AddBelongsToMany[S, T any](source *Table[S], name string, target *Table[T], config BelongsToManyConfig) *BelongsToMany[S, T] {
	if config.Property == "" {
		config.Property = utility.Underscore(withoutPlugin(name))
	}
	if source.alias == target.alias {
		panic(fmt.Sprintf("orm: the `%s` association on `%s` cannot target the same table.", withoutPlugin(name), source.alias))
	}
	foreignKeys := slices.Clone(config.ForeignKeys)
	if len(foreignKeys) == 0 {
		if config.ForeignKey != "" {
			foreignKeys = []string{config.ForeignKey}
		} else {
			// The table name without a database or schema prefix, as
			// _modelKey's pluginSplit drops it.
			table := source.table
			if _, after, ok := strings.Cut(table, "."); ok {
				table = after
			}
			foreignKeys = []string{utility.Underscore(utility.Singularize(table)) + "_id"}
		}
	}
	config.ForeignKey = foreignKeys[0]
	config.ForeignKeys = slices.Clone(foreignKeys)

	bindingKeys := slices.Clone(config.BindingKeys)
	if len(bindingKeys) == 0 {
		if config.BindingKey != "" {
			bindingKeys = []string{config.BindingKey}
		} else {
			bindingKeys = slices.Clone(source.primaryKey)
		}
	}
	config.BindingKey = bindingKeys[0]
	config.BindingKeys = slices.Clone(bindingKeys)
	if len(foreignKeys) != len(bindingKeys) {
		panic(fmt.Sprintf("orm: Cannot match provided foreignKey for `%s`, got `(%s)` but expected foreign key for `(%s)`",
			withoutPlugin(name), strings.Join(foreignKeys, ", "), strings.Join(bindingKeys, ", ")))
	}
	checkFields(source, bindingKeys, func(c string) string {
		return fmt.Sprintf("orm: the belongsToMany association %s of %s binds to %q, which %s does not have", name, source.alias, c, source.alias)
	})

	targetForeignKeys := slices.Clone(config.TargetForeignKeys)
	if len(targetForeignKeys) == 0 {
		if config.TargetForeignKey != "" {
			targetForeignKeys = []string{config.TargetForeignKey}
		} else {
			targetForeignKeys = []string{utility.Underscore(utility.Singularize(target.alias)) + "_id"}
		}
	}
	config.TargetForeignKey = targetForeignKeys[0]
	config.TargetForeignKeys = slices.Clone(targetForeignKeys)
	if config.Finder == "" {
		config.Finder = "all"
	}
	config.Strategy = manyStrategy("belongsToMany", name, config.Strategy)
	switch config.SaveStrategy {
	case "":
		config.SaveStrategy = SaveReplace
	case SaveReplace, SaveAppend:
	default:
		panic(fmt.Sprintf("orm: invalid save strategy `%s`", config.SaveStrategy))
	}
	if config.JunctionProperty == "" {
		config.JunctionProperty = "_joinData"
	}
	if config.CascadeCallbacks && config.Through == nil {
		panic(fmt.Sprintf("orm: the belongsToMany association %s of %s has CascadeCallbacks without Through", name, source.alias))
	}
	alias := ""
	if config.Through != nil {
		if config.JoinTable != "" && config.JoinTable != config.Through.TableName() {
			panic(fmt.Sprintf("orm: the belongsToMany association %s of %s has JoinTable %s and Through %s", name, source.alias, config.JoinTable, config.Through.TableName()))
		}
		config.JoinTable = config.Through.TableName()
		alias = config.Through.Alias()
	}
	if config.JoinTable == "" {
		names := []string{utility.Underscore(source.table), utility.Underscore(target.table)}
		slices.Sort(names)
		config.JoinTable = names[0] + "_" + names[1]
	}
	a := &BelongsToMany[S, T]{
		name:              withoutPlugin(name),
		source:            source,
		target:            target,
		property:          propertyOf[S](config.Property, reflect.TypeFor[[]T]()),
		config:            config,
		foreignKeys:       foreignKeys,
		targetForeignKeys: targetForeignKeys,
		bindingKeys:       bindingKeys,
		junction:          config.JoinTable,
		alias:             alias,
		through:           config.Through,
		joinData:          junctionField[T](config.JunctionProperty, config.Through, name),
	}
	if a.alias == "" {
		a.alias = utility.Camelize(config.JoinTable, "_")
	}
	a.targetConditions, a.junctionConditions = splitConditions(config.Conditions, a.name, a.alias)
	a.checkJunctionAssociation()
	if tk := a.targetKeys(); len(a.targetForeignKeys) != len(tk) {
		panic(fmt.Sprintf("orm: Cannot match provided targetForeignKey for `%s`, got `(%s)` but expected foreign key for `(%s)`",
			a.name, strings.Join(a.targetForeignKeys, ", "), strings.Join(tk, ", ")))
	}
	source.addAssociation(a)
	return a
}

// Name returns the association's name ("Tags").
func (a *BelongsToMany[S, T]) Name() string { return a.name }

// Property returns the name of the entity field that holds the associated
// entities ("tags").
func (a *BelongsToMany[S, T]) Property() string { return a.config.Property }

// JunctionTable returns the junction table's name ("articles_tags").
func (a *BelongsToMany[S, T]) JunctionTable() string { return a.junction }

// JunctionAlias returns the junction table's alias in queries: Through's
// alias, else the table name camelized ("ArticlesTags").
func (a *BelongsToMany[S, T]) JunctionAlias() string { return a.alias }

// JunctionProperty returns the name of the target's property holding its
// junction row ("_joinData"), BelongsToMany::getJunctionProperty.
func (a *BelongsToMany[S, T]) JunctionProperty() string { return a.config.JunctionProperty }

// CascadeCallbacks reports whether deleting a source deletes its junction
// rows one by one through the junction table, Association::
// getCascadeCallbacks.
func (a *BelongsToMany[S, T]) CascadeCallbacks() bool { return a.config.CascadeCallbacks }

// Target returns the associated table.
func (a *BelongsToMany[S, T]) Target() *Table[T] { return a.target }

// Source returns the table the association was added to.
func (a *BelongsToMany[S, T]) Source() *Table[S] { return a.source }

// Config returns the association's configuration with its defaults
// filled in, what CakePHP's getters (getForeignKey, getConditions,
// getFinder, ...) read. An association does not change once added, so
// there are no setters: the configuration is given to AddBelongsToMany.
func (a *BelongsToMany[S, T]) Config() BelongsToManyConfig { return a.config }

// Strategy returns how Contain reads the targets, StrategySelect or
// StrategySubquery.
func (a *BelongsToMany[S, T]) Strategy() Strategy { return a.config.Strategy }

// junctionBelongsTo returns Through's association named like the target
// when it is a belongsTo, the one BelongsToMany::junction() would generate
// (nil without Through or without one).
func (a *BelongsToMany[S, T]) junctionBelongsTo() Association {
	if a.through == nil {
		return nil
	}
	assoc, err := a.through.GetAssociation(a.target.alias)
	if err != nil || assoc.Type() != ManyToOne {
		return nil
	}
	return assoc
}

// targetKeys returns the target's columns that the junction's
// TargetForeignKeys hold: the binding key of the junction's belongsTo
// association named like the target (testCustomTargetBindingKey*), else
// the target's primary key. It validates any association on Through
// named like the target on each use, as CakePHP's junction() does.
func (a *BelongsToMany[S, T]) targetKeys() []string {
	a.checkJunctionAssociation()
	if assoc := a.junctionBelongsTo(); assoc != nil {
		if key := assoc.BindingKey(); len(key) > 0 {
			return key
		}
	}
	return a.target.primaryKey
}

// checkJunctionAssociation panics when Through already has an association
// named like the target that is not a belongsTo of the target on
// TargetForeignKeys, BelongsToMany::_generateJunctionAssociations'
// "incompatible" error: the junction could not be joined to the target by
// it.
func (a *BelongsToMany[S, T]) checkJunctionAssociation() {
	if a.through == nil {
		return
	}
	assoc, err := a.through.GetAssociation(a.target.alias)
	if err != nil {
		return
	}
	if assoc.Type() != ManyToOne || !slices.Equal(assoc.ForeignKey(), a.targetForeignKeys) ||
		assoc.TargetTable() != AnyTable(a.target) || len(assoc.BindingKey()) != len(a.targetForeignKeys) {
		panic(fmt.Sprintf("orm: the existing `%s` association on `%s` is incompatible with the `%s` association on `%s`",
			a.target.alias, a.through.Alias(), a.name, a.source.alias))
	}
}

// slot returns the property field of the source entity src points to.
func (a *BelongsToMany[S, T]) slot(src any) *[]T {
	return reflect.ValueOf(src).Elem().FieldByIndex(a.property.index).Addr().Interface().(*[]T)
}

// eagerLoad selects the target rows linked to the sources through the
// junction table in one query (by the keys, or joined to the source query
// with the subquery strategy), loads the nested paths into them, and puts
// each source's into its property; a source without links gets an empty
// list. A target with a junction property gets its junction row in it,
// a clean junction entity read from the junction columns selected beside
// the target's (SelectWithPivotLoader).
func (a *BelongsToMany[S, T]) eagerLoad(ctx context.Context, sources []any, load containLoad) error {
	var keys []any
	seen := map[string]bool{}
	for _, src := range sources {
		setMany(src, a.config.Property, a.anySlot, nil, false, nil)
		values, k, ok := keyTuple(src, a.bindingKeys)
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, filterValue(values))
	}
	if len(keys) == 0 {
		return nil
	}
	tks := a.targetKeys()
	targetSchema, err := a.target.Schema(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	if len(targetSchema.PrimaryKey()) == 0 {
		return fmt.Errorf("orm: the `%s` table does not define a primary key", a.target.table)
	}
	for _, tk := range tks {
		if !targetSchema.HasColumn(tk) {
			return fmt.Errorf("orm: the `%s` table does not have key column `%s`", a.target.table, tk)
		}
	}
	rows := eagerRows(sources)
	junctionColumns, err := a.eagerJunctionColumns(rows)
	if err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	filters, err := load.eagerFilters(ctx, a, a.source.alias, a.target.alias, a.bindingKeys,
		qualify(a.foreignKeys, func(c string) string { return a.alias + "." + c }), keys)
	if err != nil {
		return err
	}
	find := a.assocFind()
	find.sort = a.config.Sort
	keyTypes, types, err := a.junctionKeyTypes(ctx, a.alias+".")
	if err != nil {
		return err
	}
	keyOn := a.junctionKeyOnWith(tks)
	var on any = keyOn
	var formatJunction func([]any, AnyQuery) error
	if a.through != nil {
		// The junction table's Model.beforeFind adds to the join's
		// conditions and formats the junction entities.
		if on, formatJunction, err = a.through.junctionJoin(ctx, a.alias, keyOn); err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
	}
	fkCount := len(a.foreignKeys)
	// links queues, per target key, the source key tuples of the rows read in
	// SQL order, for targets without a junction property.
	links := map[string][][]any{}
	// sourceKey reads the junction's foreign keys selected first among
	// the extras with the junction's types, so that a binary UUID read as
	// its bytes compares with the source's text key.
	sourceKey := func(extras [][]any) error {
		for _, e := range extras {
			for j, fk := range a.foreignKeys {
				v, err := rowValue(types, fk, e[j])
				if err != nil {
					return err
				}
				e[j] = v
			}
		}
		return nil
	}
	var targets []any
	var extras [][]any
	for _, filter := range filters {
		q, err := eagerQuery(a.target, a.name, load, find, eagerFilter{}, nil)
		if err != nil {
			return err
		}
		f := filter
		q.build = func(sq *database.SelectQuery) {
			sq.TypeMap().AddDefaults(keyTypes)
			for _, fk := range a.foreignKeys {
				sq.SelectAs(a.alias+"__"+fk, a.alias+"."+fk)
			}
			for _, c := range junctionColumns {
				sq.SelectAs(a.junctionPrefix()+c, a.alias+"."+c)
			}
			sq.Join(database.JoinInner, a.junction, a.alias, on)
			// The junction is joined first: the filter's join refers to it.
			f.applyTo(sq)
		}
		q.extra = fkCount + len(junctionColumns)
		if !rows {
			q.hydrate = func(ctx context.Context, sources []any, partExtras [][]any) error {
				if err := sourceKey(partExtras); err != nil {
					return err
				}
				if a.joinData == nil {
					for i, t := range sources {
						_, tk, _ := keyTuple(t, tks)
						links[tk] = append(links[tk], slices.Clone(partExtras[i][:fkCount]))
					}
					return nil
				}
				if err := a.setJoinData(ctx, sources, partExtras, junctionColumns, false); err != nil {
					return err
				}
				if formatJunction == nil {
					return nil
				}
				js := make([]any, len(sources))
				for i, t := range sources {
					js[i] = reflect.ValueOf(t).Elem().FieldByIndex(a.joinData.index).Interface()
				}
				return formatJunction(js, q.Any())
			}
		}
		partTargets, partExtras, err := eagerTargets(ctx, q, rows)
		if err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
		if q.hasRes {
			// A Model.beforeFind listener answered with rows of its own
			// (Query.SetResult): they carry no link to a source.
			continue
		}
		if rows {
			if err := sourceKey(partExtras); err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
			if err := a.setJoinData(ctx, partTargets, partExtras, junctionColumns, q.castDisabled); err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
		}
		targets = append(targets, partTargets...)
		extras = append(extras, partExtras...)
	}
	bySource, err := a.groupTargets(targets, extras, links, tks)
	if err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	used := map[string]bool{}
	for _, src := range sources {
		_, k, ok := keyTuple(src, a.bindingKeys)
		if linked, found := bySource[k]; found && ok {
			setMany(src, a.config.Property, a.anySlot, linked, used[k], a.cloneTargets)
			used[k] = true
		}
	}
	return nil
}

// groupTargets groups the targets eagerLoad read by the key of the source
// each is linked to, as SelectWithPivotLoader::_buildResultMap groups the
// formatted results by their junction property, so that a formatter that
// reorders or removes targets leaves every source its own. Rows (AllRows
// runs no formatter) pair with extras by position; an entity with a
// junction property is grouped by the junction's foreign key; one without
// takes the next source key read for its primary key. A target with
// neither (a formatter made it) is an error, as in CakePHP.
func (a *BelongsToMany[S, T]) groupTargets(targets []any, extras [][]any, links map[string][][]any, tks []string) (map[string][]any, error) {
	bySource := map[string][]any{}
	fkCount := len(a.foreignKeys)
	for i, t := range targets {
		var k string
		switch {
		case isRow(t):
			k = tupleKey(extras[i][:fkCount])
		case a.joinData != nil:
			j := reflect.ValueOf(t).Elem().FieldByIndex(a.joinData.index)
			if j.IsNil() {
				return nil, fmt.Errorf("`%s` is missing from the belongsToMany results; results cannot be created", a.config.JunctionProperty)
			}
			_, k, _ = keyTuple(j.Interface(), a.foreignKeys)
		default:
			_, tk, _ := keyTuple(t, tks)
			queue := links[tk]
			if len(queue) == 0 {
				return nil, fmt.Errorf("a %s target has no junction row; results cannot be created", a.name)
			}
			k = tupleKey(queue[0])
			links[tk] = queue[1:]
		}
		bySource[k] = append(bySource[k], t)
	}
	return bySource, nil
}

// isRow reports whether t, an element of eagerTargets, is a row.
func isRow(t any) bool {
	_, ok := t.(map[string]any)
	return ok
}

// eagerJunctionColumns returns the junction columns eagerLoad reads
// beside each target: for entities those of the junction entity when the
// target has a junction property (none otherwise); for rows, which always
// get the junction row, those of the junction table, or the deduplicated
// key columns when the association has none.
func (a *BelongsToMany[S, T]) eagerJunctionColumns(rows bool) ([]string, error) {
	switch {
	case rows && a.through == nil:
		return uniqueColumns(a.foreignKeys, a.targetForeignKeys), nil
	case rows || a.joinData != nil:
		return a.through.junctionColumns()
	}
	return nil, nil
}

// uniqueColumns returns a followed by the elements of b not already in a.
func uniqueColumns(a, b []string) []string {
	out := slices.Clone(a)
	for _, c := range b {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// anySlot is slot for setMany.
func (a *BelongsToMany[S, T]) anySlot(src any) *[]T { return a.slot(src) }

// marshalProperty sets the property from request data,
// Marshaller::_marshalAssociation, _belongsToMany and _mergeBelongsToMany.
// An object with "_ids" loads the targets with those keys (loadByIDs;
// "_ids" holding anything but a list or an object, PHP's is_array, loads
// none), and with OnlyIDs data without "_ids" loads none. Otherwise a list,
// or an object read as a PHP array (phpArray), holds rows: into an empty
// property they are marshalled by marshalRows, into a filled one merged by
// key as PatchEntities does (Marshaller::mergeMany); then each row's
// junction data is marshalled into its target (marshalJoinData, merging
// only into a filled property). Rows that are not objects are
// skipped, and a value that is neither a list nor an object makes the
// property nil. A property set from rows that are objects is always dirty,
// as Entity::set treats any array as a change and the targets in it may
// have been patched; otherwise, as Marshaller::merge skips values equal to
// the original, a stored entity's property is dirty only when it changes.
func (a *BelongsToMany[S, T]) marshalProperty(ctx context.Context, source any, value any, isNew bool, opts *marshalOptions) (bool, error) {
	slot := a.slot(source)
	var next []T
	rows, isArray := phpArray(value)
	object, _ := value.(map[string]any)
	ids, hasIDs := object["_ids"]
	switch {
	case hasIDs:
		loaded, err := loadByIDs(ctx, a.target, a.name, ids)
		if err != nil {
			return false, err
		}
		next = loaded
	case isArray && !opts.onlyIDs && slices.ContainsFunc(rows, isObject):
		// The targets' own 'associated' may name the junction property,
		// which is not one of their associations (_belongsToMany's
		// junctionProperty option).
		rowOpts := *opts
		rowOpts.junctionProperty = a.config.JunctionProperty
		var entities []*T
		var data []map[string]any
		var err error
		// Only a filled property merges (_mergeBelongsToMany); an empty
		// one is marshalled as NewEntity does, junction data included
		// (_mergeAssociation hands an empty original to _belongsToMany).
		filled := len(*slot) > 0
		if !filled {
			entities, data, err = a.marshalRows(ctx, rows, &rowOpts)
		} else {
			original := make([]*T, len(*slot))
			for i := range *slot {
				original[i] = &(*slot)[i]
			}
			entities, data, err = a.target.mergeMany(ctx, original, rows, &rowOpts)
		}
		if err == nil {
			err = a.marshalJoinData(ctx, entities, data, opts, !isNew && filled)
		}
		if err != nil {
			return false, err
		}
		next = make([]T, len(entities))
		for i, e := range entities {
			next[i] = *e
			cloneEntityState(&next[i])
		}
		*slot = next
		return true, nil
	case isArray:
		next = []T{}
	}
	if !isNew && reflect.DeepEqual(*slot, next) {
		return false, nil
	}
	*slot = next
	return true, nil
}

// isObject reports whether a row of request data is an object.
func isObject(row any) bool {
	_, ok := row.(map[string]any)
	return ok
}

// marshalRows builds the targets of rows of request data,
// Marshaller::_belongsToMany: a row without the target's primary key is a
// new entity; the rows with one are read with one query and each patched
// into its stored entity, so that a form can link existing targets and
// change them at once. A key no stored row has is dropped, unless ForceNew
// is given, when the row becomes a new entity with that key. Rows that are
// not objects are skipped. The result is in the order of the rows (PHP
// keys its array by the row's position). Two rows with the same key are
// both patched into one stored entity, which then appears twice. A key
// that does not convert to the key field's type is an *IDConversionError,
// as loadByIDs gives. The rows the targets were marshalled from are
// returned beside them.
func (a *BelongsToMany[S, T]) marshalRows(ctx context.Context, rows []any, opts *marshalOptions) ([]*T, []map[string]any, error) {
	target := a.target
	keys, err := newRequestKeys(target)
	if err != nil {
		return nil, nil, err
	}
	records := make([]*T, len(rows))
	keyed := map[int]string{} // row position -> converted key, for rows with one
	for i, row := range rows {
		data, ok := row.(map[string]any)
		if !ok {
			continue
		}
		raws, hasKey := target.rowKeyValues(data)
		if !hasKey {
			e := new(T)
			if err := target.patch(ctx, e, data, true, opts); err != nil {
				return nil, nil, err
			}
			records[i] = e
			continue
		}
		k, err := keys.addTuple(raws)
		if err != nil {
			return nil, nil, err
		}
		keyed[i] = k
	}
	existing := map[string]*T{}
	if query := keys.query(nil); len(query) > 0 {
		cols := qualify(target.primaryKey, target.AliasField)
		for _, chunk := range chunkKeys(query, len(cols)) {
			where, err := keysCondition(cols, chunk)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", a.name, err)
			}
			found, err := target.Find().Where(where).All(ctx)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", a.name, err)
			}
			for i := range found {
				existing[target.entityKey(&found[i])] = &found[i]
			}
		}
	}
	for i, row := range rows {
		k, ok := keyed[i]
		if !ok {
			continue
		}
		data := row.(map[string]any)
		e, stored := existing[k]
		if !stored {
			if !opts.forceNew {
				continue
			}
			e = new(T)
		}
		if err := target.patch(ctx, e, data, !stored, opts); err != nil {
			return nil, nil, err
		}
		records[i] = e
	}
	var out []*T
	var from []map[string]any
	for i, e := range records {
		if e != nil {
			out = append(out, e)
			from = append(from, rows[i].(map[string]any))
		}
	}
	return out, from, nil
}

// loadByIDs returns the entities of target (the target of the association
// name) whose primary key is one of ids,
// Marshaller::_loadAssociatedByIds, in the order the database returns
// them. ids may be a list or an object, whose keys are ignored (a PHP
// array either way); anything else gives an empty list. For a composite
// primary key each element must be a list of as many values (scalars or
// wrong-length lists are skipped). An id that does not convert to its key
// field's type gives an *IDConversionError and loads nothing (CakePHP's
// type throws while binding it); a zero key, which no stored row has, is
// left out; an id given twice is asked for once, so that a long list of
// copies cannot exceed the database's limit on bound values.
func loadByIDs[T any](ctx context.Context, target *Table[T], name string, ids any) ([]T, error) {
	var values []any
	switch list := reflect.ValueOf(ids); list.Kind() {
	case reflect.Slice, reflect.Array:
		for i := range list.Len() {
			values = append(values, list.Index(i).Interface())
		}
	case reflect.Map:
		for _, v := range list.Seq2() {
			values = append(values, v.Interface())
		}
	default:
		return []T{}, nil
	}
	keys, err := newRequestKeys(target)
	if err != nil {
		return nil, err
	}
	pkLen := len(target.primaryKey)
	for _, v := range values {
		if pkLen == 1 {
			if _, err := keys.add(v); err != nil {
				return nil, err
			}
			continue
		}
		rv := reflect.ValueOf(v)
		if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) || rv.Len() != pkLen {
			continue
		}
		tuple := make([]any, pkLen)
		for i := range pkLen {
			tuple[i] = rv.Index(i).Interface()
		}
		if _, err := keys.addTuple(tuple); err != nil {
			return nil, err
		}
	}
	query := keys.query(nil)
	if len(query) == 0 {
		return []T{}, nil
	}
	cols := qualify(target.primaryKey, target.AliasField)
	found := make([]T, 0, len(query))
	for _, chunk := range chunkKeys(query, len(cols)) {
		where, err := keysCondition(cols, chunk)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		part, err := target.Find().Where(where).All(ctx)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		found = append(found, part...)
	}
	return found, nil
}

// keyFieldTypes returns the types of the entity fields holding target's
// primary key columns, which request data's keys are converted to.
func keyFieldTypes[T any](target *Table[T]) ([]reflect.Type, error) {
	fields, err := entityFields[T]()
	if err != nil {
		return nil, err
	}
	et := reflect.TypeFor[T]()
	out := make([]reflect.Type, len(target.primaryKey))
	for i, pk := range target.primaryKey {
		found := false
		for _, f := range fields {
			if f.column == pk {
				out[i] = et.FieldByIndex(f.index).Type
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("orm: %s has no field for its primary key %q", target.alias, pk)
		}
	}
	return out, nil
}

// saveAssociated saves the entities in the source's property and links
// them to it, BelongsToMany::saveAssociated: with SaveReplace the links of
// entities no longer in the property are deleted (replaceLinks and
// _diffLinks). Every target is saved (Save does nothing for a clean stored
// one) except, with SaveReplace, one already linked that holds no junction
// entity when its type has a junction property (_diffLinks drops it from
// the inserts); a type with none cannot hold the _joinData every contained
// PHP target carries, so its linked targets are saved. With a junction table (Through) each link is written by saveLink,
// through the junction table's Save; a target already linked keeps its
// link when it holds no junction entity, or one whose keys are the link's
// (its row is then saved, which writes what changed in it); a linked
// target holding a junction entity with other keys (one marshalled from a
// request) has its link replaced by that entity. Without Through a missing
// link is a plain INSERT. A link that cannot be saved fails the source's
// save. A new source with no associated entities saves nothing.
//
// The targets are saved with o less an entry naming the junction
// property; the junction rows with that entry's associations, none
// without one (_saveTarget's $joinAssociations), and o's values and
// CheckRules, as _saveLinks passes $options to the junction's save.
func (a *BelongsToMany[S, T]) saveAssociated(ctx context.Context, source any, o *saveOptions) (bool, error) {
	sourceIsNew := o.sourceIsNew || a.source.IsNew(source.(*S))
	if len(*a.slot(source)) == 0 && sourceIsNew {
		return true, nil
	}
	return a.saveLinks(ctx, source, o, a.config.SaveStrategy == SaveReplace)
}

// sourceKeyValues reads the source entity's binding key values, returning
// ok=false if any key column is missing/nil or if a new source has all
// zero key columns.
func (a *BelongsToMany[S, T]) sourceKeyValues(source any) ([]any, bool) {
	vals := make([]any, len(a.bindingKeys))
	allZero := true
	for i, c := range a.bindingKeys {
		v, ok := ColumnValue(source, c)
		if !ok || v == nil {
			return nil, false
		}
		if !isZero(v) {
			allZero = false
		}
		vals[i] = v
	}
	if allZero && (len(a.bindingKeys) == 1 || a.source.IsNew(source.(*S))) {
		return nil, false
	}
	return vals, true
}

// junctionRowMap builds the deduplicated column list and values map for
// inserting a link between srcVals and tgtVals.
func (a *BelongsToMany[S, T]) junctionRowMap(srcVals, tgtVals []any) ([]any, map[string]any) {
	cols := uniqueColumns(a.foreignKeys, a.targetForeignKeys)
	names := make([]any, len(cols))
	for i, c := range cols {
		names[i] = c
	}
	row := make(map[string]any, len(cols))
	for i, c := range a.foreignKeys {
		row[c] = srcVals[i]
	}
	for i, c := range a.targetForeignKeys {
		row[c] = tgtVals[i]
	}
	return names, row
}

// saveLinks is saveAssociated past its new-source check, and ReplaceLinks'
// body: replace deletes the links of the targets no longer in the
// property (_diffLinks), through the junction table's Delete with Through
// (one by one, its rules and events run; false from one returns false),
// else with one DELETE.
func (a *BelongsToMany[S, T]) saveLinks(ctx context.Context, source any, o *saveOptions, replace bool) (bool, error) {
	targets := a.slot(source)
	o, joint := o.without(a.config.JunctionProperty)
	junctionOptions := &saveOptions{hasAssociated: true, values: o.values, nested: o.nested, checkRules: o.checkRules, atomic: o.atomic, keepDirty: o.keepDirty}
	if joint != nil && joint.hasAssociated {
		junctionOptions.associated = joint.associated
	}
	key, ok := a.sourceKeyValues(source)
	if !ok {
		return false, ErrNoSourceKey
	}
	conn, err := a.junctionConnection()
	if err != nil {
		return false, err
	}
	sourceIsNew := o.sourceIsNew || a.source.IsNew(source.(*S))
	var existing map[string][]any
	if sourceIsNew {
		existing = map[string][]any{}
	} else {
		existing, err = a.links(ctx, key)
		if err != nil {
			return false, err
		}
	}
	tks := a.targetKeys()
	keep := map[string]bool{}
	for i := range *targets {
		e := &(*targets)[i]
		if a.target.IsNew(e) {
			continue
		}
		tkVals := columnValues(e, tks)
		tkKey := tupleKey(tkVals)
		if j := a.joint(e); j != nil {
			// _collectJointEntities: a target holding a junction entity
			// keeps the link that entity's keys name.
			if !a.jointLinks(j, key, tkVals) {
				continue
			}
		}
		if _, linked := existing[tkKey]; linked {
			keep[tkKey] = true
		}
	}
	if replace {
		var deletes [][]any
		for k, v := range existing {
			if !keep[k] {
				deletes = append(deletes, v)
			}
		}
		if ok, err := a.deleteLinks(ctx, conn, key, deletes, o.eventOptions()); err != nil || !ok {
			return false, err
		}
		for _, v := range deletes {
			delete(existing, tupleKey(v))
		}
	}
	for i := range *targets {
		e := &(*targets)[i]
		if replace && a.joinData != nil && !a.target.IsNew(e) && a.joint(e) == nil {
			// _diffLinks drops a target already linked that holds no
			// junction entity from the inserts: it is not saved. A target
			// type without a junction property is saved: it cannot hold
			// the _joinData every contained PHP target carries.
			tkKey := tupleKey(columnValues(e, tks))
			if keep[tkKey] {
				continue
			}
		}
		saved, err := a.target.save(ctx, e, o)
		if err != nil || !saved {
			return false, err
		}
		tkVals := columnValues(e, tks)
		tkKey := tupleKey(tkVals)
		_, linked := existing[tkKey]
		switch {
		case a.through != nil:
			if linked && a.joint(e) == nil {
				continue
			}
			// A link that cannot be saved stops only an atomic save
			// (_saveLinks); a non-atomic one goes on with the next.
			ok, err := a.saveLink(ctx, e, key, tkVals, junctionOptions)
			if err != nil {
				return false, err
			}
			if !ok && o.isAtomic() {
				return false, nil
			}
		case linked:
			continue
		default:
			names, types, err := a.junctionKeyTypes(ctx, "")
			if err != nil {
				return false, err
			}
			cols, row := a.junctionRowMap(key, tkVals)
			_, err = conn.InsertQuery(a.junction).SetTypeBuilder(types.buildType).SetDefaultTypes(names).
				Insert(cols...).Values(row).Execute(ctx)
			if err != nil {
				return false, fmt.Errorf("%s: %w", a.name, err)
			}
		}
		existing[tkKey] = tkVals
	}
	if d, ok := source.(DirtyTracker); ok {
		d.SetDirty(a.config.Property, false)
	}
	return true, nil
}

// deleteLinks deletes the links between the source key and the target
// keys tks: with Through each junction row is read through the junction
// table's Find and deleted through its Delete, as _diffLinks deletes the
// junction entities, so its events see whole entities; false from one
// returns false. Without Through one DELETE removes them.
func (a *BelongsToMany[S, T]) deleteLinks(ctx context.Context, conn *database.Connection, key []any, tks [][]any, o Options) (bool, error) {
	if len(tks) == 0 {
		return true, nil
	}
	filterTks := make([]any, len(tks))
	for i, tk := range tks {
		filterTks[i] = filterValue(tk)
	}
	if a.through == nil {
		names, types, err := a.junctionKeyTypes(ctx, "")
		if err != nil {
			return false, err
		}
		inCond, err := keysCondition(a.targetForeignKeys, filterTks)
		if err != nil {
			return false, fmt.Errorf("%s: %w", a.name, err)
		}
		_, err = conn.DeleteQuery(a.junction).SetTypeBuilder(types.buildType).SetDefaultTypes(names).
			Where(keyEquals(a.foreignKeys, key, unqualified)).
			Where(inCond).Execute(ctx)
		if err != nil {
			return false, fmt.Errorf("%s: %w", a.name, err)
		}
		return true, nil
	}
	alias := a.through.Alias()
	qual := func(c string) string { return alias + "." + c }
	inCond, err := keysCondition(qualify(a.targetForeignKeys, qual), filterTks)
	if err != nil {
		return false, fmt.Errorf("%s: %w", a.name, err)
	}
	joints, err := a.through.findJunctions(ctx, keyEquals(a.foreignKeys, key, qual), inCond)
	if err != nil {
		return false, fmt.Errorf("%s: %w", a.name, err)
	}
	for _, j := range joints {
		ok, err := a.through.deleteJunction(ctx, j, o)
		if err != nil {
			return false, fmt.Errorf("%s: %w", a.name, err)
		}
		// A non-atomic replace goes on with the next link.
		if !ok && o.atomicOf() {
			return false, nil
		}
	}
	return true, nil
}

// cascadeDelete deletes the source's rows in the junction table,
// BelongsToMany::cascadeDelete, unless KeepJunctionRows is set: with
// CascadeCallbacks each row Through finds is deleted by Through's Delete,
// a refused one aborting the source's delete; otherwise one DELETE
// removes them.
func (a *BelongsToMany[S, T]) cascadeDelete(ctx context.Context, source any, o Options) error {
	if a.config.KeepJunctionRows {
		return nil
	}
	key, ok := a.sourceKeyValues(source)
	if !ok {
		return nil
	}
	if a.config.CascadeCallbacks {
		qual := func(c string) string { return a.alias + "." + c }
		joints, err := a.through.findJunctions(ctx, keyEquals(a.foreignKeys, key, qual))
		if err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
		for _, j := range joints {
			deleted, err := a.through.deleteJunction(ctx, j, o)
			if err != nil {
				return fmt.Errorf("%s: %w", a.name, err)
			}
			if !deleted {
				return errDeleteAborted
			}
		}
		return nil
	}
	conn, err := a.junctionConnection()
	if err != nil {
		return err
	}
	names, types, err := a.junctionKeyTypes(ctx, "")
	if err != nil {
		return err
	}
	if _, err := conn.DeleteQuery(a.junction).SetTypeBuilder(types.buildType).SetDefaultTypes(names).
		Where(keyEquals(a.foreignKeys, key, unqualified)).Execute(ctx); err != nil {
		return fmt.Errorf("%s: %w", a.name, err)
	}
	return nil
}

// attachJoin joins the junction table (ON junctionOn), then the target
// table on the junction's target key, BelongsToMany::attachTo; the junction's columns
// (Through's entity columns, or the deduplicated key columns without it) are read into
// _matchingData when the target's are. A negated join joins
// nothing: it keeps the source rows whose key is not among the junction
// keys of the targets the builder's conditions find, or is NULL
// (_appendNotMatching).
func (a *BelongsToMany[S, T]) attachJoin(ctx context.Context, q *database.SelectQuery, sourceAlias string, n *joinNode, path string, st *joinState) error {
	dummy, err := joinDummy(ctx, a.target, a.Name(), n, a.assocFind(), false)
	if err != nil {
		return err
	}
	tks := a.targetKeys()
	if n.negate {
		sub, _, _, err := dummy.selectQuery(ctx)
		if err != nil {
			return err
		}
		on, err := a.junctionOn(ctx, keyPairs(a.alias, a.targetForeignKeys, a.target.alias, tks))
		if err != nil {
			return err
		}
		sub.Reset(database.ClauseSelect)
		for _, fk := range a.foreignKeys {
			sub.Select(database.NewIdentifierExpression(a.alias + "." + fk))
		}
		sub.Join(database.JoinInner, a.junction, a.alias, on)
		if len(a.bindingKeys) == 1 {
			sourceKey := database.NewIdentifierExpression(sourceAlias + "." + a.bindingKeys[0])
			q.Where(database.NewQueryExpression(nil, q.TypeMap(), "AND").NotInOrNull(sourceKey, sub))
		} else {
			idents := database.NewQueryExpression(nil, q.TypeMap(), ",")
			nulls := database.NewQueryExpression(nil, q.TypeMap(), "AND")
			for _, bk := range a.bindingKeys {
				idents.Add(database.NewIdentifierExpression(sourceAlias+"."+bk), nil)
				nulls.IsNull(sourceAlias + "." + bk)
			}
			orExp := database.NewQueryExpression(nil, q.TypeMap(), "OR")
			orExp.NotIn(idents, sub).Add(nulls, nil)
			q.Where(orExp)
		}
		return nil
	}
	on, err := a.junctionOn(ctx, keyPairs(a.alias, a.foreignKeys, sourceAlias, a.bindingKeys))
	if err != nil {
		return err
	}
	q.Join(n.kind, a.junction, a.alias, on)
	junction := &matchingAlias{name: a.alias, columns: uniqueColumns(a.foreignKeys, a.targetForeignKeys)}
	if a.through != nil {
		if junction, err = a.through.matchingTarget(ctx, a.alias); err != nil {
			return err
		}
	}
	st.appendFields(junction, n, nil, false)
	return joinTarget(ctx, q, a.target, a.Name(), path, n, dummy, keyPairs(a.Name(), tks, a.alias, a.targetForeignKeys), st)
}

// junctionOn is the ON clause of the junction joined by attachJoin: key
// and the association's junction conditions without a junction table;
// with one (Through), the WHERE of its dummy query, which its
// Model.beforeFind may add to, followed by those, as
// BelongsToMany::attachTo attaches the junction association. A negated
// join's subquery gets the same clause, so that NotMatching keeps exactly
// the sources Matching drops (CakePHP's _appendJunctionJoin joins the bare
// junction there; specs/orm-contain.md). The junction's formatters do not
// run on the junction rows read into _matchingData: CakePHP's attachTo of
// the junction association gives them no property path to reach them.
func (a *BelongsToMany[S, T]) junctionOn(ctx context.Context, key map[string]any) (any, error) {
	maps.Copy(key, a.junctionConditions)
	if a.through == nil {
		return key, nil
	}
	on, _, err := a.through.junctionJoin(ctx, a.alias, key)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	return on, nil
}

// savesBefore is false: the links need the source's key, so the targets
// are saved after the source.
func (a *BelongsToMany[S, T]) savesBefore() bool { return false }

// targetExists reports whether a target row has values in the binding
// key, which for a belongsToMany is the source's primary key column, as
// CakePHP's ExistsIn reads Association::getBindingKey.
func (a *BelongsToMany[S, T]) targetExists(ctx context.Context, columns []string, values []any) (bool, error) {
	return existsByKey(ctx, a.target, a.assocFind(), columns, values)
}

// cloneProperty implements association.
func (a *BelongsToMany[S, T]) cloneProperty(source any) { a.cloneTargets(a.slot(source)) }
