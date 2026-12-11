package migrations

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// The column grammar of `bake migration`, the plugin's Util\ColumnParser:
//
//	{name}:{type}{?}[{length}]:{index}:{indexName}
//
// Everything but the name is optional. `?` makes the column nullable, the
// length is `[n]` or `[precision,scale]`, the index is `unique`, `primary`
// (or `primary_key`) or any other word for a plain index, and the type
// `references` makes an integer column with a foreign key, its third
// part naming the referenced table.
var (
	columnGrammar = regexp.MustCompile(`^(\w+)(?::(\w+\??(?:\[(?:[0-9]|[1-9][0-9]+)(?:,(?:[0-9]|[1-9][0-9]+))?\])?))?(?::(\w+))?(?::(\w+))?$`)
	typeLength    = regexp.MustCompile(`(\w+\??)\[([0-9,]+)\]`)
)

// ErrColumnGrammar is returned for a field argument that does not follow
// the column grammar.
var ErrColumnGrammar = fmt.Errorf("%w: invalid field", ErrInvalidArgument)

// ParsedField is a column of the column grammar: the arguments of
// Table.AddColumn.
type ParsedField struct {
	Name string
	// Type is a column type (TypeString, ...).
	Type string
	// Options always has `null` and `default` (nil); `limit`, or
	// `precision` and `scale`, when the type has a length; and
	// `autoIncrement` for an integer primary key.
	Options Options
}

// ParsedIndex is an index of the column grammar: the arguments of
// Table.AddIndex.
type ParsedIndex struct {
	Name    string
	Columns []string
	Unique  bool
}

// ParsedForeignKey is a foreign key of the column grammar, made by a field
// of type `references`.
type ParsedForeignKey struct {
	Name              string
	Columns           []string
	ReferencedTable   string
	ReferencedColumns []string
	// Update and Delete are the actions, CASCADE for both.
	Update, Delete string
}

type columnArgument struct {
	field, typ, indexType, indexName string
}

// parseColumnArguments matches every argument against the grammar. The
// plugin filters arguments by their array keys, so in effect it keeps
// all of them and fails on an invalid one with an undefined index; gocake
// reports it.
func parseColumnArguments(args []string) ([]columnArgument, error) {
	parsed := make([]columnArgument, 0, len(args))
	for _, arg := range args {
		m := columnGrammar.FindStringSubmatch(arg)
		if m == nil {
			return nil, fmt.Errorf("%w %q: the column grammar is {name}:{type}{?}[{length}]:{index}:{indexName}", ErrColumnGrammar, arg)
		}
		parsed = append(parsed, columnArgument{field: m[1], typ: m[2], indexType: m[3], indexName: m[4]})
	}
	return parsed, nil
}

// ValidArguments returns the arguments that follow the column grammar,
// all of them, or an error naming the first that does not.
func ValidArguments(args []string) ([]string, error) {
	if _, err := parseColumnArguments(args); err != nil {
		return nil, err
	}
	return slices.Clone(args), nil
}

func isPrimary(s string) bool { return s == "primary" || s == "primary_key" }

// ParseFields returns the columns of the field arguments, in order; a name
// given twice keeps its first place and its last definition, as a PHP
// array does.
func ParseFields(args []string) ([]ParsedField, error) {
	parsed, err := parseColumnArguments(args)
	if err != nil {
		return nil, err
	}
	var fields []ParsedField
	for _, a := range parsed {
		typ := a.typ
		typeIsPk := isPrimary(typ)
		isPrimaryKey := typeIsPk || isPrimary(a.indexType)
		if typeIsPk {
			typ = "primary"
		}
		switch typ {
		case "references":
			typ = "integer"
		case "references?":
			typ = "integer?"
		}
		// strpos($type, '?') is truthy only past the first character.
		nullable := strings.Index(typ, "?") > 0
		if nullable {
			typ = strings.ReplaceAll(typ, "?", "")
		}
		fieldType, length, precision := TypeAndLength(a.field, typ)
		options := Options{"null": nullable, "default": nil}
		switch {
		case precision != nil:
			options["precision"], options["scale"] = precision[0], precision[1]
		case length != nil:
			options["limit"] = *length
		}
		if isPrimaryKey && fieldType == TypeInteger {
			options["autoIncrement"] = true
		}
		f := ParsedField{Name: a.field, Type: fieldType, Options: options}
		if i := slices.IndexFunc(fields, func(o ParsedField) bool { return o.Name == f.Name }); i >= 0 {
			fields[i] = f
		} else {
			fields = append(fields, f)
		}
	}
	return fields, nil
}

// ParseIndexes returns the indexes of the field arguments: one per index
// name, over the columns that name it, in order. Primary keys, references
// and fields without an index part make none.
func ParseIndexes(args []string) ([]ParsedIndex, error) {
	parsed, err := parseColumnArguments(args)
	if err != nil {
		return nil, err
	}
	var indexes []ParsedIndex
	for _, a := range parsed {
		if strings.HasPrefix(a.typ, "references") || isPrimary(a.typ) || isPrimary(a.indexType) || a.indexType == "" {
			continue
		}
		unique := a.indexType == "unique"
		name := IndexName(a.field, a.indexType, a.indexName, unique)
		i := slices.IndexFunc(indexes, func(x ParsedIndex) bool { return x.Name == name })
		if i < 0 {
			indexes = append(indexes, ParsedIndex{Name: name, Unique: unique})
			i = len(indexes) - 1
		}
		indexes[i].Columns = append(indexes[i].Columns, a.field)
	}
	return indexes, nil
}

