package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/gocake-dev/gocake/database"
)

// Strategy is how Contain loads an association's rows, CakePHP's
// Association strategy.
type Strategy string

const (
	// StrategyJoin joins the target table into the source's query, so
	// that the query can select, order and filter by its columns; the
	// default for belongsTo and hasOne.
	StrategyJoin Strategy = "join"
	// StrategySelect reads the targets with a query of their own after
	// the source's, by the keys the sources hold (an IN list); the
	// default for hasMany and belongsToMany.
	StrategySelect Strategy = "select"
	// StrategySubquery reads the targets with a query of their own that
	// joins the source's query as a subquery selecting its keys, instead
	// of listing the keys (SelectLoader::_buildSubquery): for many
	// sources, a short statement.
	StrategySubquery Strategy = "subquery"
)

// manyStrategy returns the strategy of a hasMany or belongsToMany
// association from its config: StrategySelect by default; another than
// select or subquery is a set-up mistake and panics, as
// Association::setStrategy throws.
func manyStrategy(kind, name string, s Strategy) Strategy {
	switch s {
	case "":
		return StrategySelect
	case StrategySelect, StrategySubquery:
		return s
	}
	panic(fmt.Sprintf("orm: the %s association %s: invalid strategy `%s` was provided", kind, name, s))
}

// joinStrategy returns the strategy and join type of a belongsTo or
// hasOne association from its config: StrategyJoin and a LEFT join by
// default. Another strategy than join or select is a set-up mistake and
// panics, as Association::setStrategy throws.
func joinStrategy(kind, name string, s Strategy, j database.JoinType) (Strategy, database.JoinType) {
	if s == "" {
		s = StrategyJoin
	}
	if s != StrategyJoin && s != StrategySelect {
		panic(fmt.Sprintf("orm: the %s association %s: invalid strategy %q; valid options are (join, select)", kind, name, s))
	}
	if j == "" {
		j = database.JoinLeft
	}
	return s, j
}

// noForeignKey panics when a belongsTo or hasOne named name of the table
// aliased source has NoForeignKey (on) with a ForeignKey, the select
// strategy, or dependent: without a key its targets can only be joined.
func noForeignKey(source, name string, on bool, foreignKey []string, s Strategy, dependent bool) {
	switch {
	case !on:
	case len(foreignKey) > 0:
		panic(fmt.Sprintf("orm: the association %s of %s has NoForeignKey and the foreign key %q", name, source, foreignKey))
	case s == StrategySelect:
		panic(fmt.Sprintf("orm: the association %s of %s has NoForeignKey, so it cannot use the select strategy", name, source))
	case dependent:
		panic(fmt.Sprintf("orm: the association %s of %s has NoForeignKey, so it cannot be dependent", name, source))
	}
}

// ErrJoinedOnly is returned when a contain reads a belongsTo or hasOne
// with NoForeignKey by a query of its own (ContainOptions.Strategy): its
// targets cannot be matched to the sources without a key.
var ErrJoinedOnly = errors.New("orm: an association without a foreign key can only be joined")

// joinableAssociation is an association Contain can load by joining its
// table into the source's query (belongsTo and hasOne), EagerLoader's
// canBeJoined.
type joinableAssociation interface {
	association
	// containJoinType is the join type a contain joins with.
	containJoinType() database.JoinType
	// propertyIndex is the index of the property field in the source
	// entity.
	propertyIndex() []int
	// loadNested loads calls into the targets the join put into the
	// sources' properties, for the associations under it that are not
	// joined.
	loadNested(ctx context.Context, sources []any, calls []containCall, from *containSource) error
}

// containedJoin is a table a contain joined: its alias and entity
// (m), the contained table whose entities hold it (parent; nil for the
// query's own), and the property of those entities it goes into, by index
// and name.
type containedJoin struct {
	m        *matchingAlias
	parent   *containedJoin
	property []int
	name     string
}

// depth is how many contained tables are above c.
func (c *containedJoin) depth() int {
	d := 0
	for p := c.parent; p != nil; p = p.parent {
		d++
	}
	return d
}

// containJoinNode is what a join tree node made for a contain carries:
// the contained table holding the property (nil: the query's own), the
// association's property, the contain calls under it and the contain's
// options (Fields and Conditions go to the join's dummy query,
// NoForeignKey drops the key condition).
type containJoinNode struct {
	parent   *containedJoin
	property []int
	name     string
	nested   []containCall
	options  ContainOptions
}

// joinOn is the key condition of a join, or none when the association
// has NoForeignKey or n is a contain joined with
// ContainOptions.NoForeignKey, Association::attachTo's
// `if ($options['foreignKey'])`.
func joinOn(n *joinNode, noForeignKey bool, on map[string]any) map[string]any {
	if noForeignKey || n.contain != nil && n.contain.options.NoForeignKey {
		return nil
	}
	return on
}

