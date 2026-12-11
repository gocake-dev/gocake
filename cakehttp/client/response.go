package client

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility/cakexml"
)

var (
	statusLineRe = regexp.MustCompile(`(?i)^HTTP/([\d.]+)\s+([0-9]+)(.*)`)
	charsetRe    = regexp.MustCompile(`(?i)charset\s*=\s*["']?([^"';\s]+)["']?`)
)

// Response represents an HTTP client response, porting Cake\Http\Client\Response.
type Response struct {
	protocolVersion string
	statusCode      int
	reasonPhrase    string
	headerOrder     []string
	headers         map[string][]string
	headerNames     map[string]string
	body            *cakehttp.Stream
	cookies         *cakehttp.CookieCollection
}

// NewResponse creates a Response from raw HTTP header lines (including an
// optional status line like "HTTP/1.1 200 OK") and a body string.
//
// If the response carries "Content-Encoding: gzip", the body is automatically
// decompressed.
func NewResponse(headers []string, body string) (*Response, error) {
	r := &Response{
		protocolVersion: "1.1",
		headers:         map[string][]string{},
		headerNames:     map[string]string{},
	}
	r.parseHeaders(headers)

	rawBody := []byte(body)
	if strings.EqualFold(r.HeaderLine("Content-Encoding"), "gzip") && len(rawBody) > 0 {
		decoded, err := decodeGzipBody(rawBody)
		if err != nil {
			return nil, err
		}
		rawBody = decoded
	}
	r.body = cakehttp.NewStreamFromBytes(rawBody)
	return r, nil
}

// MustResponse creates a Response or panics on error. Useful in tests.
func MustResponse(headers []string, body string) *Response {
	r, err := NewResponse(headers, body)
	if err != nil {
		panic(err)
	}
	return r
}

// NewResponseFromHTTP converts a stdlib *http.Response and pre-read body bytes
// into a client *Response.
func NewResponseFromHTTP(hr *http.Response, body []byte) (*Response, error) {
	r := &Response{
		protocolVersion: fmt.Sprintf("%d.%d", hr.ProtoMajor, hr.ProtoMinor),
		statusCode:      hr.StatusCode,
		headers:         map[string][]string{},
		headerNames:     map[string]string{},
	}
	if _, reason, ok := strings.Cut(hr.Status, " "); ok {
		r.reasonPhrase = strings.TrimSpace(reason)
	} else {
		r.reasonPhrase = http.StatusText(hr.StatusCode)
	}
	keys := make([]string, 0, len(hr.Header))
	for k := range hr.Header {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		vals := slices.Clone(hr.Header[k])
		r.headerOrder = append(r.headerOrder, k)
		r.headers[k] = vals
		r.headerNames[strings.ToLower(k)] = k
	}
	rawBody := body
	if strings.EqualFold(r.HeaderLine("Content-Encoding"), "gzip") && len(rawBody) > 0 {
		decoded, err := decodeGzipBody(rawBody)
		if err != nil {
			return nil, err
		}
		rawBody = decoded
	}
	r.body = cakehttp.NewStreamFromBytes(rawBody)
	return r, nil
}

func decodeGzipBody(body []byte) ([]byte, error) {
	if gr, err := gzip.NewReader(bytes.NewReader(body)); err == nil {
		decoded, readErr := io.ReadAll(gr)
		_ = gr.Close()
		if readErr == nil {
			return decoded, nil
		}
	}
	// Fallback matching CakePHP's raw gzinflate handling for minimal gzip headers.
	offset := 0
	if len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b {
		offset = 2
	}
	if len(body) > offset+8 && body[offset] == 0x08 {
		fr := flate.NewReader(bytes.NewReader(body[offset+8:]))
		decoded, err := io.ReadAll(fr)
		_ = fr.Close()
		if err == nil {
			return decoded, nil
		}
	}
	return nil, ErrGzipDecode
}

