package cakehttp_test

import (
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// A cookie an action sets without a path applies to the whole site, as
// CakePHP's Cookie defaults path to "/": left without one, the browser
// would scope a cookie set by /users/login to /users only. The caller's
// cookie is not changed.
func TestResponseSetCookieDefaultsPath(t *testing.T) {
	c := &http.Cookie{Name: "remember", Value: "x"}
	resp := cakehttp.NewResponse()
	if err := resp.SetCookie(c); err != nil {
		t.Fatal(err)
	}
	cookies := resp.Cookies()
	if len(cookies) != 1 || cookies[0].Path != "/" {
		t.Fatalf("cookies = %v", cookies)
	}
	if c.Path != "" {
		t.Fatal("SetCookie changed the caller's cookie")
	}
	if err := resp.SetCookie(&http.Cookie{Name: "remember", Value: "y", Path: "/"}); err != nil {
		t.Fatal(err)
	}
	if cookies = resp.Cookies(); len(cookies) != 1 || cookies[0].Value != "y" {
		t.Fatalf("an explicit / must replace the defaulted cookie: %v", cookies)
	}
	if err := resp.SetCookie(&http.Cookie{Name: "remember", Value: "z", Path: "/users"}); err != nil {
		t.Fatal(err)
	}
	if cookies = resp.Cookies(); len(cookies) != 2 {
		t.Fatalf("a cookie with another path is another cookie: %v", cookies)
	}
}
