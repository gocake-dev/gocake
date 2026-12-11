package database

import (
	"errors"
	"maps"
	"sync"
)

// ErrTypeConversion is wrapped by the error of a database type that
// cannot convert a value (CakePHP's InvalidArgumentException and
// CakeException from its types).
var ErrTypeConversion = errors.New("cannot convert value")

// Type converts the values of one column type between Go and the
// database: CakePHP's TypeInterface. ToGo is CakePHP's toPHP. PDO's
// parameter kinds (toStatement) have no counterpart: database/sql binds a
// value by its Go type, so ToDatabase returning the right Go type is
// almost all it takes (see StatementValuer for the rest).
type Type interface {
	// Name is the name the type was built for ("integer", "uuid").
	Name() string
	// BaseType is the name of the type this one is a variant of; by
	// default its own name.
	BaseType() string
	// ToDatabase converts a Go value to the value bound for the database.
	ToDatabase(value any, driver Driver) (any, error)
	// ToGo converts a value read from the database to its Go value.
	ToGo(value any, driver Driver) (any, error)
	// Marshal converts request data to the Go value; nil when the data
	// is not a value of the type.
	Marshal(value any) any
	// NewID returns a new primary key value, or nil when the type does
	// not generate them.
	NewID() any
}

// BatchCaster is a Type that converts several fields of a row at once,
// CakePHP's BatchCastingInterface. ManyToGo converts values[f] for each
// f in fields, in place; a field that is absent or nil is left alone.
type BatchCaster interface {
	ManyToGo(values map[string]any, fields []string, driver Driver) error
}

// OptionalConverter is a Type that may need no ToGo conversion at all,
// CakePHP's OptionalConvertInterface.
type OptionalConverter interface {
	RequiresToGoCast() bool
}

// StatementValuer is a Type whose ToDatabase result is bound differently
// from how database/sql would bind its Go value: CakePHP's toStatement
// choosing a PDO parameter kind that converts it. StatementValue returns
// the value sent to the driver. DecimalType binds a float64 as text,
// because PHP binds it with PDO::PARAM_STR, that is as its (string) cast.
type StatementValuer interface {
	StatementValue(value any) any
}

// BoundValue is the value sent to the driver for value bound as typ: its
// ToDatabase result, passed through StatementValue when typ has one.
func BoundValue(typ Type, value any, driver Driver) (any, error) {
	v, err := typ.ToDatabase(value, driver)
	if err != nil {
		return nil, err
	}
	if sv, ok := typ.(StatementValuer); ok {
		v = sv.StatementValue(v)
	}
	return v, nil
}

// NamedType gives a Type its name, CakePHP's abstract BaseType (named
// otherwise so that embedding it does not hide the BaseType method).
// Embed it in a type of your own.
type NamedType struct {
	name string
}

// NewNamedType names a type.
func NewNamedType(name string) NamedType { return NamedType{name: name} }

// Name is the name the type was built for.
func (b NamedType) Name() string { return b.name }

// BaseType is the type's own name.
func (b NamedType) BaseType() string { return b.name }

// NewID returns nil: the type generates no primary keys.
func (b NamedType) NewID() any { return nil }

// TypeConstructor builds a Type for a name; it is what CakePHP's
// TypeFactory maps a name to (a class name there).
type TypeConstructor func(name string) Type

// The type factory is package state, as CakePHP's static TypeFactory:
// constructors by name and the types built from them.
var (
	typesMu      sync.Mutex
	typeBuilders = defaultTypeConstructors()
	builtTypes   = map[string]Type{}
)

