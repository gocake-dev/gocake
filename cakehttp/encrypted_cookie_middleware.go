package cakehttp

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// EncryptedCookieMiddleware encrypts the values of the cookies it names
// as the response sets them, and decrypts them as requests bring them
// back (CakePHP's EncryptedCookieMiddleware with the "aes" cipher), so a
// client can neither read nor change them. The format is
// utility.EncryptCookie's, which CakePHP reads and writes as well. A
// cookie a client forged or changed reaches the application as "". To use
// several keys, add the middleware once per key.
//
// As in CakePHP, a value is not tied to its cookie's name: a client may
// copy one encrypted cookie's value into another named cookie, which then
// decrypts to the first one's value. Pass WithBindNames() to close that.
type EncryptedCookieMiddleware struct {
	names  []string
	mapped map[string]struct{}
	key    []byte
	bound  bool
}

// EncryptedCookieOption configures NewEncryptedCookieMiddleware.
type EncryptedCookieOption func(*EncryptedCookieMiddleware)

// WithBindNames makes the middleware encrypt each cookie's name with its
// value and refuse a value encrypted for another name, which then reaches
// the application as "", as a forged one does. The ciphertext keeps
// CakePHP's format, but a CakePHP application decrypting a bound cookie
// reads the name and a NUL byte before the value, and cookies encrypted
// before WithBindNames was turned on read as "": enable it unless a PHP
// application shares the cookies.
func WithBindNames() EncryptedCookieOption {
	return func(m *EncryptedCookieMiddleware) { m.bound = true }
}

// NewEncryptedCookieMiddleware returns the middleware for the cookies
// names, encrypted with key and the application's salt (utility.SetSalt).
// Cookie names are matched after applying PHP's cookie-name normalization
// (dots and spaces before '[' become '_'), matching ServerRequest.Cookies.
// A key shorter than 32 bytes is an error wrapping utility.ErrInvalidKey.
func NewEncryptedCookieMiddleware(names []string, key []byte, opts ...EncryptedCookieOption) (*EncryptedCookieMiddleware, error) {
	if len(key) < 32 {
		return nil, fmt.Errorf("encrypted cookies: %w", utility.ErrInvalidKey)
	}
	mapped := make(map[string]struct{}, len(names))
	for _, name := range names {
		mapped[phpCookieName(name)] = struct{}{}
	}
	m := &EncryptedCookieMiddleware{
		names:  slices.Clone(names),
		mapped: mapped,
		key:    slices.Clone(key),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m, nil
}

func (m *EncryptedCookieMiddleware) matchesName(name string) bool {
	_, ok := m.mapped[phpCookieName(name)]
	return ok
}

// encrypt encrypts the value of the cookie name.
func (m *EncryptedCookieMiddleware) encrypt(name, value string) (string, error) {
	if m.bound {
		value = phpCookieName(name) + "\x00" + value
	}
	return utility.EncryptCookie(value, m.key)
}

// decrypt decrypts the value of the cookie name; a bound value encrypted
// for another name is "". (Cookie names cannot hold a NUL byte, so the
// name ends at the first one.)
func (m *EncryptedCookieMiddleware) decrypt(name, value string) (string, error) {
	plain, err := utility.DecryptCookie(value, m.key)
	if err != nil || !m.bound {
		return plain, err
	}
	rest, ok := strings.CutPrefix(plain, phpCookieName(name)+"\x00")
	if !ok {
		return "", nil
	}
	return rest, nil
}

// Process decrypts the named request cookies, calls next, and encrypts the
// named cookies of its response: those set with Response.SetCookie and
// those in Set-Cookie headers. A missing salt is an error. A response
// returned with an error is passed on unchanged.
func (m *EncryptedCookieMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	if cookies := req.Cookies(); len(cookies) > 0 {
		changed := false
		for name, value := range cookies {
			if !m.matchesName(name) {
				continue
			}
			plain, err := m.decrypt(name, value)
			if err != nil {
				return nil, err
			}
			cookies[name] = plain
			changed = true
		}
		if changed {
			req = req.WithCookies(cookies)
		}
	}
	resp, err := next.Handle(req)
	if err != nil || resp == nil {
		return resp, err
	}
	if err := m.encodeSetCookieHeader(resp); err != nil {
		return nil, errors.Join(err, resp.Close())
	}
	if err := m.encodeCookies(resp); err != nil {
		return nil, errors.Join(err, resp.Close())
	}
	return resp, nil
}

// encodeCookies encrypts the named cookies set with SetCookie.
func (m *EncryptedCookieMiddleware) encodeCookies(resp *Response) error {
	for _, c := range resp.Cookies() {
		if !m.matchesName(c.Name) {
			continue
		}
		value, err := m.encrypt(c.Name, c.Value)
		if err != nil {
			return err
		}
		encrypted := *c //nolint:gosec // a copy of the application's cookie: its Secure, HttpOnly and SameSite are the application's choice
		encrypted.Value = value
		if err := resp.SetCookie(&encrypted); err != nil {
			return err
		}
	}
	return nil
}

// encodeSetCookieHeader encrypts the named cookies of the Set-Cookie
// headers. The name and value are read as CookieCollection::createFromHeader
// reads them (up to the first ";", urldecoded) and the value is written
// rawurlencoded; the attributes, and the headers of other cookies, are
// kept as they were written.
func (m *EncryptedCookieMiddleware) encodeSetCookieHeader(resp *Response) error {
	headers := resp.Header().Values("Set-Cookie")
	if len(headers) == 0 {
		return nil
	}
	out := make([]string, len(headers))
	for i, line := range headers {
		out[i] = line
		pair, attributes, hasAttributes := strings.Cut(line, ";")
		rawName, rawValue, _ := strings.Cut(pair, "=")
		name := utility.URLDecode(rawName)
		if !m.matchesName(name) {
			continue
		}
		value, err := m.encrypt(name, utility.URLDecode(rawValue))
		if err != nil {
			return err
		}
		out[i] = rawName + "=" + utility.RawURLEncode(value)
		if hasAttributes {
			out[i] += ";" + attributes
		}
	}
	resp.Header()["Set-Cookie"] = out
	return nil
}

// BindNames returns a copy configured to bind cookie names. It never mutates
// the middleware. Prefer WithBindNames at construction; retain the returned
// copy when migrating callers of the former mutable builder.
func (m *EncryptedCookieMiddleware) BindNames() *EncryptedCookieMiddleware {
	copy := *m
	copy.bound = true
	return &copy
}
