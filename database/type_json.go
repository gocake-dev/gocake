package database

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// JSONOptions are the flags of a JSONType, PHP's JSON_* constants for
// json_encode and json_decode. Without flags the text is written as
// CakePHP writes it: "/" as "\/" and non-ASCII characters as \u escapes.
type JSONOptions uint

// Encoding flags (SetEncodingOptions).
const (
	// JSONUnescapedSlashes writes "/" as it is.
	JSONUnescapedSlashes JSONOptions = 1 << iota
	// JSONUnescapedUnicode writes non-ASCII characters as UTF-8 (U+2028
	// and U+2029 stay escaped).
	JSONUnescapedUnicode
	// JSONHexTag writes < and > as \u003C and \u003E.
	JSONHexTag
	// JSONHexAmp writes & as \u0026.
	JSONHexAmp
	// JSONHexApos writes ' as \u0027.
	JSONHexApos
	// JSONHexQuot writes " inside strings as \u0022.
	JSONHexQuot
	// JSONPrettyPrint indents with four spaces.
	JSONPrettyPrint
)

// Decoding flags (SetDecodingOptions).
const (
	// JSONBigIntAsString reads an integer outside int64 as its text
	// instead of a float64.
	JSONBigIntAsString JSONOptions = 1 << (iota + 16)
)

// JSONType is a value stored as JSON text: CakePHP's JsonType, built for
// "json". In Go a JSON object reads as map[string]any, an array as
// []any, an integer as int64, another number as float64, and strings,
// booleans and null as string, bool and nil.
type JSONType struct {
	NamedType
	encoding JSONOptions
	decoding JSONOptions
}

// NewJSONType builds a JSONType named name.
func NewJSONType(name string) *JSONType {
	return &JSONType{NamedType: NewNamedType(name)}
}

// SetEncodingOptions sets the flags ToDatabase writes with.
func (t *JSONType) SetEncodingOptions(o JSONOptions) *JSONType {
	t.encoding = o
	return t
}

// SetDecodingOptions sets the flags ToGo reads with.
func (t *JSONType) SetDecodingOptions(o JSONOptions) *JSONType {
	t.decoding = o
	return t
}

// ToDatabase encodes the value as JSON text; nil is NULL. A stream (an
// io.Reader or io.Writer) and a value encoding/json cannot encode (a
// channel, a function, NaN) are errors. A json.RawMessage (or pointer to
// one) is validated and written directly without double-encoding (nil or
// empty becomes SQL NULL). Map keys are written in sorted order (Go maps
// have no other).
func (t *JSONType) ToDatabase(value any, _ Driver) (any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case json.RawMessage:
		if len(v) == 0 {
			return nil, nil
		}
		if !json.Valid(v) {
			return nil, fmt.Errorf("%w: invalid json.RawMessage", ErrTypeConversion)
		}
	case *json.RawMessage:
		if v == nil || len(*v) == 0 {
			return nil, nil
		}
		if !json.Valid(*v) {
			return nil, fmt.Errorf("%w: invalid json.RawMessage", ErrTypeConversion)
		}
	case io.Reader, io.Writer:
		return nil, fmt.Errorf("%w: cannot convert a stream (%T) to JSON", ErrTypeConversion, value)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTypeConversion, err)
	}
	out := escapeJSON(bytes.TrimSuffix(b.Bytes(), []byte("\n")), t.encoding)
	if t.encoding&JSONPrettyPrint != 0 {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, out, "", "    "); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrTypeConversion, err)
		}
		out = pretty.Bytes()
	}
	return string(out), nil
}

// escapeJSON rewrites the strings of encoding/json's output with the
// escapes PHP's json_encode uses under the flags o.
func escapeJSON(in []byte, o JSONOptions) []byte {
	var out bytes.Buffer
	out.Grow(len(in))
	inString := false
	for i := 0; i < len(in); {
		c := in[i]
		if !inString {
			out.WriteByte(c)
			inString = c == '"'
			i++
			continue
		}
		switch {
		case c == '"':
			out.WriteByte(c)
			inString = false
		case c == '\\':
			next := in[i+1]
			switch {
			case next == '"' && o&JSONHexQuot != 0:
				out.WriteString(`\u0022`)
			case next == 'u':
				out.Write(in[i : i+6])
				i += 4
			default:
				out.Write(in[i : i+2])
			}
			i++
		case c == '/' && o&JSONUnescapedSlashes == 0:
			out.WriteString(`\/`)
		case (c == '<' || c == '>') && o&JSONHexTag != 0:
			fmt.Fprintf(&out, `\u%04X`, c)
		case c == '&' && o&JSONHexAmp != 0:
			out.WriteString(`\u0026`)
		case c == '\'' && o&JSONHexApos != 0:
			out.WriteString(`\u0027`)
		case c >= utf8.RuneSelf && o&JSONUnescapedUnicode == 0:
			r, size := utf8.DecodeRune(in[i:])
			if r1, r2 := utf16.EncodeRune(r); r1 != utf8.RuneError {
				fmt.Fprintf(&out, `\u%04x\u%04x`, r1, r2)
			} else {
				fmt.Fprintf(&out, `\u%04x`, r)
			}
			i += size
			continue
		default:
			out.WriteByte(c)
		}
		i++
	}
	return out.Bytes()
}

// ToGo decodes JSON text (a string or []byte). A value that is not text,
// and text that is not JSON, read as nil, as PHP's json_decode returns
// null for them.
func (t *JSONType) ToGo(value any, _ Driver) (any, error) {
	var text []byte
	switch v := value.(type) {
	case string:
		text = []byte(v)
	case []byte:
		text = v
	default:
		return nil, nil
	}
	v, err := t.decode(text)
	if err != nil {
		return nil, nil //nolint:nilerr // json_decode returns null for text that is not JSON
	}
	return v, nil
}

// ManyToGo decodes the fields of a row; a field that is not text is an
// error, text that is not JSON reads as nil.
func (t *JSONType) ManyToGo(values map[string]any, fields []string, _ Driver) error {
	for _, f := range fields {
		v, ok := values[f]
		if !ok || v == nil {
			continue
		}
		var text []byte
		switch s := v.(type) {
		case string:
			text = []byte(s)
		case []byte:
			text = s
		default:
			return conversionError(v, "JSON")
		}
		decoded, err := t.decode(text)
		if err != nil {
			decoded = nil
		}
		values[f] = decoded
	}
	return nil
}

// errTrailingJSON is text after the first JSON value.
var errTrailingJSON = errors.New("text after the JSON value")

// decode reads one JSON value with numbers as int64 or float64.
func (t *JSONType) decode(text []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errTrailingJSON
	}
	return t.numbers(v), nil
}

// numbers replaces the json.Number values in v, as json_decode reads
// them: an integer as int64, unless it does not fit (a float64, or its
// text with JSONBigIntAsString), anything else as float64.
func (t *JSONType) numbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := string(x)
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n
			}
			if t.decoding&JSONBigIntAsString != 0 {
				return s
			}
		}
		f, _ := strconv.ParseFloat(s, 64) // json.Number is valid JSON; out of range is ±Inf, as PHP's INF
		return f
	case []any:
		for i := range x {
			x[i] = t.numbers(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = t.numbers(x[k])
		}
	}
	return v
}

// Marshal keeps request data as it is.
func (t *JSONType) Marshal(value any) any { return value }
