package cakehttp_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

const cookieKey = "super secret key that no one can guess"

func encryptedCookieMiddleware(t *testing.T, names ...string) *cakehttp.EncryptedCookieMiddleware {
	t.Helper()
	m, err := cakehttp.NewEncryptedCookieMiddleware(names, []byte(cookieKey))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func encryptCookie(t *testing.T, value string) string {
	t.Helper()
	enc, err := utility.EncryptCookie(value, []byte(cookieKey))
	if err != nil {
		t.Fatal(err)
	}
	return enc
}

// encryptedCookieRequest is a request whose Cookie header carries cookies as the
// Server sends them: values rawurlencoded.
func encryptedCookieRequest(cookies map[string]string) *cakehttp.ServerRequest {
	r := httptest.NewRequest(http.MethodGet, "/cookies/nom", nil)
	var pairs []string
	for name, value := range cookies {
		pairs = append(pairs, name+"="+utility.RawURLEncode(value))
	}
	r.Header.Set("Cookie", strings.Join(pairs, "; "))
	return cakehttp.NewServerRequest(r)
}

// The application reads an encrypted cookie as the value it wrote, and
// the cookies the middleware does not name are left alone.
//
// Ports: Http/Middleware/EncryptedCookieMiddlewareTest::testDecodeRequestCookies
func TestDecodeRequestCookies(t *testing.T) {
	req := encryptedCookieRequest(map[string]string{
		"plain":  "always plain",
		"secret": encryptCookie(t, "decoded"),
	})
	if v, _ := req.Cookie("secret"); v == "decoded" {
		t.Fatal("the request cookie is not encrypted")
	}
	c := &capture{}
	resp, err := encryptedCookieMiddleware(t, "secret", "ninja").Process(req, c)
	if err != nil || resp == nil {
		t.Fatalf("Process = %v, %v", resp, err)
	}
	if v, _ := c.req.Cookie("secret"); v != "decoded" {
		t.Errorf("secret = %q, want decoded", v)
	}
	if v, _ := c.req.Cookie("plain"); v != "always plain" {
		t.Errorf("plain = %q, want always plain", v)
	}
}

// A cookie a client emptied, re-prefixed, altered or filled with
// characters base64 does not have reaches the application as "", not as
// an error the client could provoke at will.
//
// Ports: Http/Middleware/EncryptedCookieMiddlewareTest::testDecodeMalformedCookies
func TestDecodeMalformedCookies(t *testing.T) {
	enc := encryptCookie(t, "secret data")
	prefix := len(utility.CookiePrefix)
	altered := []byte(enc)
	if altered[prefix+10] == 'M' {
		altered[prefix+10] = 'A'
	} else {
		altered[prefix+10] = 'M'
	}
	for name, cookie := range map[string]string{
		"empty":         "",
		"wrong prefix":  "foo" + enc[3:],
		"altered":       string(altered),
		"invalid chars": enc[:prefix+10] + "M#" + enc[prefix+10:],
	} {
		c := &capture{}
		if _, err := encryptedCookieMiddleware(t, "secret").Process(encryptedCookieRequest(map[string]string{"secret": cookie}), c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if v, ok := c.req.Cookie("secret"); !ok || v != "" {
			t.Errorf("%s: secret = %q, %v; want \"\"", name, v, ok)
		}
	}
}

// Cookies the application writes straight into Set-Cookie headers are
// encrypted as well; the others keep their header as it was.
//
// Ports: Http/Middleware/EncryptedCookieMiddlewareTest::testEncodeResponseSetCookieHeader
func TestEncodeResponseSetCookieHeader(t *testing.T) {
	handler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse()
		resp.Header().Add("Set-Cookie", "secret=be%20quiet")
		resp.Header().Add("Set-Cookie", "plain=in%20clear")
		resp.Header().Add("Set-Cookie", "ninja=shuriken; Path=/dojo; HttpOnly")
		return resp, nil
	})
	resp, err := encryptedCookieMiddleware(t, "secret", "ninja").Process(encryptedCookieRequest(nil), handler)
	if err != nil {
		t.Fatal(err)
	}
	headers := resp.Header().Values("Set-Cookie")
	line := strings.Join(headers, ", ")
	if strings.Contains(line, "ninja=shuriken") {
		t.Errorf("ninja is not encrypted: %s", line)
	}
	if headers[1] != "plain=in%20clear" {
		t.Errorf("plain = %q, want it unchanged", headers[1])
	}
	for i, want := range map[int]string{0: "be quiet", 2: "shuriken"} {
		name, rest, _ := strings.Cut(headers[i], "=")
		value, attributes, _ := strings.Cut(rest, ";")
		got, err := utility.DecryptCookie(utility.RawURLDecode(value), []byte(cookieKey))
		if err != nil || got != want {
			t.Errorf("%s decrypts to %q, %v; want %q", name, got, err, want)
		}
		if i == 2 && attributes != " Path=/dojo; HttpOnly" {
			t.Errorf("ninja's attributes = %q, want them kept", attributes)
		}
	}
}

