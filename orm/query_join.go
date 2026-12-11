package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// Errors of association joins (InnerJoinWith, LeftJoinWith, NotMatching).
var (
	// ErrJoinConflict is returned when two association paths join the
	// same alias ("Authors" and "Articles.Authors"): the second join would
	// replace the first, EagerLoader::mergeJoins' assertion.
	ErrJoinConflict = errors.New("orm: conflicting association join")
	// ErrJoinContain is returned when the builder of a join with a
	// belongsTo or hasOne association contains associations: those
	// associations are themselves loaded by joining (CakePHP's JOIN
	// strategy), so a contain inside the join cannot be honoured.
	ErrJoinContain = errors.New("orm: association joined with the JOIN strategy cannot contain associations")
	// ErrQueryBuilder is returned when a QueryBuilder answers with a query
	// of another table than the association's target.
	ErrQueryBuilder = errors.New("orm: query builder did not return a query of the association's target")
)

// QueryBuilder changes the query of an association's target table that a
// join is made from, CakePHP's queryBuilder closure: its Where conditions
// become conditions of the join (or, for NotMatching of a belongsToMany,
// of the subquery), its own InnerJoinWith, LeftJoinWith and NotMatching
// calls join the target's associations after it. It returns the query it
// was given, or one of the same table.
type QueryBuilder func(q AnyQuery) AnyQuery

// assocJoin is one Matching, InnerJoinWith, LeftJoinWith or NotMatching
// call: a dotted path of associations, the join type, the builder of the
// last step, whether the last step must not match and whether the call
// reads no columns of the joined tables (all but Matching).
type assocJoin struct {
	path     string
	kind     database.JoinType
	builder  QueryBuilder
	negate   bool
	noFields bool
}

// joinNode is one association of the join tree a query's join calls make,
// EagerLoader's matching containments: each step of a path is a node, the
// steps after it its children. noFields is CakePHP's 'fields' => false:
// the join reads only what its builder selects.
type joinNode struct {
	name     string
	kind     database.JoinType
	builder  QueryBuilder
	negate   bool
	noFields bool
	children []*joinNode
	// contain is set for a join Contain made (attachContain), which reads
	// the table into an association property instead of _matchingData.
	contain *containJoinNode
}

// mergeJoinPath adds the steps of j to the tree nodes and returns it,
// EagerLoader::setMatching followed by contain's merge, where the later
// call's options win and the options it does not give are kept: a step
// already in the tree (by name) takes the call's join
// type; the steps before the last are not negated; the last is negated by
// NotMatching (other calls keep what it was) and gets the call's builder,
// composed after a builder it had. A call reading no columns marks every
// step so; Matching leaves the mark as it was.
func mergeJoinPath(nodes []*joinNode, j assocJoin) []*joinNode {
	steps := strings.Split(j.path, ".")
	list := &nodes
	for i, step := range steps {
		var n *joinNode
		for _, c := range *list {
			if c.name == step {
				n = c
				break
			}
		}
		if n == nil {
			n = &joinNode{name: step}
			*list = append(*list, n)
		}
		n.kind = j.kind
		if j.noFields {
			n.noFields = true
		}
		if i < len(steps)-1 {
			n.negate = false
		} else {
			if j.negate {
				n.negate = true
			}
			// As EagerLoader merges options: a repeat with no builder keeps
			// the earlier one, and two builders compose in order.
			if first, second := n.builder, j.builder; first != nil && second != nil {
				n.builder = func(q AnyQuery) AnyQuery { return second(first(q)) }
			} else if second != nil {
				n.builder = second
			}
		}
		list = &n.children
	}
	return nodes
}

// joinState is what joining a query's association tree collects: the
// alias each join was made under, with the path that made it, the contain
// paths the builders added, the joined tables whose columns go into
// _matchingData (by alias) and the columns the joins read. includeFields
// says whether a join reads every column of its table when its builder
// selects none: the main query selects nothing of its own, or reads all
// its columns (SelectQuery::_hasFields false).
type joinState struct {
	aliases       map[string]string
	contain       []containCall
	matching      map[string]*matchingAlias
	fields        []selectField
	includeFields bool
	// contained are the tables contains joined, by alias; pending
	// resolves the contain calls below joined contains, level by level
	// (attachContain).
	contained map[string]*containedJoin
	pending   []func() error
	// formats run the formatters of the joined contains' queries on the
	// entities the joins read (joinContained), in the order they were
	// joined.
	formats []func(ctx context.Context, sources []any, q AnyQuery) error
	// selected are the aliases of the query's selection, which the
	// associations it reads by keys need theirs among (checkKeySelected).
	selected map[string]bool
	// translateOverlays apply TranslateBehavior values selected onto main,
	// contained-joined, or _matchingData entities/rows.
	translateOverlays []*translateOverlay
	// translateCols maps selected alias (e.g., "__tr_0") to the overlay & column
	// index so selectTargets can wire the column index cleanly.
	translateCols map[string]translateColRef
}

