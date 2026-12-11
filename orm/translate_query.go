package orm

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// translateQuerySetter is implemented by anyQuery[E] so TranslateBehavior can
// attach query hooks without widening the public AnyQuery interface.
type translateQuerySetter interface {
	setTranslate(tq *translateQuery)
	addPostLoad(fn func(ctx context.Context, results []any) error)
}

// translateQuery carries the per-query translation parameters configured by
// TranslateBehavior.beforeFind.
type translateQuery struct {
	behavior       *TranslateBehavior
	locale         string
	filterOverride *bool
}

// translateOverlay describes translated columns selected in a query and where
// to overlay them during scanning (main entity/row, contained-joined entity/row,
// or _matchingData entity/row).
type translateOverlay struct {
	join       *containedJoin
	match      *matchingAlias
	locale     string
	localeIdx  int
	allowEmpty bool
	cols       []translateOverlayCol
}

type translateOverlayCol struct {
	field string
	idx   int
}

type translateColRef struct {
	overlay  *translateOverlay
	colPos   int
	isLocale bool
}

func (tq *translateQuery) joinType() database.JoinType {
	if tq.filterOverride != nil {
		if *tq.filterOverride {
			return database.JoinInner
		}
		return database.JoinLeft
	}
	tq.behavior.mu.RLock()
	only := tq.behavior.OnlyTranslated
	tq.behavior.mu.RUnlock()
	if only {
		return database.JoinInner
	}
	return database.JoinLeft
}

// applyMain adds translation joins, ShadowTable WHERE/ORDER disambiguation, and
// overlay columns for the main query's table.
func (tq *translateQuery) applyMain(
	ctx context.Context,
	sq *database.SelectQuery,
	table AnyTable,
	mainAlias string,
	rawFields []selectField,
	autoFields *bool,
	targets *[]selectTarget,
	st *joinState,
) error {
	b := tq.behavior
	b.mu.RLock()
	strategy := b.Strategy
	tblName := b.TranslationTable
	refName := b.ReferenceName
	hasOneAlias := b.HasOneAlias
	disallowEmpty := b.DisallowEmptyTranslations
	onlyTranslated := b.OnlyTranslated
	b.mu.RUnlock()

	pkCol := b.primaryKey()
	selectAll := len(rawFields) == 0 || (autoFields != nil && *autoFields)
	selectedSet := selectedFieldSet(rawFields, mainAlias, *targets)
	joinKind := tq.joinType()

	if strategy == TranslateStrategyEAV {
		fields, err := b.TranslatedFields(ctx)
		if err != nil {
			return err
		}
		ov := &translateOverlay{
			locale:     tq.locale,
			localeIdx:  -1,
			allowEmpty: !disallowEmpty,
		}
		for _, f := range fields {
			joinAlias := mainAlias + "_" + f + "_translation"
			on := map[string]any{
				joinAlias + ".foreign_key": database.NewIdentifierExpression(mainAlias + "." + pkCol),
				joinAlias + ".model":       refName,
				joinAlias + ".field":       f,
				joinAlias + ".locale":      tq.locale,
			}
			if disallowEmpty {
				on[joinAlias+".content !="] = ""
			}
			sq.Join(joinKind, tblName, joinAlias, on)
			if selectAll || selectedSet[f] {
				colAlias := "__tr_m_" + strconv.Itoa(len(*targets))
				sq.SelectAs(colAlias, joinAlias+".content")
				idx := len(*targets)
				*targets = append(*targets, selectTarget{translate: true})
				ov.cols = append(ov.cols, translateOverlayCol{field: f, idx: idx})
			}
		}
		st.translateOverlays = append(st.translateOverlays, ov)
		return nil
	}

	// ShadowTable strategy
	translatedFields, err := b.TranslatedFields(ctx)
	if err != nil {
		return err
	}
	mainFields, err := b.mainTableFields(ctx)
	if err != nil {
		return err
	}
	translatedSet := make(map[string]bool, len(translatedFields))
	for _, f := range translatedFields {
		translatedSet[f] = true
	}
	mainSet := make(map[string]bool, len(mainFields))
	for _, f := range mainFields {
		mainSet[f] = true
	}

	var toSelect []string
	joinRequired := false
	if selectAll {
		toSelect = translatedFields
		joinRequired = true
	} else {
		for _, f := range translatedFields {
			if selectedSet[f] {
				toSelect = append(toSelect, f)
				joinRequired = true
			}
		}
	}

	orderNeed := disambiguateOrderClause(sq, hasOneAlias, mainAlias, translatedSet, mainSet)
	whereNeed := disambiguateWhereClause(sq, hasOneAlias, mainAlias, translatedSet, mainSet)
	filterNeed := onlyTranslated || (tq.filterOverride != nil && *tq.filterOverride)

	if !joinRequired && !orderNeed && !whereNeed && !filterNeed {
		return nil
	}

	on := map[string]any{
		hasOneAlias + ".id":     database.NewIdentifierExpression(mainAlias + "." + pkCol),
		hasOneAlias + ".locale": tq.locale,
	}
	sq.Join(joinKind, tblName, hasOneAlias, on)

	ov := &translateOverlay{
		locale:     tq.locale,
		localeIdx:  -1,
		allowEmpty: !disallowEmpty,
	}
	// Select shadow locale column
	locAlias := "__tr_ml_" + strconv.Itoa(len(*targets))
	sq.SelectAs(locAlias, hasOneAlias+".locale")
	ov.localeIdx = len(*targets)
	*targets = append(*targets, selectTarget{translate: true})

	for _, f := range toSelect {
		colAlias := "__tr_m_" + strconv.Itoa(len(*targets))
		sq.SelectAs(colAlias, hasOneAlias+"."+f)
		idx := len(*targets)
		*targets = append(*targets, selectTarget{translate: true})
		ov.cols = append(ov.cols, translateOverlayCol{field: f, idx: idx})
	}
	st.translateOverlays = append(st.translateOverlays, ov)
	return nil
}

