package view_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/view"
)

// A controller passes data to its template through view variables; the
// builder is where they collect before the view exists.
//
// Ports: View/ViewBuilderTest::testSetVar, View/ViewBuilderTest::testSetVars, View/ViewBuilderTest::testHasVar
func TestBuilderVars(t *testing.T) {
	b := view.NewBuilder()
	b.SetVar("testing", "value")
	if got := b.Var("testing"); got != "value" {
		t.Errorf("Var = %v", got)
	}

	b = view.NewBuilder()
	b.SetVars(map[string]any{"test": "val", "foo": "bar"}, true)
	b.SetVars(map[string]any{"test": "updated"}, true)
	if want := map[string]any{"foo": "bar", "test": "updated"}; !maps.Equal(b.Vars(), want) {
		t.Errorf("merged vars = %v", b.Vars())
	}
	b.SetVars(map[string]any{"overwrite": "yes"}, false)
	if want := map[string]any{"overwrite": "yes"}; !maps.Equal(b.Vars(), want) {
		t.Errorf("replaced vars = %v", b.Vars())
	}

	b = view.NewBuilder()
	if b.HasVar("foo") {
		t.Error("HasVar(foo) before setting")
	}
	b.SetVar("foo", "value").SetVar("bar", nil)
	if !b.HasVar("foo") || !b.HasVar("bar") {
		t.Error("HasVar should see variables set, also to nil")
	}
}

// Each string property starts empty and the setter chains.
//
// Ports: View/ViewBuilderTest::testStringProperties
func TestBuilderStringProperties(t *testing.T) {
	cases := []struct {
		name  string
		value string
		set   func(*view.Builder, string) *view.Builder
		get   func(*view.Builder) string
	}{
		{"layoutPath", "Admin/", (*view.Builder).SetLayoutPath, (*view.Builder).LayoutPath},
		{"templatePath", "Admin/", (*view.Builder).SetTemplatePath, (*view.Builder).TemplatePath},
		{"plugin", "TestPlugin", (*view.Builder).SetPlugin, (*view.Builder).Plugin},
		{"layout", "admin", (*view.Builder).SetLayout, (*view.Builder).Layout},
		{"theme", "TestPlugin", (*view.Builder).SetTheme, (*view.Builder).Theme},
		{"template", "edit", (*view.Builder).SetTemplate, (*view.Builder).Template},
		{"name", "Articles", (*view.Builder).SetName, (*view.Builder).Name},
	}
	for _, c := range cases {
		b := view.NewBuilder()
		if got := c.get(b); got != "" {
			t.Errorf("%s: default %q", c.name, got)
		}
		if c.set(b, c.value) != b {
			t.Errorf("%s: setter should return the builder", c.name)
		}
		if got := c.get(b); got != c.value {
			t.Errorf("%s = %q, want %q", c.name, got, c.value)
		}
	}
}

// The layout wraps the template unless it is switched off.
//
// Ports: View/ViewBuilderTest::testBoolProperties, View/ViewBuilderTest::testDisableAutoLayout
func TestBuilderAutoLayout(t *testing.T) {
	b := view.NewBuilder()
	if !b.IsAutoLayoutEnabled() {
		t.Error("auto layout should default to on")
	}
	if b.EnableAutoLayout(false) != b || b.IsAutoLayoutEnabled() {
		t.Error("EnableAutoLayout(false) should switch it off and chain")
	}
	b = view.NewBuilder().DisableAutoLayout()
	if b.IsAutoLayoutEnabled() {
		t.Error("DisableAutoLayout should switch it off")
	}
}

// Options travel to the view class; a missing one is nil.
//
// Ports: View/ViewBuilderTest::testOptionSetGet
func TestBuilderOptions(t *testing.T) {
	b := view.NewBuilder()
	if b.SetOption("foo", "bar") != b || b.Option("foo") != "bar" {
		t.Error("SetOption/Option")
	}
	b.SetOption("foo", "overwrite")
	if b.Option("foo") != "overwrite" || b.Option("nonexistent") != nil {
		t.Error("Option after overwrite")
	}
}

func site() fstest.MapFS {
	return fstest.MapFS{
		"layout/default.html":     {Data: []byte(`<title>{{fetch "title"}}</title><main>{{fetch "content"}}</main>`)},
		"layout/Admin/plain.html": {Data: []byte(`[{{fetch "content"}}]`)},
		"Articles/index.html":     {Data: []byte(`<h1>Articles</h1>{{range .articles}}<p>{{.}}</p>{{end}}`)},
		"Articles/my_view.html":   {Data: []byte(`{{assign "title" .title}}view`)},
		"Element/x.html":          {Data: []byte(`element`)},
	}
}

func render(t *testing.T, b *view.Builder, set *view.Templates) (string, error) {
	t.Helper()
	return b.Build(set, nil).Render(context.Background())
}

