package collection

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// MarshalJSON writes the collection as CakePHP's jsonSerialize does: its
// elements as Compile keeps them, as a JSON array when the keys are the
// integers 0, 1, 2, ... in order, else as an object whose names are the
// keys written as PHP's (string) cast writes them.
func (c Collection[K, V]) MarshalJSON() ([]byte, error) {
	compiled, err := c.TryCompile()
	if err != nil {
		return nil, err
	}
	list := true
	i := 0
	for k := range compiled.All() {
		if n, ok := any(k).(int); !ok || n != i {
			list = false
			break
		}
		i++
	}
	var b bytes.Buffer
	if list {
		b.WriteByte('[')
	} else {
		b.WriteByte('{')
	}
	first := true
	for k, v := range compiled.All() {
		if !first {
			b.WriteByte(',')
		}
		first = false
		if !list {
			name, err := json.Marshal(jsonKeyString(k))
			if err != nil {
				return nil, fmt.Errorf("collection: key %v: %w", k, err)
			}
			b.Write(name)
			b.WriteByte(':')
		}
		value, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("collection: value at key %v: %w", k, err)
		}
		b.Write(value)
	}
	if list {
		b.WriteByte(']')
	} else {
		b.WriteByte('}')
	}
	return b.Bytes(), nil
}

// jsonKeyString formats k as a JSON object member name, preserving exact
// decimal digits for all signed and unsigned integer types (including
// uint64 values above MaxInt64).
func jsonKeyString(k any) string {
	rv := reflect.ValueOf(k)
	if rv.IsValid() {
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return strconv.FormatInt(rv.Int(), 10)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			return strconv.FormatUint(rv.Uint(), 10)
		}
	}
	return cakehash.String(k)
}

// UnmarshalJSON reads what MarshalJSON writes back into a collection that
// can be read any number of times (CakePHP's unserialize of a serialized
// collection): an array's values keyed 0, 1, 2, ..., an object's members
// in their order, keyed by their names. A name becomes a key as PHP turns
// an array key into one: for a string key type as it is, for an integer
// key type parsed, and for an interface key type an integer when it is
// written as one, else a string. It returns an error for a name that the
// key type cannot hold.
func (c *Collection[K, V]) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("collection: %w", err)
	}
	read := newOrderedMap[K, V]()
	switch tok {
	case json.Delim('['):
		for i := 0; dec.More(); i++ {
			k, err := jsonKey[K](strconv.Itoa(i))
			if err != nil {
				return err
			}
			var v V
			if err := dec.Decode(&v); err != nil {
				return fmt.Errorf("collection: value %d: %w", i, err)
			}
			read.set(k, v)
		}
	case json.Delim('{'):
		for dec.More() {
			tok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("collection: %w", err)
			}
			name, _ := tok.(string)
			k, err := jsonKey[K](name)
			if err != nil {
				return err
			}
			var v V
			if err := dec.Decode(&v); err != nil {
				return fmt.Errorf("collection: value %q: %w", name, err)
			}
			read.set(k, v)
		}
	case nil:
		*c = Collection[K, V]{}
		return nil
	default:
		return errors.New("collection: JSON is neither an array nor an object")
	}
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("collection: %w", err)
	}
	*c = read.collection()
	return nil
}

// jsonKey converts a JSON member name into a key of type K.
func jsonKey[K comparable](name string) (K, error) {
	var k K
	rv := reflect.ValueOf(&k).Elem()
	switch rv.Kind() {
	case reflect.String:
		rv.SetString(name)
		return k, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(name, 10, rv.Type().Bits())
		if err == nil {
			rv.SetInt(n)
			return k, nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, err := strconv.ParseUint(name, 10, rv.Type().Bits())
		if err == nil {
			rv.SetUint(n)
			return k, nil
		}
	case reflect.Interface:
		var key any = name
		if cakehash.IsIntKey(name) {
			if n, err := strconv.Atoi(name); err == nil {
				key = n
			}
		}
		if v := reflect.ValueOf(key); v.Type().AssignableTo(rv.Type()) {
			rv.Set(v)
			return k, nil
		}
	default:
	}
	return k, fmt.Errorf("collection: the name %q cannot be a %T key", name, k)
}