// attachContain joins or defers the contain calls on t's associations, t
// being joined under sourceAlias at path ("" for the query's own table),
// EagerLoader::_resolveJoins: a belongsTo or hasOne with the JOIN
// strategy whose name no other join of the query has taken is joined
// under its name, reading its columns into its property; the others, and
// the calls below a joined one that cannot be joined, are left in
// st.contain to be loaded by queries of their own after the main one.
// A contain's options choose the strategy and join type over the
// association's (an invalid strategy is an error), and go with the
// association either way. The calls below a joined association are resolved after every
// association of this level (breadth first), so that a repeated alias is
// joined where it is nearest the query's table (EagerLoader::
// _fixStrategies loads the nested repeats with select).
func attachContain[S any](ctx context.Context, t *Table[S], sq *database.SelectQuery, sourceAlias string, calls []containCall, prefix string, st *joinState) error {
	names, loads := splitContain(calls)
	for _, name := range names {
		load := loads[name]
		a, err := t.association(name)
		if err != nil {
			return err
		}
		path := a.Name()
		if prefix != "" {
			path = prefix + "." + path
		}
		ja, joinable := a.(joinableAssociation)
		strategy, err := load.options.strategyFor(a.Name(), a.Strategy())
		if err != nil {
			return err
		}
		if _, taken := st.aliases[a.Name()]; !joinable || strategy != StrategyJoin || taken {
			st.contain = append(st.contain, containCall{path: path, builder: load.builder, options: load.options})
			for _, c := range load.nested {
				st.contain = append(st.contain, containCall{path: path + "." + c.path, builder: c.builder, joined: c.joined, options: c.options})
			}
			continue
		}
		kind := load.options.JoinType
		if kind == "" {
			kind = ja.containJoinType()
		}
		st.contain = append(st.contain, containCall{path: path, joined: true})
		n := &joinNode{name: a.Name(), kind: kind, builder: load.builder, noFields: load.options.NoFields, contain: &containJoinNode{
			parent: st.contained[sourceAlias], property: ja.propertyIndex(), name: a.Property(), nested: load.nested, options: load.options,
		}}
		if err := a.attachJoin(ctx, sq, sourceAlias, n, path, st); err != nil {
			return err
		}
	}
	return nil
}

// joinContained records m, joined for the contain node n, and defers the resolution of the calls under it
// (n's nested calls and the dummy's contain) until the level is done.
func joinContained[T any](ctx context.Context, sq *database.SelectQuery, target *Table[T], m *matchingAlias, path string, n *joinNode, dummy *Query[T], st *joinState) {
	jc := &containedJoin{m: m, parent: n.contain.parent, property: n.contain.property, name: n.contain.name}
	st.contained[m.name] = jc
	if postLoads := dummy.postLoad; len(postLoads) > 0 {
		st.formats = append(st.formats, func(ctx context.Context, sources []any, _ AnyQuery) error {
			return runJoinedPostLoad(ctx, jc, sources, postLoads)
		})
	}
	if formatters := dummy.format; len(formatters) > 0 {
		st.formats = append(st.formats, func(_ context.Context, sources []any, q AnyQuery) error {
			return formatJoined(jc, path, sources, formatters, q)
		})
	}
	nested := slices.Concat(n.contain.nested, dummy.contain)
	if len(nested) == 0 {
		return
	}
	st.pending = append(st.pending, func() error {
		return attachContain(ctx, target, sq, m.name, nested, path, st)
	})
}