// defaultTypeConstructors is CakePHP's TypeFactory::$_types, for the
// types ported so far; other names build a StringType, as unknown names
// do in CakePHP.
func defaultTypeConstructors() map[string]TypeConstructor {
	str := func(n string) Type { return NewStringType(n) }
	integer := func(n string) Type { return NewIntegerType(n) }
	uuid := func(n string) Type { return NewUUIDType(n) }
	dateTime := func(n string) Type { return NewDateTimeType(n) }
	dateTimeFractional := func(n string) Type { return NewDateTimeFractionalType(n) }
	return map[string]TypeConstructor{
		"biginteger":          integer,
		"binary":              func(n string) Type { return NewBinaryType(n) },
		"binaryuuid":          func(n string) Type { return NewBinaryUUIDType(n) },
		"boolean":             func(n string) Type { return NewBoolType(n) },
		"char":                str,
		"cidr":                str,
		"citext":              str,
		"date":                func(n string) Type { return NewDateType(n) },
		"datetime":            dateTime,
		"datetimefractional":  dateTimeFractional,
		"decimal":             func(n string) Type { return NewDecimalType(n) },
		"float":               func(n string) Type { return NewFloatType(n) },
		"geometry":            str,
		"integer":             integer,
		"inet":                str,
		"json":                func(n string) Type { return NewJSONType(n) },
		"linestring":          str,
		"macaddr":             str,
		"nativeuuid":          uuid,
		"point":               str,
		"polygon":             str,
		"smallinteger":        integer,
		"string":              str,
		"text":                str,
		"time":                func(n string) Type { return NewTimeType(n) },
		"timestamp":           dateTime,
		"timestampfractional": dateTimeFractional,
		"timestamptimezone":   func(n string) Type { return NewDateTimeTimezoneType(n) },
		"tinyinteger":         integer,
		"uuid":                uuid,
		"year":                integer,
	}
}

// BuildType returns the Type for name, building it once from its
// constructor; a name nothing is mapped to builds the "string"
// constructor with that name (a StringType by default), TypeFactory::build.
func BuildType(name string) Type {
	typesMu.Lock()
	defer typesMu.Unlock()
	return buildTypeLocked(name)
}

func buildTypeLocked(name string) Type {
	if t, ok := builtTypes[name]; ok {
		return t
	}
	c, ok := typeBuilders[name]
	if !ok {
		c = typeBuilders["string"]
	}
	if c == nil {
		c = func(n string) Type { return NewStringType(n) }
	}
	t := c(name)
	builtTypes[name] = t
	return t
}

// BuildAllTypes builds every mapped type and returns all built types,
// those set with SetType included (TypeFactory::buildAll).
func BuildAllTypes() map[string]Type {
	typesMu.Lock()
	defer typesMu.Unlock()
	for name := range typeBuilders {
		buildTypeLocked(name)
	}
	return maps.Clone(builtTypes)
}

// SetType makes t the Type built for name, without mapping a constructor
// (TypeFactory::set).
func SetType(name string, t Type) {
	typesMu.Lock()
	defer typesMu.Unlock()
	builtTypes[name] = t
}

// MapType maps name to a constructor, forgetting the type built for it
// (TypeFactory::map).
func MapType(name string, c TypeConstructor) {
	typesMu.Lock()
	defer typesMu.Unlock()
	typeBuilders[name] = c
	delete(builtTypes, name)
}

// SetTypeConstructors replaces the whole map and forgets every built
// type (TypeFactory::setMap).
func SetTypeConstructors(m map[string]TypeConstructor) {
	typesMu.Lock()
	defer typesMu.Unlock()
	typeBuilders = maps.Clone(m)
	if typeBuilders == nil {
		typeBuilders = map[string]TypeConstructor{}
	}
	builtTypes = map[string]Type{}
}

// TypeConstructors returns a copy of the map of names to constructors
// (TypeFactory::getMap).
func TypeConstructors() map[string]TypeConstructor {
	typesMu.Lock()
	defer typesMu.Unlock()
	return maps.Clone(typeBuilders)
}

// MappedType returns the constructor mapped to name
// (TypeFactory::getMapped).
func MappedType(name string) (TypeConstructor, bool) {
	typesMu.Lock()
	defer typesMu.Unlock()
	c, ok := typeBuilders[name]
	return c, ok
}

// HasType reports whether name has a registered constructor or a built type
// instance set with SetType (such as an enum type from EnumTypeFrom).
func HasType(name string) bool {
	typesMu.Lock()
	defer typesMu.Unlock()
	if _, ok := builtTypes[name]; ok {
		return true
	}
	_, ok := typeBuilders[name]
	return ok
}

// ClearTypes empties the map and forgets every built type
// (TypeFactory::clear).
func ClearTypes() {
	SetTypeConstructors(nil)
}
