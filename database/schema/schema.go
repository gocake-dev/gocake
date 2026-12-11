// Package schema reads and writes the structure of database tables. It ports
// CakePHP's Database\Schema dialects: a dialect describes a table's columns,
// indexes and constraints as the database reports them, and writes the SQL
// that declares a column. There are dialects for SQLite, MySQL and
// PostgreSQL.
package schema

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// Abstract column types, the names CakePHP's type system uses.
const (
	TypeBinary              = "binary"
	TypeBinaryUUID          = "binaryuuid"
	TypeDate                = "date"
	TypeDatetime            = "datetime"
	TypeDatetimeFractional  = "datetimefractional"
	TypeTime                = "time"
	TypeYear                = "year"
	TypeTimestamp           = "timestamp"
	TypeTimestampFractional = "timestampfractional"
	TypeTimestampTimezone   = "timestamptimezone"
	TypeInterval            = "interval"
	TypeJSON                = "json"
	TypeString              = "string"
	TypeChar                = "char"
	TypeCitext              = "citext"
	TypeText                = "text"
	TypeTinyInteger         = "tinyinteger"
	TypeSmallInteger        = "smallinteger"
	TypeInteger             = "integer"
	TypeBigInteger          = "biginteger"
	TypeFloat               = "float"
	TypeDecimal             = "decimal"
	TypeBoolean             = "boolean"
	TypeUUID                = "uuid"
	TypeNativeUUID          = "nativeuuid"
	TypeGeometry            = "geometry"
	TypePoint               = "point"
	TypeLinestring          = "linestring"
	TypePolygon             = "polygon"
	TypeInet                = "inet"
	TypeCidr                = "cidr"
	TypeMacaddr             = "macaddr"
	TypeBit                 = "bit"
)

// Text and binary lengths that select MySQL's TINY, MEDIUM and LONG variants.
const (
	LengthTiny   = 255
	LengthMedium = 16777215
	LengthLong   = 4294967295
)

// Index and constraint types, as Index.Type reports them.
const (
	IndexIndex        = "index"
	IndexFulltext     = "fulltext"
	ConstraintPrimary = "primary"
	ConstraintUnique  = "unique"
	ConstraintForeign = "foreign"
	ConstraintCheck   = "check"
)

// Referential actions of a foreign key, as ForeignKey.Update and Delete
// report them.
const (
	ActionCascade    = "cascade"
	ActionSetNull    = "setNull"
	ActionSetDefault = "setDefault"
	ActionNoAction   = "noAction"
	ActionRestrict   = "restrict"
)

// Deferrable modes of a foreign key.
const (
	Deferred    = "DEFERRABLE INITIALLY DEFERRED"
	Immediate   = "DEFERRABLE INITIALLY IMMEDIATE"
	NotDeferred = "NOT DEFERRABLE"
)

// ErrSchema is wrapped by errors about a table's structure, such as a column
// type that cannot be parsed (CakePHP's DatabaseException).
var ErrSchema = errors.New("schema error")

// wrapDescribeError wraps an error from describing a table's columns,
// indexes or foreign keys in ErrSchema, so that callers can tell a table
// that cannot be read from other failures. An error that already wraps
// ErrSchema is kept as it is.
func wrapDescribeError(err *error, what, table string) {
	if *err != nil && !errors.Is(*err, ErrSchema) {
		*err = fmt.Errorf("%w: could not describe %s on `%s`: %w", ErrSchema, what, table, *err)
	}
}