// applyJoined adds translation joins and overlay columns for a joined
// BelongsTo, HasOne, or Matching target table.
func (tq *translateQuery) applyJoined(
	ctx context.Context,
	sq *database.SelectQuery,
	target AnyTable,
	alias string,
	m *matchingAlias,
	jc *containedJoin,
	n *joinNode,
	selected []selectField,
	autoFields bool,
	st *joinState,
) error {
	b := tq.behavior
	b.mu.RLock()
	strategy := b.Strategy
	tblName := b.TranslationTable
	refName := b.ReferenceName
	disallowEmpty := b.DisallowEmptyTranslations
	b.mu.RUnlock()

	pkCol := b.primaryKey()
	joinKind := tq.joinType()

	// Determine whether columns of this joined table are being hydrated.
	wantOverlay := jc != nil || !n.noFields
	selectAll := len(selected) == 0 || autoFields
	selectedSet := selectedFieldSet(selected, alias, nil)

	if st.translateCols == nil {
		st.translateCols = map[string]translateColRef{}
	}

	if strategy == TranslateStrategyEAV {
		fields, err := b.TranslatedFields(ctx)
		if err != nil {
			return err
		}
		var ov *translateOverlay
		if wantOverlay {
			ov = &translateOverlay{
				join:       jc,
				match:      m,
				locale:     tq.locale,
				localeIdx:  -1,
				allowEmpty: !disallowEmpty,
			}
			if jc != nil {
				ov.match = nil
			}
		}
		for _, f := range fields {
			joinAlias := alias + "_" + f + "_translation"
			on := map[string]any{
				joinAlias + ".foreign_key": database.NewIdentifierExpression(alias + "." + pkCol),
				joinAlias + ".model":       refName,
				joinAlias + ".field":       f,
				joinAlias + ".locale":      tq.locale,
			}
			if disallowEmpty {
				on[joinAlias+".content !="] = ""
			}
			sq.Join(joinKind, tblName, joinAlias, on)
			if ov != nil && (selectAll || selectedSet[f]) {
				colAlias := "__tr_j_" + strconv.Itoa(len(st.translateCols))
				colPos := len(ov.cols)
				ov.cols = append(ov.cols, translateOverlayCol{field: f, idx: -1})
				st.translateCols[colAlias] = translateColRef{overlay: ov, colPos: colPos}
				st.fields = append(st.fields, selectField{alias: colAlias, value: joinAlias + ".content"})
			}
		}
		if ov != nil {
			st.translateOverlays = append(st.translateOverlays, ov)
		}
		return nil
	}

	// ShadowTable strategy for joined target
	translatedFields, err := b.TranslatedFields(ctx)
	if err != nil {
		return err
	}
	joinAlias := alias + "Translation"
	var toSelect []string
	if selectAll {
		toSelect = translatedFields
	} else {
		for _, f := range translatedFields {
			if selectedSet[f] {
				toSelect = append(toSelect, f)
			}
		}
	}
	if !wantOverlay && joinKind != database.JoinInner {
		return nil
	}
	if wantOverlay && len(toSelect) == 0 && joinKind != database.JoinInner {
		return nil
	}

	on := map[string]any{
		joinAlias + ".id":     database.NewIdentifierExpression(alias + "." + pkCol),
		joinAlias + ".locale": tq.locale,
	}
	sq.Join(joinKind, tblName, joinAlias, on)

	if wantOverlay {
		ov := &translateOverlay{
			join:       jc,
			match:      m,
			locale:     tq.locale,
			localeIdx:  -1,
			allowEmpty: !disallowEmpty,
		}
		if jc != nil {
			ov.match = nil
		}
		locAlias := "__tr_jl_" + strconv.Itoa(len(st.translateCols))
		st.translateCols[locAlias] = translateColRef{overlay: ov, isLocale: true}
		st.fields = append(st.fields, selectField{alias: locAlias, value: joinAlias + ".locale"})
		for _, f := range toSelect {
			colAlias := "__tr_j_" + strconv.Itoa(len(st.translateCols))
			colPos := len(ov.cols)
			ov.cols = append(ov.cols, translateOverlayCol{field: f, idx: -1})
			st.translateCols[colAlias] = translateColRef{overlay: ov, colPos: colPos}
			st.fields = append(st.fields, selectField{alias: colAlias, value: joinAlias + "." + f})
		}
		st.translateOverlays = append(st.translateOverlays, ov)
	}
	return nil
}

