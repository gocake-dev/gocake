package orm

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// MatchingProperty is the tag of the entity field Matching fills,
// CakePHP's _matchingData property: `orm:"_matchingData"` on a struct
// field whose fields hold the joined tables' entities by alias.
const MatchingProperty = "_matchingData"

// matchingAlias is a table an association join joined, whose columns a
// query may read into _matchingData: its alias, its entity type (nil for
// a junction table without Through, which has none), the types of its
// columns (nil: values as read), the columns it reads when it reads all
// of them, and its primary key's columns (nil if not known).
type matchingAlias struct {
	name       string
	entity     reflect.Type
	types      *columnTypes
	columns    []string
	primaryKey []string
}

// matchingTarget implements JunctionTable and describes t joined under
// alias: its entity's columns, typed by its schema.
func (t *Table[E]) matchingTarget(ctx context.Context, alias string) (*matchingAlias, error) {
	types, err := t.columnTypes(ctx)
	if err != nil {
		return nil, err
	}
	fields, err := entityFields[E]()
	if err != nil {
		return nil, err
	}
	columns := make([]string, len(fields))
	for i, f := range fields {
		columns[i] = f.column
	}
	return &matchingAlias{name: alias, entity: reflect.TypeFor[E](), types: types, columns: columns, primaryKey: t.primaryKey}, nil
}

// appendFields records the table m as joined (in _matchingData, unless a
// contain joined it) and adds the columns of it
// the query reads, Association::_appendFields: what the join's builder
// selected, or every column when the builder selected nothing and the
// join reads columns (Matching, and the main query selects nothing of its
// own), or when the builder enabled auto fields. When the builder selected
// columns, the primary key is added unless a selected name is it or ends
// with "."+key, as CakePHP checks. Columns without a table are the
// joined table's (aliasFields with m's alias).
func (st *joinState) appendFields(m *matchingAlias, n *joinNode, selected []selectField, auto bool) {
	if n.contain == nil {
		st.matching[m.name] = m
	}
	fields := slices.Clone(selected)
	switch {
	case (len(fields) == 0 && st.includeFields && !n.noFields) || auto:
		for _, c := range m.columns {
			fields = append(fields, selectField{value: c})
		}
	case len(fields) > 0:
		for _, key := range m.primaryKey {
			if !selectsKey(fields, key) {
				fields = append(fields, selectField{value: key})
			}
		}
	}
	st.fields = append(st.fields, aliasFields(fields, m.name)...)
}

// selectsKey reports whether one of fields is the name key, qualified or
// not.
func selectsKey(fields []selectField, key string) bool {
	for _, f := range fields {
		if s, ok := f.value.(string); ok && (s == key || strings.HasSuffix(s, "."+key)) {
			return true
		}
	}
	return false
}

// Matching finds the entities with an associated row for the named
// association (matching the builder's conditions, if one is given), as
// InnerJoinWith does, and also reads the joined rows, SelectQuery::
// matching: each table the join joins (every step of a dotted path, and a
// belongsToMany's junction table) is read into the entity's
// _matchingData, an entity per alias. The builder may Select some columns
// of the joined tables (the primary key is added); otherwise all are read,
// unless the main query selects columns of its own without
// EnableAutoFields(true).
//
// The entity holds them in a struct field tagged `orm:"_matchingData"`,
// whose fields are pointers to the joined tables' entity types, named by
// alias (an `orm:"alias"` tag, or the field's name):
//
//	type Article struct {
//		orm.Entity
//		ID       int
//		Title    string
//		Matching struct {
//			Tags         *Tag
//			ArticlesTags *ArticlesTag
//		} `orm:"_matchingData"`
//	}
//
// A joined table without a field there is not kept; a field of another
// type than the table's entity makes the query fail. AllRows puts the
// joined rows in a map under "_matchingData", keyed by alias. An entity
// is found once per matching row (each with that row in _matchingData).
func (q *Query[E]) Matching(association string, builder ...QueryBuilder) *Query[E] {
	return q.addJoin(assocJoin{path: association, kind: database.JoinInner}, builder)
}

// DistinctOn makes the query return one row for each distinct value of
// fields, SelectQuery::distinct with fields: DISTINCT ON on PostgreSQL,
// GROUP BY the fields on SQLite and MySQL (database.SelectQuery.
// DistinctOn). It replaces Distinct, and Distinct replaces it.
func (q *Query[E]) DistinctOn(fields ...any) *Query[E] {
	q.dirty()
	q.distinct = false
	q.distinctOn = append(q.distinctOn, fields...)
	return q
}

