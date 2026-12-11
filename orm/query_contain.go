package orm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// ErrNoForeignKey is returned when a hasMany is contained with
// ContainOptions.NoForeignKey: its targets are read by a query of their
// own and matched to their sources by the foreign key, so the key cannot
// be left out (SelectLoader::_linkField's DatabaseException).
var ErrNoForeignKey = errors.New("orm: cannot have foreignKey = false for hasMany associations; you must provide a foreignKey column")

// ErrKeyNotSelected is returned when a query contains an association it
// reads by the sources' keys (StrategySelect) but does not select the
// key column the association needs: belongsTo's foreign key, the binding
// key of the others (EagerLoader::loadExternal's InvalidArgumentException).
var ErrKeyNotSelected = errors.New("orm: association key not selected")

// checkKeySelected fails with ErrKeyNotSelected when a, contained by a
// query of the table whose alias is alias, needs a key the query did not
// select to match its targets to the sources. The subquery strategy is
// checked too (PHP's requiresKeys skips it, and its result injector then
// reads an undefined index), and the contains below a joined one
// (load.source.selected nil) are not, as PHP checks only undotted paths.
func checkKeySelected(a association, alias string, load containLoad) error {
	if load.source == nil || load.source.selected == nil {
		return nil
	}
	keys := a.BindingKey()
	if a.Type() == ManyToOne {
		keys = a.ForeignKey()
	}
	if !slices.ContainsFunc(keys, func(key string) bool { return !load.source.selected[alias+"__"+key] }) {
		return nil
	}
	return fmt.Errorf("unable to load `%s` association; ensure foreign key in `%s` is selected: %w", a.Name(), alias, ErrKeyNotSelected)
}

// ContainOptions are the options of one contained association,
// CakePHP's contain options array ('Authors' => ['fields' => ...]).
type ContainOptions struct {
	// Fields are the target's columns to read (unqualified names are the
	// target's); the key that links a target to its source is added when
	// it is missing. Nil reads every column.
	Fields []string
	// NoFields joins a belongsTo or hasOne without reading its columns
	// (other than those Fields or the QueryBuilder select), CakePHP's
	// 'fields' => false: the join can still filter or order the main
	// query, and when nothing of it is read its property is left as it
	// is. A query of its own (the select and subquery strategies) reads
	// its columns as without it.
	NoFields bool
	// Conditions filter the targets read, as Where takes them; for a
	// joined association they are added to the join's ON clause, so that
	// a LEFT join keeps the source with a nil property.
	Conditions any
	// Sort orders the targets read by a query of their own, as OrderBy
	// takes it; a joined association is not sorted (it is one row per
	// source).
	Sort any
	// Strategy overrides the association's own for this contain:
	// StrategySelect reads a belongsTo or hasOne by a query of its own,
	// StrategyJoin joins one configured with StrategySelect, and
	// StrategySubquery reads any association by a query of its own joined
	// to the source query as a subquery. hasMany and belongsToMany are
	// always read by a query of their own (StrategyJoin reads them as
	// StrategySelect). Another value makes the query fail when it runs.
	Strategy Strategy
	// JoinType overrides the association's join type when the contain
	// joins it (database.JoinInner finds only the sources with a target
	// matching Conditions).
	JoinType database.JoinType
	// NoForeignKey joins a belongsTo or hasOne on Conditions (and the
	// QueryBuilder's Where) alone, without the key condition, CakePHP's
	// 'foreignKey' => false. A hasMany contained with it fails with
	// ErrNoForeignKey; the others ignore it.
	NoForeignKey bool
	// Finder is the name of a finder of the target table (Table.AddFinder,
	// or a behavior's) applied to the query that reads the targets, or
	// that a joined association is joined from, CakePHP's 'finder' option;
	// FinderArgs are its arguments. "" applies none.
	Finder     string
	FinderArgs []any
	// QueryBuilder changes the query that reads the targets (or that the
	// join is made from), as ContainWith's builder does; it runs after
	// Fields, Conditions and Sort are applied, and before a join's
	// Conditions.
	QueryBuilder QueryBuilder
}

// merge returns the options of a later contain call of the same
// association over o, EagerLoader::_reformatContain's `$options +
// $existing`: what later sets wins, what it leaves zero is kept (so
// NoForeignKey and NoFields cannot be unset by a later call). Query
// builders are not merged here (containLoad composes them).
func (o ContainOptions) merge(later ContainOptions) ContainOptions {
	if later.Fields != nil {
		o.Fields = later.Fields
	}
	if later.Conditions != nil {
		o.Conditions = later.Conditions
	}
	if later.Sort != nil {
		o.Sort = later.Sort
	}
	if later.Strategy != "" {
		o.Strategy = later.Strategy
	}
	if later.JoinType != "" {
		o.JoinType = later.JoinType
	}
	if later.Finder != "" {
		o.Finder, o.FinderArgs = later.Finder, later.FinderArgs
	}
	o.NoForeignKey = o.NoForeignKey || later.NoForeignKey
	o.NoFields = o.NoFields || later.NoFields
	return o
}

