package migrations

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/utility"
)

// MigrationHelper formats table schemas, columns, indexes, constraints and
// option maps for generated migration code. It ports
// Migrations\View\Helper\MigrationHelper.
type MigrationHelper struct {
	conn *database.Connection
}

// NewMigrationHelper returns a MigrationHelper for conn.
func NewMigrationHelper(conn *database.Connection) *MigrationHelper {
	return &MigrationHelper{conn: conn}
}

func (h *MigrationHelper) isMysql() bool {
	return h != nil && h.conn != nil && h.conn.Driver().Name() == "Mysql"
}

// TableMethod returns the Table builder save method for action ("drop_table"
// -> "drop", "create_table" -> "create", otherwise "update").
func (h *MigrationHelper) TableMethod(action string) string {
	switch action {
	case "drop_table":
		return "drop"
	case "create_table":
		return "create"
	default:
		return "update"
	}
}

// IndexMethod returns the Table builder index method for action ("drop_field"
// -> "removeIndex", otherwise "addIndex").
func (h *MigrationHelper) IndexMethod(action string) string {
	if action == "drop_field" {
		return "removeIndex"
	}
	return "addIndex"
}

// ColumnMethod returns the Table builder column method for action.
func (h *MigrationHelper) ColumnMethod(action string) string {
	switch action {
	case "drop_field":
		return "removeColumn"
	case "alter_field":
		return "changeColumn"
	default:
		return "addColumn"
	}
}

// FormatConstraintAction converts a CakePHP schema constraint action name to
// the upper-snake form expected by ForeignKey (e.g. "setNull" -> "SET_NULL").
func (h *MigrationHelper) FormatConstraintAction(action string) string {
	upper := strings.ToUpper(strings.ReplaceAll(action, " ", "_"))
	switch upper {
	case "CASCADE", "RESTRICT", "SET_NULL", "NO_ACTION":
		return upper
	default:
		return strings.ToUpper(utility.Underscore(action))
	}
}

// HelperColumn holds the column type and options computed by MigrationHelper.
type HelperColumn struct {
	ColumnType string
	Options    Options
}

// Columns returns the non-primary-key columns of tableSchema.
func (h *MigrationHelper) Columns(tableSchema *schema.TableSchema) map[string]HelperColumn {
	pks := tableSchema.PrimaryKey()
	out := map[string]HelperColumn{}
	for _, name := range tableSchema.Columns() {
		if slices.Contains(pks, name) {
			continue
		}
		out[name] = h.Column(tableSchema, name)
	}
	return out
}

// Column returns the normalized migration column type and options for colName.
func (h *MigrationHelper) Column(tableSchema *schema.TableSchema, colName string) HelperColumn {
	col, err := tableSchema.Column(colName)
	if err != nil {
		return HelperColumn{}
	}
	colType := col.Type
	if colType == schema.TypeTimestampFractional || colType == schema.TypeDatetimeFractional {
		colType = TypeTimestamp
	}
	return HelperColumn{
		ColumnType: colType,
		Options:    h.Attributes(tableSchema, colName),
	}
}

// Attributes computes the sorted migration option map for colName on
// tableSchema, mapping CakePHP's length/unsigned/collate conventions.
func (h *MigrationHelper) Attributes(tableSchema *schema.TableSchema, colName string) Options {
	col, err := tableSchema.Column(colName)
	if err != nil {
		return Options{}
	}
	attrs := Options{}
	if col.Length != nil {
		attrs["limit"] = *col.Length
	}
	if col.Precision != nil {
		attrs["precision"] = *col.Precision
	}
	if col.Default != nil {
		if s, ok := col.Default.(string); ok {
			attrs["default"] = strings.Trim(s, "'")
		} else {
			attrs["default"] = col.Default
		}
	} else {
		attrs["default"] = nil
	}
	if col.Null != nil {
		attrs["null"] = *col.Null
	}
	if col.Comment != "" {
		attrs["comment"] = col.Comment
	}
	if col.AutoIncrement {
		attrs["autoIncrement"] = true
	}
	if col.OnUpdate != "" {
		attrs["update"] = col.OnUpdate
	}
	if h.isMysql() {
		attrs["signed"] = !col.Unsigned
	}
	defaultCollation, _ := tableSchema.Options()["collation"].(string)
	if col.Collate != "" && col.Collate != defaultCollation {
		attrs["collate"] = col.Collate
	}
	if col.Type == schema.TypeTimestampTimezone {
		attrs["timezone"] = true
	}
	return attrs
}

