package secrets

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

func TestSealAndOpen(t *testing.T) {
	utility.SetSalt("a salt of the application, long and random")
	key := []byte("a key of at least thirty-two bytes, from config")
	sealed, err := Seal("user 42", key)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok, err := Open(sealed, key); err != nil || !ok || v != "user 42" {
		t.Fatalf("Open = %q, %v, %v", v, ok, err)
	}
	tampered := []byte(sealed)
	tampered[len(tampered)-2] ^= 1
	if _, ok, err := Open(string(tampered), key); ok || err != nil {
		t.Errorf("tampered value opened: ok %v, err %v", ok, err)
	}
	if _, ok, err := Open(sealed, []byte("another key of at least thirty-two bytes")); ok || err != nil {
		t.Errorf("other key opened: ok %v, err %v", ok, err)
	}
	if _, ok, _ := Open("", key); ok {
		t.Error("empty value opened")
	}
	if _, err := Seal("x", []byte("short")); err == nil {
		t.Error("short key accepted")
	}
}

func TestTokenMatches(t *testing.T) {
	if !TokenMatches("abc", "abc") || TokenMatches("abd", "abc") || TokenMatches("ab", "abc") {
		t.Error("TokenMatches is wrong")
	}
}

func TestEncryptedCookies(t *testing.T) {
	utility.SetSalt("a salt of the application, long and random")
	m, err := EncryptedCookies([]byte("a key of at least thirty-two bytes, from config"))
	if err != nil {
		t.Fatal(err)
	}
	set := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse()
		return resp, resp.SetCookie(&http.Cookie{Name: "cart", Value: "3 apples"})
	})
	resp, err := m.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), set)
	if err != nil {
		t.Fatal(err)
	}
	sent := resp.Cookie("cart").Value
	if !strings.HasPrefix(sent, utility.CookiePrefix) {
		t.Fatalf("cart cookie %q is not encrypted", sent)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Cookie", "cart="+utility.RawURLEncode(sent))
	var got string
	read := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		got, _ = req.Cookie("cart")
		return cakehttp.NewResponse(), nil
	})
	if _, err := m.Process(cakehttp.NewServerRequest(r), read); err != nil {
		t.Fatal(err)
	}
	if got != "3 apples" {
		t.Errorf("cart reads %q, want 3 apples", got)
	}

	// The cart's value sent as "remember" is refused, not read as a token.
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Cookie", "remember="+utility.RawURLEncode(sent))
	remember := "unread"
	if _, err := m.Process(cakehttp.NewServerRequest(r), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		remember, _ = req.Cookie("remember")
		return cakehttp.NewResponse(), nil
	})); err != nil {
		t.Fatal(err)
	}
	if remember != "" {
		t.Errorf("the cart copied into remember reads %q, want \"\"", remember)
	}
}

// The sample's CSRF cookie is a __Host- cookie: Secure, at "/".
func TestCsrfProtection(t *testing.T) {
	utility.SetSalt("a salt of the application, long and random")
	resp, err := CsrfProtection().Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)),
		cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) { return cakehttp.NewResponse(), nil }))
	if err != nil {
		t.Fatal(err)
	}
	c := resp.Cookie("__Host-csrfToken")
	if c == nil || !c.Secure || c.Path != "/" || !c.HttpOnly {
		t.Errorf("CSRF cookie = %+v, want __Host-csrfToken, Secure, HttpOnly, at /", c)
	}
}