// matchPlan says how one joined table's columns fill an entity's
// _matchingData: the columns' positions in the row (pick) and the fields
// of the joined entity they fill, and the index of the slot holding the
// joined entity in the entity (nil: the entity has no slot for it).
type matchPlan struct {
	m      *matchingAlias
	slot   []int
	fields []field
	pick   []int
}

// planMatching groups the targets read into _matchingData by joined
// table, for entities of type entity. An entity without a
// _matchingData field, or without a slot for a table, keeps nothing of
// it; a slot whose type is not a pointer to the table's entity type is an
// error.
func planMatching(entity reflect.Type, targets []selectTarget) ([]*matchPlan, error) {
	var plans []*matchPlan
	byAlias := map[*matchingAlias]*matchPlan{}
	for _, t := range targets {
		if t.match != nil && byAlias[t.match] == nil {
			p := &matchPlan{m: t.match}
			byAlias[t.match] = p
			plans = append(plans, p)
		}
	}
	if len(plans) == 0 {
		return nil, nil
	}
	info := infoOf(entity)
	if info.err != nil || info.matching == nil {
		return nil, info.err
	}
	holder := entity.FieldByIndex(info.matching.index).Type
	for _, p := range plans {
		sf, ok := matchingSlot(holder, p.m.name)
		if !ok {
			continue
		}
		if p.m.entity == nil || sf.Type != reflect.PointerTo(p.m.entity) {
			want := "no entity (give the belongsToMany association its junction table as Through)"
			if p.m.entity != nil {
				want = reflect.PointerTo(p.m.entity).String()
			}
			return nil, fmt.Errorf("orm: the %s field %s of %s is a %s; the %s join reads %s", MatchingProperty, sf.Name, entity, sf.Type, p.m.name, want)
		}
		p.slot = append(slices.Clone(info.matching.index), sf.Index...)
		attributes, err := attributesOf(p.m.entity)
		if err != nil {
			return nil, err
		}
		for i, t := range targets {
			if t.match != p.m {
				continue
			}
			for _, f := range attributes {
				if f.column == t.key {
					p.fields = append(p.fields, f)
					p.pick = append(p.pick, i)
					break
				}
			}
		}
	}
	return plans, nil
}

// matchingSlot returns the field of the _matchingData struct type holder
// for the joined table alias: the one tagged `orm:"<alias>"`, or else
// named alias.
func matchingSlot(holder reflect.Type, alias string) (reflect.StructField, bool) {
	for i := range holder.NumField() {
		sf := holder.Field(i)
		if sf.IsExported() && matchingName(sf) == alias {
			return sf, true
		}
	}
	return reflect.StructField{}, false
}

// matchingName is the alias a field of a _matchingData struct holds: its
// orm tag, or its name.
func matchingName(sf reflect.StructField) string {
	if name, _, _ := strings.Cut(sf.Tag.Get("orm"), ","); name != "" {
		return name
	}
	return sf.Name
}

// fillMatching puts into e (an entity struct, addressable) the joined
// entities plans read from values, each clean as Find's entities are.
func fillMatching(e reflect.Value, plans []*matchPlan, values []any) error {
	for _, p := range plans {
		if p.slot == nil {
			continue
		}
		target := reflect.New(p.m.entity)
		picked := make([]any, len(p.pick))
		for k, i := range p.pick {
			picked[k] = values[i]
		}
		if err := hydrate(target.Interface(), p.fields, p.m.types, picked); err != nil {
			return fmt.Errorf("%s: %w", p.m.name, err)
		}
		e.FieldByIndex(p.slot).Set(target)
	}
	return nil
}

// matchingArray converts a _matchingData struct for ToArray: each joined
// entity by alias; nil when it holds none.
func matchingArray(v reflect.Value, onPath map[uintptr]bool) map[string]any {
	var out map[string]any
	for i := range v.NumField() {
		sf := v.Type().Field(i)
		fv := v.Field(i)
		if !sf.IsExported() || fv.Kind() != reflect.Pointer || fv.IsNil() {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[matchingName(sf)] = entityArray(fv, onPath)
	}
	return out
}
