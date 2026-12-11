package view

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/gocake-dev/gocake/cakehttp"
)

// JSONView renders view variables as JSON, CakePHP's JsonView. Its options
// (Builder.SetOption):
//
//   - "serialize": which variables to encode. A string encodes that
//     variable alone; a []string encodes an object of those variables
//     ({"articles": [...]}) in that order, leaving out names that are not
//     set; a [][2]string does the same with each pair {key, variable}
//     renaming a variable; true encodes all variables (in name order: Go
//     does not keep the order they were set in). Without it, the view
//     renders the template from the "json" subfolder of the template path
//     (Articles/json/index.html) without a layout.
//   - "jsonOptions": a JSONFlags; false for none. The default escapes
//     <, >, &, ' and " inside strings, so the output is safe in HTML.
//   - "jsonp": true, or the name of a query parameter (true means
//     "callback"): when the request has it, the output is wrapped as
//     <callback>(<json>) and its type is application/javascript.
//
// With the templates in debug mode the JSON is indented by four spaces.
var JSONView Class = jsonView{}

// JSONFlags are the escaping flags of JSONView's jsonOptions option, as
// PHP's JSON_HEX_* flags: each makes a character inside strings a \u
// escape.
type JSONFlags int

// The JSON escaping flags.
const (
	// JSONHexTag escapes < and > as \u003C and \u003E.
	JSONHexTag JSONFlags = 1 << iota
	// JSONHexAmp escapes & as \u0026.
	JSONHexAmp
	// JSONHexApos escapes ' as \u0027.
	JSONHexApos
	// JSONHexQuot escapes " as \u0022.
	JSONHexQuot
)

// DefaultJSONFlags are JSONView's flags when the jsonOptions option is not
// set: all four escapes.
const DefaultJSONFlags = JSONHexTag | JSONHexAmp | JSONHexApos | JSONHexQuot

// ErrSerializationFailure is wrapped by JSONView's error when the data
// cannot be encoded, SerializationFailureException.
var ErrSerializationFailure = errors.New("serialization of view data failed")

// ErrSerializeOption is returned by JSONView for a serialize option of a
// type it does not know.
var ErrSerializeOption = errors.New("unsupported serialize option")

// jsonpCallback is what a JSONP callback may be: a JavaScript name or a
// dotted path of names (jQuery.cb_1).
var jsonpCallback = regexp.MustCompile(`^[A-Za-z_$][\w$.]*$`)

type jsonView struct{}

func (jsonView) ContentType() string { return "application/json" }

func (jsonView) Render(ctx context.Context, v *View) (string, error) {
	out, err := renderSerialized(ctx, v, "json", func(data any) (string, error) {
		return encodeJSON(data, v)
	})
	if err != nil {
		return "", err
	}
	var param string
	switch p := v.GetConfig("jsonp").(type) {
	case bool:
		if p {
			param = "callback"
		}
	case string:
		param = p
	}
	if param != "" && v.request != nil {
		if callback := v.request.Query().Get(param); callback != "" {
			if !jsonpCallback.MatchString(callback) {
				return "", cakehttp.NewBadRequestError("Invalid JSONP callback")
			}
			// The leading comment keeps a callback from starting the
			// response with bytes a plugin could sniff (Rosetta Flash).
			out = "/**/" + callback + "(" + out + ")"
			v.contentType = "application/javascript"
		}
	}
	return out, nil
}

// renderSerialized is SerializedView::render: the serialize option's data
// through encode, or else the template from subDir without a layout.
func renderSerialized(ctx context.Context, v *View, subDir string, encode func(any) (string, error)) (string, error) {
	data, ok, err := v.dataToSerialize()
	if err != nil {
		return "", err
	}
	if !ok {
		v.subDir = subDir
		v.autoLayout = false
		return v.RenderTemplate(ctx)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return encode(data)
}

// orderedObject is the object of a serialize list: keys in the list's
// order, which a Go map would lose.
type orderedObject struct {
	keys   []string
	values []any
}

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(o.values[i])
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// dataToSerialize is SerializedView::serializeKeys with
// JsonView::_dataToSerialize. It reports false when there is no serialize
// option (or it is false), so the template is rendered instead, and an
// ErrSerializeOption error for an option of another type.
func (v *View) dataToSerialize() (any, bool, error) {
	var pairs [][2]string
	switch s := v.GetConfig("serialize").(type) {
	case nil:
		return nil, false, nil
	case bool:
		if !s {
			return nil, false, nil
		}
		for _, name := range slices.Sorted(maps.Keys(v.vars)) {
			pairs = append(pairs, [2]string{name, name})
		}
	case string:
		if s == "" {
			return nil, true, nil
		}
		return v.vars[s], true, nil
	case []string:
		for _, name := range s {
			pairs = append(pairs, [2]string{name, name})
		}
	case [][2]string:
		pairs = s
	default:
		return nil, false, fmt.Errorf("%w: %T", ErrSerializeOption, s)
	}
	var obj orderedObject
	for _, p := range pairs {
		if value, ok := v.vars[p[1]]; ok {
			obj.keys = append(obj.keys, p[0])
			obj.values = append(obj.values, value)
		}
	}
	if len(obj.keys) == 0 {
		return nil, true, nil
	}
	return obj, true, nil
}

// encodeJSON is JsonView::_serialize.
func encodeJSON(data any, v *View) (string, error) {
	flags := DefaultJSONFlags
	switch o := v.GetConfig("jsonOptions").(type) {
	case JSONFlags:
		flags = o
	case bool:
		if !o {
			flags = 0
		}
	case nil:
	default:
		return "", fmt.Errorf("view: jsonOptions must be JSONFlags or bool, not %T", o)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(data); err != nil {
		return "", fmt.Errorf("%w: %w", ErrSerializationFailure, err)
	}
	out := escapeJSONStrings(bytes.TrimSuffix(buf.Bytes(), []byte("\n")), flags)
	if v.templates != nil && v.templates.debug {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, out, "", "    "); err != nil {
			return "", fmt.Errorf("%w: %w", ErrSerializationFailure, err)
		}
		return pretty.String(), nil
	}
	return string(out), nil
}

// escapeJSONStrings applies flags to the characters inside the string
// literals of the valid JSON in src.
func escapeJSONStrings(src []byte, flags JSONFlags) []byte {
	if flags == 0 {
		return src
	}
	var out bytes.Buffer
	out.Grow(len(src))
	inString := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			out.WriteByte(c)
			continue
		}
		switch {
		case c == '\\' && i+1 < len(src):
			if src[i+1] == '"' && flags&JSONHexQuot != 0 {
				out.WriteString(`\u0022`)
			} else {
				out.WriteByte(c)
				out.WriteByte(src[i+1])
			}
			i++
		case c == '"':
			inString = false
			out.WriteByte(c)
		case (c == '<' || c == '>') && flags&JSONHexTag != 0:
			fmt.Fprintf(&out, `\u%04X`, c)
		case c == '&' && flags&JSONHexAmp != 0:
			out.WriteString(`\u0026`)
		case c == '\'' && flags&JSONHexApos != 0:
			out.WriteString(`\u0027`)
		default:
			out.WriteByte(c)
		}
	}
	return out.Bytes()
}
