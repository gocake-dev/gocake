package utility_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/utility"
)

const cookieKey = "super secret key that no one can guess"

// An encrypted cookie is CakePHP's format: the "Cake" prefix and the
// base64 of Security::encrypt under the key and the application's salt,
// so cookies pass between a CakePHP application and a gocake one.
func TestEncryptCookieRoundTrip(t *testing.T) {
	utility.SetSalt("app salt")
	enc, err := utility.EncryptCookie("secret data", []byte(cookieKey))
	if err != nil {
		t.Fatal(err)
	}
	rest, ok := strings.CutPrefix(enc, "Q2FrZQ==.")
	if !ok {
		t.Fatalf("EncryptCookie = %q, want the Q2FrZQ==. prefix", enc)
	}
	raw, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := utility.Decrypt(raw, []byte(cookieKey), nil)
	if err != nil || string(plain) != "secret data" {
		t.Fatalf("Decrypt of the cookie body = %q, %v", plain, err)
	}
	got, err := utility.DecryptCookie(enc, []byte(cookieKey))
	if err != nil || got != "secret data" {
		t.Fatalf("DecryptCookie = %q, %v; want secret data", got, err)
	}
}

// A cookie is client input: whatever a client sends in place of an
// encrypted value must read as an absent value, never as an error the
// client can provoke.
func TestDecryptCookieRejectsForgeries(t *testing.T) {
	utility.SetSalt("app salt")
	key := []byte(cookieKey)
	enc, err := utility.EncryptCookie("secret data", key)
	if err != nil {
		t.Fatal(err)
	}
	body := enc[len(utility.CookiePrefix):]
	flipped := []byte(body)
	if flipped[10] == 'A' {
		flipped[10] = 'B'
	} else {
		flipped[10] = 'A'
	}
	otherKey, err := utility.EncryptCookie("secret data", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"empty":         "",
		"prefix only":   utility.CookiePrefix,
		"wrong prefix":  "foo" + enc[3:],
		"no prefix":     body,
		"altered":       utility.CookiePrefix + string(flipped),
		"invalid chars": utility.CookiePrefix + body[:10] + "#" + body[10:],
		"short":         utility.CookiePrefix + "Zm9v",
		"other key":     otherKey,
	} {
		got, err := utility.DecryptCookie(value, key)
		if err != nil || got != "" {
			t.Errorf("%s: DecryptCookie(%q) = %q, %v; want \"\", nil", name, value, got, err)
		}
	}
}

// The key is the application's, not the client's: a short one is an error
// whatever the client sent.
func TestCookieCryptShortKey(t *testing.T) {
	utility.SetSalt("app salt")
	if _, err := utility.EncryptCookie("x", []byte("short")); !errors.Is(err, utility.ErrInvalidKey) {
		t.Errorf("EncryptCookie with a short key: %v, want ErrInvalidKey", err)
	}
	enc, err := utility.EncryptCookie("x", []byte(cookieKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := utility.DecryptCookie(enc, []byte("short")); !errors.Is(err, utility.ErrInvalidKey) {
		t.Errorf("DecryptCookie with a short key: %v, want ErrInvalidKey", err)
	}
}

// Arrays are stored as JSON, and _explode still reads the comma and pipe
// format of CakePHP 1.x, including its quirk that a plain value with a
// comma is cut at the comma.
func TestImplodeExplodeCookieValue(t *testing.T) {
	s, err := utility.ImplodeCookieValue(map[string]any{"name": "a&b", "list": []int{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if s != `{"list":[1,2],"name":"a&b"}` {
		t.Errorf("ImplodeCookieValue = %s", s)
	}
	if s, err := utility.ImplodeCookieValue("plain"); err != nil || s != "plain" {
		t.Errorf("ImplodeCookieValue(string) = %q, %v", s, err)
	}
	if _, err := utility.ImplodeCookieValue(func() {}); err == nil {
		t.Error("ImplodeCookieValue(func) gave no error")
	}
	for _, tc := range []struct {
		in   string
		want any
	}{
		{`{"list":[1,2],"name":"a&b"}`, map[string]any{"list": []any{json.Number("1"), json.Number("2")}, "name": "a&b"}},
		{`[1,"x"]`, []any{json.Number("1"), "x"}},
		{`{"a":1`, `{"a":1`},
		{`[1] x`, `[1] x`},
		{"plain", "plain"},
		{"", ""},
		{"hello, world", "hello"},
		{"name|Bob,age|42", map[string]string{"name": "Bob", "age": "42"}},
		{"a|b|c", map[string]string{"a": "b"}},
		{"a|1,b", "b"},
	} {
		if got := utility.ExplodeCookieValue(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ExplodeCookieValue(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
}
