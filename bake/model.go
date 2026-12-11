package bake

import (
	"context"
	"errors"
	"fmt"
	"go/token"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// ErrBake is wrapped by the errors of a bake that cannot be done: a missing
// table, a column name Go cannot use, a composite primary key.
var ErrBake = errors.New("bake")

// Association kinds, the keys of ModelCommand's associations array.
const (
	BelongsTo     = "belongsTo"
	HasOne        = "hasOne"
	HasMany       = "hasMany"
	BelongsToMany = "belongsToMany"
)

// Model is what bake knows about one table, ModelCommand::getTableContext:
// everything the table and entity files are generated from.
type Model struct {
	// Table is the database table ("stock_movements"), Alias the table's
	// name in queries ("StockMovements"), Entity the entity type
	// ("StockMovement").
	Table, Alias, Entity string
	PrimaryKey           string
	DisplayField         string
	Columns              []Column
	// Associations are in ModelCommand's order: belongsTo, hasOne,
	// hasMany, belongsToMany.
	Associations []Association
	// Validation holds the rules of each column that has some, in column
	// order.
	Validation []FieldValidation
	Rules      []Rule
	// Behaviors are the names of the behaviors to add ("Timestamp").
	Behaviors []string
	// Accessible lists the fields request data may set; nil (--no-fields)
	// leaves the entity open, without an Accessible method.
	Accessible []string
}

// Column is a table column with the entity field that holds it.
type Column struct {
	schema.Column
	// Field is the entity's Go field ("SupplierID"), GoType its type
	// ("int", "*string", "time.Time").
	Field, GoType string
	// Hidden columns are left out of JSON, CakePHP's Entity::$_hidden.
	Hidden bool
}

// Association is an association bake found.
type Association struct {
	// Kind is BelongsTo, HasOne, HasMany or BelongsToMany.
	Kind string
	// Alias is the association's name ("Suppliers", "ParentCategories"),
	// Target the alias of the target table ("Suppliers", "Categories").
	Alias, Target string
	// Self is true when the target is the table itself (parent_id).
	Self                         bool
	ForeignKey, TargetForeignKey string
	JoinTable                    string
	// Property is the entity's property ("supplier", "stock_movements"),
	// Field its Go field and GoType its type ("*Supplier", "[]Category").
	Property, Field, GoType string
}

// FieldValidation is the validation of one column.
type FieldValidation struct {
	Field string
	Rules []ValidationRule
}

// ValidationRule is one call on the validator: Method("field", Args...).
// Args are Go expressions.
type ValidationRule struct {
	Method string
	Args   []string
}

// Rule is an application rule: "isUnique" or "existsIn".
type Rule struct {
	Name   string
	Fields []string
	// Association is existsIn's association alias.
	Association string
	Message     string
}

// ModelOptions are the options of `bake model` that change what is read.
type ModelOptions struct {
	// Table is the database table; "" is the name underscored.
	Table string
	// DisplayField and PrimaryKey replace the guessed ones.
	DisplayField, PrimaryKey string
	NoAssociations           bool
	NoValidation             bool
	NoRules                  bool
	// Fields replaces the accessible fields; NoFields leaves the entity
	// open.
	Fields   []string
	NoFields bool
	// Hidden replaces the hidden fields (token, password, passwd);
	// NoHidden hides none.
	Hidden   []string
	NoHidden bool

	// firstKey takes a composite primary key's first column as the key
	// instead of refusing the table (Target).
	firstKey bool
}

// defaultHidden are the sensitive column names a baked entity hides
// from JSON (json:"-") and omits from Accessible() by default, and that
// baked pages leave out of index/view when the entity hides none.
var defaultHidden = []string{
	"token", "password", "passwd", "password_hash",
	"api_token", "remember_token", "access_token", "refresh_token",
	"reset_token", "verification_token", "auth_token",
	"secret", "webhook_secret", "api_secret", "client_secret", "signing_secret",
	"private_key",
}

// isDefaultHidden reports whether column name matches a default sensitive
// field (exact match or sensitive suffix such as *_password_hash, *_secret,
// *_token, *_private_key).
func isDefaultHidden(name string) bool {
	lower := strings.ToLower(name)
	if slices.Contains(defaultHidden, lower) {
		return true
	}
	for _, suffix := range []string{"_password", "_passwd", "_password_hash", "_secret", "_token", "_private_key"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// IgnoredTables are the tables bake does not offer, TableScanner's default
// ignore list; a pattern starts with "/".
var IgnoredTables = []string{"i18n", "cake_sessions", "cake_migrations", "cake_seeds", "sessions", "/phinxlog/"}

// Scanner reads the schema of one connection, caching what it has read,
// as ModelCommand keeps its table list (TableScanner) and table objects.
type Scanner struct {
	dialect schema.Dialect
	tables  []string
	info    map[string]*tableInfo
}

// tableInfo is what the scanner read about one table.
type tableInfo struct {
	columns []schema.Column
	indexes []schema.Index
	fks     []schema.ForeignKey
}

// NewScanner returns a scanner of the connection's schema.
func NewScanner(conn *database.Connection) (*Scanner, error) {
	d, err := schema.NewDialect(conn)
	if err != nil {
		return nil, err
	}
	return &Scanner{dialect: d, info: map[string]*tableInfo{}}, nil
}

// ListAll returns every table of the connection, sorted,
// TableScanner::listAll; a database without tables is an error. Tables
// whose names are not identifiers (identifier) are left out, so that no
// name that could carry code, markup or a path reaches what bake writes,
// whether as a model or as an association's target or join table.
func (s *Scanner) ListAll(ctx context.Context) ([]string, error) {
	tables, err := s.listTables(ctx)
	if err != nil {
		return nil, err
	}
	if len(tables) == 0 {
		return nil, fmt.Errorf("%w: your database does not have any tables", ErrBake)
	}
	return tables, nil
}

// listTables reads and caches the identifier tables, sorted; it may
// return none.
func (s *Scanner) listTables(ctx context.Context) ([]string, error) {
	if s.tables != nil {
		return s.tables, nil
	}
	tables, err := s.dialect.ListTables(ctx)
	if err != nil {
		return nil, err
	}
	tables = slices.DeleteFunc(tables, func(t string) bool { return !identifier.MatchString(t) })
	sort.Strings(tables)
	if tables == nil {
		tables = []string{}
	}
	s.tables = tables
	return tables, nil
}

// HasTable reports whether the connection has the table; a database
// without tables has none, which is not an error here.
func (s *Scanner) HasTable(ctx context.Context, table string) (bool, error) {
	tables, err := s.listTables(ctx)
	if err != nil {
		return false, err
	}
	return slices.Contains(tables, table), nil
}

// RemoveShadowTranslationTables leaves out of tables every <x>_translations
// whose <x> is in tables too, TableScanner::removeShadowTranslationTables:
// the shadow table of the Translate behavior belongs to <x>'s model, so
// bake all does not bake it as a model of its own.
// As in PHP, a table removed earlier no longer counts as a base, so of
// users, users_translations and users_translations_translations the last
// one stays.
func RemoveShadowTranslationTables(tables []string) []string {
	out := slices.Clone(tables)
	for _, t := range tables {
		if base, ok := strings.CutSuffix(t, "_translations"); ok && base != "" && slices.Contains(out, base) {
			out = slices.DeleteFunc(out, func(o string) bool { return o == t })
		}
	}
	return out
}

// ListUnskipped returns the tables not in IgnoredTables,
// TableScanner::listUnskipped.
func (s *Scanner) ListUnskipped(ctx context.Context) ([]string, error) {
	tables, err := s.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range tables {
		skip, err := ignored(t)
		if err != nil {
			return nil, err
		}
		if !skip {
			out = append(out, t)
		}
	}
	return out, nil
}

// ignored is TableScanner::shouldSkip. A pattern that is not a valid
// regular expression is an ErrBake error (PHP's preg_match warns).
func ignored(table string) (bool, error) {
	for _, ig := range IgnoredTables {
		if pattern, ok := strings.CutPrefix(ig, "/"); ok {
			re, err := regexp.Compile(strings.TrimSuffix(pattern, "/"))
			if err != nil {
				return false, fmt.Errorf("%w: IgnoredTables pattern %q: %w", ErrBake, ig, err)
			}
			if re.MatchString(table) {
				return true, nil
			}
			continue
		}
		if ig == table {
			return true, nil
		}
	}
	return false, nil
}

// describe reads a table's columns, indexes and foreign keys once.
func (s *Scanner) describe(ctx context.Context, table string) (*tableInfo, error) {
	if info, ok := s.info[table]; ok {
		return info, nil
	}
	columns, err := s.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return nil, err
	}
	indexes, err := s.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return nil, err
	}
	fks, err := s.dialect.DescribeForeignKeys(ctx, table)
	if err != nil {
		return nil, err
	}
	info := &tableInfo{columns: columns, indexes: indexes, fks: fks}
	s.info[table] = info
	return info, nil
}

// primaryKey returns the primary key's columns.
func (t *tableInfo) primaryKey() []string {
	for _, ix := range t.indexes {
		if ix.Type == schema.ConstraintPrimary {
			return ix.Columns
		}
	}
	return nil
}

// column returns the column called name.
func (t *tableInfo) column(name string) (schema.Column, bool) {
	for _, c := range t.columns {
		if c.Name == name {
			return c, true
		}
	}
	return schema.Column{}, false
}

// referencedBy returns the table a foreign key constraint on field refers
// to, or "", ModelCommand::findTableReferencedBy. A referenced table whose
// name is not an identifier counts as none.
func (t *tableInfo) referencedBy(field string) string {
	if _, ok := t.column(field); !ok {
		return ""
	}
	for _, fk := range t.fks {
		if slices.Contains(fk.Columns, field) {
			if !identifier.MatchString(fk.ReferencedTable) {
				return ""
			}
			return fk.ReferencedTable
		}
	}
	return ""
}

// hasUniqueConstraintFor reports whether a unique constraint covers
// exactly field, ModelCommand::hasUniqueConstraintFor.
func (t *tableInfo) hasUniqueConstraintFor(field string) bool {
	for _, ix := range t.indexes {
		if ix.Type == schema.ConstraintUnique && slices.Equal(ix.Columns, []string{field}) {
			return true
		}
	}
	return false
}

// Target reads the model of an association's target for the pages that
// link to it: its columns, key and display field, without associations,
// validation or rules. A composite primary key is not an error here: its
// first column is the key, as Bake's templates use primaryKey[0]
// (AssociationFilter takes the target's key as an array), so a table
// with many order_lines keyed (order_id, line_no) still gets its pages.
func (s *Scanner) Target(ctx context.Context, name string) (*Model, error) {
	return s.Model(ctx, name, ModelOptions{NoAssociations: true, NoValidation: true, NoRules: true, firstKey: true})
}

// Model reads what bake needs to generate the table and entity of the
// model called name ("StockMovements"), ModelCommand::bake up to
// getTableContext.
func (s *Scanner) Model(ctx context.Context, name string, opts ModelOptions) (*Model, error) {
	alias := utility.Camelize(name, "_")
	if err := checkName(alias); err != nil {
		return nil, err
	}
	table := opts.Table
	if table == "" {
		table = utility.Underscore(alias)
	}
	if err := checkTable(table); err != nil {
		return nil, err
	}
	tables, err := s.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(tables, table) {
		return nil, fmt.Errorf("%w: the table %s does not exist", ErrBake, table)
	}
	info, err := s.describe(ctx, table)
	if err != nil {
		return nil, err
	}
	for _, c := range info.columns {
		if !identifier.MatchString(c.Name) {
			return nil, fmt.Errorf("%w: unable to bake model, a table column name must start with a letter or underscore and cannot contain special characters, found `%s`", ErrBake, c.Name)
		}
	}
	pk := info.primaryKey()
	if opts.PrimaryKey != "" {
		pk = splitList(opts.PrimaryKey)
		for _, k := range pk {
			if _, ok := info.column(k); !ok {
				return nil, fmt.Errorf("%w: the primary key %s is not a column of the table %s", ErrBake, k, table)
			}
		}
	}
	if opts.firstKey && len(pk) > 1 {
		pk = pk[:1]
	}
	if len(pk) != 1 {
		return nil, fmt.Errorf("%w: the table %s has %d primary key columns; gocake's ORM needs exactly one", ErrBake, table, len(pk))
	}
	m := &Model{
		Table:      table,
		Alias:      alias,
		Entity:     utility.Singularize(alias),
		PrimaryKey: pk[0],
	}

	var assocs []Association
	if !opts.NoAssociations {
		if assocs, err = s.associations(ctx, m, info, tables); err != nil {
			return nil, err
		}
	}
	m.Associations = assocs

	hidden := []string{}
	switch {
	case opts.NoHidden:
	case opts.Hidden != nil:
		hidden = opts.Hidden
	default:
		for _, c := range info.columns {
			if isDefaultHidden(c.Name) {
				hidden = append(hidden, c.Name)
			}
		}
	}
	m.DisplayField = opts.DisplayField
	if m.DisplayField == "" {
		m.DisplayField = orm.GuessDisplayField(info.columns, []string{m.PrimaryKey}, hidden)[0]
	}
	if err := m.setColumns(info.columns, hidden); err != nil {
		return nil, err
	}
	switch {
	case opts.NoFields:
	case opts.Fields != nil:
		m.Accessible = opts.Fields
	default:
		// Omit the primary key, framework-managed timestamp columns, sensitive
		// credential/secret columns, and associations by default so request
		// data cannot mass-assign them.
		schemaKey := info.primaryKey()
		for _, c := range info.columns {
			if slices.Contains(schemaKey, c.Name) ||
				slices.Contains([]string{"created", "modified", "updated"}, c.Name) ||
				isDefaultHidden(c.Name) {
				continue
			}
			m.Accessible = append(m.Accessible, c.Name)
		}
	}
	if !opts.NoValidation {
		m.Validation = validation(info, m)
	}
	if !opts.NoRules {
		m.Rules = rules(info, m)
	}
	m.Behaviors = behaviors(info)
	return m, nil
}

// setColumns gives each column its entity field and Go type, and each
// association its property field, refusing two that share a field name.
func (m *Model) setColumns(columns []schema.Column, hidden []string) error {
	seen := map[string]string{}
	claim := func(field, owner string) error {
		if prev, ok := seen[field]; ok {
			return fmt.Errorf("%w: %s and %s of %s both become the entity field %s", ErrBake, prev, owner, m.Table, field)
		}
		seen[field] = owner
		return nil
	}
	for _, c := range columns {
		col := Column{Column: c, Field: entityField(c.Name), GoType: goType(c), Hidden: slices.Contains(hidden, c.Name)}
		if !token.IsIdentifier(col.Field) {
			return fmt.Errorf("%w: the column %s of %s has no Go name (%q is not an identifier); rename the column", ErrBake, c.Name, m.Table, col.Field)
		}
		if err := claim(col.Field, "the column "+c.Name); err != nil {
			return err
		}
		m.Columns = append(m.Columns, col)
	}
	for i := range m.Associations {
		a := &m.Associations[i]
		if err := claim(a.Field, "the association "+a.Alias); err != nil {
			return err
		}
	}
	return nil
}

// reservedFields are the names an entity's own fields cannot take: the
// embedded orm.Entity and the methods it brings (a field Errors would
// hide Errors() and the entity would stop being an orm.ErrorHolder; a
// field Entity would not compile), and the Accessible method bake writes.
var reservedFields = func() map[string]bool {
	names := map[string]bool{"Entity": true, "Accessible": true}
	t := reflect.TypeFor[*orm.Entity]()
	for i := range t.NumMethod() {
		names[t.Method(i).Name] = true
	}
	return names
}()

// entityField is the entity's Go field for a column or association
// property: its GoName, with a Field suffix when that name is reserved
// ("errors" → ErrorsField). The orm tag keeps the column's name.
func entityField(name string) string {
	f := GoName(name)
	if reservedFields[f] {
		f += "Field"
	}
	return f
}

// goType is the entity field type of a column: integers are int (int64
// for biginteger), float is float64, boolean bool, dates and date-times
// time.Time, binary columns []byte, and everything else, decimal and
// time-of-day included, a string. A nullable column is a pointer, binary
// excepted.
func goType(c schema.Column) string {
	var t string
	switch c.Type {
	case schema.TypeTinyInteger, schema.TypeSmallInteger, schema.TypeInteger:
		t = "int"
	case schema.TypeBigInteger:
		t = "int64"
	case schema.TypeFloat:
		t = "float64"
	case schema.TypeBoolean:
		t = "bool"
	case schema.TypeDate, schema.TypeDatetime, schema.TypeDatetimeFractional,
		schema.TypeTimestamp, schema.TypeTimestampFractional, schema.TypeTimestampTimezone:
		t = "time.Time"
	case schema.TypeBinary, schema.TypeBinaryUUID:
		return "[]byte"
	case schema.TypeJSON:
		return "json.RawMessage"
	default:
		t = "string"
	}
	if c.Null != nil && *c.Null {
		return "*" + t
	}
	return t
}

// initialisms are the words Go writes in capitals in names.
var initialisms = map[string]bool{
	"api": true, "ascii": true, "css": true, "dns": true, "html": true, "http": true, "https": true,
	"id": true, "ip": true, "json": true, "sql": true, "ssh": true, "tcp": true, "tls": true,
	"uid": true, "ui": true, "uri": true, "url": true, "utf8": true, "uuid": true, "xml": true,
}

// GoName returns the exported Go name of a snake_case database name:
// "supplier_id" → "SupplierID", "stock_movements" → "StockMovements".
func GoName(name string) string {
	var b strings.Builder
	for part := range strings.SplitSeq(name, "_") {
		if part == "" {
			continue
		}
		if initialisms[strings.ToLower(part)] {
			b.WriteString(strings.ToUpper(part))
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

// modelKey is ConventionsTrait::_modelKey: "Users" → "user_id".
func modelKey(name string) string {
	return utility.Underscore(utility.Singularize(name)) + "_id"
}

// modelNameFromKey is ConventionsTrait::_modelNameFromKey: "user_id" →
// "Users".
func modelNameFromKey(key string) string {
	return utility.Camelize(utility.Pluralize(strings.ReplaceAll(key, "_id", "")), "_")
}
