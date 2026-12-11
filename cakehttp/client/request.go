package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility/cakehash"
	"github.com/gocake-dev/gocake/utility/cakexml"
)

// HTTP method constants matching Cake\Http\Client\Request.
const (
	MethodGet     = http.MethodGet
	MethodPost    = http.MethodPost
	MethodPut     = http.MethodPut
	MethodDelete  = http.MethodDelete
	MethodPatch   = http.MethodPatch
	MethodHead    = http.MethodHead
	MethodOptions = http.MethodOptions
	MethodTrace   = http.MethodTrace
)

var validHeaderKeyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-_:]+$`)

// HeaderEntry represents an ordered header name and value(s).
type HeaderEntry struct {
	Name   string
	Values []string
}

// Request is an immutable HTTP client request, porting Cake\Http\Client\Request.
type Request struct {
	method          string
	uri             *url.URL
	rawURI          string
	protocolVersion string
	headerOrder     []string
	headers         map[string][]string
	headerNames     map[string]string
	body            *cakehttp.Stream
}

// NewRequest constructs an HTTP client Request.
//
// headers may be nil, map[string]string, map[string][]string, map[string]any,
// or []HeaderEntry (to preserve insertion order). data may be nil, string,
// []byte, *FormData, []Field, map[string]any, or any JSON/XML/form-serializable
// container.
func NewRequest(rawURL, method string, headers any, data any) (*Request, error) {
	if method == "" {
		method = MethodGet
	}
	r := &Request{
		method:          method,
		rawURI:          rawURL,
		protocolVersion: "1.1",
		headers:         map[string][]string{},
		headerNames:     map[string]string{},
		body:            cakehttp.NewStream(""),
	}
	if rawURL != "" {
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidURL, err)
		}
		r.uri = u
	} else {
		r.uri = &url.URL{}
	}

	if err := r.addHeaders(headers); err != nil {
		return nil, err
	}
	r.addDefaultHeaders()
	if err := r.setBodyData(data); err != nil {
		return nil, err
	}
	return r, nil
}

// MustRequest constructs a Request or panics on error. Useful in tests.
func MustRequest(rawURL, method string, headers any, data any) *Request {
	r, err := NewRequest(rawURL, method, headers, data)
	if err != nil {
		panic(err)
	}
	return r
}

func (r *Request) clone() *Request {
	cp := &Request{
		method:          r.method,
		rawURI:          r.rawURI,
		protocolVersion: r.protocolVersion,
		headerOrder:     slices.Clone(r.headerOrder),
		headers:         make(map[string][]string, len(r.headers)),
		headerNames:     make(map[string]string, len(r.headerNames)),
		body:            cakehttp.NewStreamFromBytes(r.body.Bytes()),
	}
	if r.uri != nil {
		u := *r.uri
		cp.uri = &u
	}
	for k, vals := range r.headers {
		cp.headers[k] = slices.Clone(vals)
	}
	for k, v := range r.headerNames {
		cp.headerNames[k] = v
	}
	return cp
}

func (r *Request) addDefaultHeaders() {
	if !r.HasHeader("Connection") {
		_ = r.setHeaderInPlace("Connection", []string{"close"})
	}
	if !r.HasHeader("User-Agent") {
		_ = r.setHeaderInPlace("User-Agent", []string{"CakePHP"})
	}
}

func (r *Request) addHeaders(headers any) error {
	if headers == nil {
		return nil
	}
	switch h := headers.(type) {
	case []HeaderEntry:
		for _, entry := range h {
			if err := r.setHeaderInPlace(entry.Name, entry.Values); err != nil {
				return err
			}
		}
	case map[string]string:
		keys := make([]string, 0, len(h))
		for k := range h {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if err := r.setHeaderInPlace(k, []string{h[k]}); err != nil {
				return err
			}
		}
	case map[string][]string:
		keys := make([]string, 0, len(h))
		for k := range h {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if err := r.setHeaderInPlace(k, h[k]); err != nil {
				return err
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(h))
		for k := range h {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			switch v := h[k].(type) {
			case string:
				if err := r.setHeaderInPlace(k, []string{v}); err != nil {
					return err
				}
			case []string:
				if err := r.setHeaderInPlace(k, v); err != nil {
					return err
				}
			default:
				if err := r.setHeaderInPlace(k, []string{formatScalar(v)}); err != nil {
					return err
				}
			}
		}
	case http.Header:
		keys := make([]string, 0, len(h))
		for k := range h {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if err := r.setHeaderInPlace(k, h[k]); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("%w: unsupported headers type %T", ErrInvalidHeader, headers)
	}
	return nil
}

func (r *Request) setHeaderInPlace(name string, values []string) error {
	if !validHeaderKeyRe.MatchString(name) {
		return fmt.Errorf("%w: `%s` is not a valid header key", ErrInvalidHeader, name)
	}
	cleaned := make([]string, len(values))
	for i, v := range values {
		cleaned[i] = newlineStripper.Replace(v)
	}
	norm := strings.ToLower(name)
	if oldKey, exists := r.headerNames[norm]; exists {
		delete(r.headers, oldKey)
		for i, k := range r.headerOrder {
			if k == oldKey {
				r.headerOrder[i] = name
				break
			}
		}
	} else {
		r.headerOrder = append(r.headerOrder, name)
	}
	r.headerNames[norm] = name
	r.headers[name] = cleaned
	return nil
}

func (r *Request) setBodyData(data any) error {
	if data == nil {
		return nil
	}
	switch v := data.(type) {
	case string:
		r.body = cakehttp.NewStream(v)
		return nil
	case []byte:
		r.body = cakehttp.NewStreamFromBytes(v)
		return nil
	case *FormData:
		if err := r.setHeaderInPlace("Content-Type", []string{v.ContentType()}); err != nil {
			return err
		}
		r.body = cakehttp.NewStream(v.String())
		return nil
	case *cakehttp.Stream:
		r.body = cakehttp.NewStreamFromBytes(v.Bytes())
		return nil
	}

	// Structured payload (map, slice, []Field, cakehash.Container)
	if isEmptyStructuredData(data) {
		return nil
	}
	contentType := strings.ToLower(r.HeaderLine("Content-Type"))
	switch {
	case strings.Contains(contentType, "application/json"):
		encoded, err := json.Marshal(data)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrRequest, err)
		}
		r.body = cakehttp.NewStreamFromBytes(encoded)
	case strings.Contains(contentType, "application/xml"):
		doc, err := cakexml.FromArray(data, cakexml.ArrayOptions{})
		if err != nil {
			return fmt.Errorf("%w: %w", ErrRequest, err)
		}
		r.body = cakehttp.NewStream(doc.XML())
	default:
		fd := NewFormData()
		fd.AddMany(data)
		if err := r.setHeaderInPlace("Content-Type", []string{fd.ContentType()}); err != nil {
			return err
		}
		r.body = cakehttp.NewStream(fd.String())
	}
	return nil
}

func isEmptyStructuredData(data any) bool {
	switch d := data.(type) {
	case map[string]any:
		return len(d) == 0
	case []Field:
		return len(d) == 0
	case []any:
		return len(d) == 0
	case []string:
		return len(d) == 0
	case cakehash.Container:
		for range cakehash.Each(d) {
			return false
		}
		return true
	}
	return false
}

// Method returns the HTTP method.
func (r *Request) Method() string { return r.method }

// WithMethod returns a copy of r with the given HTTP method.
func (r *Request) WithMethod(method string) *Request {
	cp := r.clone()
	cp.method = method
	return cp
}

// URI returns a copy of the parsed request URL.
func (r *Request) URI() *url.URL {
	if r.uri == nil {
		return &url.URL{}
	}
	u := *r.uri
	return &u
}

// URIString returns the string representation of the request URI.
func (r *Request) URIString() string {
	if r.uri == nil {
		return r.rawURI
	}
	return r.uri.String()
}

// WithURI returns a copy of r with a new URI.
func (r *Request) WithURI(u *url.URL) *Request {
	cp := r.clone()
	if u != nil {
		uCopy := *u
		cp.uri = &uCopy
		cp.rawURI = uCopy.String()
	} else {
		cp.uri = &url.URL{}
		cp.rawURI = ""
	}
	return cp
}

// RequestTarget returns the path and query string ("/path?query") of the URI.
func (r *Request) RequestTarget() string {
	if r.uri == nil {
		return "/"
	}
	target := r.uri.EscapedPath()
	if target == "" {
		target = "/"
	}
	if r.uri.RawQuery != "" {
		target += "?" + r.uri.RawQuery
	}
	return target
}

// ProtocolVersion returns the HTTP protocol version (e.g. "1.1", "2").
func (r *Request) ProtocolVersion() string { return r.protocolVersion }

// WithProtocolVersion returns a copy of r with the given HTTP protocol version.
func (r *Request) WithProtocolVersion(version string) *Request {
	cp := r.clone()
	cp.protocolVersion = version
	return cp
}

// HasHeader reports whether name exists (case-insensitive).
func (r *Request) HasHeader(name string) bool {
	_, ok := r.headerNames[strings.ToLower(name)]
	return ok
}

// Header returns the values for name (case-insensitive).
func (r *Request) Header(name string) []string {
	key, ok := r.headerNames[strings.ToLower(name)]
	if !ok {
		return nil
	}
	return slices.Clone(r.headers[key])
}

// HeaderLine returns the comma-joined values for name (case-insensitive).
func (r *Request) HeaderLine(name string) string {
	return strings.Join(r.Header(name), ", ")
}

// Headers returns a copy of all headers preserving original key casing.
func (r *Request) Headers() map[string][]string {
	out := make(map[string][]string, len(r.headers))
	for k, vals := range r.headers {
		out[k] = slices.Clone(vals)
	}
	return out
}

// OrderedHeaders returns all headers in insertion order.
func (r *Request) OrderedHeaders() []HeaderEntry {
	out := make([]HeaderEntry, 0, len(r.headerOrder))
	for _, k := range r.headerOrder {
		out = append(out, HeaderEntry{
			Name:   k,
			Values: slices.Clone(r.headers[k]),
		})
	}
	return out
}

// WithHeader returns a copy of r with header name replaced by values.
func (r *Request) WithHeader(name string, values ...string) *Request {
	cp := r.clone()
	_ = cp.setHeaderInPlace(name, values)
	return cp
}

// WithAddedHeader returns a copy of r with values appended to header name.
func (r *Request) WithAddedHeader(name string, values ...string) *Request {
	cp := r.clone()
	norm := strings.ToLower(name)
	if existingKey, ok := cp.headerNames[norm]; ok {
		merged := append(slices.Clone(cp.headers[existingKey]), values...)
		_ = cp.setHeaderInPlace(existingKey, merged)
		return cp
	}
	_ = cp.setHeaderInPlace(name, values)
	return cp
}

// WithoutHeader returns a copy of r with header name removed.
func (r *Request) WithoutHeader(name string) *Request {
	cp := r.clone()
	norm := strings.ToLower(name)
	if key, ok := cp.headerNames[norm]; ok {
		delete(cp.headerNames, norm)
		delete(cp.headers, key)
		cp.headerOrder = slices.DeleteFunc(cp.headerOrder, func(s string) bool { return s == key })
	}
	return cp
}

// Body returns the request body stream.
func (r *Request) Body() *cakehttp.Stream { return r.body }

// StringBody returns the request body as a string without mutating the cursor.
func (r *Request) StringBody() string {
	if r.body == nil {
		return ""
	}
	return r.body.String()
}

// WithBody returns a copy of r with body replaced.
func (r *Request) WithBody(body *cakehttp.Stream) *Request {
	cp := r.clone()
	if body == nil {
		cp.body = cakehttp.NewStream("")
	} else {
		cp.body = cakehttp.NewStreamFromBytes(body.Bytes())
	}
	return cp
}

// WithStringBody returns a copy of r with body set to s.
func (r *Request) WithStringBody(s string) *Request {
	cp := r.clone()
	cp.body = cakehttp.NewStream(s)
	return cp
}