// strategyFor is the strategy a contain with these options loads an
// association with whose own strategy is own: the option's when set;
// another value than join, select or subquery is an error.
func (o ContainOptions) strategyFor(name string, own Strategy) (Strategy, error) {
	switch o.Strategy {
	case "":
		return own, nil
	case StrategyJoin, StrategySelect, StrategySubquery:
		return o.Strategy, nil
	}
	return "", fmt.Errorf("orm: the contain of %s: invalid strategy %q; valid options are (join, select, subquery)", name, o.Strategy)
}

// containCall is one association path a query contains (Contain,
// ContainWith, or a join builder's Contain under the joined path), with
// the builder of its last step. joined marks a path the main query
// joined (attachContain): its targets are in the sources already, and
// only the calls below it are loaded.
type containCall struct {
	path    string
	builder QueryBuilder
	joined  bool
	// options are the call's ContainOptions other than its builder.
	options ContainOptions
}

// containLoad is what loading one association needs, EagerLoadable's
// config and associations: the builder of its target query (the builders
// of every call naming it, composed in call order) and the contain calls
// below it, relative to the target; joined says the main query joined
// the association, so that only nested is left to load.
type containLoad struct {
	builder QueryBuilder
	nested  []containCall
	joined  bool
	// options are the ContainOptions of the calls naming it, merged in
	// call order (ContainOptions.merge).
	options ContainOptions
	// source is the query whose rows are loaded into, for the subquery
	// strategy (nil: none).
	source *containSource
}

// Contain loads the named associations of the entities the query finds
// into their properties, SelectQuery::contain: each association is read
// with one more query after the main one. A dotted path loads the
// associations of the associated entities too ("Products.Categories":
// the products, and each product's categories), and implies its first
// steps. An unknown name at any level makes All return
// ErrUnknownAssociation. Calls add to the associations contained so far;
// ClearContain drops them (CakePHP's $override).
func (q *Query[E]) Contain(associations ...string) *Query[E] {
	q.dirty()
	for _, a := range associations {
		q.contain = append(q.contain, containCall{path: a})
	}
	return q
}

// ContainWith contains the association path as Contain does and has
// builder change the query that reads the last step's target table,
// SelectQuery::contain($association, $builder): its Where conditions
// filter the associated rows, its Select narrows the columns read (the
// key that links a target to its source is added when it is missing), its
// own Contain and ContainWith load the target's associations, and its
// Matching or join calls filter by them:
//
//	authors.Find().ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
//		return q.Where(map[string]any{"Articles.published": "Y"})
//	})
//
// The builder runs on a query of the target table for which
// IsEagerLoaded reports true, and returns it (or another query of that
// table; any other query is ErrQueryBuilder when the query runs). Builders
// given for one association in several calls run in call order.
func (q *Query[E]) ContainWith(association string, builder QueryBuilder) *Query[E] {
	return q.ContainWithOptions(association, ContainOptions{QueryBuilder: builder})
}

// ContainWithOptions contains the association path as Contain does, with
// the options of its last step, SelectQuery::contain([$association =>
// $options]): the columns read, conditions, order, strategy and join type
// for this query alone, and a QueryBuilder as ContainWith's:
//
//	articles.Find().ContainWithOptions("Authors", orm.ContainOptions{
//		JoinType:   database.JoinInner,
//		Conditions: map[string]any{"Authors.active": true},
//	})
//
// Options given for one association in several calls merge: a later
// call's non-zero options replace the earlier ones, and query builders
// run in call order.
func (q *Query[E]) ContainWithOptions(association string, options ContainOptions) *Query[E] {
	q.dirty()
	builder := options.QueryBuilder
	options.QueryBuilder = nil
	q.contain = append(q.contain, containCall{path: association, builder: builder, options: options})
	return q
}

// ClearContain drops every association the query contains,
// SelectQuery::clearContain; Contain after it is CakePHP's
// contain($associations, true).
func (q *Query[E]) ClearContain() *Query[E] {
	q.dirty()
	q.contain = nil
	return q
}

// Contained returns the associations the query contains, at the first
// level, in the order they were first named, SelectQuery::getContain's
// keys.
func (q *Query[E]) Contained() []string {
	names, _ := splitContain(q.contain)
	return names
}

// IsEagerLoaded reports whether the query reads the targets of an
// association for another query (a contain or a join builder's query),
// SelectQuery::isEagerLoaded; Model.beforeFind gets primary false for it.
func (q *Query[E]) IsEagerLoaded() bool { return q.eager }