func (r *Response) parseHeaders(headers []string) {
	for _, line := range headers {
		if m := statusLineRe.FindStringSubmatch(line); m != nil {
			r.protocolVersion = m[1]
			code, _ := strconv.Atoi(m[2])
			r.statusCode = code
			r.reasonPhrase = strings.TrimSpace(m[3])
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		norm := strings.ToLower(name)
		if existingKey, exists := r.headerNames[norm]; exists {
			r.headers[existingKey] = append(r.headers[existingKey], value)
		} else {
			r.headerOrder = append(r.headerOrder, name)
			r.headerNames[norm] = name
			r.headers[name] = []string{value}
		}
	}
}

func (r *Response) clone() *Response {
	cp := &Response{
		protocolVersion: r.protocolVersion,
		statusCode:      r.statusCode,
		reasonPhrase:    r.reasonPhrase,
		headerOrder:     slices.Clone(r.headerOrder),
		headers:         make(map[string][]string, len(r.headers)),
		headerNames:     make(map[string]string, len(r.headerNames)),
		body:            cakehttp.NewStreamFromBytes(r.body.Bytes()),
	}
	for k, vals := range r.headers {
		cp.headers[k] = slices.Clone(vals)
	}
	for k, v := range r.headerNames {
		cp.headerNames[k] = v
	}
	return cp
}

// ProtocolVersion returns the HTTP protocol version (e.g. "1.0", "1.1").
func (r *Response) ProtocolVersion() string { return r.protocolVersion }

// StatusCode returns the HTTP status code.
func (r *Response) StatusCode() int { return r.statusCode }

// ReasonPhrase returns the HTTP reason phrase, or "" when absent.
func (r *Response) ReasonPhrase() string { return r.reasonPhrase }

// WithStatus returns a copy of r with status code and optional reason phrase.
func (r *Response) WithStatus(code int, reasonPhrase ...string) *Response {
	cp := r.clone()
	cp.statusCode = code
	if len(reasonPhrase) > 0 {
		cp.reasonPhrase = reasonPhrase[0]
	} else {
		cp.reasonPhrase = http.StatusText(code)
	}
	return cp
}

// IsOk reports whether the status code is in the 200-399 range.
func (r *Response) IsOk() bool {
	return r.statusCode >= 200 && r.statusCode <= 399
}

// IsSuccess reports whether the status code is in the 200-299 range.
func (r *Response) IsSuccess() bool {
	return r.statusCode >= 200 && r.statusCode <= 299
}

// IsRedirect reports whether the response has a redirect status code
// (301, 302, 303, 307, 308) and a non-empty Location header.
func (r *Response) IsRedirect() bool {
	switch r.statusCode {
	case http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect:
		return r.HeaderLine("Location") != ""
	default:
		return false
	}
}

// HasHeader reports whether name exists (case-insensitive).
func (r *Response) HasHeader(name string) bool {
	_, ok := r.headerNames[strings.ToLower(name)]
	return ok
}

// Header returns the values for name (case-insensitive).
func (r *Response) Header(name string) []string {
	key, ok := r.headerNames[strings.ToLower(name)]
	if !ok {
		return nil
	}
	return slices.Clone(r.headers[key])
}

// HeaderLine returns the comma-joined values for name (case-insensitive).
func (r *Response) HeaderLine(name string) string {
	return strings.Join(r.Header(name), ", ")
}

// Headers returns a copy of all headers.
func (r *Response) Headers() map[string][]string {
	out := make(map[string][]string, len(r.headers))
	for k, vals := range r.headers {
		out[k] = slices.Clone(vals)
	}
	return out
}

// WithHeader returns a copy of r with header name replaced.
func (r *Response) WithHeader(name string, values ...string) *Response {
	cp := r.clone()
	norm := strings.ToLower(name)
	if oldKey, ok := cp.headerNames[norm]; ok {
		delete(cp.headers, oldKey)
		for i, k := range cp.headerOrder {
			if k == oldKey {
				cp.headerOrder[i] = name
				break
			}
		}
	} else {
		cp.headerOrder = append(cp.headerOrder, name)
	}
	cp.headerNames[norm] = name
	cp.headers[name] = slices.Clone(values)
	return cp
}

// Encoding returns the charset from the Content-Type header, or "" if absent.
func (r *Response) Encoding() string {
	ct := r.HeaderLine("Content-Type")
	if ct == "" {
		return ""
	}
	if m := charsetRe.FindStringSubmatch(ct); m != nil {
		return m[1]
	}
	return ""
}

// Body returns the response body stream.
func (r *Response) Body() *cakehttp.Stream { return r.body }

// StringBody returns the response body as a string without advancing the cursor.
func (r *Response) StringBody() string {
	if r.body == nil {
		return ""
	}
	return r.body.String()
}

// JSON decodes the response body as JSON, returning nil if the body is empty
// or not valid JSON.
func (r *Response) JSON() any {
	s := r.StringBody()
	if s == "" {
		return nil
	}
	var out any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

// XML parses the response body as an XML document, returning nil if the body
// is empty or cannot be parsed.
func (r *Response) XML() *cakexml.Document {
	s := r.StringBody()
	if s == "" {
		return nil
	}
	doc, err := cakexml.Build(s, cakexml.BuildOptions{})
	if err != nil {
		return nil
	}
	return doc
}

// CookieCollection returns the parsed Set-Cookie headers as a CookieCollection.
func (r *Response) CookieCollection() *cakehttp.CookieCollection {
	if r.cookies == nil {
		r.cookies = cakehttp.CreateCookieCollectionFromHeader(r.Header("Set-Cookie"), cakehttp.CookieOptions{})
	}
	return r.cookies
}

// Cookie returns the scalar value of the named cookie and whether it exists.
func (r *Response) Cookie(name string) (string, bool) {
	c := r.CookieCollection().Lookup(name)
	if c == nil {
		return "", false
	}
	return c.ScalarValue(), true
}

// CookieData returns the attribute map for the named cookie, or nil if absent.
func (r *Response) CookieData(name string) map[string]any {
	c := r.CookieCollection().Lookup(name)
	if c == nil {
		return nil
	}
	return c.ToArray()
}

// Cookies returns a map of all Set-Cookie values keyed by cookie name.
func (r *Response) Cookies() map[string]map[string]any {
	cc := r.CookieCollection()
	out := make(map[string]map[string]any, cc.Count())
	for c := range cc.Iter() {
		out[c.Name()] = c.ToArray()
	}
	return out
}