// ParsePrimaryKey returns the primary key columns of the field arguments.
func ParsePrimaryKey(args []string) ([]string, error) {
	parsed, err := parseColumnArguments(args)
	if err != nil {
		return nil, err
	}
	var pk []string
	for _, a := range parsed {
		if isPrimary(a.typ) || isPrimary(a.indexType) {
			pk = append(pk, a.field)
		}
	}
	return pk, nil
}

// ParseForeignKeys returns the foreign keys of the `references` fields: to
// the table the third part names, or else to the plural of the field
// without `_id`, on its `id` column, named by the fourth part or
// `fk_<field>`.
func ParseForeignKeys(args []string) ([]ParsedForeignKey, error) {
	parsed, err := parseColumnArguments(args)
	if err != nil {
		return nil, err
	}
	var keys []ParsedForeignKey
	for _, a := range parsed {
		if !strings.HasPrefix(a.typ, "references") {
			continue
		}
		table := a.indexType
		if table == "" {
			table = utility.Pluralize(strings.TrimSuffix(a.field, "_id"))
		}
		name := a.indexName
		if name == "" {
			name = "fk_" + a.field
		}
		fk := ParsedForeignKey{
			Name: name, Columns: []string{a.field}, ReferencedTable: table,
			ReferencedColumns: []string{"id"}, Update: "CASCADE", Delete: "CASCADE",
		}
		if i := slices.IndexFunc(keys, func(o ParsedForeignKey) bool { return o.Name == name }); i >= 0 {
			keys[i] = fk
		} else {
			keys = append(keys, fk)
		}
	}
	return keys, nil
}

// TypeAndLength returns the column type of a field and its length: a
// `type[n]` or `type[p,s]` gives its own (precision is then [p, s]);
// otherwise the type is ColumnType's and the length its default
// (DefaultLength).
func TypeAndLength(field, typ string) (fieldType string, length *int, precision []int) {
	if m := typeLength.FindStringSubmatch(typ); m != nil {
		parts := strings.Split(m[2], ",")
		if len(parts) > 1 {
			p, _ := strconv.Atoi(parts[0])
			s, _ := strconv.Atoi(parts[1])
			return m[1], nil, []int{p, s}
		}
		n, _ := strconv.Atoi(parts[0])
		return m[1], &n, nil
	}
	fieldType = ColumnType(field, typ)
	length, precision = DefaultLength(fieldType)
	return fieldType, length, precision
}

// ColumnType returns typ when it is a column type; otherwise the type the
// field's name suggests: integer for `id` and primary keys, datetime for
// created, modified, updated and *_at, decimal for latitude, longitude,
// lat and lng, and string for the rest.
func ColumnType(field, typ string) string {
	if slices.Contains(ColumnTypes, typ) {
		return typ
	}
	switch {
	case typ == "primary", field == "id":
		return TypeInteger
	case field == "created", field == "modified", field == "updated", strings.HasSuffix(field, "_at"):
		return TypeDatetime
	case field == "latitude", field == "longitude", field == "lat", field == "lng":
		return TypeDecimal
	}
	return TypeString
}

// DefaultLength returns the length the column grammar gives a type
// without one: a limit, or a precision and scale for decimal.
func DefaultLength(typ string) (limit *int, precision []int) {
	n := 0
	switch typ {
	case TypeString:
		n = 255
	case TypeTinyInteger:
		n = 4
	case TypeSmallInteger:
		n = 6
	case TypeInteger:
		n = 11
	case TypeBigInteger:
		n = 20
	case TypeDecimal:
		return nil, []int{10, 6}
	default:
		return nil, nil
	}
	return &n, nil
}

// IndexName returns the name of an index of the column grammar: the given
// name, or PRIMARY, UNIQUE_<FIELD> or BY_<FIELD>.
func IndexName(field, indexType, indexName string, unique bool) string {
	if indexName != "" {
		return indexName
	}
	switch {
	case indexType == "primary":
		return "PRIMARY"
	case unique:
		return strings.ToUpper("UNIQUE_" + field)
	}
	return strings.ToUpper("BY_" + field)
}

// ColumnTypes are the column types of the plugin's AdapterInterface, the
// PHINX_TYPE_ constants (all but SQL Server's filestream, which gocake
// does not support).
var ColumnTypes = []string{
	TypeString, TypeChar, TypeText, TypeInteger, TypeTinyInteger, TypeSmallInteger,
	TypeMediumInteger, TypeBigInteger, TypeBit, TypeFloat, TypeDouble, TypeDecimal,
	TypeDatetime, TypeTimestamp, TypeTime, TypeDate, TypeYear, TypeInterval,
	TypeBinary, TypeVarbinary, TypeBlob, TypeTinyBlob, TypeMediumBlob, TypeLongBlob,
	TypeBoolean, TypeJSON, TypeJSONB, TypeUUID, TypeBinaryUUID, TypeNativeUUID,
	TypeEnum, TypeSet, TypeCIDR, TypeInet, TypeMacaddr, TypeGeometry, TypeGeography,
	TypePoint, TypeLinestring, TypePolygon,
}