// newJoinState is the state of joining a query's associations;
// includeFields says whether joins read every column of their table when
// their builder selects none.
func newJoinState(includeFields bool) *joinState {
	return &joinState{aliases: map[string]string{}, matching: map[string]*matchingAlias{}, contained: map[string]*containedJoin{}, includeFields: includeFields}
}

// attachJoins joins the associations of t that nodes name to sq, a query
// in which t's rows are under sourceAlias, EagerLoader::attachAssociations;
// prefix is the path to t ("" for the query's own table).
func attachJoins[S any](ctx context.Context, t *Table[S], sq *database.SelectQuery, sourceAlias string, nodes []*joinNode, prefix string, st *joinState) error {
	for _, n := range nodes {
		a, err := t.association(n.name)
		if err != nil {
			return err
		}
		path := a.Name()
		if prefix != "" {
			path = prefix + "." + path
		}
		if err := a.attachJoin(ctx, sq, sourceAlias, n, path, st); err != nil {
			return err
		}
	}
	return nil
}

// joinDummy is the query of target an association named name is joined
// from, Association::attachTo's $dummy: target.Find() with the
// association's conditions and finder (a contain's Finder replaces the
// association's, unlike SelectLoader, which runs both), marked as loaded for
// another query, passed through n's builder, with Model.beforeFind
// dispatched for it. joinStrategy says the association is itself loaded
// by joining (a belongsTo or hasOne with StrategyJoin): the builder of a
// Matching, InnerJoinWith, LeftJoinWith or NotMatching join of it cannot
// contain (a contain's own join can).
func joinDummy[T any](ctx context.Context, target *Table[T], name string, n *joinNode, assoc assocFind, joinStrategy bool) (*Query[T], error) {
	if n.contain != nil && n.contain.options.Finder != "" {
		// Association::attachTo: the contain's finder takes the place of
		// the association's ($options += ['finder' => getFinder()]); the
		// association's conditions still apply (Association::find).
		assoc.finder, assoc.finderArgs = n.contain.options.Finder, n.contain.options.FinderArgs
	}
	dummy := assocQuery(target, assoc)
	dummy.eagerLoaded()
	if n.contain != nil {
		for _, f := range n.contain.options.Fields {
			dummy.Select(f)
		}
		if n.contain.options.Conditions != nil {
			dummy.Where(n.contain.options.Conditions)
		}
	}
	if n.builder != nil {
		built, ok := n.builder(dummy.Any()).(anyQuery[T])
		if !ok {
			return nil, fmt.Errorf("%w: the query builder for association `%s` did not return a query of %s", ErrQueryBuilder, name, target.alias)
		}
		dummy = built.q
	}
	if dummy.err != nil {
		return nil, dummy.err
	}
	if joinStrategy && n.contain == nil && len(dummy.contain) > 0 {
		return nil, fmt.Errorf("%w: `%s` association cannot contain() associations when using JOIN strategy", ErrJoinContain, name)
	}
	if err := dummy.triggerBeforeFind(ctx); err != nil {
		return nil, err
	}
	return dummy, nil
}

// targetTypes returns the types of target's columns by plain name and
// qualified by target's alias and by alias, and the ones qualified by
// alias alone.
func targetTypes[T any](ctx context.Context, target *Table[T], alias string) (all, qualified map[string]string, err error) {
	types, err := target.columnTypes(ctx)
	if err != nil {
		return nil, nil, err
	}
	all = make(map[string]string, 3*len(types.types))
	qualified = make(map[string]string, len(types.types))
	for column, typ := range types.types {
		all[column] = typ.Name()
		all[target.alias+"."+column] = typ.Name()
		all[alias+"."+column] = typ.Name()
		qualified[alias+"."+column] = typ.Name()
	}
	return all, qualified, nil
}

