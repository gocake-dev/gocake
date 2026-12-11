package orm

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/utility"
)

// TranslateStrategy selects how TranslateBehavior stores and reads translations.
type TranslateStrategy string

const (
	// TranslateStrategyShadowTable stores translations in a dedicated per-table
	// shadow table (e.g. articles_translations with columns id, locale, and
	// each translated column). This is the default in CakePHP 5.
	TranslateStrategyShadowTable TranslateStrategy = "shadow"
	// TranslateStrategyEAV stores translations in a shared Entity-Attribute-Value
	// table (default i18n with columns id, locale, model, foreign_key, field, content).
	TranslateStrategyEAV TranslateStrategy = "eav"
)

// TranslateFindOptions configures TranslateBehavior's "translations" finder.
type TranslateFindOptions struct {
	Locales []string
}

// TranslateBehavior translates dynamic record columns by storing translations
// in either a dedicated shadow table (default) or a shared EAV i18n table,
// porting CakePHP 5's TranslateBehavior with ShadowTableStrategy and EavStrategy.
//
// Attach it with Table.AddBehavior("Translate", &orm.TranslateBehavior{...}).
type TranslateBehavior struct {
	// Strategy selects ShadowTable (default) or EAV.
	Strategy TranslateStrategy
	// Fields lists the columns to translate. Required for EAV; when empty for
	// ShadowTable, fields are auto-detected from the shadow table's schema
	// excluding "id" and "locale".
	Fields []string
	// DefaultLocale is the locale stored directly on the primary table.
	// When empty and NoDefaultLocale is false, defaults to i18n.DefaultLocale().
	DefaultLocale string
	// NoDefaultLocale disables default-locale storage on the primary table
	// (CakePHP's 'defaultLocale' => ''): all locales are stored in the
	// translation table.
	NoDefaultLocale bool
	// ReferenceName is the model name stored in EAV's "model" column, or used
	// to derive the default shadow table name ("<ReferenceName>Translations").
	// Defaults to CamelCase of the table name (or the table alias).
	ReferenceName string
	// Plugin is an optional plugin prefix (e.g. "SomeRandomPlugin") mirrored
	// into the default shadow TranslationTableAlias ("Plugin.NameTranslations").
	Plugin string
	// TranslationTable is the SQL table name for translations.
	// Defaults to "i18n" for EAV, or "<reference>_translations" for ShadowTable.
	TranslationTable string
	// TranslationTableAlias overrides the logical alias of the translation
	// table (default "I18n" for EAV, "<ReferenceName>Translations" for ShadowTable).
	TranslationTableAlias string
	// HasOneAlias overrides the shadow-table hasOne join alias (default
	// "<MainAlias>Translation").
	HasOneAlias string
	// TranslationConnection optionally supplies a separate database connection
	// for the translation table (defaults to the bound table's connection).
	TranslationConnection *database.Connection
	// DisallowEmptyTranslations mirrors CakePHP's 'allowEmptyTranslations' => false:
	// empty string "" translations are ignored on read and stripped on save.
	DisallowEmptyTranslations bool
	// OnlyTranslated restricts finds to rows that have a translation for the
	// active locale (INNER JOIN).
	OnlyTranslated bool
	// JoinStrategy is the strategy used for find("translations") ("subquery"
	// by default, or "select").
	JoinStrategy Strategy
	// Validator is the name of the validator on the bound table used when
	// marshalling "_translations" ("" skips validation, matching CakePHP's
	// default 'validator' => false; "default" uses the table's default validator).
	Validator string

	mu            sync.RWMutex
	table         AnyTable
	locale        string
	defaultLocale string
	fields        []string
	mainFields    []string
}

