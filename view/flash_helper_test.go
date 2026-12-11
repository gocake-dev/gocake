package view_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/view"
)

// flashSite holds the elements of CakePHP's FlashHelper tests, as Go
// templates.
func flashSite(src string) fstest.MapFS {
	return fstest.MapFS{
		"Pages/p.html":                 {Data: []byte(src)},
		"element/flash/default.html":   {Data: []byte(`<div class="message">{{.message}}</div>`)},
		"element/flash_helper.html":    {Data: []byte("<div id=\"notificationLayout\">\n\t<h1>{{.params.name}}</h1>\n\t<h3>{{.params.title}}</h3>\n\t<p>{{.message}}</p>\n</div>")},
		"element/flash_classy.html":    {Data: []byte(`<div id="{{.key}}-message">{{.message}}</div>`)},
		"element/flash/unescaped.html": {Data: []byte(`<p>{{.message}}</p>`)},
	}
}

// flashRequest returns a request whose session holds the stacks of
// FlashHelperTest::setUp.
func flashRequest(t *testing.T) *cakehttp.ServerRequest {
	t.Helper()
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	notification := map[string]any{
		"key": "notification", "message": "This is a test of the emergency broadcasting system",
		"element": "flash_helper", "params": map[string]any{"title": "Notice!", "name": "Alert!"},
	}
	flash := map[string]any{"key": "flash", "message": "This is a calling", "element": "flash/default", "params": map[string]any{}}
	classy := map[string]any{"key": "classy", "message": "Recorded", "element": "flash_classy", "params": map[string]any{}}
	req.Session().Write("Flash", map[string]any{
		"flash":        []any{flash},
		"notification": []any{notification},
		"classy":       []any{classy},
		"stack":        []any{flash, notification, classy},
	})
	return req
}

func renderFlash(t *testing.T, req *cakehttp.ServerRequest, src string) (string, error) {
	t.Helper()
	set := view.NewTemplates(flashSite(src), false)
	return view.NewBuilder().SetTemplatePath("Pages").SetTemplate("p").DisableAutoLayout().
		Build(set, req).Render(context.Background())
}

// Ports: View/Helper/FlashHelperTest::testFlash
// Each key's messages render through their element; a key without
// messages renders nothing.
func TestFlashHelperRender(t *testing.T) {
	req := flashRequest(t)
	for src, want := range map[string]string{
		`{{(flash).Render ""}}`:             `<div class="message">This is a calling</div>`,
		`{{(flash).Render "classy"}}`:       `<div id="classy-message">Recorded</div>`,
		`{{(flash).Render "notification"}}`: "<div id=\"notificationLayout\">\n\t<h1>Alert!</h1>\n\t<h3>Notice!</h3>\n\t<p>This is a test of the emergency broadcasting system</p>\n</div>",
		`{{(flash).Render "nonexistent"}}`:  ``,
	} {
		got, err := renderFlash(t, req, src)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v\nwant %q", src, got, err, want)
		}
	}
}

