package controller_test

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
)

// Ports: Controller/ControllerTest::testControllerRedirect
// A local path becomes an absolute URL on the configured base, never on
// the request's Host; a full URL is kept.
func TestControllerRedirect(t *testing.T) {
	if err := routing.SetFullBaseURL("http://localhost"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = routing.SetFullBaseURL("") })
	for target, want := range map[string]string{
		"/foo/bar":                   "http://localhost/foo/bar",
		"http://cakephp.org/foo/bar": "http://cakephp.org/foo/bar",
	} {
		c := &PostsController{}
		if err := c.Redirect(target); err != nil {
			t.Fatal(err)
		}
		if got := c.Response().Header().Get("Location"); got != want {
			t.Errorf("Redirect(%q): Location %q, want %q", target, got, want)
		}
		if c.Response().StatusCode() != 302 {
			t.Errorf("status %d, want 302", c.Response().StatusCode())
		}
	}
}

// Ports: Controller/ControllerTest::testRedirectByCode
// Any 3xx can be chosen; the redirect replaces rendering.
func TestRedirectByCode(t *testing.T) {
	for _, code := range []int{300, 301, 302, 303, 304, 305, 307} {
		c := &PostsController{}
		if err := c.Redirect("http://cakephp.org", code); err != nil {
			t.Fatal(err)
		}
		r := c.Response()
		if r.StatusCode() != code || r.Header().Get("Location") != "http://cakephp.org" || c.IsAutoRenderEnabled() {
			t.Errorf("%d: status %d, Location %q, autoRender %v", code, r.StatusCode(), r.Header().Get("Location"), c.IsAutoRenderEnabled())
		}
	}
}

// Ports: Controller/ControllerTest::testRedirectWithInvalidStatusCode
// A non-3xx redirect is a programming error reported as an error.
func TestRedirectWithInvalidStatusCode(t *testing.T) {
	c := &PostsController{}
	if err := c.Redirect("/foo/bar", 200); !errors.Is(err, controller.ErrInvalidRedirectStatus) {
		t.Errorf("err = %v", err)
	}
}
