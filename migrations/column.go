package migrations

import (
	"fmt"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database/schema"
)

// Column types, the names the plugin's adapters understand. Most are
// CakePHP's schema types; the rest are the plugin's own.
const (
	TypeString        = "string"
	TypeChar          = "char"
	TypeText          = "text"
	TypeInteger       = "integer"
	TypeTinyInteger   = "tinyinteger"
	TypeSmallInteger  = "smallinteger"
	TypeMediumInteger = "mediuminteger"
	TypeBigInteger    = "biginteger"
	TypeBit           = "bit"
	TypeFloat         = "float"
	TypeDouble        = "double"
	TypeDecimal       = "decimal"
	TypeDatetime      = "datetime"
	TypeTimestamp     = "timestamp"
	TypeTime          = "time"
	TypeDate          = "date"
	TypeYear          = "year"
	TypeInterval      = "interval"
	TypeBinary        = "binary"
	TypeVarbinary     = "varbinary"
	TypeBlob          = "blob"
	TypeTinyBlob      = "tinyblob"
	TypeMediumBlob    = "mediumblob"
	TypeLongBlob      = "longblob"
	TypeBoolean       = "boolean"
	TypeJSON          = "json"
	TypeJSONB         = "jsonb"
	TypeUUID          = "uuid"
	TypeBinaryUUID    = "binaryuuid"
	TypeNativeUUID    = "nativeuuid"
	TypeEnum          = "enum"
	TypeSet           = "set"
	TypeCIDR          = "cidr"
	TypeInet          = "inet"
	TypeMacaddr       = "macaddr"
	TypeGeometry      = "geometry"
	TypeGeography     = "geography"
	TypePoint         = "point"
	TypeLinestring    = "linestring"
	TypePolygon       = "polygon"
	TypeFilestream    = "filestream"
)

// PostgreSQL identity generation modes for Column.SetGenerated.
const (
	GeneratedAlways    = "ALWAYS"
	GeneratedByDefault = "BY DEFAULT"
)

// Column describes one column of a table. It ports the plugin's
// Db\Table\Column. Optional numbers read as (value, true) when they are set.
type Column struct {
	name        string
	typ         string
	literalType bool
	limit       *int
	null        bool
	def         any
	identity    bool
	generated   string
	seed        *int
	increment   *int
	scale       *int
	after       string
	update      string
	comment     string
	signed      bool
	timezone    bool
	properties  []string
	values      []string
	collation   string
	encoding    string
	srid        *int
}

// NewColumn returns a column that is signed, with PostgreSQL identity
// generation BY DEFAULT. Its nullability follows the
// `Migrations.column_null_default` configuration (true when unset).
func NewColumn() *Column {
	nullDefault := true
	if v, ok := core.AppConfig().Read("Migrations.column_null_default").(bool); ok {
		nullDefault = v
	}
	return &Column{null: nullDefault, signed: true, generated: GeneratedByDefault}
}

// SetName sets the column name.
func (c *Column) SetName(name string) *Column { c.name = name; return c }

// Name returns the column name.
func (c *Column) Name() string { return c.name }

// SetType sets the column type, one of the Type constants.
func (c *Column) SetType(typ string) *Column { c.typ = typ; c.literalType = false; return c }

// SetLiteralType sets a raw SQL column type written as it is (PHP's
// Column::setType(Literal::from(...))).
func (c *Column) SetLiteralType(typ Literal) *Column {
	c.typ = string(typ)
	c.literalType = true
	return c
}

// IsLiteralType reports whether the column's type was set as a Literal.
func (c *Column) IsLiteralType() bool { return c.literalType }

// ToSchemaColumn converts c into the schema.Column passed to CakePHP's
// schema dialects (the plugin's Column::toArray).
func (c *Column) ToSchemaColumn() schema.Column { return schemaColumn(c) }

// Type returns the column type.
func (c *Column) Type() string { return c.typ }

// SetLimit sets the length (or the precision of a decimal); nil removes it.
func (c *Column) SetLimit(limit *int) *Column { c.limit = limit; return c }

