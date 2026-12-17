package cakehttp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/utility/cakexml"
)

// BodyParser turns a request body into the request's parsed body. It
// returns an error for a body it cannot parse, which the
// BodyParserMiddleware answers with 400 Bad Request.
type BodyParser func(body []byte) (map[string]any, error)

// BodyParserConfig configures a BodyParserMiddleware. The zero value
// parses JSON bodies of PUT, POST, PATCH and DELETE requests within the
// default limits.
type BodyParserConfig struct {
	// NoJSON leaves out the JSON parser for application/json and
	// text/json (CakePHP's 'json' => false).
	NoJSON bool
	// XML enables the XML parser for application/xml and text/xml
	// (CakePHP's 'xml' => true). Defaults to false.
	XML bool
	// Methods are the methods whose bodies are parsed; empty means PUT,
	// POST, PATCH and DELETE.
	Methods []string
	// Limits bound what the JSON parser builds: MaxNestingLevel is the
	// deepest nesting of arrays and objects, MaxInputVars the most
	// values (members and elements, at every level) in one body. A body
	// over either limit is refused with 400. Zero fields take
	// DefaultMaxNestingLevel and DefaultMaxInputVars.
	Limits FormLimits
}

// BodyParserMiddleware parses request bodies that ReadServerRequest leaves
// unread, by their Content-Type, into the parsed body (CakePHP's
// BodyParserMiddleware). It is built once and is safe for concurrent use;
// AddParser and SetMethods belong to set-up, before the server starts.
type BodyParserMiddleware struct {
	parsers map[string]BodyParser
	methods []string
}

// ErrJSONLimit is wrapped by the error DecodeJSON returns for a body that
// nests deeper or holds more values than its limits allow.
var ErrJSONLimit = errors.New("JSON body exceeds the input limits")

// NewBodyParserMiddleware makes a BodyParserMiddleware from config.
func NewBodyParserMiddleware(config BodyParserConfig) *BodyParserMiddleware {
	m := &BodyParserMiddleware{parsers: map[string]BodyParser{}}
	m.SetMethods(config.Methods)
	if !config.NoJSON {
		limits := config.Limits.withDefaults()
		m.AddParser([]string{"application/json", "text/json"}, func(body []byte) (map[string]any, error) {
			return DecodeJSON(body, limits)
		})
	}
	if config.XML {
		m.AddParser([]string{"application/xml", "text/xml"}, DecodeXML)
	}
	return m
}

// SetMethods sets the methods whose bodies are parsed; none means PUT,
// POST, PATCH and DELETE. It returns m.
func (m *BodyParserMiddleware) SetMethods(methods []string) *BodyParserMiddleware {
	if len(methods) == 0 {
		methods = []string{http.MethodPut, http.MethodPost, http.MethodPatch, http.MethodDelete}
	}
	m.methods = slices.Clone(methods)
	return m
}

// Methods returns the methods whose bodies are parsed.
func (m *BodyParserMiddleware) Methods() []string { return slices.Clone(m.methods) }

// AddParser sets parser for the content types, compared without regard
// to case; a later parser for a type replaces an earlier one. It returns
// m.
func (m *BodyParserMiddleware) AddParser(types []string, parser BodyParser) *BodyParserMiddleware {
	for _, t := range types {
		m.parsers[strings.ToLower(t)] = parser
	}
	return m
}

// ParserTypes returns the content types that have a parser, sorted.
func (m *BodyParserMiddleware) ParserTypes() []string {
	return slices.Sorted(maps.Keys(m.parsers))
}

// Process parses the body of a request whose method and Content-Type
// (parameters such as charset ignored) have a parser, and passes the
// request on with the result as its parsed body. A body the parser
// refuses is a 400 error; a body over the server's size limit is the
// read error, a 413.
func (m *BodyParserMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	if !slices.Contains(m.methods, req.Method()) {
		return next.Handle(req)
	}
	mediaType, _, _ := strings.Cut(req.HeaderLine("Content-Type"), ";")
	parser, ok := m.parsers[strings.ToLower(mediaType)]
	if !ok {
		return next.Handle(req)
	}
	var body []byte
	if r := req.HTTPRequest(); r.Body != nil {
		var err error
		if body, err = readRequestBody(r.Body); err != nil {
			return nil, err
		}
	}
	parsed, err := parser(body)
	if err != nil {
		// CakePHP throws a BadRequestException without the parser's
		// reason; the client learns no more than that here either.
		return nil, NewBadRequestError("")
	}
	return next.Handle(req.WithParsedBody(parsed).WithBody(NewStreamFromBytes(body)))
}