// selectedFieldSet extracts column names belonging to mainAlias from raw select
// fields (and optionally already-resolved targets).
func selectedFieldSet(rawFields []selectField, mainAlias string, targets []selectTarget) map[string]bool {
	set := map[string]bool{}
	for _, sf := range rawFields {
		if s, ok := sf.value.(string); ok {
			if tbl, col, qualified := strings.Cut(s, "."); qualified {
				if tbl == mainAlias {
					set[col] = true
				}
			} else if fieldName.MatchString(s) {
				set[s] = true
			}
		}
		if sf.alias != "" && !strings.Contains(sf.alias, "__") {
			set[sf.alias] = true
		}
	}
	for _, t := range targets {
		if t.f != nil && !t.translate && t.column != "" {
			set[t.column] = true
		}
	}
	return set
}

// disambiguateWhereClause prefixes bare field names in sq's WHERE clause with
// hasOneAlias (for translated fields) or mainAlias (for main table fields).
// Reports whether any translated field was referenced.
func disambiguateWhereClause(sq *database.SelectQuery, hasOneAlias, mainAlias string, translated, main map[string]bool) bool {
	clause, err := sq.Clause(database.ClauseWhere)
	if err != nil || clause == nil {
		return false
	}
	expr, ok := clause.(*database.QueryExpression)
	if !ok || expr == nil {
		return false
	}
	joinRequired := false
	rewrite := func(name string) (string, bool) {
		if strings.Contains(name, ".") {
			if strings.HasPrefix(name, hasOneAlias+".") {
				joinRequired = true
			}
			return name, false
		}
		if translated[name] {
			joinRequired = true
			return hasOneAlias + "." + name, true
		}
		if main[name] {
			return mainAlias + "." + name, true
		}
		return name, false
	}
	var nodes []database.Expression
	expr.Traverse(func(x database.Expression) { nodes = append(nodes, x) })
	inSubquery := map[database.Expression]bool{}
	for _, x := range nodes {
		if sub, ok := x.(*database.SelectQuery); ok {
			sub.Traverse(func(y database.Expression) { inSubquery[y] = true })
		}
	}
	for _, x := range nodes {
		if inSubquery[x] {
			continue
		}
		switch f := x.(type) {
		case *database.ComparisonExpression:
			if s, ok := f.Field().(string); ok {
				if next, changed := rewrite(s); changed {
					f.SetField(next)
				}
			}
		case *database.BetweenExpression:
			if s, ok := f.Field().(string); ok {
				if next, changed := rewrite(s); changed {
					f.SetField(next)
				}
			}
		case *database.IdentifierExpression:
			if next, changed := rewrite(f.Identifier()); changed {
				f.SetIdentifier(next)
			}
		}
	}
	return joinRequired
}

