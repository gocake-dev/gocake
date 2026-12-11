package orm

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// splitConditions splits a belongsToMany's Conditions between its target
// (BelongsToMany::targetConditions) and its junction (::junctionConditions).
// From a map, the target gets the entries keyed by name+"." or by a
// position, or holding an Expression; the junction the entries keyed by
// junctionAlias+"." or by an operator (OR, NOT, AND, XOR), which CakePHP
// assumes hold junction conditions. A list goes to the target, as every
// key of a PHP list is a position, and so does any other form; the
// junction then gets none.
func splitConditions(conditions any, name, junctionAlias string) (target any, junction map[string]any) {
	switch c := conditions.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		targetMap := map[string]any{}
		junction = map[string]any{}
		for k, v := range c {
			_, isExpression := v.(database.Expression)
			if strings.HasPrefix(k, name+".") || isPosition(k) || isExpression {
				targetMap[k] = v
			}
			if strings.HasPrefix(k, junctionAlias+".") || slices.Contains([]string{"OR", "NOT", "AND", "XOR"}, strings.ToUpper(k)) {
				junction[k] = v
			}
		}
		if len(targetMap) > 0 {
			target = targetMap
		}
		if len(junction) == 0 {
			junction = nil
		}
		return target, junction
	}
	return conditions, nil
}

// isPosition reports whether a map key is one PHP would hold as an int.
func isPosition(k string) bool {
	n, err := strconv.Atoi(k)
	return err == nil && strconv.Itoa(n) == k
}

// assocFind is what the association adds to every query of its targets:
// its target conditions and finder.
func (a *BelongsToMany[S, T]) assocFind() assocFind {
	return assocFind{conditions: a.targetConditions, finder: a.config.Finder, finderArgs: a.config.FinderArgs}
}

// junctionKeyOn is the condition joining the junction to the targets,
// with the association's junction conditions.
func (a *BelongsToMany[S, T]) junctionKeyOn() map[string]any {
	return a.junctionKeyOnWith(a.targetKeys())
}

func (a *BelongsToMany[S, T]) junctionKeyOnWith(tks []string) map[string]any {
	on := keyPairs(a.target.alias, tks, a.alias, a.targetForeignKeys)
	maps.Copy(on, a.junctionConditions)
	return on
}

// appendJunctionJoin inner-joins the junction to q's targets, first among
// q's raw joins and replacing one under the junction's alias,
// BelongsToMany::_appendJunctionJoin. With a junction table (Through)
// the junction's columns are typed by its schema when the query is built.
func (a *BelongsToMany[S, T]) appendJunctionJoin(q *Query[T]) {
	j := QueryJoin{Type: database.JoinInner, Table: a.junction, Alias: a.alias, Conditions: a.junctionKeyOn()}
	if through := a.through; through != nil {
		alias := a.alias
		j.typesFor = func(ctx context.Context) (map[string]string, error) {
			m, err := through.matchingTarget(ctx, alias)
			if err != nil {
				return nil, err
			}
			types := make(map[string]string, len(m.types.types))
			for column, typ := range m.types.types {
				types[alias+"."+column] = typ.Name()
			}
			return types, nil
		}
	}
	q.dirty()
	others := slices.DeleteFunc(slices.Clone(q.rawJoins), func(o QueryJoin) bool { return o.Alias == a.alias })
	q.rawJoins = append([]QueryJoin{j}, others...)
}

// Find returns a query of the target table with the association's target
// conditions, through its Finder, BelongsToMany::find: the targets the
// association can link to. When the association has junction conditions
// the junction is joined with them, so that only targets with a link
// they cover are found.
func (a *BelongsToMany[S, T]) Find() *Query[T] {
	q := assocQuery(a.target, a.assocFind())
	if len(a.junctionConditions) > 0 {
		a.appendJunctionJoin(q)
	}
	return q
}

// Exists reports whether a target row meets the association's target
// conditions (and the where clause its Finder adds) and conditions (the
// form Where takes), Association::exists: only the where clause of Find
// is kept, so the junction is not joined.
func (a *BelongsToMany[S, T]) Exists(ctx context.Context, conditions any) (bool, error) {
	return assocExists(ctx, a.target, a.assocFind(), conditions)
}

// UpdateAll sets fields on the target rows that meet the association's
// target conditions (and its Finder's where clause) and conditions, and
// returns how many rows changed, Association::updateAll. The junction
// conditions do not apply.
func (a *BelongsToMany[S, T]) UpdateAll(ctx context.Context, fields map[string]any, conditions any) (int64, error) {
	return assocUpdateAll(ctx, a.target, a.assocFind(), fields, conditions)
}

// DeleteAll deletes the target rows that meet the association's target
// conditions (and its Finder's where clause) and conditions, and returns
// how many were deleted, Association::deleteAll. The junction rows are
// left; the junction conditions do not apply.
func (a *BelongsToMany[S, T]) DeleteAll(ctx context.Context, conditions any) (int64, error) {
	return assocDeleteAll(ctx, a.target, a.assocFind(), conditions)
}

// links returns the target keys linked to the source key that the
// association covers, by their map key (tupleKey): the junction rows of
// the source joined to targets found by the association's conditions and
// finder, as replaceLinks reads the existing links, so that a save
// leaves the links the association does not cover alone. The targets'
// Model.beforeFind is dispatched, as for any read of them.
func (a *BelongsToMany[S, T]) links(ctx context.Context, key []any) (map[string][]any, error) {
	q := assocQuery(a.target, a.assocFind())
	a.appendJunctionJoin(q)
	if err := q.triggerBeforeFind(ctx); err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	if q.err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, q.err)
	}
	sq, _, _, err := q.selectQuery(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	names, types, err := a.junctionKeyTypes(ctx, a.alias+".")
	if err != nil {
		return nil, err
	}
	sq.SetTypeBuilder(types.buildType)
	sq.TypeMap().AddDefaults(names)
	sq.Reset(database.ClauseSelect)
	for _, tfk := range a.targetForeignKeys {
		sq.Select(database.NewIdentifierExpression(a.alias + "." + tfk))
	}
	sq.Where(keyEquals(a.foreignKeys, key, func(c string) string { return a.alias + "." + c }))
	rows, err := sq.Execute(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	values, err := rows.FetchAllNum()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", a.name, err)
	}
	out := map[string][]any{}
	for _, row := range values {
		vals := make([]any, len(a.targetForeignKeys))
		for i, tfk := range a.targetForeignKeys {
			v, err := rowValue(types, tfk, row[i])
			if err != nil {
				return nil, fmt.Errorf("%s: %w", a.name, err)
			}
			vals[i] = v
		}
		out[tupleKey(vals)] = vals
	}
	return out, nil
}