// InitializeBehavior binds the behavior to table, Behavior::initialize.
func (b *TranslateBehavior) InitializeBehavior(table AnyTable) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.table = table
	if b.Strategy == "" {
		b.Strategy = TranslateStrategyShadowTable
	}
	if b.JoinStrategy == "" {
		b.JoinStrategy = StrategySubquery
	}
	if b.NoDefaultLocale {
		b.defaultLocale = ""
	} else if b.DefaultLocale != "" {
		b.defaultLocale = b.DefaultLocale
	} else {
		b.defaultLocale = i18n.DefaultLocale()
	}

	if b.ReferenceName == "" {
		name := table.TableName()
		if name == "" {
			name = table.Alias()
		}
		b.ReferenceName = utility.Camelize(name, "_")
	}

	if b.Strategy == TranslateStrategyEAV {
		if b.TranslationTable == "" {
			b.TranslationTable = "i18n"
		}
		if b.TranslationTableAlias == "" {
			if b.TranslationTable == "i18n" {
				b.TranslationTableAlias = "I18n"
			} else {
				b.TranslationTableAlias = utility.Camelize(b.TranslationTable, "_")
			}
		}
	} else {
		if b.TranslationTableAlias == "" {
			prefix := ""
			if b.Plugin != "" {
				prefix = b.Plugin + "."
			}
			b.TranslationTableAlias = prefix + b.ReferenceName + "Translations"
		}
		if b.TranslationTable == "" {
			b.TranslationTable = utility.Underscore(b.ReferenceName) + "_translations"
		}
		if b.HasOneAlias == "" {
			b.HasOneAlias = table.Alias() + "Translation"
		}
	}

	if len(b.Fields) > 0 {
		b.fields = slices.Clone(b.Fields)
	} else {
		b.fields = nil
	}
	b.mainFields = nil
	return nil
}

// SetLocale sets the locale used for subsequent find and save operations on
// the bound table. Passing "" clears the override and falls back to
// i18n.GetLocale().
func (b *TranslateBehavior) SetLocale(locale string) *TranslateBehavior {
	b.mu.Lock()
	b.locale = locale
	b.mu.Unlock()
	return b
}

// Locale returns the active locale: the override from SetLocale if non-empty,
// otherwise i18n.GetLocale() with any "@..." options stripped.
func (b *TranslateBehavior) Locale() string {
	b.mu.RLock()
	loc := b.locale
	b.mu.RUnlock()
	if loc != "" {
		return loc
	}
	g := i18n.GetLocale()
	if base, _, ok := strings.Cut(g, "@"); ok {
		return base
	}
	return g
}

// DefaultLocaleValue returns the resolved default locale ("" when disabled).
func (b *TranslateBehavior) DefaultLocaleValue() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.defaultLocale
}

// ReferenceNameValue returns the resolved reference name.
func (b *TranslateBehavior) ReferenceNameValue() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.ReferenceName
}

// TranslationTableName returns the resolved SQL name of the translation table.
func (b *TranslateBehavior) TranslationTableName() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.TranslationTable
}

// TranslationTableAliasName returns the resolved alias of the translation table.
func (b *TranslateBehavior) TranslationTableAliasName() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.TranslationTableAlias
}

// HasOneAliasName returns the resolved shadow-table hasOne alias.
func (b *TranslateBehavior) HasOneAliasName() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.HasOneAlias
}

// MainTableAlias returns the alias of the bound table.
func (b *TranslateBehavior) MainTableAlias() string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.table == nil {
		return ""
	}
	return b.table.Alias()
}

// JoinStrategyValue returns the configured strategy for find("translations").
func (b *TranslateBehavior) JoinStrategyValue() Strategy {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.JoinStrategy
}

// TranslationConnectionValue returns the connection used for translation reads and writes.
func (b *TranslateBehavior) TranslationConnectionValue() (*database.Connection, error) {
	b.mu.RLock()
	c := b.TranslationConnection
	t := b.table
	b.mu.RUnlock()
	if c != nil {
		return c, nil
	}
	if t == nil {
		return nil, fmt.Errorf("orm: TranslateBehavior is not initialized")
	}
	return t.Connection()
}

// TranslatedFields returns the configured (or, for ShadowTable, auto-detected)
// list of translated fields.
func (b *TranslateBehavior) TranslatedFields(ctx context.Context) ([]string, error) {
	b.mu.RLock()
	if len(b.fields) > 0 || b.Strategy == TranslateStrategyEAV {
		out := slices.Clone(b.fields)
		b.mu.RUnlock()
		return out, nil
	}
	tblName := b.TranslationTable
	b.mu.RUnlock()

	conn, err := b.TranslationConnectionValue()
	if err != nil {
		return nil, err
	}
	dialect, err := schema.NewDialect(conn)
	if err != nil {
		return nil, err
	}
	tbl, err := dialect.Describe(ctx, tblName)
	if err != nil {
		return nil, err
	}
	cols := tbl.Columns()
	fields := make([]string, 0, len(cols))
	for _, col := range cols {
		if col == "id" || col == "locale" {
			continue
		}
		fields = append(fields, col)
	}
	b.mu.Lock()
	b.fields = fields
	b.mu.Unlock()
	return slices.Clone(fields), nil
}

