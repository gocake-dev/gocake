package cakehttp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// Response is the response an action or middleware builds. CakePHP's
// Response is immutable (withStatus returns a copy); in Go a response is
// built in place, as with net/http's ResponseWriter, so the setters change
// it.
type Response struct {
	status          int
	reasonPhrase    string
	protocol        string
	charset         string
	header          http.Header
	body            bytes.Buffer
	stream          io.Reader // a body read while it is written, after body
	bodyStream      *Stream
	cookies         []*http.Cookie
	cakeCookies     *CookieCollection
	links           *LinkProvider
	cacheDirectives map[string]any
	cacheOrder      []string
	filePath        string
	fileRange       *[2]int64
}

// NewResponse returns an empty 200 response of type text/html in UTF-8,
// CakePHP's defaults.
func NewResponse() *Response {
	r := &Response{
		status:   http.StatusOK,
		protocol: "1.1",
		charset:  "UTF-8",
		header:   http.Header{},
	}
	r.header.Set("Content-Type", "text/html; charset=UTF-8")
	return r
}

// StatusCode returns the status code.
func (r *Response) StatusCode() int { return r.status }

// ReasonPhrase returns the HTTP reason phrase for the response status.
func (r *Response) ReasonPhrase() string {
	if r.reasonPhrase != "" {
		return r.reasonPhrase
	}
	return http.StatusText(r.status)
}

// SetReasonPhrase sets a custom HTTP reason phrase.
func (r *Response) SetReasonPhrase(phrase string) *Response {
	r.reasonPhrase = phrase
	return r
}

// SetStatus sets the status code. For 204 and 304 responses (which have no
// body), Content-Type is cleared, matching CakePHP's Response::_setStatus.
func (r *Response) SetStatus(code int) *Response {
	r.status = code
	if code == http.StatusNoContent || code == http.StatusNotModified {
		r.header.Del("Content-Type")
	}
	return r
}

// Type returns the content type without its parameters ("text/html"),
// Response::getType; "" when there is none.
func (r *Response) Type() string {
	t, _, _ := strings.Cut(r.header.Get("Content-Type"), ";")
	return t
}

// ErrInvalidContentType is returned by SetType for an alias that is not
// in the MIME type map.
var ErrInvalidContentType = errors.New("invalid content type")

// charsetTypes are the non-text types that get a charset, as text/* do.
var charsetTypes = []string{"application/javascript", "application/xml", "application/rss+xml"}

// SetType sets the content type, Response::withType: a full type
// ("application/json") or an extension the MIME type map knows ("json").
// text/* and a few textual application types get "; charset=UTF-8"
// unless the type has parameters already. A 204 or 304 response has no
// content type, so for those it removes the header.
func (r *Response) SetType(contentType string) error {
	if !strings.Contains(contentType, "/") {
		t, ok := MimeType(contentType)
		if !ok {
			return fmt.Errorf("%w: `%s` is an invalid content type", ErrInvalidContentType, contentType)
		}
		contentType = t
	}
	if r.status == http.StatusNoContent || r.status == http.StatusNotModified {
		r.header.Del("Content-Type")
		return nil
	}
	if (strings.HasPrefix(contentType, "text/") || slices.Contains(charsetTypes, contentType)) && !strings.Contains(contentType, ";") {
		contentType += "; charset=UTF-8"
	}
	r.header.Set("Content-Type", contentType)
	return nil
}

// Header returns the header map, to read or change.
func (r *Response) Header() http.Header { return r.header }

// ErrInvalidCookie is wrapped by the error of SetCookie for a cookie that
// cannot be sent (CakePHP's Cookie throws InvalidArgumentException).
var ErrInvalidCookie = errors.New("invalid cookie")

// SetCookie adds c to the cookies the response sets
// (Response::withCookie). Its value is sent rawurlencoded, as CakePHP
// sends it; ServerRequest.Cookie decodes it again. A cookie of the same
// name, domain and path replaces the earlier one, as in CakePHP's
// CookieCollection. A cookie without a path gets "/", Cookie's default,
// rather than the browser's default of the request's directory.
//
// A cookie with an empty name, a name holding any of "=,;", a tab, CR, LF,
// VT or FF (Cookie::validateName), or another name, path or domain that
// net/http will not write, is an error wrapping ErrInvalidCookie, and the
// response is unchanged.
func (r *Response) SetCookie(c *http.Cookie) error {
	if err := validateCookie(c); err != nil {
		return err
	}
	if c.Path == "" {
		withPath := *c //nolint:gosec // a copy of the application's cookie: its Secure, HttpOnly and SameSite are the application's choice
		withPath.Path = "/"
		c = &withPath
	}
	for i, old := range r.cookies {
		if old.Name == c.Name && strings.EqualFold(old.Domain, c.Domain) && old.Path == c.Path {
			r.cookies[i] = c
			return nil
		}
	}
	r.cookies = append(r.cookies, c)
	return nil
}