// joinTarget joins target under alias to sq, Association::attachTo: ON
// the dummy's conditions (bound with target's column types) and on; the
// alias must not be joined already by another path. The target's types
// are added to sq's for its WHERE conditions; a negated join adds
// "<alias>.<primary key> IS NULL" (_appendNotMatching). Then the dummy's
// joins are added to n's children, its contain paths (under path) to
// st's (for a contain's join, to the calls resolved below it), and n's
// children are joined onto the target.
func joinTarget[T any](ctx context.Context, sq *database.SelectQuery, target *Table[T], alias, path string, n *joinNode, dummy *Query[T], on map[string]any, st *joinState) error {
	if prev, ok := st.aliases[alias]; ok {
		return fmt.Errorf("%w: You cannot join with `%s` because it conflicts with the existing `%s` join", ErrJoinConflict, path, prev)
	}
	st.aliases[alias] = path
	all, qualified, err := targetTypes(ctx, target, alias)
	if err != nil {
		return err
	}
	conditions, err := dummyConditions(target, all, dummy.where, on, alias)
	if err != nil {
		return err
	}
	sq.Join(n.kind, target.table, alias, conditions)
	sq.TypeMap().AddDefaults(qualified)
	m, err := target.matchingTarget(ctx, alias)
	if err != nil {
		return err
	}
	selected, err := expandSelection(ctx, dummy.fields, target, alias, true, false)
	if err != nil {
		return err
	}
	st.appendFields(m, n, selected, dummy.autoFieldsOn())
	if n.negate {
		sq.WhereNull(alias + "." + target.primaryKey[0])
	}
	if n.contain != nil {
		joinContained(ctx, sq, target, m, path, n, dummy, st)
	} else {
		if formatters := dummy.format; len(formatters) > 0 {
			aliasName := m.name
			st.formats = append(st.formats, func(_ context.Context, sources []any, q AnyQuery) error {
				return formatMatching(aliasName, path, sources, formatters, q)
			})
		}
		for _, c := range dummy.contain {
			c.path = path + "." + c.path
			st.contain = append(st.contain, c)
		}
	}
	if dummy.translate != nil {
		if err := dummy.translate.applyJoined(ctx, sq, target, alias, m, st.contained[m.name], n, selected, dummy.autoFieldsOn(), st); err != nil {
			return err
		}
	}
	for _, j := range dummy.joins {
		n.children = mergeJoinPath(n.children, j)
	}
	return attachJoins(ctx, target, sq, alias, n.children, path, st)
}

// formatMatching runs formatters added by a Matching builder or the
// target's Model.beforeFind on the entities hydrated into
// _matchingData.<alias> (Association::_formatAssociationResults with
// the _matchingData property path).
func formatMatching[T any](alias, path string, sources []any, formatters []Formatter[T], q AnyQuery) error {
	if len(sources) == 0 {
		return nil
	}
	first := reflect.ValueOf(sources[0])
	if first.Kind() != reflect.Pointer || first.IsNil() || first.Elem().Kind() != reflect.Struct {
		return nil
	}
	info := infoOf(first.Elem().Type())
	if info.err != nil || info.matching == nil {
		return nil
	}
	holder := first.Elem().Type().FieldByIndex(info.matching.index).Type
	sf, ok := matchingSlot(holder, alias)
	if !ok || sf.Type != reflect.PointerTo(reflect.TypeFor[T]()) {
		return nil
	}
	slotIdx := append(slices.Clone(info.matching.index), sf.Index...)
	var slots []*T
	for _, src := range sources {
		v := reflect.ValueOf(src)
		if v.Kind() != reflect.Pointer || v.IsNil() {
			continue
		}
		fv := v.Elem().FieldByIndex(slotIdx)
		if !fv.IsNil() {
			slots = append(slots, fv.Interface().(*T))
		}
	}
	if len(slots) == 0 {
		return nil
	}
	list := make([]T, len(slots))
	for i, p := range slots {
		list[i] = *p
	}
	for _, f := range formatters {
		list = f(list, q)
	}
	if len(list) != len(slots) {
		return fmt.Errorf("orm: a formatter of the matching %s returned %d entities for %d", path, len(list), len(slots))
	}
	for i, p := range slots {
		*p = list[i]
	}
	return nil
}

// dummyConditions is the WHERE expression of where followed by on, built
// with types as the dummy query builds it, to be a join's ON clause. A
// field of where qualified by the target's own alias is requalified by
// alias, the association's name the target is joined under: in CakePHP
// the target table's alias is the association's name, so a listener's or
// finder's AliasField names the join; here the target is the table the
// association was made with ("Categories" for a "Parents" self-join).
func dummyConditions[T any](target *Table[T], types map[string]string, where []queryCond, on map[string]any, alias string) (any, error) {
	conn, err := target.Connection()
	if err != nil {
		return nil, err
	}
	tmp := conn.SelectQuery().SetDefaultTypes(types)
	for _, w := range where {
		tmp.Where(w.conditions, w.types...)
	}
	if alias != target.alias {
		clause, err := tmp.Clause(database.ClauseWhere)
		if err != nil {
			return nil, err
		}
		if expr, ok := clause.(*database.QueryExpression); ok && expr != nil {
			requalify(expr, target.alias+".", alias+".")
		}
	}
	if len(on) > 0 {
		tmp.Where(on)
	}
	return tmp.Clause(database.ClauseWhere)
}

