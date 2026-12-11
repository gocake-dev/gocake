package orm

import (
	"context"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// selectField is one entry of a Query's SELECT clause: a field under an
// alias, or with alias "" a field given without one (Select).
type selectField struct {
	alias string
	value any
}

// selectTarget says where one column the query reads goes: into the
// entity field f (nil: nowhere), converted with the type of column; in a
// row (AllRows) under key, at the top level or, for another table's
// "<Alias>__<column>", in the map under nest (key "": nowhere). match is
// the joined table nest names when the column goes into _matchingData,
// join the one when it goes into a contained association's property.
type selectTarget struct {
	f      *field
	column string
	nest   string
	key    string
	match  *matchingAlias
	join   *containedJoin
	// typ converts the value of a selected expression with a return type
	// (a SQL function), SelectQuery::_addDefaultSelectTypes: it wins over
	// the column's type.
	typ database.Type
	// translate marks a column selected solely for a TranslateBehavior overlay;
	// normal entity/row scanning skips it.
	translate bool
}

// returnType returns the type a selected expression's value is read
// with: its return type (FunctionExpression.ReturnType) when that names
// a mapped type that converts what drivers read; nil otherwise, and the
// value is read as the driver read it. A type that needs no conversion
// (the default "string" of CAST, say) is skipped as CakePHP's result
// casting skips it, so CAST(... AS boolean) reads a bool, not "1".
func returnType(value any) database.Type {
	typed, ok := value.(interface{ ReturnType() string })
	if !ok {
		return nil
	}
	name := typed.ReturnType()
	if _, mapped := database.MappedType(name); !mapped {
		return nil
	}
	t := database.BuildType(name)
	if o, ok := t.(database.OptionalConverter); ok && !o.RequiresToGoCast() {
		return nil
	}
	return t
}

// fieldName matches a column name or an alias-qualified one, the strings
// Select aliases as CakePHP's aliasField does.
var fieldName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

// Select chooses what the query reads, SelectQuery::select: a column
// ("title"), an alias-qualified column ("Articles.title"), SQL or a
// database.Expression; SelectAs gives a field an alias. Once a query
// selects something it reads only that, unless EnableAutoFields(true)
// adds every column of the entity after it. A column is read as
// "Articles.title AS Articles__title" and fills the entity's field for
// it; the fields of columns not read keep their zero value, so an entity
// read with Select is partial. SQL and expressions without an alias are
// read but fill no field. Strings are SQL: they must come from code,
// never from request input. A table (an AnyTable, the query's own or a
// joined one) or an Association stands for every column of the table's
// schema under its alias, SelectQuery::select($table): Select(articles,
// articles.GetAssociation("Authors")) reads the article and the author a
// contain joins.
func (q *Query[E]) Select(fields ...any) *Query[E] {
	q.dirty()
	for _, f := range fields {
		switch v := f.(type) {
		case Association:
			f = tableSelection{table: v.TargetTable(), association: v.Name()}
		case AnyTable:
			f = tableSelection{table: v}
		}
		q.fields = append(q.fields, selectField{value: f})
	}
	return q
}

// tableSelection is a table given to Select: every column of its schema,
// read when the query is built (expandSelection). association is the
// name of the association it was given as, "" for a table.
type tableSelection struct {
	table       AnyTable
	association string
}

// expandSelection returns fields with each tableSelection replaced by its
// table's schema columns qualified by the alias the table is read under,
// SelectQuery::select(Table): an association's name; a table's own
// alias, except that the query's own table (own) is read under the
// query's alias (ownAlias), which a join or contain builder's query has
// as the association's name; and an association whose target is own is
// read under ownAlias in an eager-loaded query (a builder's, or a
// contain's own query), where own is that association's target. With
// bare (DisableAutoAliasing) the columns are not qualified.
func expandSelection(ctx context.Context, fields []selectField, own AnyTable, ownAlias string, eager, bare bool) ([]selectField, error) {
	entries := make([]selectField, 0, len(fields))
	for _, f := range fields {
		ts, ok := f.value.(tableSelection)
		if !ok {
			entries = append(entries, f)
			continue
		}
		alias := ts.table.Alias()
		switch {
		case ts.table == own && (ts.association == "" || eager):
			alias = ownAlias
		case ts.association != "":
			alias = ts.association
		}
		described, err := ts.table.Columns(ctx)
		if err != nil {
			return nil, err
		}
		for _, c := range described {
			if bare {
				entries = append(entries, selectField{value: c.Name})
			} else {
				entries = append(entries, selectField{value: alias + "." + c.Name})
			}
		}
	}
	return entries, nil
}

// SelectAs reads field under alias, CakePHP's select(['alias' => field]):
// the value fills the entity's column or virtual field named alias
// (`orm:"alias,virtual"` for one that is not a column), converted with
// the type of the column field names when it names one. A field already
// selected under the same alias is replaced in its place.
func (q *Query[E]) SelectAs(alias string, field any) *Query[E] {
	q.dirty()
	q.fields = setSelectField(q.fields, alias, field)
	return q
}

// SelectAlso selects fields in addition to every column of the entity,
// SelectQuery::selectAlso: Select and EnableAutoFields(true). An aliased
// field is SelectAs followed by EnableAutoFields(true).
func (q *Query[E]) SelectAlso(fields ...any) *Query[E] {
	return q.Select(fields...).EnableAutoFields(true)
}

// SelectAllExcept selects every column of the entity except the named
// ones, SelectQuery::selectAllExcept for the query's own table; with
// overwrite the fields selected so far are dropped first. A column
// selected already stays in its place. The columns are the entity's
// column fields (the ones a query reads by default), not the schema's;
// after DisableAutoAliasing they are selected by their bare names.
func (q *Query[E]) SelectAllExcept(except []string, overwrite bool) *Query[E] {
	fields, err := entityFields[E]()
	if err != nil {
		if q.err == nil {
			q.err = err
		}
		return q
	}
	q.dirty()
	if overwrite {
		q.fields = nil
	}
	for _, f := range fields {
		if slices.Contains(except, f.column) {
			continue
		}
		if q.noAutoAlias {
			if !slices.ContainsFunc(q.fields, func(s selectField) bool { return s.alias == "" && s.value == any(f.column) }) {
				q.fields = append(q.fields, selectField{value: f.column})
			}
			continue
		}
		q.fields = setSelectField(q.fields, q.table.alias+"__"+f.column, q.table.alias+"."+f.column)
	}
	return q
}

// DisableAutoAliasing writes the selected fields as given,
// SelectQuery::disableAutoAliasing: a column is not read as
// "<Alias>.<column> AS <Alias>__<column>", the default columns and a
// table given to Select are its bare column names, and SelectAllExcept
// selects bare names too. An entity read from such a query is filled
// from the columns named bare or qualified by the query's alias.
func (q *Query[E]) DisableAutoAliasing() *Query[E] {
	q.dirty()
	q.noAutoAlias = true
	return q
}

// EnableAutoFields says whether the query reads every column of the
// entity besides what Select chose, SelectQuery::enableAutoFields. A
// query that selects nothing reads every column whatever this says.
func (q *Query[E]) EnableAutoFields(on bool) *Query[E] {
	q.dirty()
	q.autoFields = &on
	return q
}

// autoFieldsOn reports whether EnableAutoFields(true) was called.
func (q *Query[E]) autoFieldsOn() bool { return q.autoFields != nil && *q.autoFields }

// autoFieldsOff reports whether EnableAutoFields(false) was called; then
// a joined contain is an entity even when every column read for it is
// NULL (ResultSetFactory::groupResult checks autoFields !== false).
func (q *Query[E]) autoFieldsOff() bool { return q.autoFields != nil && !*q.autoFields }

// setSelectField adds field under alias to fields, replacing a field with
// the same alias in its place, as PHP's array_merge replaces a string key.
func setSelectField(fields []selectField, alias string, value any) []selectField {
	for i := range fields {
		if fields[i].alias == alias {
			fields[i].value = value
			return fields
		}
	}
	return append(fields, selectField{alias: alias, value: value})
}

// selection returns the SELECT clause the query reads, in order,
// SelectQuery::_addDefaultFields: the selected fields (a table given to
// Select as its schema's columns, "<Alias>.<column>", expandSelection),
// followed by every column of the entity when nothing is selected or auto fields are on;
// then aliased as aliasFields does: a column without an alias is read as
// "<Alias>__<column>", and a later one with the same alias is dropped,
// while an explicit alias replaces an earlier field in its place.
func (q *Query[E]) selection(ctx context.Context, columns []field) ([]selectField, error) {
	entries, err := expandSelection(ctx, q.fields, q.table, q.table.alias, q.eager, q.noAutoAlias)
	if err != nil {
		return nil, err
	}
	if len(q.fields) == 0 || q.autoFieldsOn() {
		for _, f := range columns {
			entries = append(entries, selectField{value: f.column})
		}
	}
	if q.noAutoAlias {
		return entries, nil
	}
	return aliasFields(entries, q.table.alias), nil
}

// aliasFields aliases entries as SelectQuery::aliasFields does, a column
// without a table taking defaultAlias: "title" is read as
// "<defaultAlias>__title", "Tags.name" as "Tags__name"; a later unaliased
// entry with an alias seen before is dropped, an explicit alias replaces
// the earlier field in its place; SQL and expressions stay unaliased.
func aliasFields(entries []selectField, defaultAlias string) []selectField {
	out := make([]selectField, 0, len(entries))
	seen := map[string]int{}
	for _, e := range entries {
		explicit := e.alias != ""
		if !explicit {
			name, ok := e.value.(string)
			if !ok || !fieldName.MatchString(name) {
				out = append(out, e)
				continue
			}
			table, column, qualified := strings.Cut(name, ".")
			if !qualified {
				table, column = defaultAlias, name
			}
			e = selectField{alias: table + "__" + column, value: table + "." + column}
		}
		if i, ok := seen[e.alias]; ok {
			if explicit {
				out[i].value = e.value
			}
			continue
		}
		seen[e.alias] = len(out)
		out = append(out, e)
	}
	return out
}

// selectTargets maps each entry of the selection to the entity field it
// fills, as ResultSetFactory groups a row by alias: "<Alias>__<column>"
// of the query's own alias fills the column's field, an alias without
// "__" the column or virtual field of that name; a table an association
// join joined (matching) goes into _matchingData, a table a contain
// joined into the association's property (planContained); other aliases
// and unaliased SQL fill nothing. The column whose type converts the
// value is the one the alias or the selected field names. For a row, the
// same entries are keyed by column or alias, and another table's
// "<Alias>__<column>" goes into a map of its own under Alias (under
// "_matchingData" for a joined one, under the property for a contained
// one).
func (q *Query[E]) selectTargets(selection []selectField, st *joinState) ([]selectTarget, error) {
	attributes, err := attributesOf(reflect.TypeFor[E]())
	if err != nil {
		return nil, err
	}
	byName := make(map[string]*field, len(attributes))
	for i := range attributes {
		byName[attributes[i].column] = &attributes[i]
	}
	targets := make([]selectTarget, len(selection))
	prefix := q.table.alias + "__"
	for i, s := range selection {
		if ref, ok := st.translateCols[s.alias]; ok {
			targets[i] = selectTarget{translate: true}
			if ref.isLocale {
				ref.overlay.localeIdx = i
			} else {
				ref.overlay.cols[ref.colPos].idx = i
			}
			continue
		}
		switch {
		case s.alias == "" && q.noAutoAlias:
			// An unaliased query's column, bare or qualified by the
			// query's alias, fills its field (ResultSetFactory puts a
			// key without "__" under the default alias).
			if name, ok := s.value.(string); ok && fieldName.MatchString(name) {
				table, column, qualified := strings.Cut(name, ".")
				if !qualified {
					column = table
				}
				if !qualified || table == q.table.alias {
					targets[i] = selectTarget{f: byName[column], column: column, key: column}
				}
			}
		case s.alias == "":
		case strings.HasPrefix(s.alias, prefix):
			column := strings.TrimPrefix(s.alias, prefix)
			targets[i] = selectTarget{f: byName[column], column: column, key: column}
		case strings.Contains(s.alias, "__"):
			nest, key, _ := strings.Cut(s.alias, "__")
			targets[i] = selectTarget{nest: nest, key: key, match: st.matching[nest], join: st.contained[nest]}
		default:
			column := s.alias
			if name, ok := s.value.(string); ok && fieldName.MatchString(name) {
				table, c, qualified := strings.Cut(name, ".")
				if !qualified {
					column = name
				} else if table == q.table.alias {
					column = c
				}
			}
			targets[i] = selectTarget{f: byName[s.alias], column: column, key: s.alias}
		}
		if s.alias != "" && targets[i].match == nil && targets[i].nest == "" {
			targets[i].typ = returnType(s.value)
		}
	}
	return targets, nil
}

// fillTargets hydrates e from values, one per target; values of targets
// without a field are skipped.
func fillTargets(e any, targets []selectTarget, types *columnTypes, values []any) error {
	fields := make([]field, 0, len(targets))
	picked := make([]any, 0, len(targets))
	for i, t := range targets {
		if t.f == nil || t.translate {
			continue
		}
		f := *t.f
		f.column = t.column
		fields = append(fields, f)
		picked = append(picked, values[i])
	}
	return hydrate(e, fields, types, picked)
}

// SQL returns the SELECT statement the query runs, with CakePHP's named
// placeholders (":c0") for its values, SelectQuery::sql: names quoted for
// the connection's driver, Model.beforeFind dispatched first as when the
// query runs. Contained associations are read by queries of their own,
// which it does not show.
func (q *Query[E]) SQL(ctx context.Context) (string, error) {
	sq, err := q.builtQuery(ctx)
	if err != nil {
		return "", err
	}
	return sq.SQL(nil)
}