// mainTableFields returns the cached schema column names of the bound table.
func (b *TranslateBehavior) mainTableFields(ctx context.Context) ([]string, error) {
	b.mu.RLock()
	if len(b.mainFields) > 0 {
		out := slices.Clone(b.mainFields)
		b.mu.RUnlock()
		return out, nil
	}
	t := b.table
	b.mu.RUnlock()

	cols, err := t.Columns(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.Name
	}
	b.mu.Lock()
	b.mainFields = out
	b.mu.Unlock()
	return slices.Clone(out), nil
}

// TranslationField returns the fully aliased column name for field in the
// current locale, TranslateBehavior::translationField.
func (b *TranslateBehavior) TranslationField(field string) string {
	b.mu.RLock()
	t := b.table
	defLoc := b.defaultLocale
	strategy := b.Strategy
	hasOne := b.HasOneAlias
	b.mu.RUnlock()

	if b.Locale() == defLoc {
		return t.AliasField(field)
	}
	fields, err := b.TranslatedFields(context.Background())
	if err == nil && slices.Contains(fields, field) {
		if strategy == TranslateStrategyEAV {
			return t.Alias() + "_" + field + "_translation.content"
		}
		return hasOne + "." + field
	}
	return t.AliasField(field)
}

var _ event.Subscriber = (*TranslateBehavior)(nil)

// ImplementedEvents returns the event bindings TranslateBehavior subscribes to.
func (b *TranslateBehavior) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind(EventBeforeFind, event.Func(b.HandleEvent)),
		event.Bind(EventBeforeMarshal, event.Func(b.HandleEvent)),
		event.Bind(EventBeforeSave, event.Func(b.HandleEvent)),
		event.Bind(EventAfterSave, event.Func(b.HandleEvent)),
		event.Bind(EventAfterDelete, event.Func(b.HandleEvent)),
	}
}

// FindTranslations is the "translations" custom finder,
// TranslateBehavior::findTranslations. It loads all translations (or only
// those matching the given locales) into each entity's "_translations" map.
func (b *TranslateBehavior) FindTranslations(q AnyQuery, args ...any) (AnyQuery, error) {
	locales := parseTranslateLocales(args)
	setter, ok := q.(translateQuerySetter)
	if !ok {
		return q, nil
	}
	setter.addPostLoad(func(ctx context.Context, results []any) error {
		return b.loadTranslations(ctx, results, locales)
	})
	return q, nil
}

func parseTranslateLocales(args []any) []string {
	var out []string
	for _, a := range args {
		switch v := a.(type) {
		case TranslateFindOptions:
			out = append(out, v.Locales...)
		case *TranslateFindOptions:
			if v != nil {
				out = append(out, v.Locales...)
			}
		case []string:
			out = append(out, v...)
		case string:
			if v != "" {
				out = append(out, v)
			}
		case map[string]any:
			if locs, ok := v["locales"]; ok {
				out = append(out, parseTranslateLocales([]any{locs})...)
			}
		}
	}
	return out
}

// HandleEvent dispatches TranslateBehavior's model callbacks.
func (b *TranslateBehavior) HandleEvent(ctx context.Context, ev *event.Event) error {
	switch ev.Name() {
	case EventBeforeMarshal:
		return b.beforeMarshal(ev)
	case EventBeforeFind:
		return b.beforeFind(ev)
	case EventBeforeSave:
		return b.beforeSave(ctx, ev)
	case EventAfterSave:
		return b.afterSave(ctx, ev)
	case EventAfterDelete:
		return b.afterDelete(ctx, ev)
	}
	return nil
}