// Column describes one column. It is the array that CakePHP's
// describeColumns() returns and columnDefinitionSql() reads. A nil pointer is
// PHP's null: not set.
type Column struct {
	Name string
	// Type is one of the Type constants, or a database type name that is
	// written as is.
	Type string
	// BaseType is the type Type is a variant of, when it is a type of the
	// application's own ("" to ask the database type mapped to Type; see
	// TableSchema.BaseColumnType). The dialects do not read it.
	BaseType  string
	Length    *int
	Precision *int
	// Null is true for a nullable column, false for NOT NULL, nil when not
	// stated.
	Null *bool
	// Default is nil (no default), a string, an integer, a float, a bool or
	// an Expression.
	Default       any
	Unsigned      bool
	AutoIncrement bool
	Comment       string
	// Collate is the column's collation ("" for the table's). MySQL reports
	// and writes it; SQLite does neither.
	Collate string
	// OnUpdate is the expression a MySQL date/time column takes on update,
	// such as CURRENT_TIMESTAMP ("" for none).
	OnUpdate string
	// Fixed marks a binary column of fixed length (MySQL BINARY rather than
	// VARBINARY).
	Fixed bool
	// Srid is the spatial reference system of a geospatial column, nil when
	// not stated.
	Srid *int
	// GeometryType is the shape a PostGIS geometry or geography column is
	// constrained to, as describe reads it ("Point", "Polygon", "Geometry"
	// for any). The dialects do not write it.
	GeometryType string
	// Generated is PostgreSQL's identity mode of an auto-incrementing
	// column, "ALWAYS" or "BY DEFAULT" ("" writes BY DEFAULT).
	Generated string
}

// Index describes an index, a unique constraint or the primary key.
type Index struct {
	// Definition is SQLite's complete key list and optional WHERE predicate
	// for an expression index, including its enclosing parentheses.
	Definition string
	// Expressions holds MySQL functional key parts by zero-based key position.
	// Columns contains only the ordinary column key parts.
	Expressions map[int]string
	Name        string
	// Type is IndexIndex, ConstraintUnique or ConstraintPrimary.
	Type    string
	Columns []string
	// Length holds the prefix length of indexed columns that have one.
	Length map[string]int
	// Constraint is the database's name of a PostgreSQL primary key, which
	// Name reports as "primary".
	Constraint string
	// Include lists the non-key columns of a PostgreSQL covering index.
	Include []string
	// AccessMethod is a PostgreSQL index's method when it is not btree
	// (gin, gist, ...).
	AccessMethod string
}

// ForeignKey describes a foreign key constraint. CakePHP reports one
// referenced column as a string and several as a list; ReferencedColumns is
// always a list.
type ForeignKey struct {
	Name              string
	Columns           []string
	ReferencedTable   string
	ReferencedColumns []string
	// Update and Delete are Action constants.
	Update string
	Delete string
	// Deferrable is one of the deferrable modes, or "" when not known.
	Deferrable string
}

// CheckConstraint describes a CHECK constraint.
type CheckConstraint struct {
	Name       string
	Expression string
}

// Expression is SQL written into a statement as is, such as the default
// value CURRENT_TIMESTAMP. It plays the part of CakePHP's QueryExpression in
// column defaults.
type Expression string

// SQL implements database.Expression: the SQL is written as it is.
func (e Expression) SQL(*database.ValueBinder) (string, error) { return string(e), nil }

// Traverse implements database.Expression; an Expression has no parts.
func (e Expression) Traverse(func(database.Expression)) {}

// Clone implements database.Expression.
func (e Expression) Clone() database.Expression { return e }

// isNumeric reports whether s is a number as PHP's is_numeric reads one:
// optional surrounding whitespace, a sign, digits with an optional decimal
// point, and an optional exponent.
func isNumeric(s string) bool {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	s = strings.TrimRight(s, " \t\n\r\v\f")
	if s != "" && (s[0] == '+' || s[0] == '-') {
		s = s[1:]
	}
	digits := 0
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}

// convertOnClause turns a referential action as the database reports it into
// an Action constant. Like CakePHP, anything other than CASCADE, RESTRICT and
// NO ACTION reads as ActionSetNull (SET DEFAULT included).
func convertOnClause(clause string) string {
	switch clause {
	case "CASCADE", "RESTRICT":
		return strings.ToLower(clause)
	case "NO ACTION":
		return ActionNoAction
	}
	return ActionSetNull
}

var ddlWord = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
