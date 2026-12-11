package cache

import (
	"bytes"
	"encoding/base64"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	gobPrefix  = "gc:v1:gob:"
	jsonPrefix = "gc:v1:json:"
)

var asciiIntRe = regexp.MustCompile(`^-?\d+$`)

type gobEnvelope struct {
	IsNil bool
	Value any
}

func init() {
	gob.Register(map[string]any{})
	gob.Register(map[string]string{})
	gob.Register(map[string]int{})
	gob.Register(map[string]int64{})
	gob.Register(map[string]float64{})
	gob.Register(map[string][]string{})
	gob.Register([]any{})
	gob.Register([]string{})
	gob.Register([]int{})
	gob.Register([]int64{})
	gob.Register([]float64{})
	gob.Register([]byte{})
	gob.Register(time.Time{})
	gob.Register(time.Duration(0))
}

// RegisterType registers a Go value type with the gob serializer so structs
// can round-trip through FileEngine, RedisEngine, and MemcachedEngine.
func RegisterType(v any) {
	if v != nil {
		gob.Register(v)
	}
}

// TypeName returns the canonical type name used by AllowedTypes policies
// (e.g. "pkg.StructName" or reflect.Type.String()).
func TypeName(v any) string {
	if v == nil {
		return ""
	}
	t := reflect.TypeOf(v)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.String()
}

// AllowedTypesPolicy controls which Go struct types may be unserialized from
// cache backends (CakePHP RedisEngine's `allowedClasses` hardening option).
type AllowedTypesPolicy struct {
	// Mode controls struct unserialization:
	//   "" or "all"       – allow all registered types (default)
	//   "none"            – block all struct types; preserve scalars, slices, maps
	//   "whitelist"       – allow only struct types listed in Allowed
	Mode    string
	Allowed []string
}

func parseAllowedTypes(v any) (AllowedTypesPolicy, error) {
	if v == nil {
		return AllowedTypesPolicy{Mode: "all"}, nil
	}
	switch x := v.(type) {
	case AllowedTypesPolicy:
		if x.Mode == "" {
			x.Mode = "all"
		}
		return x, nil
	case bool:
		if x {
			return AllowedTypesPolicy{Mode: "all"}, nil
		}
		return AllowedTypesPolicy{Mode: "none"}, nil
	case []string:
		return AllowedTypesPolicy{Mode: "whitelist", Allowed: slices.Clone(x)}, nil
	case []any:
		list := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return AllowedTypesPolicy{}, fmt.Errorf("%w: allowedClasses entries must be strings", ErrInvalidArgument)
			}
			list = append(list, s)
		}
		return AllowedTypesPolicy{Mode: "whitelist", Allowed: list}, nil
	default:
		return AllowedTypesPolicy{}, fmt.Errorf("%w: invalid allowedClasses value %T", ErrInvalidArgument, v)
	}
}

func (p AllowedTypesPolicy) configValue() any {
	switch p.Mode {
	case "none":
		return false
	case "whitelist":
		return slices.Clone(p.Allowed)
	default:
		return true
	}
}

func (p AllowedTypesPolicy) check(types []string) error {
	if len(types) == 0 || p.Mode == "" || p.Mode == "all" {
		return nil
	}
	if p.Mode == "none" {
		return fmt.Errorf("%w: %s", ErrBlockedType, types[0])
	}
	for _, tn := range types {
		if !slices.Contains(p.Allowed, tn) {
			return fmt.Errorf("%w: %s", ErrBlockedType, tn)
		}
	}
	return nil
}

// collectStructTypes walks v and returns sorted unique struct type names
// encountered (excluding nil interfaces and basic containers).
func collectStructTypes(v any) []string {
	if v == nil {
		return nil
	}
	seen := map[string]struct{}{}
	var walk func(rv reflect.Value)
	walk = func(rv reflect.Value) {
		if !rv.IsValid() {
			return
		}
		switch rv.Kind() {
		case reflect.Interface, reflect.Pointer:
			if rv.IsNil() {
				return
			}
			walk(rv.Elem())
		case reflect.Struct:
			seen[rv.Type().String()] = struct{}{}
		case reflect.Slice, reflect.Array:
			for i := range rv.Len() {
				walk(rv.Index(i))
			}
		case reflect.Map:
			iter := rv.MapRange()
			for iter.Next() {
				walk(iter.Key())
				walk(iter.Value())
			}
		}
	}
	walk(reflect.ValueOf(v))
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// asInt64 reports whether v is a signed integer value suitable for raw ASCII
// counter storage in Redis and Memcached.
func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case int16:
		return int64(x), true
	case int8:
		return int64(x), true
	default:
		return 0, false
	}
}

// encodeValue serializes v into a single-line ASCII-safe string.
// When rawInts is true, integer values are encoded as bare decimal strings so
// Redis INCRBY/DECRBY and Memcached incr/decr operate natively on them.
// serializer must be "gob" (default) or "json".
func encodeValue(v any, serializer string, rawInts bool) (string, bool, error) {
	if rawInts {
		if n, ok := asInt64(v); ok {
			return strconv.FormatInt(n, 10), true, nil
		}
	}
	if serializer == "json" {
		b, err := json.Marshal(v)
		if err != nil {
			return "", false, fmt.Errorf("cache json encode: %w", err)
		}
		return jsonPrefix + string(b), false, nil
	}
	var buf bytes.Buffer
	env := gobEnvelope{IsNil: v == nil, Value: v}
	if err := gob.NewEncoder(&buf).Encode(&env); err != nil {
		return "", false, fmt.Errorf("cache gob encode: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(buf.Bytes())
	types := collectStructTypes(v)
	if len(types) > 0 {
		return gobPrefix + "T:" + strings.Join(types, ",") + ":" + encoded, false, nil
	}
	return gobPrefix + encoded, false, nil
}

// decodeValue reverses encodeValue, enforcing policy on struct types.
func decodeValue(raw string, rawInts bool, policy AllowedTypesPolicy) (any, error) {
	if rawInts && asciiIntRe.MatchString(raw) {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("cache int decode: %w", err)
		}
		return n, nil
	}
	if payload, ok := strings.CutPrefix(raw, jsonPrefix); ok {
		var v any
		dec := json.NewDecoder(strings.NewReader(payload))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("cache json decode: %w", err)
		}
		return normalizeJSONNumbers(v), nil
	}
	if rest, ok := strings.CutPrefix(raw, gobPrefix); ok {
		var types []string
		if afterT, hasTypes := strings.CutPrefix(rest, "T:"); hasTypes {
			typeList, b64, found := strings.Cut(afterT, ":")
			if !found {
				return nil, fmt.Errorf("cache gob decode: malformed type header")
			}
			if typeList != "" {
				types = strings.Split(typeList, ",")
			}
			rest = b64
		}
		if err := policy.check(types); err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return nil, fmt.Errorf("cache gob base64 decode: %w", err)
		}
		var env gobEnvelope
		if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&env); err != nil {
			return nil, fmt.Errorf("cache gob decode: %w", err)
		}
		if env.IsNil {
			return nil, nil
		}
		return env.Value, nil
	}
	// Fallback for plain unserialized strings (e.g. written with serialize: false).
	return raw, nil
}

func normalizeJSONNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	case []any:
		for i, elem := range x {
			x[i] = normalizeJSONNumbers(elem)
		}
		return x
	case map[string]any:
		for k, elem := range x {
			x[k] = normalizeJSONNumbers(elem)
		}
		return x
	default:
		return v
	}
}