// disambiguateOrderClause prefixes bare field names in sq's ORDER BY clause
// with hasOneAlias (for translated fields) or mainAlias (for main table fields).
// Reports whether any translated field was referenced.
func disambiguateOrderClause(sq *database.SelectQuery, hasOneAlias, mainAlias string, translated, main map[string]bool) bool {
	clause, err := sq.Clause(database.ClauseOrder)
	if err != nil || clause == nil {
		return false
	}
	ob, ok := clause.(*database.OrderByExpression)
	if !ok || ob == nil {
		return false
	}
	joinRequired := false
	changed := false
	type part struct {
		field string
		value any
	}
	var parts []part
	rewrite := func(name string) string {
		if strings.Contains(name, ".") {
			if strings.HasPrefix(name, hasOneAlias+".") {
				joinRequired = true
			}
			return name
		}
		if translated[name] {
			joinRequired = true
			changed = true
			return hasOneAlias + "." + name
		}
		if main[name] {
			changed = true
			return mainAlias + "." + name
		}
		return name
	}
	ob.EachPart(func(field string, value any) {
		if field != "" {
			parts = append(parts, part{field: rewrite(field), value: value})
			return
		}
		if oc, ok := value.(*database.OrderClauseExpression); ok {
			if s, ok := oc.Field().(string); ok {
				next := rewrite(s)
				if next != s {
					parts = append(parts, part{value: database.NewOrderClauseExpression(next, oc.Direction())})
					return
				}
			}
		}
		parts = append(parts, part{value: value})
	})
	if !changed {
		return joinRequired
	}
	sq.Reset(database.ClauseOrder)
	for _, p := range parts {
		if p.field != "" {
			sq.OrderBy(map[string]any{p.field: p.value})
		} else {
			sq.OrderBy(p.value)
		}
	}
	return joinRequired
}

// applyTranslateOverlaysEntity applies all translation overlays onto entity e
// (a pointer to the main entity struct) and its joined contained / matching
// entities.
func applyTranslateOverlaysEntity(e reflect.Value, overlays []*translateOverlay, values []any, mainTypes *columnTypes) error {
	for _, ov := range overlays {
		var target any
		var types *columnTypes
		switch {
		case ov.join != nil:
			target = followContainedEntity(e, ov.join)
			types = ov.join.m.types
		case ov.match != nil:
			target = followMatchingEntity(e.Elem(), ov.match.name)
			types = ov.match.types
		default:
			target = e.Interface()
			types = mainTypes
		}
		if target == nil {
			continue
		}
		loc := ov.locale
		if ov.localeIdx >= 0 && ov.localeIdx < len(values) && values[ov.localeIdx] != nil {
			if s, err := rowValue(nil, "", values[ov.localeIdx]); err == nil {
				if str, ok := s.(string); ok && str != "" {
					loc = str
				}
			}
		}
		for _, c := range ov.cols {
			if c.idx < 0 || c.idx >= len(values) {
				continue
			}
			raw := values[c.idx]
			if raw == nil {
				continue
			}
			val, err := rowValue(types, c.field, raw)
			if err != nil {
				return err
			}
			if !ov.allowEmpty {
				if s, ok := val.(string); ok && s == "" {
					continue
				}
			}
			if err := setTranslatedEntityField(target, c.field, val); err != nil {
				return err
			}
		}
		if ct, ok := target.(cleanTranslatable); ok {
			ct.setLocaleClean(loc)
		}
	}
	return nil
}

// applyTranslateOverlaysRow applies all translation overlays onto an unhydrated
// row map and its joined contained / matching maps.
func applyTranslateOverlaysRow(row map[string]any, overlays []*translateOverlay, values []any, mainTypes *columnTypes) error {
	for _, ov := range overlays {
		var target map[string]any
		var types *columnTypes
		switch {
		case ov.join != nil:
			target = followContainedRow(row, ov.join)
			types = ov.join.m.types
		case ov.match != nil:
			if m, ok := row[MatchingProperty].(map[string]any); ok {
				target, _ = m[ov.match.name].(map[string]any)
			}
			types = ov.match.types
		default:
			target = row
			types = mainTypes
		}
		if target == nil {
			continue
		}
		loc := ov.locale
		if ov.localeIdx >= 0 && ov.localeIdx < len(values) && values[ov.localeIdx] != nil {
			if s, err := rowValue(nil, "", values[ov.localeIdx]); err == nil {
				if str, ok := s.(string); ok && str != "" {
					loc = str
				}
			}
		}
		for _, c := range ov.cols {
			if c.idx < 0 || c.idx >= len(values) {
				continue
			}
			raw := values[c.idx]
			if raw == nil {
				continue
			}
			val, err := rowValue(types, c.field, raw)
			if err != nil {
				return err
			}
			if !ov.allowEmpty {
				if s, ok := val.(string); ok && s == "" {
					continue
				}
			}
			target[c.field] = val
		}
		target["_locale"] = loc
	}
	return nil
}