// validateCookie is Cookie::validateName, then net/http's own check of
// the cookie as it is written (its value encoded).
func validateCookie(c *http.Cookie) error {
	if c.Name == "" {
		return fmt.Errorf("%w: the cookie name cannot be empty", ErrInvalidCookie)
	}
	if strings.ContainsAny(c.Name, "=,;\t\r\n\v\f") {
		return fmt.Errorf("%w: the cookie name `%s` contains invalid characters", ErrInvalidCookie, c.Name)
	}
	encoded := *c //nolint:gosec // a copy, only checked
	encoded.Value = utility.RawURLEncode(c.Value)
	if err := encoded.Valid(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidCookie, err)
	}
	return nil
}

// Cookie returns the first cookie the response sets under name, or nil
// (Response::getCookie). Names match whatever their case, as in
// CakePHP's CookieCollection.
func (r *Response) Cookie(name string) *http.Cookie {
	for _, c := range r.cookies {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

// Cookies returns the cookies the response sets, in the order they were
// added. The Server writes each as a Set-Cookie header (see SetCookie).
func (r *Response) Cookies() []*http.Cookie { return append([]*http.Cookie(nil), r.cookies...) }

// cookieHeader is Cookie::toHeaderValue: the Set-Cookie value of c with
// its value rawurlencoded, so that any byte (a space, a quote, a comma,
// a non-ASCII letter) reaches the client and comes back unchanged through
// ServerRequest.Cookie, where net/http alone would drop or quote it. It
// is "" for a cookie net/http refuses to write (SetCookie refuses those).
func cookieHeader(c *http.Cookie) string {
	encoded := *c //nolint:gosec // a copy of the application's cookie: its Secure, HttpOnly and SameSite are the application's choice
	encoded.Value = utility.RawURLEncode(c.Value)
	return encoded.String()
}

// SetLocation sets the Location header and turns a 200 status into 302
// (Response::withLocation).
func (r *Response) SetLocation(url string) *Response {
	r.header.Set("Location", url)
	if r.status == http.StatusOK {
		r.status = http.StatusFound
	}
	return r
}

// Write appends p to the body.
func (r *Response) Write(p []byte) (int, error) { return r.body.Write(p) }

// WriteString appends s to the body.
func (r *Response) WriteString(s string) (int, error) { return r.body.WriteString(s) }

// SetBody replaces the body with s.
func (r *Response) SetBody(s string) *Response {
	_ = r.Close() // the body is replaced or the write already failed; a close error adds nothing
	r.body.Reset()
	r.body.WriteString(s)
	return r
}

// SetBodyStream replaces the body with stream, which is read only when the
// response is written, so a file is sent without being held in memory
// (CakePHP's Response with a 'stream'). WriteTo closes the stream when it
// is an io.Closer.
func (r *Response) SetBodyStream(stream io.Reader) *Response {
	_ = r.Close() // the body is replaced or the write already failed; a close error adds nothing
	r.body.Reset()
	r.stream = stream
	return r
}

// Body returns the buffered body. The slice is valid until the body
// changes. A body set with SetBodyStream is not buffered: WriteTo reads it.
func (r *Response) Body() []byte { return r.body.Bytes() }

// WriteTo writes the body to w: the buffered body, then the stream, which
// it closes. It is how the Server sends a response, and a response is
// written once.
func (r *Response) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(r.body.Bytes())
	written := int64(n)
	if err != nil || r.stream == nil {
		_ = r.Close() // the body is replaced or the write already failed; a close error adds nothing
		return written, err
	}
	m, err := io.Copy(w, r.stream)
	written += m
	if cerr := r.Close(); err == nil {
		err = cerr
	}
	return written, err
}

// Close closes and forgets the body stream (SetBodyStream), if it is an
// io.Closer. WriteTo closes it after writing; a response that will not be
// written, such as one returned together with an error, is closed by
// whoever drops it.
func (r *Response) Close() error {
	stream := r.stream
	r.stream = nil
	if c, ok := stream.(io.Closer); ok {
		return c.Close()
	}
	return nil
}
