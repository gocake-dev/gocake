package controller_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// xmlView and plainTextView stand in for CakePHP's XmlView and the test
// app's PlainTextView: view classes with their own content type.
type xmlView struct{}

func (xmlView) ContentType() string { return "application/xml" }
func (xmlView) Render(_ context.Context, v *view.View) (string, error) {
	data, _ := v.Var("data")
	return `<?xml version="1.0"?><data>` + data.(string) + `</data>`, nil
}

type plainTextView struct{}

func (plainTextView) ContentType() string { return "text/plain" }
func (plainTextView) Render(ctx context.Context, v *view.View) (string, error) {
	return v.RenderTemplate(ctx)
}

// ContentTypesController is the test app's controller of the same name:
// All offers JSON and XML views besides HTML, Plain only plain text.
type ContentTypesController struct{ controller.BaseController }

func (c *ContentTypesController) All(_ context.Context) error {
	c.AddViewClasses(view.JSONView, xmlView{})
	c.Set("data", "hello world")
	c.ViewBuilder().SetOption("serialize", "data")
	c.ViewBuilder().DisableAutoLayout()
	return nil
}

func (c *ContentTypesController) Plain(_ context.Context) error {
	c.AddViewClasses(plainTextView{})
	c.ViewBuilder().DisableAutoLayout()
	return nil
}

// contentTypesRender runs the action named by params with the Accept
// header and renders, returning the response.
func contentTypesRender(t *testing.T, accept string, p routing.Params, setup func(*ContentTypesController)) (*cakehttp.Response, error) {
	t.Helper()
	p.Controller = "ContentTypes"
	if p.Pass == nil {
		p.Pass = []string{}
	}
	hr := httptest.NewRequest(http.MethodGet, "/", nil)
	if accept != "" {
		hr.Header.Set("Accept", accept)
	}
	req := cakehttp.NewServerRequest(hr).WithAttribute(routing.ParamsAttribute, &p)
	f := controller.NewFactory().SetTemplates(view.NewTemplates(fstest.MapFS{
		"ContentTypes/all.html":   {Data: []byte(`<p>{{.data}}</p>`)},
		"ContentTypes/plain.html": {Data: []byte(`hello world`)},
	}, false)).Register("ContentTypes", func() controller.Controller { return &ContentTypesController{} })
	c, err := f.Create(req)
	if err != nil {
		t.Fatal(err)
	}
	ct := c.(*ContentTypesController)
	ctx := context.Background()
	if p.Action == "plain" {
		_ = ct.Plain(ctx)
	} else {
		_ = ct.All(ctx)
	}
	if setup != nil {
		setup(ct)
	}
	if err := ct.Render(ctx, ""); err != nil {
		return nil, err
	}
	return ct.Response(), nil
}

// Ports: Controller/ControllerTest::testAddViewClasses
//
// View classes accumulate in the order they are added; that order breaks
// ties between classes of one content type.
func TestAddViewClasses(t *testing.T) {
	c := &ContentTypesController{}
	if len(c.ViewClasses()) != 0 {
		t.Fatal("a new controller has view classes")
	}
	c.AddViewClasses(plainTextView{})
	c.AddViewClasses(xmlView{})
	got := c.ViewClasses()
	if len(got) != 2 || got[0] != (plainTextView{}) || got[1] != (xmlView{}) {
		t.Errorf("ViewClasses = %v", got)
	}
}

// Ports: Controller/ControllerTest::testRenderViewClassesBrowserAcceptFallback, Controller/ControllerTest::testRenderViewClassesContentNegotiationMatch, Controller/ControllerTest::testRenderViewClassContentNegotiationMatchLast, Controller/ControllerTest::testRenderViewClassesContentNegotiationNoMatch, Controller/ControllerTest::testRenderViewClassContentNegotiationSkipWithViewClass, Controller/ControllerTest::testRenderViewClassesSetContentTypeHeader
//
// The Accept header picks the view class: a browser (HTML first, XML at
// q=0.9) still gets HTML, an API client gets JSON or XML, an unknown type
// gets HTML, and a class the controller set itself is never overridden.
func TestRenderViewClassesByAccept(t *testing.T) {
	all := routing.Params{Action: "all"}
	for _, tc := range []struct {
		name, accept string
		params       routing.Params
		setup        func(*ContentTypesController)
		contentType  string
		body         string
	}{
		{"browser", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", all, nil, "text/html; charset=UTF-8", "<p>hello world</p>"},
		{"json", "application/json", all, nil, "application/json", `"hello world"`},
		{"xml", "application/xml", all, nil, "application/xml; charset=UTF-8", "<?xml"},
		{"no match", "text/plain", all, nil, "text/html; charset=UTF-8", "hello world"},
		{"class set", "application/xml", all, func(c *ContentTypesController) { c.ViewBuilder().SetClass(view.HTMLView) }, "text/html; charset=UTF-8", "<p>hello world</p>"},
		{"plain", "text/plain", routing.Params{Action: "plain"}, nil, "text/plain; charset=UTF-8", "hello world"},
	} {
		resp, err := contentTypesRender(t, tc.accept, tc.params, tc.setup)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := resp.Header().Get("Content-Type"); got != tc.contentType {
			t.Errorf("%s: Content-Type = %q, want %q", tc.name, got, tc.contentType)
		}
		if !strings.Contains(string(resp.Body()), tc.body) {
			t.Errorf("%s: body %q should contain %q", tc.name, resp.Body(), tc.body)
		}
	}
}

// Ports: Controller/ControllerTest::testRenderViewClassesUsesSingleMimeExt, Controller/ControllerTest::testRenderViewClassesUsesMultiMimeExt, Controller/ControllerTest::testRenderViewClassesMineExtMissingView
//
// The URL's extension wins over the Accept header; an extension no view
// class renders is a 404, not an HTML page under a .json URL.
func TestRenderViewClassesByExtension(t *testing.T) {
	resp, err := contentTypesRender(t, "text/html", routing.Params{Action: "all", Ext: "json"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if resp.Header().Get("Content-Type") != "application/json" || json.Unmarshal(resp.Body(), &s) != nil || s != "hello world" {
		t.Errorf("json: %q %q", resp.Header().Get("Content-Type"), resp.Body())
	}
	resp, err = contentTypesRender(t, "", routing.Params{Action: "all", Ext: "xml"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header().Get("Content-Type") != "application/xml; charset=UTF-8" || !strings.HasPrefix(string(resp.Body()), "<?xml") {
		t.Errorf("xml: %q %q", resp.Header().Get("Content-Type"), resp.Body())
	}
	_, err = contentTypesRender(t, "", routing.Params{Action: "plain", Ext: "json"}, nil)
	var he *cakehttp.HTTPError
	if !errors.As(err, &he) || he.StatusCode() != http.StatusNotFound {
		t.Errorf("missing view class: err = %v, want a 404", err)
	}
}

// A class set on the builder renders without negotiation; JSONView with a
// serialize list encodes those variables as one object.
func TestRenderWithBuilderClass(t *testing.T) {
	c := &PostsController{}
	c.Set("test", "value")
	c.ViewBuilder().SetOption("serialize", []string{"test"}).SetClass(view.JSONView)
	if err := c.Render(context.Background(), "index"); err != nil {
		t.Fatal(err)
	}
	if got := string(c.Response().Body()); got != `{"test":"value"}` {
		t.Errorf("body = %q", got)
	}
}