func followContainedEntity(e reflect.Value, jc *containedJoin) any {
	var chain []*containedJoin
	for c := jc; c != nil; c = c.parent {
		chain = append(chain, c)
	}
	slices.Reverse(chain)
	v := e
	for _, c := range chain {
		if v.Kind() != reflect.Pointer || v.IsNil() {
			return nil
		}
		v = v.Elem().FieldByIndex(c.property)
		if v.Kind() != reflect.Pointer || v.IsNil() {
			return nil
		}
	}
	return v.Interface()
}

func followContainedRow(row map[string]any, jc *containedJoin) map[string]any {
	var chain []*containedJoin
	for c := jc; c != nil; c = c.parent {
		chain = append(chain, c)
	}
	slices.Reverse(chain)
	cur := row
	for _, c := range chain {
		next, ok := cur[c.name].(map[string]any)
		if !ok || next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

func followMatchingEntity(e reflect.Value, alias string) any {
	info := infoOf(e.Type())
	if info.err != nil || info.matching == nil {
		return nil
	}
	holder := e.FieldByIndex(info.matching.index)
	sf, ok := matchingSlot(holder.Type(), alias)
	if !ok {
		return nil
	}
	fv := holder.FieldByIndex(sf.Index)
	if fv.Kind() != reflect.Pointer || fv.IsNil() {
		return nil
	}
	return fv.Interface()
}

// setTranslatedEntityField assigns val to entity's column or virtual field
// without marking the entity dirty (preserving clean state or dirtiness of
// unrelated fields).
func setTranslatedEntityField(entity any, fieldName string, val any) error {
	rv := reflect.ValueOf(entity)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return nil
	}
	attrs, err := attributesOf(rv.Elem().Type())
	if err != nil {
		return err
	}
	for _, a := range attrs {
		if a.column != fieldName {
			continue
		}
		if err := assign(rv.Elem().FieldByIndex(a.index), val); err != nil {
			return fmt.Errorf("translation field %s: %w", fieldName, err)
		}
		if d, ok := entity.(DirtyTracker); ok {
			d.SetDirty(fieldName, false)
		}
		return nil
	}
	return nil
}

// runJoinedPostLoad runs postLoad callbacks (such as FindTranslations) on the
// entities/rows populated by a joined BelongsTo/HasOne contain.
func runJoinedPostLoad(ctx context.Context, jc *containedJoin, sources []any, fns []func(ctx context.Context, results []any) error) error {
	var targets []any
	for _, src := range sources {
		if row, ok := src.(map[string]any); ok {
			if m := followContainedRow(row, jc); m != nil {
				targets = append(targets, m)
			}
			continue
		}
		if ent := followContainedEntity(reflect.ValueOf(src), jc); ent != nil {
			targets = append(targets, ent)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	for _, fn := range fns {
		if err := fn(ctx, targets); err != nil {
			return err
		}
	}
	return nil
}

// loadTranslations fetches all (or locale-filtered) translations for results
// and attaches them under "_translations".
func (b *TranslateBehavior) loadTranslations(ctx context.Context, results []any, locales []string) error {
	if len(results) == 0 {
		return nil
	}
	pkCol := b.primaryKey()
	keys := make([]any, 0, len(results))
	keyStrs := make([]string, len(results))
	seen := map[string]bool{}
	for i, res := range results {
		kv := sourceValue(res, pkCol)
		if kv == nil {
			continue
		}
		ks := keyOf(kv)
		keyStrs[i] = ks
		if !seen[ks] {
			seen[ks] = true
			keys = append(keys, kv)
		}
	}
	if len(keys) == 0 {
		return nil
	}

	conn, err := b.TranslationConnectionValue()
	if err != nil {
		return err
	}
	b.mu.RLock()
	strategy := b.Strategy
	tbl := b.TranslationTable
	refName := b.ReferenceName
	disallowEmpty := b.DisallowEmptyTranslations
	b.mu.RUnlock()

	// grouped: keyStr -> locale -> field -> value
	grouped := map[string]map[string]map[string]any{}

	if strategy == TranslateStrategyEAV {
		sq := conn.SelectQuery().
			Select("foreign_key", "locale", "field", "content").
			From(tbl).
			Where(map[string]any{
				"model":          refName,
				"foreign_key IN": keys,
			})
		if len(locales) > 0 {
			sq.Where(map[string]any{"locale IN": locales})
		}
		if disallowEmpty {
			sq.Where(map[string]any{"content !=": ""})
		}
		stmt, err := sq.Execute(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for {
			row, err := stmt.FetchNum()
			if err != nil {
				return err
			}
			if row == nil {
				break
			}
			fkStr := keyOf(row[0])
			loc, _ := rowValue(nil, "", row[1])
			fld, _ := rowValue(nil, "", row[2])
			val, _ := rowValue(nil, "", row[3])
			locStr, _ := loc.(string)
			fldStr, _ := fld.(string)
			if grouped[fkStr] == nil {
				grouped[fkStr] = map[string]map[string]any{}
			}
			if grouped[fkStr][locStr] == nil {
				grouped[fkStr][locStr] = map[string]any{}
			}
			grouped[fkStr][locStr][fldStr] = val
		}
	} else {
		dialect, err := schema.NewDialect(conn)
		if err != nil {
			return err
		}
		tableSchema, err := dialect.Describe(ctx, tbl)
		if err != nil {
			return err
		}
		cols := tableSchema.Columns()
		sel := make([]any, len(cols))
		for i, c := range cols {
			sel[i] = c
		}
		sq := conn.SelectQuery().
			Select(sel...).
			From(tbl).
			Where(map[string]any{"id IN": keys})
		if len(locales) > 0 {
			sq.Where(map[string]any{"locale IN": locales})
		}
		stmt, err := sq.Execute(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		idIdx, locIdx := -1, -1
		for i, c := range cols {
			switch c {
			case "id":
				idIdx = i
			case "locale":
				locIdx = i
			}
		}
		for {
			row, err := stmt.FetchNum()
			if err != nil {
				return err
			}
			if row == nil {
				break
			}
			if idIdx < 0 || locIdx < 0 {
				continue
			}
			idStr := keyOf(row[idIdx])
			loc, _ := rowValue(nil, "", row[locIdx])
			locStr, _ := loc.(string)
			if grouped[idStr] == nil {
				grouped[idStr] = map[string]map[string]any{}
			}
			if grouped[idStr][locStr] == nil {
				grouped[idStr][locStr] = map[string]any{}
			}
			for i, c := range cols {
				if c == "id" || c == "locale" {
					continue
				}
				val, _ := rowValue(nil, "", row[i])
				grouped[idStr][locStr][c] = val
			}
		}
	}

	for i, res := range results {
		ks := keyStrs[i]
		byLoc := grouped[ks]
		if rowMap, ok := res.(map[string]any); ok {
			if len(byLoc) == 0 {
				if _, exists := rowMap["_translations"]; !exists {
					rowMap["_translations"] = map[string]map[string]any{}
				}
				continue
			}
			trRows := make(map[string]map[string]any, len(byLoc))
			for loc, fields := range byLoc {
				m := make(map[string]any, len(fields)+1)
				for f, v := range fields {
					m[f] = v
				}
				m["locale"] = loc
				trRows[loc] = m
			}
			rowMap["_translations"] = trRows
			continue
		}

		ct, ok := res.(cleanTranslatable)
		if !ok {
			continue
		}
		if len(byLoc) == 0 {
			if tr, ok := res.(Translatable); ok && tr.Translations() != nil {
				continue
			}
			ct.setTranslationsClean(map[string]any{})
			continue
		}
		elemType := reflect.TypeOf(res).Elem()
		trEntities := make(map[string]any, len(byLoc))
		for loc, fields := range byLoc {
			trPtr := reflect.New(elemType)
			trEnt := trPtr.Interface()
			for f, v := range fields {
				if v == nil {
					continue
				}
				if err := setTranslatedEntityField(trEnt, f, v); err != nil {
					return err
				}
			}
			// If the struct has a "locale" column/virtual field, populate it too.
			_ = setTranslatedEntityField(trEnt, "locale", loc)
			if trCT, ok := trEnt.(cleanTranslatable); ok {
				trCT.setLocaleClean(loc)
			}
			if d, ok := trEnt.(DirtyTracker); ok {
				d.Clean()
			}
			trEntities[loc] = trEnt
		}
		ct.setTranslationsClean(trEntities)
	}
	return nil
}