// Limit returns the length, if one is set.
func (c *Column) Limit() (int, bool) { return deref(c.limit) }

// SetPrecision is SetLimit: the plugin keeps a decimal's precision as its
// limit.
func (c *Column) SetPrecision(precision *int) *Column { return c.SetLimit(precision) }

// Precision returns the limit.
func (c *Column) Precision() (int, bool) { return deref(c.limit) }

// SetScale sets the number of digits after the decimal point; nil removes it.
func (c *Column) SetScale(scale *int) *Column { c.scale = scale; return c }

// Scale returns the scale, if one is set.
func (c *Column) Scale() (int, bool) { return deref(c.scale) }

// SetPrecisionAndScale sets both numbers of a decimal.
func (c *Column) SetPrecisionAndScale(precision, scale int) *Column {
	c.limit, c.scale = &precision, &scale
	return c
}

// SetNull sets whether the column accepts NULL.
func (c *Column) SetNull(null bool) *Column { c.null = null; return c }

// IsNull reports whether the column accepts NULL.
func (c *Column) IsNull() bool { return c.null }

// SetDefault sets the default value: nil for none, a Go value to be quoted,
// or a Literal written as it is.
func (c *Column) SetDefault(def any) *Column { c.def = def; return c }

// Default returns the default value, nil when there is none.
func (c *Column) Default() any { return c.def }

// SetIdentity marks the column as auto-incrementing.
func (c *Column) SetIdentity(identity bool) *Column { c.identity = identity; return c }

// IsIdentity reports whether the column auto-increments.
func (c *Column) IsIdentity() bool { return c.identity }

// SetGenerated sets PostgreSQL's identity mode (GeneratedAlways or
// GeneratedByDefault); "" makes the identity a serial column.
//
// The mode is written into the SQL as it is, unquoted and unchecked: it
// must come from migration code, never from user input.
func (c *Column) SetGenerated(generated string) *Column { c.generated = generated; return c }

// Generated returns PostgreSQL's identity mode.
func (c *Column) Generated() string { return c.generated }

// SetSeed sets the first value of an identity (SQL Server).
func (c *Column) SetSeed(seed int) *Column { c.seed = &seed; return c }

// Seed returns the identity's first value, if one is set.
func (c *Column) Seed() (int, bool) { return deref(c.seed) }

// SetIncrement sets the step of an identity (SQL Server).
func (c *Column) SetIncrement(increment int) *Column { c.increment = &increment; return c }

// Increment returns the identity's step, if one is set.
func (c *Column) Increment() (int, bool) { return deref(c.increment) }

// SetAfter places the column after another one (MySQL).
func (c *Column) SetAfter(after string) *Column { c.after = after; return c }

// After returns the column this one is placed after.
func (c *Column) After() string { return c.after }

// SetUpdate sets the ON UPDATE clause (MySQL), e.g. "CURRENT_TIMESTAMP".
func (c *Column) SetUpdate(update string) *Column { c.update = update; return c }

// Update returns the ON UPDATE clause.
func (c *Column) Update() string { return c.update }

// SetComment sets the column comment.
func (c *Column) SetComment(comment string) *Column { c.comment = comment; return c }

// Comment returns the column comment.
func (c *Column) Comment() string { return c.comment }

// SetSigned sets whether a number column is signed (MySQL).
func (c *Column) SetSigned(signed bool) *Column { c.signed = signed; return c }

// IsSigned reports whether a number column is signed.
func (c *Column) IsSigned() bool { return c.signed }

// SetTimezone sets whether a time column keeps a time zone (PostgreSQL).
func (c *Column) SetTimezone(timezone bool) *Column { c.timezone = timezone; return c }

// IsTimezone reports whether a time column keeps a time zone.
func (c *Column) IsTimezone() bool { return c.timezone }

// SetProperties sets driver-specific column properties.
func (c *Column) SetProperties(properties []string) *Column { c.properties = properties; return c }

// Properties returns the driver-specific column properties.
func (c *Column) Properties() []string { return c.properties }