// ColumnOptions filters and translates an option map from CakePHP schema
// keys to migrations option keys (`collate` -> `collation`, `precision` ->
// `scale` + `limit`/`length` -> `precision`, removing nil/empty `collate`,
// `comment`, `autoIncrement`, and removing `signed` on non-MySQL). It ports
// MigrationHelper::getColumnOption.
func (h *MigrationHelper) ColumnOptions(options Options) Options {
	wanted := []string{
		"length", "limit", "default", "signed", "null", "comment",
		"autoIncrement", "precision", "after", "collate", "timezone",
	}
	out := Options{}
	for _, k := range wanted {
		if v, ok := options[k]; ok {
			out[k] = v
		}
	}
	if s, ok := out["comment"].(string); !ok || s == "" {
		delete(out, "comment")
	}
	if b, ok := out["autoIncrement"].(bool); !ok || !b {
		delete(out, "autoIncrement")
	}
	if s, ok := out["collate"].(string); !ok || s == "" {
		delete(out, "collate")
	} else {
		out["collation"] = s
		delete(out, "collate")
	}
	if !h.isMysql() {
		delete(out, "signed")
	}
	if prec, ok := out["precision"]; !ok || prec == nil {
		delete(out, "precision")
	} else {
		out["scale"] = prec
		delete(out, "precision")
		if lim, ok := out["limit"]; ok {
			out["precision"] = lim
			delete(out, "limit")
		}
		if ln, ok := out["length"]; ok {
			out["precision"] = ln
			delete(out, "length")
		}
	}
	return out
}

// HasAutoIdIncompatiblePrimaryKey reports whether any table in tables has a
// primary key whose signedness conflicts with MySQL's automatic primary key
// setting (`Migrations.unsigned_primary_keys`).
func (h *MigrationHelper) HasAutoIdIncompatiblePrimaryKey(tables []*schema.TableSchema) bool {
	if !h.isMysql() {
		return false
	}
	useUnsigned, _ := core.AppConfig().Read("Migrations.unsigned_primary_keys").(bool)
	for _, ts := range tables {
		for _, pkCol := range ts.PrimaryKey() {
			col, err := ts.Column(pkCol)
			if err != nil {
				continue
			}
			if col.Unsigned == !useUnsigned {
				return true
			}
		}
	}
	return false
}

// Value formats a Go value as a migration literal string (ports
// MigrationHelper::value).
func (h *MigrationHelper) Value(v any, numbersAsString bool) string {
	if v == nil {
		return "null"
	}
	switch val := v.(type) {
	case bool:
		if val {
			return "true"
		}
		return "false"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		if numbersAsString {
			return fmt.Sprintf("'%v'", val)
		}
		return fmt.Sprint(val)
	case string:
		if val == "null" || val == "NULL" {
			return "null"
		}
		if val == "true" || val == "false" {
			return val
		}
		if !numbersAsString {
			if _, err := strconv.ParseFloat(val, 64); err == nil {
				return val
			}
		}
		escaped := strings.ReplaceAll(val, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `'`, `\'`)
		return "'" + escaped + "'"
	default:
		return fmt.Sprintf("'%v'", val)
	}
}

// StringifyList formats a string slice as a bracketed list across indented
// lines (ports MigrationHelper::stringifyList).
func (h *MigrationHelper) StringifyList(items []string, indent int) string {
	if len(items) == 0 {
		return "[]"
	}
	pad := strings.Repeat(" ", indent)
	var b strings.Builder
	b.WriteString("[\n")
	for _, item := range items {
		fmt.Fprintf(&b, "%s    %s,\n", pad, h.Value(item, true))
	}
	fmt.Fprintf(&b, "%s]", pad)
	return b.String()
}

// formatGoValue formats a Go value as a valid Go expression literal for
// generated migration/seed source files.
func formatGoValue(v any) string {
	switch val := v.(type) {
	case nil:
		return "nil"
	case bool:
		return strconv.FormatBool(val)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprint(val)
	case schema.Expression:
		return fmt.Sprintf("migration.Literal(%q)", string(val))
	case Literal:
		return fmt.Sprintf("migration.Literal(%q)", string(val))
	case string:
		return strconv.Quote(val)
	default:
		return strconv.Quote(fmt.Sprint(val))
	}
}

// formatGoOptions formats a migrations.Options map as deterministic Go code.
func formatGoOptions(opts Options) string {
	if len(opts) == 0 {
		return "nil"
	}
	keys := slices.Sorted(maps.Keys(opts))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%q: %s", k, formatGoValue(opts[k])))
	}
	return "migration.Options{" + strings.Join(parts, ", ") + "}"
}

// formatGoStringSlice formats a []string as a Go composite literal.
func formatGoStringSlice(ss []string) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = strconv.Quote(s)
	}
	return "[]string{" + strings.Join(parts, ", ") + "}"
}
