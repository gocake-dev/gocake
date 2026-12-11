package cakehttp

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// DataString returns the body field at key (a dot-separated path into the
// parsed body) as a string, handling both form-urlencoded strings and scalar
// JSON values (numbers, json.Number, booleans). Missing, nil, slice, and map
// values return "".
func (r *ServerRequest) DataString(key string) string {
	switch v := r.Data(key).(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case int:
		return strconv.Itoa(v)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		return ""
	}
}

// DataInt returns the body field at key parsed as an int, working uniformly
// across form-urlencoded strings and JSON numbers (int64, float64, json.Number).
func (r *ServerRequest) DataInt(key string) (int, bool) {
	return parseIntValue(r.Data(key))
}

// DataBool returns the body field at key as a boolean, accepting JSON bools,
// numeric 1, and case-insensitive form strings ("1", "true", "on", "yes").
func (r *ServerRequest) DataBool(key string) bool {
	switch v := r.Data(key).(type) {
	case bool:
		return v
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "on", "yes":
			return true
		}
		return false
	case json.Number:
		s := strings.TrimSpace(v.String())
		if s == "1" {
			return true
		}
		if n, ok := parseIntValue(v); ok {
			return n == 1
		}
		return false
	case int:
		return v == 1
	case int8:
		return v == 1
	case int16:
		return v == 1
	case int32:
		return v == 1
	case int64:
		return v == 1
	case uint:
		return v == 1
	case uint8:
		return v == 1
	case uint16:
		return v == 1
	case uint32:
		return v == 1
	case uint64:
		return v == 1
	case float32:
		return v == 1
	case float64:
		return v == 1
	default:
		return false
	}
}

// DataIntSlice returns the body field at key as a slice of ints, working
// uniformly across form-urlencoded values (string, []string, []any) and JSON
// arrays ([]any of int64/float64/json.Number/string, []int, or a single scalar).
// Unparseable or empty elements are skipped.
func (r *ServerRequest) DataIntSlice(key string) []int {
	raw := r.Data(key)
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []int:
		return slices.Clone(v)
	case []int64:
		var out []int
		for _, item := range v {
			if n, ok := parseIntValue(item); ok {
				out = append(out, n)
			}
		}
		return out
	case []string:
		var out []int
		for _, item := range v {
			if n, ok := parseIntValue(item); ok {
				out = append(out, n)
			}
		}
		return out
	case []any:
		var out []int
		for _, item := range v {
			if n, ok := parseIntValue(item); ok {
				out = append(out, n)
			}
		}
		return out
	default:
		if n, ok := parseIntValue(raw); ok {
			return []int{n}
		}
		return nil
	}
}

// ParamInt returns the routing parameter name parsed as an int, or a 400
// Bad Request HTTPError if the parameter is missing or not an integer.
func (r *ServerRequest) ParamInt(name string) (int, error) {
	v := r.Param(name)
	if v == nil {
		return 0, NewBadRequestError(fmt.Sprintf("missing integer parameter %q", name))
	}
	n, ok := parseIntValue(v)
	if !ok {
		return 0, NewBadRequestError(fmt.Sprintf("invalid integer parameter %q", name))
	}
	return n, nil
}

func parseIntValue(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int8:
		return int(v), true
	case int16:
		return int(v), true
	case int32:
		return int(v), true
	case int64:
		if v < math.MinInt || v > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case uint:
		if uint64(v) > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case uint8:
		return int(v), true
	case uint16:
		return int(v), true
	case uint32:
		if uint64(v) > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case uint64:
		if v > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < float64(math.MinInt) || f >= float64(math.MaxInt) {
			return 0, false
		}
		return int(f), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < float64(math.MinInt) || v >= float64(math.MaxInt) {
			return 0, false
		}
		return int(v), true
	case json.Number:
		s := strings.TrimSpace(v.String())
		if n, err := strconv.Atoi(s); err == nil {
			return n, true
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		return parseIntValue(f)
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		n, err := strconv.Atoi(s)
		return n, err == nil
	default:
		return 0, false
	}
}