// SetValues sets the values of an enum or set column.
func (c *Column) SetValues(values []string) *Column { c.values = values; return c }

// SetValuesString sets the values of an enum or set column from one string,
// split at commas and the spaces after them ("a, b,c").
func (c *Column) SetValuesString(values string) *Column {
	return c.SetValues(valuesSeparator.Split(values, -1))
}

// Values returns the values of an enum or set column, nil when unset.
func (c *Column) Values() []string { return c.values }

// SetCollation sets the column collation.
func (c *Column) SetCollation(collation string) *Column { c.collation = collation; return c }

// Collation returns the column collation.
func (c *Column) Collation() string { return c.collation }

// SetEncoding sets the column character set (MySQL).
func (c *Column) SetEncoding(encoding string) *Column { c.encoding = encoding; return c }

// Encoding returns the column character set.
func (c *Column) Encoding() string { return c.encoding }

// SetSrid sets the spatial reference of a geometry column.
func (c *Column) SetSrid(srid int) *Column { c.srid = &srid; return c }

// Srid returns the spatial reference, if one is set.
func (c *Column) Srid() (int, bool) { return deref(c.srid) }

// columnAliases are the alternative option names the plugin accepts.
var columnAliases = map[string]string{
	"length":        "limit",
	"precision":     "limit",
	"autoIncrement": "identity",
}

// SetOptions applies an option array: `limit` (aliases `length`,
// `precision`), `default`, `null`, `identity` (alias `autoIncrement`),
// `scale`, `after`, `update`, `comment`, `signed`, `timezone`,
// `properties`, `values`, `collation`, `encoding`, `srid`, `seed`,
// `increment`, `generated`. An identity column is NOT NULL unless `null` is
// given. An unknown name or a value of the wrong type is an error wrapping
// ErrInvalidOption; the options before it in byte order are applied.
func (c *Column) SetOptions(options Options) (*Column, error) {
	if id, ok := options["identity"].(bool); ok && id {
		if _, hasNull := options["null"]; !hasNull {
			c.null = false
		}
	}
	for _, key := range options.sortedKeys() {
		name := key
		if alias, ok := columnAliases[name]; ok {
			name = alias
		}
		if err := c.setOption(name, options[key]); err != nil {
			return c, err
		}
	}
	return c, nil
}

func (c *Column) setOption(name string, value any) error {
	var err error
	switch name {
	case "limit":
		c.limit, err = optOptionalInt(name, value)
	case "scale":
		c.scale, err = optOptionalInt(name, value)
	case "seed", "increment", "srid":
		var n int
		if n, err = optInt(name, value); err == nil {
			switch name {
			case "seed":
				c.SetSeed(n)
			case "increment":
				c.SetIncrement(n)
			default:
				c.SetSrid(n)
			}
		}
	case "default":
		c.def = value
	case "null", "identity", "signed", "timezone":
		var b bool
		if b, err = optBool(name, value); err == nil {
			switch name {
			case "null":
				c.null = b
			case "identity":
				c.identity = b
			case "signed":
				c.signed = b
			default:
				c.timezone = b
			}
		}
	case "after", "update", "collation", "encoding":
		var s string
		if s, err = optString(name, value); err == nil {
			switch name {
			case "after":
				c.after = s
			case "update":
				c.update = s
			case "collation":
				c.collation = s
			default:
				c.encoding = s
			}
		}
	case "comment", "generated":
		var s string
		if s, err = optOptionalString(name, value); err == nil {
			if name == "comment" {
				c.comment = s
			} else {
				c.generated = s
			}
		}
	case "properties":
		c.properties, err = optStrings(name, value)
	case "values":
		if s, ok := value.(string); ok {
			c.SetValuesString(s)
			return nil
		}
		c.values, err = optStrings(name, value)
	default:
		return invalidOption("column", name)
	}
	if err != nil {
		return fmt.Errorf("column %q: %w", c.name, err)
	}
	return nil
}

func deref(p *int) (int, bool) {
	if p == nil {
		return 0, false
	}
	return *p, true
}