// Ports: View/Helper/FlashHelperTest::testFlashElementInAttrs
// The template can choose the element and params a stack renders with.
func TestFlashHelperOptions(t *testing.T) {
	req := flashRequest(t)
	req.Session().Write("Flash.notification.0.element", "flash/default")
	req.Session().Write("Flash.notification.0.params", map[string]any{})
	set := view.NewTemplates(flashSite(""), false)
	v := view.NewBuilder().Build(set, req)
	got, err := v.Flash().Render("notification", "element", "flash_helper",
		"params", map[string]any{"title": "Notice!", "name": "Alert!"})
	want := "<div id=\"notificationLayout\">\n\t<h1>Alert!</h1>\n\t<h3>Notice!</h3>\n\t<p>This is a test of the emergency broadcasting system</p>\n</div>"
	if err != nil || string(got) != want {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := v.Flash().Render("flash", "element"); err == nil {
		t.Error("an odd option list is an error")
	}
	if _, err := v.Flash().Render("flash", 42, "red"); err == nil {
		t.Error("a non-string option name is an error")
	}
}

// Ports: View/Helper/FlashHelperTest::testFlashWithStack
// A stack renders all its messages in order, once.
func TestFlashHelperStack(t *testing.T) {
	req := flashRequest(t)
	got, err := renderFlash(t, req, `{{(flash).Render "stack"}}`)
	want := `<div class="message">This is a calling</div>` +
		"<div id=\"notificationLayout\">\n\t<h1>Alert!</h1>\n\t<h3>Notice!</h3>\n\t<p>This is a test of the emergency broadcasting system</p>\n</div>" +
		`<div id="classy-message">Recorded</div>`
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
	if req.Session().Read("Flash.stack") != nil {
		t.Fatal("the stack must be consumed")
	}
}

// Messages are escaped unless the controller asked otherwise with
// NoEscape; a missing element is a MissingTemplateError.
func TestFlashHelperEscaping(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	req.Flash().Set(`<b>bold</b> & "quoted"`, cakehttp.FlashOptions{Element: "unescaped"})
	req.Flash().Set(`<b>bold</b>`, cakehttp.FlashOptions{Element: "unescaped", NoEscape: true})
	got, err := renderFlash(t, req, `{{(flash).Render "flash"}}`)
	want := `<p>&lt;b&gt;bold&lt;/b&gt; &amp; &#34;quoted&#34;</p><p><b>bold</b></p>`
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
	req.Flash().Error("x")
	_, err = renderFlash(t, req, `{{(flash).Render "flash"}}`)
	var missing *view.MissingTemplateError
	if !errors.As(err, &missing) || !missing.Element || !strings.Contains(err.Error(), "element/flash/error.html") {
		t.Fatalf("err = %v", err)
	}
}

// Elements render with the view's variables and their own data, and
// cannot be reached outside templates/.
func TestViewElement(t *testing.T) {
	fsys := fstest.MapFS{
		"Pages/p.html":     {Data: []byte(`[{{element "box" "label" "Hi"}}]`)},
		"element/box.html": {Data: []byte(`{{.label}}/{{.site}}`)},
	}
	set := view.NewTemplates(fsys, false)
	out, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("p").DisableAutoLayout().
		SetVar("site", "Blog").SetVar("label", "view").Build(set, nil).Render(context.Background())
	if err != nil || out != "[Hi/Blog]" {
		t.Fatalf("got %q, %v", out, err)
	}
	v := view.NewBuilder().Build(set, nil)
	for _, name := range []string{"../Pages/p", "Plugin.box", ""} {
		if _, err := v.Element(context.Background(), name, nil); err == nil {
			t.Errorf("element %q: want an error", name)
		}
	}
}

// The bootstrap template set ships the flash elements as Bootstrap
// alerts, so an application using it needs none of its own; an element of
// the application's still wins over the set's.
func TestFlashElementsFromTemplateSet(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	req.Session().Write("Flash", map[string]any{"flash": []any{
		map[string]any{"key": "flash", "message": "Saved <b>", "element": "flash/success", "params": map[string]any{}},
		map[string]any{"key": "flash", "message": "Failed", "element": "flash/error", "params": map[string]any{}},
		map[string]any{"key": "flash", "message": "Note", "element": "flash/default", "params": map[string]any{"class": "mt-2"}},
		map[string]any{"key": "flash", "message": "Mine", "element": "flash/warning", "params": map[string]any{}},
	}})
	site := fstest.MapFS{
		"Pages/p.html":               {Data: []byte(`{{(flash).Render ""}}`)},
		"element/flash/warning.html": {Data: []byte(`<p class="mine">{{.message}}</p>`)},
	}
	set := view.NewTemplates(site, false).UseTemplateSet(view.TemplateSetBootstrap)
	got, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("p").DisableAutoLayout().
		Build(set, req).Render(context.Background())
	want := `<div class="alert alert-success" role="alert">Saved &lt;b&gt;</div>` + "\n" +
		`<div class="alert alert-danger" role="alert">Failed</div>` + "\n" +
		`<div class="alert alert-info mt-2" role="alert">Note</div>` + "\n" +
		`<p class="mine">Mine</p>`
	if err != nil || got != want {
		t.Errorf("Render = %q, %v\nwant %q", got, err, want)
	}
	if !set.HasTemplate("element/flash/info") {
		t.Error("HasTemplate does not see the set's files")
	}
	// The default set ships no elements: the application must have them.
	plain := view.NewTemplates(site, false)
	if plain.HasTemplate("element/flash/info") {
		t.Error("the default set has flash elements")
	}
}