// formatJoined runs formatters on the entities the join jc put into
// sources (pointers to entities; rows are not formatted), Association::
// _formatAssociationResults: the entities at jc's property path, those a
// LEFT join found nothing for left out, go through each formatter in turn
// with q, the query that joined them, and are put back one for one. A
// formatter returning another number of entities is an error.
func formatJoined[T any](jc *containedJoin, path string, sources []any, formatters []Formatter[T], q AnyQuery) error {
	var chain []*containedJoin
	for c := jc; c != nil; c = c.parent {
		chain = append(chain, c)
	}
	slices.Reverse(chain)
	var slots []*T
	for _, src := range sources {
		v := reflect.ValueOf(src)
		if v.Kind() != reflect.Pointer {
			return nil
		}
		for _, c := range chain {
			if v = v.Elem().FieldByIndex(c.property); v.IsNil() {
				break
			}
		}
		if !v.IsNil() {
			slots = append(slots, v.Interface().(*T))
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
		return fmt.Errorf("orm: a formatter of the contained %s returned %d entities for %d", path, len(list), len(slots))
	}
	for i, p := range slots {
		*p = list[i]
	}
	return nil
}

// loadJoinedNested is loadNested of an association holding one *T: the
// targets the join put into the sources (rows or entities) get calls
// loaded.
func loadJoinedNested[T any](ctx context.Context, target *Table[T], sources []any, property string, slot func(any) **T, calls []containCall, from *containSource) error {
	var targets []any
	for _, src := range sources {
		if row, ok := src.(map[string]any); ok {
			if m, ok := row[property].(map[string]any); ok && m != nil {
				targets = append(targets, m)
			}
			continue
		}
		if p := *slot(src); p != nil {
			targets = append(targets, p)
		}
	}
	return target.loadContained(ctx, targets, calls, from.joinedNested())
}

// containPlan says how a joined contain's columns fill an entity: the
// positions of the alias's values in the row (all), those that fill a
// field of the target entity (pick, fields), and the plan of the entity
// that holds it (nil: the query's own entity). keepNull makes a row of
// NULLs an entity too (auto fields off).
type containPlan struct {
	jc       *containedJoin
	parent   *containPlan
	all      []int
	fields   []field
	pick     []int
	keepNull bool
}

// planContained groups the targets read for joined contains by table,
// a parent before its children. A joined table none of whose columns is
// read has no plan, so its property is not set (ResultSetFactory::
// groupResult skips it), nor are those of the tables below it. With
// keepNull (the query turned auto fields off) a joined row of NULLs is an
// entity of NULLs, as groupResult nulls it only when autoFields !== false.
func planContained(targets []selectTarget, keepNull bool) ([]*containPlan, error) {
	var joined []*containedJoin
	for _, t := range targets {
		if t.join != nil && !slices.Contains(joined, t.join) {
			joined = append(joined, t.join)
		}
	}
	slices.SortStableFunc(joined, func(a, b *containedJoin) int { return a.depth() - b.depth() })
	byJoin := map[*containedJoin]*containPlan{}
	var plans []*containPlan
	for _, jc := range joined {
		if jc.parent != nil && byJoin[jc.parent] == nil {
			continue
		}
		p := &containPlan{jc: jc, parent: byJoin[jc.parent], keepNull: keepNull}
		attributes, err := attributesOf(jc.m.entity)
		if err != nil {
			return nil, err
		}
		for i, t := range targets {
			if t.join != jc {
				continue
			}
			p.all = append(p.all, i)
			for _, f := range attributes {
				if f.column == t.key {
					p.fields = append(p.fields, f)
					p.pick = append(p.pick, i)
					break
				}
			}
		}
		byJoin[jc] = p
		plans = append(plans, p)
	}
	return plans, nil
}

// hasData reports whether one of the values at positions is not NULL; a
// joined row of NULLs (a LEFT join that found nothing) is no entity.
func hasData(values []any, positions []int) bool {
	for _, i := range positions {
		if values[i] != nil {
			return true
		}
	}
	return false
}

// fillContained puts the entities the joined contains read from values
// into e (the query's entity, addressable) and into each other, each
// clean as Find's entities are; nil for a row of NULLs (unless keepNull),
// whose own contains are dropped.
func fillContained(e reflect.Value, plans []*containPlan, values []any) error {
	made := make(map[*containPlan]reflect.Value, len(plans))
	for _, p := range plans {
		holder := e
		if p.parent != nil {
			parent := made[p.parent]
			if !parent.IsValid() {
				continue
			}
			holder = parent.Elem()
		}
		slot := holder.FieldByIndex(p.jc.property)
		if !p.keepNull && !hasData(values, p.all) {
			slot.SetZero()
			continue
		}
		target := reflect.New(p.jc.m.entity)
		picked := make([]any, len(p.pick))
		for k, i := range p.pick {
			picked[k] = values[i]
		}
		if err := hydrate(target.Interface(), p.fields, p.jc.m.types, picked); err != nil {
			return fmt.Errorf("%s: %w", p.jc.m.name, err)
		}
		slot.Set(target)
		made[p] = target
	}
	return nil
}

// fillContainedRow is fillContained for a row (AllRows): each joined
// contain's columns, converted with its table's types, as a map under its
// property; nil for a row of NULLs.
func fillContainedRow(row map[string]any, plans []*containPlan, targets []selectTarget, values []any, castDisabled bool) error {
	made := make(map[*containPlan]map[string]any, len(plans))
	for _, p := range plans {
		holder := row
		if p.parent != nil {
			if holder = made[p.parent]; holder == nil {
				continue
			}
		}
		if !p.keepNull && !hasData(values, p.all) {
			holder[p.jc.name] = nil
			continue
		}
		m := make(map[string]any, len(p.all))
		var mt *columnTypes
		if !castDisabled {
			mt = p.jc.m.types
		}
		for _, i := range p.all {
			v, err := rowValue(mt, targets[i].key, values[i])
			if err != nil {
				return fmt.Errorf("%s column %s: %w", p.jc.m.name, targets[i].key, err)
			}
			m[targets[i].key] = v
		}
		holder[p.jc.name] = m
		made[p] = m
	}
	return nil
}