// The template renders into the default layout, and its output is
// HTML-escaped so that stored content cannot inject markup.
func TestRenderInLayoutEscapes(t *testing.T) {
	b := view.NewBuilder().SetTemplatePath("Articles").SetTemplate("index").
		SetVar("articles", []string{"<script>x</script>", "Tom & Jerry"})
	got, err := render(t, b, view.NewTemplates(site(), false))
	if err != nil {
		t.Fatal(err)
	}
	want := `<title>Articles</title><main><h1>Articles</h1><p>&lt;script&gt;x&lt;/script&gt;</p><p>Tom &amp; Jerry</p></main>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A template sets the page title with assign; plain text is escaped.
// Template names are underscored (myView -> my_view.html).
func TestRenderAssignTitle(t *testing.T) {
	b := view.NewBuilder().SetTemplatePath("Articles").SetTemplate("myView").SetVar("title", "A < B")
	got, err := render(t, b, view.NewTemplates(site(), false))
	if err != nil {
		t.Fatal(err)
	}
	if want := `<title>A &lt; B</title><main>view</main>`; got != want {
		t.Errorf("got %s", got)
	}
}

// Without the automatic layout only the template renders; a layout path
// and a template path starting with / are honoured.
func TestRenderLayoutChoices(t *testing.T) {
	set := view.NewTemplates(site(), false)
	got, err := render(t, view.NewBuilder().SetTemplatePath("Articles").SetTemplate("/Element/x").DisableAutoLayout(), set)
	if err != nil || got != "element" {
		t.Errorf("no layout: %q, %v", got, err)
	}
	got, err = render(t, view.NewBuilder().SetTemplatePath("Articles").SetTemplate("/Element/x").SetLayoutPath("Admin").SetLayout("plain"), set)
	if err != nil || got != "[element]" {
		t.Errorf("Admin/plain layout: %q, %v", got, err)
	}
}

// A missing template is an error naming the file, never an empty page.
//
// Ports: View/ViewTest::testGetTemplateException
func TestRenderMissingTemplate(t *testing.T) {
	set := view.NewTemplates(site(), false)
	_, err := render(t, view.NewBuilder(), set)
	var missing *view.MissingTemplateError
	if !errors.As(err, &missing) || err.Error() != "template file `` could not be found" {
		t.Errorf("no template: %v", err)
	}
	_, err = render(t, view.NewBuilder().SetTemplatePath("Articles").SetTemplate("edit"), set)
	if !errors.Is(err, view.ErrMissingTemplate) || !strings.Contains(err.Error(), "Articles/edit.html") {
		t.Errorf("missing file: %v", err)
	}
	_, err = render(t, view.NewBuilder().SetTemplatePath("Articles").SetTemplate("index").SetLayout("nope"), set)
	if !errors.As(err, &missing) || !missing.Layout {
		t.Errorf("missing layout: %v", err)
	}
}

// A template or layout name never reaches outside templates/.
//
// Ports: View/ViewTest::testGetViewFileNameDirectoryTraversal, View/ViewTest::testGetLayoutFileNameDirectoryTraversal
func TestRenderDirectoryTraversal(t *testing.T) {
	set := view.NewTemplates(site(), false)
	for _, name := range []string{"../../../bootstrap", "Articles/../Element/x", "/../x"} {
		_, err := render(t, view.NewBuilder().SetTemplatePath("Pages").SetTemplate(name), set)
		if err == nil || errors.Is(err, view.ErrMissingTemplate) {
			t.Errorf("template %q: %v", name, err)
		}
	}
	_, err := render(t, view.NewBuilder().SetTemplatePath("Articles").SetTemplate("index").SetLayout("../../../bootstrap"), set)
	if err == nil || errors.Is(err, view.ErrMissingTemplate) {
		t.Errorf("layout traversal: %v", err)
	}
}

// Templates are parsed once; only debug mode sees a changed file.
func TestTemplatesCache(t *testing.T) {
	fsys := site()
	cached, debug := view.NewTemplates(fsys, false), view.NewTemplates(fsys, true)
	b := func() *view.Builder {
		return view.NewBuilder().SetTemplatePath("Articles").SetTemplate("/Element/x").DisableAutoLayout()
	}
	for _, set := range []*view.Templates{cached, debug} {
		if got, _ := render(t, b(), set); got != "element" {
			t.Fatalf("first render %q", got)
		}
	}
	fsys["Element/x.html"] = &fstest.MapFile{Data: []byte("changed")}
	if got, _ := render(t, b(), cached); got != "element" {
		t.Errorf("cached templates re-read the file: %q", got)
	}
	if got, _ := render(t, b(), debug); got != "changed" {
		t.Errorf("debug templates did not re-read the file: %q", got)
	}
}

// A cancelled request does not render.
func TestRenderCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := view.NewBuilder().SetTemplatePath("Articles").SetTemplate("index").
		Build(view.NewTemplates(site(), false), nil).Render(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// A layout marks the current page in its navigation, so templates need
// the request the view renders, as a PHP template reads $this->request.
func TestRenderRequestFunction(t *testing.T) {
	set := view.NewTemplates(fstest.MapFS{
		"layout/default.html": {Data: []byte(`{{fetch "content"}}`)},
		"Pages/here.html":     {Data: []byte(`{{if eq (request).Path "/pages/here"}}<a aria-current="page">here</a>{{end}}`)},
	}, false)
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/pages/here?x=1", nil))
	got, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("here").Build(set, req).Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := `<a aria-current="page">here</a>`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