// beforeMarshal hoists fields for the default locale under "_translations" to
// the root of the data map, TranslateBehavior::beforeMarshal.
func (b *TranslateBehavior) beforeMarshal(ev *event.Event) error {
	if eo, ok := ev.Data("options").(*MarshalEventOptions); ok && !eo.Translations {
		return nil
	}
	defLoc := b.DefaultLocaleValue()
	if defLoc == "" {
		return nil
	}
	data, ok := ev.Data("data").(map[string]any)
	if !ok {
		return nil
	}
	trMap, ok := data["_translations"].(map[string]any)
	if !ok {
		return nil
	}
	defData, ok := trMap[defLoc].(map[string]any)
	if !ok {
		return nil
	}
	for k, v := range defData {
		data[k] = v
	}
	delete(trMap, defLoc)
	return nil
}

// beforeFind attaches translation joins and row overlay configuration to the
// query when the effective locale differs from the default locale.
func (b *TranslateBehavior) beforeFind(ev *event.Event) error {
	qAny := ev.Data("query")
	var setter translateQuerySetter
	switch qv := qAny.(type) {
	case translateQuerySetter:
		setter = qv
	case interface{ Any() AnyQuery }:
		setter, _ = qv.Any().(translateQuerySetter)
	}
	if setter == nil {
		return nil
	}
	opts, _ := ev.Data("options").(map[string]any)
	locale := b.Locale()
	if v, ok := opts["locale"].(string); ok && v != "" {
		locale = v
	}
	if locale == b.DefaultLocaleValue() {
		return nil
	}
	var filterOverride *bool
	if v, ok := opts["filterByCurrentLocale"].(bool); ok {
		filterOverride = &v
	}
	setter.setTranslate(&translateQuery{
		behavior:       b,
		locale:         locale,
		filterOverride: filterOverride,
	})
	return nil
}

type translateSaveKey struct {
	behavior *TranslateBehavior
	entity   any
}

// stagedTranslations holds pending translation writes prepared in beforeSave
// and persisted in afterSave (inside the same transaction).
type stagedTranslations struct {
	// byLocale maps locale -> (field -> value)
	byLocale map[string]map[string]any
}

func (b *TranslateBehavior) beforeSave(ctx context.Context, ev *event.Event) error {
	entity := ev.Data("entity")
	if entity == nil {
		return nil
	}
	isNew, _ := ev.Data("isNew").(bool)

	entityLocale := ""
	if tr, ok := entity.(Translatable); ok {
		entityLocale = tr.Locale()
	}
	locale := b.Locale()
	if entityLocale != "" {
		locale = entityLocale
	}

	translatedFields, err := b.TranslatedFields(ctx)
	if err != nil {
		return err
	}

	b.mu.RLock()
	disallowEmpty := b.DisallowEmptyTranslations
	defLoc := b.defaultLocale
	b.mu.RUnlock()

	if disallowEmpty {
		unsetEmptyFields(entity, translatedFields)
	}

	staged := map[string]map[string]any{}

	// 1. Collect dirty fields from entity._translations.
	if tr, ok := entity.(Translatable); ok {
		trMap := tr.Translations()
		for lang, trEnt := range trMap {
			if trEnt == nil {
				continue
			}
			vals := extractDirtyFields(trEnt, translatedFields)
			if len(vals) == 0 {
				continue
			}
			if staged[lang] == nil {
				staged[lang] = map[string]any{}
			}
			maps.Copy(staged[lang], vals)
		}
	}

	hasBundled := len(staged) > 0

	// 2. If in default locale:
	//    - root dirty fields stay on the primary table
	//    - if isNew && hasBundled && no root columns would be inserted, mark
	//      translatedFields dirty so the root row still inserts.
	if locale == defLoc {
		if !hasBundled {
			return nil
		}
		if isNew && !hasAnyDirtyColumn(entity, b.table.PrimaryKey(), isNew, nil) {
			if d, ok := entity.(DirtyTracker); ok {
				for _, f := range translatedFields {
					d.SetDirty(f, true)
				}
			}
		}
		putCallbackState(ctx, translateSaveKey{behavior: b, entity: entity}, &stagedTranslations{byLocale: staged})
		return nil
	}

	// 3. Non-default locale: extract dirty translated fields on the root entity.
	rootVals := extractRootDirtyFields(entity, translatedFields, isNew)
	// When both root fields and bundled _translations are present on an entity
	// without an explicit non-default _locale (e.g. defaultLocale hoisted from
	// _translations while global locale differs), persist root fields on the
	// primary table and save only the bundled _translations (matching CakePHP's
	// `if ($fields && $bundled) return;`).
	if len(rootVals) == 0 || (hasBundled && entityLocale == "") {
		if !hasBundled {
			return nil
		}
		if len(rootVals) == 0 && isNew && !hasAnyDirtyColumn(entity, b.table.PrimaryKey(), isNew, nil) {
			if d, ok := entity.(DirtyTracker); ok {
				for _, f := range translatedFields {
					d.SetDirty(f, true)
				}
			}
		}
		putCallbackState(ctx, translateSaveKey{behavior: b, entity: entity}, &stagedTranslations{byLocale: staged})
		return nil
	}

	if staged[locale] == nil {
		staged[locale] = map[string]any{}
	}
	for f, v := range rootVals {
		staged[locale][f] = v
	}

	skipCols := make([]string, 0, len(rootVals))
	for f := range rootVals {
		skipCols = append(skipCols, f)
	}

	// Suppress writing non-default-locale translated fields to the primary table.
	// On INSERT, only suppress if at least one non-skipped column remains to insert
	// (otherwise the INSERT would abort with zero columns).
	if !isNew || hasAnyDirtyColumn(entity, b.table.PrimaryKey(), isNew, skipCols) {
		putSkipColumns(ctx, entity, skipCols)
	}
	if d, ok := entity.(DirtyTracker); ok {
		for _, f := range skipCols {
			d.SetDirty(f, false)
		}
	}
	if ct, ok := entity.(cleanTranslatable); ok {
		ct.setLocaleClean(locale)
	}

	putCallbackState(ctx, translateSaveKey{behavior: b, entity: entity}, &stagedTranslations{byLocale: staged})
	return nil
}