// Cookies set with Response.SetCookie are encrypted, and what the Server
// sends a browser decrypts to what the application set.
//
// Ports: Http/Middleware/EncryptedCookieMiddlewareTest::testEncodeResponseCookieData
func TestEncodeResponseCookieData(t *testing.T) {
	handler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse()
		for name, value := range map[string]string{"secret": "be quiet", "plain": "in clear", "ninja": "shuriken"} {
			if err := resp.SetCookie(&http.Cookie{Name: name, Value: value, HttpOnly: true}); err != nil {
				return nil, err
			}
		}
		return resp, nil
	})
	resp, err := encryptedCookieMiddleware(t, "secret", "ninja").Process(encryptedCookieRequest(nil), handler)
	if err != nil {
		t.Fatal(err)
	}
	ninja := resp.Cookie("ninja")
	if ninja == nil || ninja.Value == "shuriken" || !ninja.HttpOnly {
		t.Fatalf("ninja = %+v, want it encrypted and HttpOnly", ninja)
	}
	if got, err := utility.DecryptCookie(ninja.Value, []byte(cookieKey)); err != nil || got != "shuriken" {
		t.Errorf("ninja decrypts to %q, %v", got, err)
	}
	if plain := resp.Cookie("plain"); plain == nil || plain.Value != "in clear" {
		t.Errorf("plain = %+v, want it unchanged", plain)
	}
	if n := len(resp.Cookies()); n != 3 {
		t.Errorf("%d cookies, want 3 (encrypted ones replace the originals)", n)
	}

	// Round trip: the Set-Cookie the Server writes, sent back by a browser.
	header := cakehttp.CookieHeader(ninja)
	pair, _, _ := strings.Cut(header, ";")
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Cookie", pair)
	c := &capture{}
	if _, err := encryptedCookieMiddleware(t, "ninja").Process(cakehttp.NewServerRequest(r), c); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.req.Cookie("ninja"); v != "shuriken" {
		t.Errorf("ninja sent back reads %q, want shuriken", v)
	}
}

// The key is checked when the middleware is made, not on the first
// request.
func TestEncryptedCookieMiddlewareShortKey(t *testing.T) {
	if _, err := cakehttp.NewEncryptedCookieMiddleware([]string{"a"}, []byte("short")); !errors.Is(err, utility.ErrInvalidKey) {
		t.Errorf("NewEncryptedCookieMiddleware with a short key: %v, want ErrInvalidKey", err)
	}
}

// Without WithBindNames a value is not tied to its cookie, as in CakePHP: a
// client that copies its encrypted "cart" into "remember" has the
// application read the cart as the remember token. With WithBindNames the
// copied value reads as "", as a forged one does, while each cookie still
// reads back as the value the application set.
func TestEncryptedCookieBindNames(t *testing.T) {
	setBoth := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse()
		resp.Header().Add("Set-Cookie", "cart=apples; Path=/")
		return resp, resp.SetCookie(&http.Cookie{Name: "remember", Value: "token-1"})
	})
	for _, bound := range []bool{false, true} {
		var opts []cakehttp.EncryptedCookieOption
		if bound {
			opts = append(opts, cakehttp.WithBindNames())
		}
		m, err := cakehttp.NewEncryptedCookieMiddleware([]string{"cart", "remember"}, []byte(cookieKey), opts...)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := m.Process(encryptedCookieRequest(nil), setBoth)
		if err != nil {
			t.Fatal(err)
		}
		pair, _, _ := strings.Cut(resp.Header().Get("Set-Cookie"), ";")
		_, cart, _ := strings.Cut(pair, "=")
		cart = utility.RawURLDecode(cart)
		remember := resp.Cookie("remember").Value

		c := &capture{}
		if _, err := m.Process(encryptedCookieRequest(map[string]string{"cart": cart, "remember": remember}), c); err != nil {
			t.Fatal(err)
		}
		if v, _ := c.req.Cookie("cart"); v != "apples" {
			t.Errorf("bound=%v: cart reads %q, want apples", bound, v)
		}
		if v, _ := c.req.Cookie("remember"); v != "token-1" {
			t.Errorf("bound=%v: remember reads %q, want token-1", bound, v)
		}

		c = &capture{}
		if _, err := m.Process(encryptedCookieRequest(map[string]string{"remember": cart}), c); err != nil {
			t.Fatal(err)
		}
		want := "apples"
		if bound {
			want = ""
		}
		if v, _ := c.req.Cookie("remember"); v != want {
			t.Errorf("bound=%v: cart's value copied into remember reads %q, want %q", bound, v, want)
		}
	}
}

// Configured cookie names with dots/spaces (e.g. "remember.me") match how
// ServerRequest.Cookies normalizes them ("remember_me"), both with and
// without WithBindNames (REV-160).
func TestEncryptedCookieMappedName(t *testing.T) {
	for _, bound := range []bool{false, true} {
		var opts []cakehttp.EncryptedCookieOption
		if bound {
			opts = append(opts, cakehttp.WithBindNames())
		}
		m, err := cakehttp.NewEncryptedCookieMiddleware([]string{"remember.me"}, []byte(cookieKey), opts...)
		if err != nil {
			t.Fatal(err)
		}
		set := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			resp := cakehttp.NewResponse()
			return resp, resp.SetCookie(&http.Cookie{Name: "remember.me", Value: "tok-99"})
		})
		resp, err := m.Process(encryptedCookieRequest(nil), set)
		if err != nil {
			t.Fatal(err)
		}
		c := resp.Cookie("remember.me")
		if c == nil || c.Value == "tok-99" {
			t.Fatalf("bound=%v: cookie not encrypted: %+v", bound, c)
		}

		// Client echoes "remember.me=<enc>"; ServerRequest.Cookies parses it as "remember_me".
		capH := &capture{}
		if _, err := m.Process(encryptedCookieRequest(map[string]string{"remember.me": c.Value}), capH); err != nil {
			t.Fatal(err)
		}
		if v, ok := capH.req.Cookie("remember_me"); !ok || v != "tok-99" {
			t.Errorf("bound=%v: remember_me = %q, %v; want tok-99, true", bound, v, ok)
		}
	}
}
