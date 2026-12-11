package controller_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
)

var errNotAllowed = errors.New("not allowed")

// GuardedController records what ran; its BeforeFilter decides from the
// "stop" named parameter whether the action may run.
type GuardedController struct {
	controller.BaseController
	ran []string
}

func (c *GuardedController) BeforeFilter(_ context.Context) error {
	c.ran = append(c.ran, "beforeFilter")
	p, _ := routing.RequestParams(c.Request())
	switch p.Named["stop"] {
	case "error":
		return errNotAllowed
	case "redirect":
		return c.Redirect("/users/login")
	}
	return nil
}

func (c *GuardedController) Index(_ context.Context) error {
	c.ran = append(c.ran, "index")
	c.DisableAutoRender()
	_, err := c.Response().WriteString("guarded index")
	return err
}

func invokeGuarded(t *testing.T, p routing.Params) (*GuardedController, error) {
	t.Helper()
	c := &GuardedController{}
	f := controller.NewFactory().Register("Guarded", func() controller.Controller { return c })
	resp, err := f.Handle(request(p))
	if err == nil && resp == nil {
		t.Fatal("no response and no error")
	}
	return c, err
}

// BeforeFilter runs before every action, so a controller can refuse a
// request (a login check) in one place; an error or a redirect from it
// means the action never runs.
func TestBeforeFilter(t *testing.T) {
	c, err := invokeGuarded(t, routing.Params{Controller: "Guarded", Action: "index"})
	if err != nil || len(c.ran) != 2 || c.ran[0] != "beforeFilter" || c.ran[1] != "index" {
		t.Errorf("plain request: ran %v, err %v", c.ran, err)
	}

	c, err = invokeGuarded(t, routing.Params{Controller: "Guarded", Action: "index", Named: map[string]string{"stop": "error"}})
	if !errors.Is(err, errNotAllowed) || len(c.ran) != 1 {
		t.Errorf("error: ran %v, err %v", c.ran, err)
	}

	c, err = invokeGuarded(t, routing.Params{Controller: "Guarded", Action: "index", Named: map[string]string{"stop": "redirect"}})
	if err != nil || len(c.ran) != 1 {
		t.Fatalf("redirect: ran %v, err %v", c.ran, err)
	}
	if resp := c.Response(); resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/users/login" || len(resp.Body()) != 0 {
		t.Errorf("redirect response = %d %q %q", resp.StatusCode(), resp.Header().Get("Location"), resp.Body())
	}
}

// The hook is not an action: a URL cannot call it.
func TestBeforeFilterIsNotAnAction(t *testing.T) {
	c := &GuardedController{}
	for _, action := range []string{"beforeFilter", "beforefilter"} {
		if controller.IsAction(c, action) {
			t.Errorf("IsAction(%q) = true", action)
		}
	}
}