// loadContained loads the associations the contain calls name into
// sources, pointers to entities or rows (AllRows), read by the query
// from, EagerLoader::loadExternal: each first step is loaded once, with
// the rest of its paths nested.
func (t *Table[E]) loadContained(ctx context.Context, sources []any, calls []containCall, from *containSource) error {
	if len(calls) == 0 || len(sources) == 0 {
		return nil
	}
	names, loads := splitContain(calls)
	for _, name := range names {
		a, err := t.association(name)
		if err != nil {
			return err
		}
		load := loads[name]
		if ja, ok := a.(joinableAssociation); ok && load.joined {
			if err := ja.loadNested(ctx, sources, load.nested, from); err != nil {
				return err
			}
			continue
		}
		load.source = from
		if err := checkKeySelected(a, t.alias, *load); err != nil {
			return err
		}
		if err := a.eagerLoad(ctx, sources, *load); err != nil {
			return err
		}
	}
	return nil
}

// splitContain splits contain calls at their first dot, EagerLoader::
// _reformatContain: the first steps in the order they first appear
// (compared exactly, as association names are), and for each, keyed by
// its name, the builder of the calls that end there
// and the calls that go deeper, without the first step.
func splitContain(calls []containCall) ([]string, map[string]*containLoad) {
	var names []string
	loads := map[string]*containLoad{}
	for _, c := range calls {
		first, rest, deeper := strings.Cut(c.path, ".")
		l, seen := loads[first]
		if !seen {
			names = append(names, first)
			l = &containLoad{}
			loads[first] = l
		}
		if !deeper {
			l.options = l.options.merge(c.options)
		}
		switch {
		case deeper:
			l.nested = append(l.nested, containCall{path: rest, builder: c.builder, joined: c.joined, options: c.options})
		case c.joined:
			l.joined = true
		case c.builder != nil && l.builder != nil:
			first, second := l.builder, c.builder
			l.builder = func(q AnyQuery) AnyQuery { return second(first(q)) }
		case c.builder != nil:
			l.builder = c.builder
		}
	}
	return names, loads
}

// assocFind is what an association adds to every query reading its
// target, Association::find and the loaders' defaults: its own conditions
// and finder (with its arguments), and the order its targets are read in
// when the contain gives none.
type assocFind struct {
	conditions any
	sort       any
	finder     string
	finderArgs []any
}

// assocQuery is Association::find: the target's query with the association's
// conditions, through its finder, which replaces the target's "all"
// finder as Association::find passes it to Table::find.
func assocQuery[T any](target *Table[T], assoc assocFind) *Query[T] {
	return target.query().Find(assoc.finder, assoc.finderArgs...).Where(assoc.conditions)
}

// eagerQuery is the query an association named name reads its targets
// with, SelectLoader::_buildQuery: target.Find() with the association's
// conditions and finder, then load's Finder, marked eager-loaded, on the
// connection role of the source query, reading load's
// Fields, filtered by its Conditions and filter, sorted by its Sort (or
// the association's), containing load's nested calls added to what the
// finders contained (contain() merges), then passed through
// load's builder. When the builder selected columns without auto fields,
// the link columns (the target's columns the association matches sources
// by; nil for none) are added if missing (_assertFieldsPresent), so that
// each target still finds its source.
func eagerQuery[T any](target *Table[T], name string, load containLoad, assoc assocFind, filter eagerFilter, link []string) (*Query[T], error) {
	q := assocQuery(target, assoc)
	if load.options.Finder != "" {
		q = q.Find(load.options.Finder, load.options.FinderArgs...)
	}
	q.eagerLoaded()
	if load.source != nil {
		q.role = load.source.role
		q.castDisabled = load.source.castDisabled
	}
	if load.options.Fields != nil {
		for _, f := range load.options.Fields {
			q.Select(f)
		}
	}
	if load.options.Conditions != nil {
		q.Where(load.options.Conditions)
	}
	switch {
	case filter.sub != nil:
		q.build = filter.applyTo
	case filter.where != nil:
		q.Where(filter.where)
	}
	switch {
	case load.options.Sort != nil:
		q.OrderBy(load.options.Sort)
	case assoc.sort != nil:
		q.OrderBy(assoc.sort)
	}
	q.contain = append(slices.Clone(q.contain), load.nested...)
	if load.builder != nil {
		built, ok := load.builder(q.Any()).(anyQuery[T])
		if !ok {
			return nil, fmt.Errorf("%w: the query builder for association `%s` did not return a query of %s", ErrQueryBuilder, name, target.alias)
		}
		q = built.q
	}
	for _, column := range link {
		q.selectLink(column)
	}
	return q, nil
}

// selectLink adds the column of the query's table to what it selects
// when it selects some fields, auto fields off, and not that column.
func (q *Query[E]) selectLink(column string) {
	if len(q.fields) == 0 || q.autoFieldsOn() {
		return
	}
	want := q.table.alias + "." + column
	for _, f := range aliasFields(q.fields, q.table.alias) {
		if s, ok := f.value.(string); ok && s == want {
			return
		}
	}
	q.fields = append(q.fields, selectField{value: want})
}