func (b *TranslateBehavior) afterSave(ctx context.Context, ev *event.Event) error {
	entity := ev.Data("entity")
	if entity == nil {
		return nil
	}
	raw := takeCallbackState(ctx, translateSaveKey{behavior: b, entity: entity})
	st, ok := raw.(*stagedTranslations)
	if !ok || st == nil || len(st.byLocale) == 0 {
		return nil
	}

	pkCol := b.primaryKey()
	pkVal, ok := ColumnValue(entity, pkCol)
	if !ok || pkVal == nil || isZero(pkVal) {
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
	b.mu.RUnlock()

	locales := make([]string, 0, len(st.byLocale))
	for lang := range st.byLocale {
		locales = append(locales, lang)
	}
	slices.Sort(locales)

	if strategy == TranslateStrategyEAV {
		for _, lang := range locales {
			fieldMap := st.byLocale[lang]
			fieldNames := make([]string, 0, len(fieldMap))
			for f := range fieldMap {
				fieldNames = append(fieldNames, f)
			}
			slices.Sort(fieldNames)

			for _, f := range fieldNames {
				val := fieldMap[f]
				existingID, found, err := findEAVRowID(ctx, conn, tbl, refName, pkVal, lang, f)
				if err != nil {
					return err
				}
				if found {
					if _, err := conn.UpdateQuery(tbl).
						Set("content", val).
						Where(map[string]any{"id": existingID}).
						Execute(ctx); err != nil {
						return err
					}
				} else {
					if _, err := conn.InsertQuery(tbl).
						Insert("locale", "model", "foreign_key", "field", "content").
						Values(map[string]any{
							"locale":      lang,
							"model":       refName,
							"foreign_key": pkVal,
							"field":       f,
							"content":     val,
						}).
						Execute(ctx); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}

	// ShadowTable strategy
	for _, lang := range locales {
		fieldMap := st.byLocale[lang]
		if len(fieldMap) == 0 {
			continue
		}
		exists, err := shadowRowExists(ctx, conn, tbl, pkVal, lang)
		if err != nil {
			return err
		}
		fieldNames := make([]string, 0, len(fieldMap))
		for f := range fieldMap {
			fieldNames = append(fieldNames, f)
		}
		slices.Sort(fieldNames)

		if exists {
			uq := conn.UpdateQuery(tbl)
			for _, f := range fieldNames {
				uq.Set(f, fieldMap[f])
			}
			if _, err := uq.Where(map[string]any{"id": pkVal, "locale": lang}).Execute(ctx); err != nil {
				return err
			}
		} else {
			cols := make([]any, 0, len(fieldNames)+2)
			vals := make(map[string]any, len(fieldNames)+2)
			cols = append(cols, "id", "locale")
			vals["id"] = pkVal
			vals["locale"] = lang
			for _, f := range fieldNames {
				cols = append(cols, f)
				vals[f] = fieldMap[f]
			}
			if _, err := conn.InsertQuery(tbl).Insert(cols...).Values(vals).Execute(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *TranslateBehavior) afterDelete(ctx context.Context, ev *event.Event) error {
	entity := ev.Data("entity")
	if entity == nil {
		return nil
	}
	pkCol := b.primaryKey()
	pkVal, ok := ColumnValue(entity, pkCol)
	if !ok || pkVal == nil || isZero(pkVal) {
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
	b.mu.RUnlock()

	if strategy == TranslateStrategyEAV {
		_, err = conn.DeleteQuery(tbl).
			Where(map[string]any{"model": refName, "foreign_key": pkVal}).
			Execute(ctx)
		return err
	}
	_, err = conn.DeleteQuery(tbl).
		Where(map[string]any{"id": pkVal}).
		Execute(ctx)
	return err
}

func (b *TranslateBehavior) primaryKey() string {
	b.mu.RLock()
	t := b.table
	b.mu.RUnlock()
	if t != nil {
		if pk := t.PrimaryKey(); len(pk) > 0 {
			return pk[0]
		}
	}
	return "id"
}

func findEAVRowID(ctx context.Context, conn *database.Connection, tbl, model string, fk any, locale, field string) (any, bool, error) {
	stmt, err := conn.SelectQuery().
		Select("id").
		From(tbl).
		Where(map[string]any{
			"model":       model,
			"foreign_key": fk,
			"locale":      locale,
			"field":       field,
		}).
		Limit(1).
		Execute(ctx)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = stmt.Close() }()
	row, err := stmt.FetchNum()
	if err != nil || row == nil || len(row) == 0 {
		return nil, false, err
	}
	return row[0], true, nil
}

func shadowRowExists(ctx context.Context, conn *database.Connection, tbl string, id any, locale string) (bool, error) {
	stmt, err := conn.SelectQuery().
		Select("id").
		From(tbl).
		Where(map[string]any{"id": id, "locale": locale}).
		Limit(1).
		Execute(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = stmt.Close() }()
	row, err := stmt.FetchNum()
	if err != nil || row == nil {
		return false, err
	}
	return true, nil
}

// unsetEmptyFields strips empty ("") and nil translated fields from
// entity._translations, removing locales that become completely empty,
// TranslateStrategyTrait::unsetEmptyFields.
func unsetEmptyFields(entity any, fields []string) {
	tr, ok := entity.(Translatable)
	if !ok {
		return
	}
	trMap := tr.Translations()
	if len(trMap) == 0 {
		return
	}
	kept := make(map[string]any, len(trMap))
	for lang, trEnt := range trMap {
		if trEnt == nil {
			continue
		}
		hasNonEmpty := false
		d, hasDirty := trEnt.(DirtyTracker)
		for _, f := range fields {
			val, exists := ColumnValue(trEnt, f)
			if !exists {
				continue
			}
			if isEmptyTranslationValue(val) {
				if hasDirty {
					d.SetDirty(f, false)
				}
				continue
			}
			hasNonEmpty = true
		}
		if hasNonEmpty {
			kept[lang] = trEnt
		}
	}
	if len(kept) == 0 {
		tr.SetTranslations(nil)
	} else {
		tr.SetTranslations(kept)
	}
}

func isEmptyTranslationValue(val any) bool {
	if val == nil {
		return true
	}
	if s, ok := val.(string); ok {
		return s == ""
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return true
		}
		if s, ok := rv.Elem().Interface().(string); ok {
			return s == ""
		}
	}
	return false
}

// extractDirtyFields reads translated field values that are dirty (or non-zero
// on a hand-built entity) from a translation sub-entity.
func extractDirtyFields(trEnt any, fields []string) map[string]any {
	out := map[string]any{}
	rv := reflect.ValueOf(trEnt)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return out
	}
	attrs, err := attributesOf(rv.Elem().Type())
	if err != nil {
		return out
	}
	byCol := make(map[string]field, len(attrs))
	for _, a := range attrs {
		byCol[a.column] = a
	}
	d, tracks := trEnt.(DirtyTracker)
	hb := handBuilt(trEnt)
	for _, f := range fields {
		af, ok := byCol[f]
		if !ok {
			continue
		}
		fv := rv.Elem().FieldByIndex(af.index)
		dirty := !tracks || d.IsDirty(f) || (hb && !fv.IsZero())
		if !dirty {
			continue
		}
		v, err := columnValue(fv)
		if err != nil {
			continue
		}
		out[f] = v
	}
	return out
}

// extractRootDirtyFields reads dirty translated field values from the root entity.
func extractRootDirtyFields(entity any, fields []string, isNew bool) map[string]any {
	out := map[string]any{}
	rv := reflect.ValueOf(entity)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return out
	}
	attrs, err := attributesOf(rv.Elem().Type())
	if err != nil {
		return out
	}
	byCol := make(map[string]field, len(attrs))
	for _, a := range attrs {
		byCol[a.column] = a
	}
	for _, f := range fields {
		af, ok := byCol[f]
		if !ok {
			continue
		}
		fv := rv.Elem().FieldByIndex(af.index)
		if !columnDirty(entity, fv, f, isNew) {
			continue
		}
		v, err := columnValue(fv)
		if err != nil {
			continue
		}
		out[f] = v
	}
	return out
}

// hasAnyDirtyColumn reports whether entity has at least one non-PK, non-skipped
// column that Table.write would persist.
func hasAnyDirtyColumn(entity any, pks []string, isNew bool, skip []string) bool {
	rv := reflect.ValueOf(entity)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return false
	}
	info := infoOf(rv.Elem().Type())
	if info.err != nil {
		return false
	}
	for _, f := range info.columns {
		if slices.Contains(pks, f.column) || slices.Contains(skip, f.column) {
			continue
		}
		if columnDirty(entity, rv.Elem().FieldByIndex(f.index), f.column, isNew) {
			return true
		}
	}
	return false
}

// translateBehavior returns the loaded TranslateBehavior on t, if any.
func (t *Table[E]) translateBehavior() *TranslateBehavior {
	if t == nil || t.behaviors == nil {
		return nil
	}
	for _, name := range t.behaviors.Loaded() {
		if beh, ok := t.behaviors.Get(name); ok {
			if b, ok := beh.(*TranslateBehavior); ok {
				return b
			}
		}
	}
	return nil
}

// marshalTranslations marshals data["_translations"] into e when t has a
// TranslateBehavior attached and translations marshalling is enabled.
func (t *Table[E]) marshalTranslations(ctx context.Context, e *E, data map[string]any, sets func(string) bool, o *marshalOptions) error {
	if o.noTranslations {
		return nil
	}
	tb := t.translateBehavior()
	if tb == nil {
		return nil
	}
	raw, ok := data["_translations"]
	if !ok || !sets("_translations") {
		return nil
	}
	tr, ok := any(e).(Translatable)
	if !ok {
		return nil
	}
	// ShadowTable auto-detects fields during buildMarshalMap in CakePHP.
	_, _ = tb.TranslatedFields(ctx)

	trMap, ok := raw.(map[string]any)
	if !ok {
		// Non-map (e.g. nil or string) clears translations without error.
		tr.SetTranslations(nil)
		return nil
	}

	childOpts := &marshalOptions{
		noTranslations: true,
		hasAssociated:  true,
		fields:         o.fields,
		hasFields:      o.hasFields,
		strictFields:   o.strictFields,
	}
	switch tb.Validator {
	case "":
		childOpts.skipValidation = true
	case "default":
		childOpts.skipValidation = false
		childOpts.validator = ""
	default:
		childOpts.skipValidation = false
		childOpts.validator = tb.Validator
	}

	existing := tr.Translations()
	out := make(map[string]any, len(existing)+len(trMap))
	maps.Copy(out, existing)

	for lang, v := range trMap {
		fieldsData, ok := v.(map[string]any)
		if !ok {
			continue
		}
		ent, exists := out[lang].(*E)
		isFresh := false
		if !exists || ent == nil {
			ent = new(E)
			isFresh = true
		}
		if err := t.patch(ctx, ent, fieldsData, isFresh, childOpts); err != nil {
			return err
		}
		out[lang] = ent
	}
	tr.SetTranslations(out)
	return nil
}