// requalify replaces the prefix from by to in the fields and identifiers
// of expr's conditions, outside subqueries (which have aliases of their
// own). Each condition that is an Expression is replaced by a copy first,
// so that an expression the caller built and may use again is unchanged.
// Conditions written as SQL text are left as they are.
func requalify(expr *database.QueryExpression, from, to string) {
	expr.IterateParts(func(part any, _ int) any {
		e, ok := part.(database.Expression)
		if !ok {
			return part
		}
		e = e.Clone()
		var nodes []database.Expression
		e.Traverse(func(x database.Expression) { nodes = append(nodes, x) })
		inSubquery := map[database.Expression]bool{}
		for _, x := range nodes {
			if sub, ok := x.(*database.SelectQuery); ok {
				sub.Traverse(func(y database.Expression) { inSubquery[y] = true })
			}
		}
		for _, x := range append(nodes, e) {
			if inSubquery[x] {
				continue
			}
			switch f := x.(type) {
			case *database.ComparisonExpression:
				if s, ok := f.Field().(string); ok && strings.HasPrefix(s, from) {
					f.SetField(to + strings.TrimPrefix(s, from))
				}
			case *database.BetweenExpression:
				if s, ok := f.Field().(string); ok && strings.HasPrefix(s, from) {
					f.SetField(to + strings.TrimPrefix(s, from))
				}
			case *database.IdentifierExpression:
				if s := f.Identifier(); strings.HasPrefix(s, from) {
					f.SetIdentifier(to + strings.TrimPrefix(s, from))
				}
			}
		}
		return e
	})
}

// InnerJoinWith joins the named association's tables, so that conditions
// can filter by the associated rows' fields ("Tags.title IN"); only
// entities with a matching associated row are found, and nothing of the
// associated rows is loaded, SelectQuery::innerJoinWith. The tables are
// joined under the association's name. A dotted path joins each step
// ("Articles.Tags": the articles, then their tags). A builder changes the
// query of the last step's target: its Where conditions are added to that
// join's ON clause, and its own InnerJoinWith, LeftJoinWith and
// NotMatching calls join further associations:
//
//	authors.Find().InnerJoinWith("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
//		return q.Where(map[string]any{"Tags.name": "go"})
//	})
//
// Columns the builder selects are read into _matchingData as Matching
// reads them. An entity linked to several matching rows is found once per row;
// Distinct folds them. An unknown name at any step, two paths joining the
// same alias (ErrJoinConflict) and a builder of a belongsTo or hasOne
// join that contains associations (ErrJoinContain) make the query fail
// when it runs. Contain paths a builder adds load as the main query's
// contain under the joined path.
func (q *Query[E]) InnerJoinWith(association string, builder ...QueryBuilder) *Query[E] {
	return q.addJoin(assocJoin{path: association, kind: database.JoinInner, noFields: true}, builder)
}

// LeftJoinWith is InnerJoinWith with a LEFT join: entities without an
// associated row are found too, with the associated fields NULL,
// SelectQuery::leftJoinWith.
func (q *Query[E]) LeftJoinWith(association string, builder ...QueryBuilder) *Query[E] {
	return q.addJoin(assocJoin{path: association, kind: database.JoinLeft, noFields: true}, builder)
}

// NotMatching finds the entities with no associated row (matching the
// builder's conditions, if one is given) for the association, the last
// step of a dotted path, SelectQuery::notMatching. The association is
// LEFT joined with the builder's conditions and its primary key must be
// NULL; for a belongsToMany the entities whose key is not among those a
// subquery of the target (with the builder's conditions) and the junction
// finds are kept instead, so that no junction rows multiply them.
func (q *Query[E]) NotMatching(association string, builder ...QueryBuilder) *Query[E] {
	return q.addJoin(assocJoin{path: association, kind: database.JoinLeft, negate: true, noFields: true}, builder)
}

// addJoin records a join call; more than one builder is a programming
// error and panics.
func (q *Query[E]) addJoin(j assocJoin, builder []QueryBuilder) *Query[E] {
	if len(builder) > 1 {
		panic("orm: an association join takes at most one builder")
	}
	q.dirty()
	if len(builder) == 1 {
		j.builder = builder[0]
	}
	q.joins = append(q.joins, j)
	return q
}
