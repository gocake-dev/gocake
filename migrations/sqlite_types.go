package migrations

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ErrUnsupportedColumnType is the plugin's UnsupportedColumnTypeException:
// the adapter cannot declare a column of the asked type.
var ErrUnsupportedColumnType = errors.New("unsupported column type")

// sqliteSQLTypes is the plugin's SqliteAdapter::$supportedColumnTypes: the
// name SQLite declares for each supported column type. The suffixes name
// SQLite's type affinity, which phinxType strips again.
var sqliteSQLTypes = map[string]string{
	TypeBigInteger:   "biginteger",
	TypeBinary:       "binary_blob",
	TypeBinaryUUID:   "uuid_blob",
	TypeBlob:         "blob",
	TypeBoolean:      "boolean_integer",
	TypeChar:         "char",
	TypeDate:         "date_text",
	TypeDatetime:     "datetime_text",
	TypeDecimal:      "decimal",
	TypeDouble:       "double",
	TypeFloat:        "float",
	TypeInteger:      "integer",
	TypeJSON:         "json_text",
	TypeJSONB:        "jsonb_text",
	TypeSmallInteger: "smallinteger",
	TypeString:       "varchar",
	TypeText:         "text",
	TypeTime:         "time_text",
	TypeTimestamp:    "timestamp_text",
	TypeTinyInteger:  "tinyinteger",
	TypeUUID:         "uuid_text",
	TypeVarbinary:    "varbinary_blob",
}

// sqliteTypeAliases is SqliteAdapter::$supportedColumnTypeAliases: other
// names of supported types that a CREATE statement may use.
var sqliteTypeAliases = map[string]string{
	"varchar":       TypeString,
	"tinyint":       TypeTinyInteger,
	"tinyinteger":   TypeTinyInteger,
	"smallint":      TypeSmallInteger,
	"int":           TypeInteger,
	"mediumint":     TypeInteger,
	"mediuminteger": TypeInteger,
	"bigint":        TypeBigInteger,
	"tinytext":      TypeText,
	"mediumtext":    TypeText,
	"longtext":      TypeText,
	"tinyblob":      TypeBlob,
	"mediumblob":    TypeBlob,
	"longblob":      TypeBlob,
	"real":          TypeFloat,
}

// sqliteUnsupportedTypes is SqliteAdapter::$unsupportedColumnTypes: types
// the plugin knows but SQLite cannot store.
var sqliteUnsupportedTypes = []string{
	TypeBit, TypeCIDR, TypeEnum, TypeFilestream, TypeGeometry, TypeInet,
	TypeInterval, TypeLinestring, TypeMacaddr, TypePoint, TypePolygon, TypeSet,
}

// sqlTypeSpec is the type an adapter declares for a column type, the
// plugin's getSqlType array.
type sqlTypeSpec struct {
	Name  string
	Limit *int
}

// sqlType is the plugin's SqliteAdapter::getSqlType for a type name: the
// declared name of a supported type (case-insensitively), with the limit
// passed through. A type SQLite cannot store, or does not know, wraps
// ErrUnsupportedColumnType.
func (a *SqliteAdapter) sqlType(typ string, limit *int) (sqlTypeSpec, error) {
	lower := strings.ToLower(typ)
	if name, ok := sqliteSQLTypes[lower]; ok {
		return sqlTypeSpec{Name: name, Limit: limit}, nil
	}
	if slices.Contains(sqliteUnsupportedTypes, lower) {
		return sqlTypeSpec{}, fmt.Errorf("%w: column type %q is not supported by SQLite", ErrUnsupportedColumnType, typ)
	}
	return sqlTypeSpec{}, fmt.Errorf("%w: column type %q is not known by SQLite", ErrUnsupportedColumnType, typ)
}

// phinxTypeSpec is the column type an adapter reads from a declared type,
// the plugin's getPhinxType array. Literal marks a Name that is no column type
// but the declaration to write back as it is (PHP's Literal); a zero Name
// that is not Literal is PHP's null (a column declared without a type).
type phinxTypeSpec struct {
	Name    string
	Literal bool
	Limit   *int
	Scale   *int
}

// sqliteDeclaredType is the plugin's pattern of a declared type it may
// know: a name, an optional affinity suffix and an optional (limit[,scale]).
var sqliteDeclaredType = regexp.MustCompile(`(?i)^([a-z]+)(_(?:integer|float|text|blob))?(?:\((\d+)(?:,(\d+))?\))?$`)

// phinxType is the plugin's SqliteAdapter::getPhinxType. sqlType is nil
// for a column declared without a type, which SQLite allows. A MySQL-style
// tinyint(1) is a boolean; supported types and their aliases are matched
// case-insensitively, without the affinity suffix; known but unsupported
// types come back lower-cased as a Literal without the suffix; anything
// else is a Literal as written (with its suffix, without the limit).
func (a *SqliteAdapter) phinxType(sqlType *string) phinxTypeSpec {
	if sqlType == nil {
		return phinxTypeSpec{}
	}
	m := sqliteDeclaredType.FindStringSubmatch(*sqlType)
	if m == nil {
		return phinxTypeSpec{Name: *sqlType, Literal: true}
	}
	typ, affinity := m[1], m[2]
	lower := strings.ToLower(typ)
	out := phinxTypeSpec{Limit: sqliteTypeNumber(m[3]), Scale: sqliteTypeNumber(m[4])}
	switch {
	case (lower == "tinyint" || lower == TypeTinyInteger) && out.Limit != nil && *out.Limit == 1:
		out.Name, out.Limit = TypeBoolean, nil
	case sqliteSQLTypes[lower] != "":
		out.Name = lower
	case sqliteTypeAliases[lower] != "":
		out.Name = sqliteTypeAliases[lower]
	case slices.Contains(sqliteUnsupportedTypes, lower):
		out.Name, out.Literal = lower, true
	default:
		out.Name, out.Literal = typ+affinity, true
	}
	return out
}

// sqliteTypeNumber reads a limit or scale of a declared type; "" is none.
// A number too large for an int is none as well (PHP's int cast would
// saturate it; no column has such a limit).
func sqliteTypeNumber(s string) *int {
	if s == "" {
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &n
}
