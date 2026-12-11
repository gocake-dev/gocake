// Package migrations is gocake's port of the CakePHP Migrations plugin:
// describing tables, columns, indexes and foreign keys in Go, the database
// adapters that turn them into SQL, and, as it grows, the migrations
// themselves and the commands that apply and revert them.
package migrations

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
)

// ErrInvalidOption is wrapped by the errors of the SetOptions methods: an
// option name the object does not know, or a value of the wrong type. It is
// the plugin's RuntimeException ("x is not a valid column option").
var ErrInvalidOption = errors.New("invalid migration option")

// ErrInvalidArgument is wrapped when a value is outside the allowed set: an
// unknown foreign key action or deferrable mode, an empty table name. It is
// the plugin's InvalidArgumentException.
var ErrInvalidArgument = errors.New("invalid migration argument")

// ErrNotPorted is wrapped when a migration uses a part of the plugin that
// gocake has not ported yet; specs/migrations.md lists them.
var ErrNotPorted = errors.New("not ported to gocake yet")

// Options are the option arrays of the PHP plugin, keyed by the same names
// (`limit`, `null`, `default`, `delete`, `unique`, ...). They are the
// configuration boundary of a migration; the objects they configure are
// typed.
type Options map[string]any

// sortedKeys returns the option names in byte order. PHP walks an option
// array in insertion order; a Go map has none, so the setters run in a fixed
// order and the first invalid option reported is always the same one.
func (o Options) sortedKeys() []string {
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func invalidOption(kind, name string) error {
	return fmt.Errorf("%w: %q is not a valid %s option", ErrInvalidOption, name, kind)
}

func wrongType(name, want string, value any) error {
	return fmt.Errorf("%w: option %q must be %s, not %T", ErrInvalidOption, name, want, value)
}

// optInt reads an integer option. Any Go integer type is accepted, and a
// float that holds a whole number (as values decoded from JSON do).
func optInt(name string, value any) (int, error) {
	switch v := value.(type) {
	case int:
		return v, nil
	case int8:
		return int(v), nil
	case int16:
		return int(v), nil
	case int32:
		return int(v), nil
	case int64:
		if v < math.MinInt || v > math.MaxInt {
			return 0, wrongType(name, "an int", value)
		}
		return int(v), nil
	case uint8:
		return int(v), nil
	case uint16:
		return int(v), nil
	case uint32:
		return int(v), nil
	case uint:
		if v > math.MaxInt {
			return 0, wrongType(name, "an int", value)
		}
		return int(v), nil
	case uint64:
		if v > math.MaxInt {
			return 0, wrongType(name, "an int", value)
		}
		return int(v), nil
	case float64:
		if v != math.Trunc(v) || v < math.MinInt || v > math.MaxInt {
			return 0, wrongType(name, "an int", value)
		}
		return int(v), nil
	}
	return 0, wrongType(name, "an int", value)
}

// optOptionalInt reads an integer option that may be nil (PHP's ?int).
func optOptionalInt(name string, value any) (*int, error) {
	if value == nil {
		return nil, nil
	}
	n, err := optInt(name, value)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func optBool(name string, value any) (bool, error) {
	if b, ok := value.(bool); ok {
		return b, nil
	}
	return false, wrongType(name, "a bool", value)
}

func optString(name string, value any) (string, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case Literal:
		return string(v), nil
	}
	return "", wrongType(name, "a string", value)
}

// optOptionalString reads a string option that may be nil (PHP's ?string);
// nil becomes "".
func optOptionalString(name string, value any) (string, error) {
	if value == nil {
		return "", nil
	}
	return optString(name, value)
}

func optStrings(name string, value any) ([]string, error) {
	switch v := value.(type) {
	case []string:
		return slices.Clone(v), nil
	case string:
		return []string{v}, nil
	case []any:
		out := make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, wrongType(name, "a list of strings", value)
			}
			out[i] = s
		}
		return out, nil
	}
	return nil, wrongType(name, "a list of strings", value)
}

var valuesSeparator = regexp.MustCompile(`,\s*`)