// DecodeJSON decodes a JSON request body as CakePHP's
// `(array)json_decode($body, true)`: an object becomes a map, a top-level
// array a map keyed "0".."n-1", a scalar the map {"0": value}, and null
// or an empty body an empty map. Nested objects are map[string]any,
// nested arrays []any, integers that fit int64 are int64 and other
// numbers float64. Only an empty body is empty: a body of white space
// or with invalid UTF-8 is an error, as json_decode's.
//
// The body is decoded without recursion, and refused with an error
// wrapping ErrJSONLimit as soon as it nests deeper than
// limits.MaxNestingLevel or holds more than limits.MaxInputVars values.
// Zero limits take the defaults.
func DecodeJSON(body []byte, limits FormLimits) (map[string]any, error) {
	limits = limits.withDefaults()
	if len(body) == 0 {
		return map[string]any{}, nil
	}
	if !utf8.Valid(body) {
		return nil, errors.New("invalid JSON body: malformed UTF-8")
	}
	v, err := decodeJSONValue(body, limits)
	if err != nil {
		return nil, err
	}
	switch v := v.(type) {
	case nil:
		return map[string]any{}, nil
	case map[string]any:
		return v, nil
	case []any:
		out := make(map[string]any, len(v))
		for i, e := range v {
			out[strconv.Itoa(i)] = e
		}
		return out, nil
	default:
		return map[string]any{"0": v}, nil
	}
}

// jsonFrame is a container being decoded: an object (with the key of the
// member whose value comes next) or an array.
type jsonFrame struct {
	object map[string]any
	array  []any
	key    string
	hasKey bool
}

func decodeJSONValue(body []byte, limits FormLimits) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var stack []*jsonFrame
	var result any
	done := false
	values := 0
	// add places a finished value in the container on top of the stack,
	// or makes it the result.
	add := func(v any) {
		if len(stack) == 0 {
			result, done = v, true
			return
		}
		top := stack[len(stack)-1]
		if top.object != nil {
			top.object[top.key] = v
			top.hasKey = false
			return
		}
		top.array = append(top.array, v)
	}
	for !done {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid JSON body: %w", err)
		}
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.object != nil && !top.hasKey {
				if key, ok := tok.(string); ok {
					top.key, top.hasKey = key, true
					continue
				}
			}
		}
		if d, ok := tok.(json.Delim); !ok || d == '{' || d == '[' {
			// A value starts: count it against the limit.
			if len(stack) > 0 {
				values++
				if values > limits.MaxInputVars {
					return nil, fmt.Errorf("%w: more than %d values", ErrJSONLimit, limits.MaxInputVars)
				}
			}
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{', '[':
				if len(stack) >= limits.MaxNestingLevel {
					return nil, fmt.Errorf("%w: nested deeper than %d levels", ErrJSONLimit, limits.MaxNestingLevel)
				}
				f := &jsonFrame{}
				if t == '{' {
					f.object = map[string]any{}
				} else {
					f.array = []any{}
				}
				stack = append(stack, f)
			default: // '}' or ']'
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.object != nil {
					add(f.object)
				} else {
					add(f.array)
				}
			}
		case json.Number:
			add(jsonNumber(t))
		default: // string, bool or nil
			add(t)
		}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid JSON body: data after the top-level value")
	}
	return result, nil
}

// jsonNumber converts a JSON number as PHP's json_decode does: an integer
// literal that fits int64 is an int64, anything else a float64.
func jsonNumber(n json.Number) any {
	s := n.String()
	if !strings.ContainsAny(s, ".eE") {
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return i
		}
	}
	// Out of float64 range ParseFloat gives ±Inf, as PHP's json_decode.
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// DecodeXML decodes an XML request body into a map, porting CakePHP's
// BodyParserMiddleware::decodeXml. External files are never read, and
// documents declaring DTD entities (such as internal entity expansion bombs)
// or malformed XML yield an empty map without error, matching CakePHP.
func DecodeXML(body []byte) (map[string]any, error) {
	if len(body) == 0 {
		return map[string]any{}, nil
	}
	raw := string(body)
	// Reject DTD entity declarations (e.g. billion laughs / XXE) as CakePHP's
	// DOMDocument with loadEntities=false produces no parsed payload.
	if strings.Contains(strings.ToUpper(raw), "<!ENTITY") {
		return map[string]any{}, nil
	}
	doc, err := cakexml.Build(raw, cakexml.BuildOptions{ReadFile: false, LoadEntities: false})
	if err != nil || doc == nil || doc.Root() == nil {
		return map[string]any{}, nil
	}
	out, err := cakexml.ToArray(doc.Root())
	if err != nil || out == nil {
		return map[string]any{}, nil
	}
	return out, nil
}
