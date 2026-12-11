package controller_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// PostsController renders its templates: Index sets a view variable and
// leaves rendering to the factory.
type PostsController struct{ controller.BaseController }

func (c *PostsController) Index(_ context.Context) error {
	c.Set("title", "<posts>")
	return nil
}

// Edit has no template.
func (c *PostsController) Edit(_ context.Context) error { return nil }

func templates() *view.Templates {
	return view.NewTemplates(fstest.MapFS{
		"layout/default.html":          {Data: []byte(`<title>{{fetch "title"}}</title>{{fetch "content"}}`)},
		"Posts/index.html":             {Data: []byte(`posts index {{.title}}`)},
		"Posts/header.html":            {Data: []byte(`header template`)},
		"element/test_element.html":    {Data: []byte(`this is the test element`)},
		"Admin/Super/Posts/index.html": {Data: []byte(`admin super posts`)},
	}, false)
}

func renderFactory() *controller.Factory {
	return controller.NewFactory().SetTemplates(templates()).
		Register("Posts", func() controller.Controller { return &PostsController{} }).
		Register("Admin/Super/Posts", func() controller.Controller { return &PostsController{} })
}

// Ports: Controller/ControllerFactoryTest::testInvokeAutoRender
//
// An action that renders nothing itself gets its template rendered in the
// layout, with the view variables it set (escaped).
func TestInvokeAutoRender(t *testing.T) {
	resp, err := renderFactory().Handle(request(routing.Params{Controller: "Posts", Action: "index"}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(resp.Body()), "<title>Posts</title>posts index &lt;posts&gt;"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if ct := resp.Header().Get("Content-Type"); ct != "text/html; charset=UTF-8" {
		t.Errorf("Content-Type = %q", ct)
	}
}

// Ports: Controller/ControllerTest::testRender, Controller/ControllerTest::testRenderViewChangesResponse
//
// Render takes a template name, else the builder's, else the action's;
// a leading slash is relative to templates/. The output becomes the body.
func TestRender(t *testing.T) {
	f := renderFactory()
	c, err := f.Create(request(routing.Params{Controller: "Posts", Action: "header"}))
	if err != nil {
		t.Fatal(err)
	}
	b := c.(*PostsController)
	ctx := context.Background()
	for _, step := range []struct {
		template, want string
	}{
		{"index", "posts index"},
		{"", "posts index"},
		{"/element/test_element", "this is the test element"},
	} {
		if err := b.Render(ctx, step.template); err != nil {
			t.Fatal(err)
		}
		if body := string(b.Response().Body()); !strings.Contains(body, step.want) {
			t.Errorf("Render(%q) = %q", step.template, body)
		}
	}

	c, _ = f.Create(request(routing.Params{Controller: "Posts", Action: "header"}))
	if err := c.(*PostsController).Render(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if body := string(c.(*PostsController).Response().Body()); !strings.Contains(body, "header template") {
		t.Errorf("the action's template: %q", body)
	}
}

// Ports: Controller/ControllerTest::testAutoRender
//
// Automatic rendering is on until switched off, and rendering switches it
// off so that the factory does not render twice.
func TestAutoRenderSwitch(t *testing.T) {
	c := &PostsController{}
	if !c.IsAutoRenderEnabled() {
		t.Error("auto render should start on")
	}
	c.DisableAutoRender()
	if c.IsAutoRenderEnabled() {
		t.Error("DisableAutoRender")
	}
	c.EnableAutoRender()
	if !c.IsAutoRenderEnabled() {
		t.Error("EnableAutoRender")
	}
}

// Ports: Controller/ControllerTest::testViewPathConventions
//
// A prefixed controller's templates live under the camelized prefix path.
func TestViewPathConventions(t *testing.T) {
	resp, err := renderFactory().Handle(request(routing.Params{Prefix: "Admin/Super", Controller: "Posts", Action: "index"}))
	if err != nil {
		t.Fatal(err)
	}
	if body := string(resp.Body()); !strings.Contains(body, "admin super posts") || !strings.Contains(body, "<title>Admin Super Posts</title>") {
		t.Errorf("body = %q", body)
	}
}

// Without templates, rendering is an error rather than an empty page, and
// a missing template is reported as such.
func TestRenderErrors(t *testing.T) {
	_, err := newFactory().Register("Posts", func() controller.Controller { return &PostsController{} }).
		Handle(request(routing.Params{Controller: "Posts", Action: "index"}))
	if !errors.Is(err, view.ErrNoTemplates) {
		t.Errorf("no templates: %v", err)
	}
	if err := (&PostsController{}).Render(context.Background(), ""); !errors.Is(err, view.ErrNoTemplates) {
		t.Errorf("bare controller: %v", err)
	}
	_, err = renderFactory().Handle(request(routing.Params{Controller: "Posts", Action: "edit"}))
	if !errors.Is(err, view.ErrMissingTemplate) {
		t.Errorf("missing template: %v", err)
	}
}
