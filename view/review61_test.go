package view_test

import (
	"context"
	"html"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/view"
)

func TestReview61PaginatorLocalPathsAndPHPQuery(t *testing.T) {
	for _, path := range []string{"//evil.example/articles", "///evil.example/articles"} {
		h := paginatorFor(path+"?filter=~+a", articlesPage(nil))
		got, err := h.Next("next")
		if err != nil || !strings.Contains(string(got), `href="/evil.example/articles?filter=%7E+a&amp;page=2"`) {
			t.Errorf("%q: %s, %v", path, got, err)
		}
	}
	h := paginatorFor("/?scope%7E%5Bfilter%5D=~", articlesPage(func(p *paging.Params) { p.Scope = "scope~" }))
	got, err := h.Next("next")
	if err != nil || !strings.Contains(string(got), "scope%7E%5Bfilter%5D=%7E") {
		t.Fatalf("scoped query: %s, %v", got, err)
	}
	h.Options(map[string]any{"url": map[string]any{"?": map[string]any{"extra~": "~"}}})
	u, err := h.GenerateURL(map[string]any{"page": 2}, nil)
	if err != nil || !strings.Contains(u, "extra%7E=%7E") {
		t.Fatalf("extra query: %s, %v", u, err)
	}

}

func TestReview61NumbersBoundaryEscaping(t *testing.T) {
	h := paginatorFor("/articles", articlesPage(func(p *paging.Params) { p.CurrentPage, p.PageCount = 50, 100 }))
	for _, escape := range []bool{true, false} {
		got, err := h.Numbers("first", "<b>first</b>", "last", "<b>last</b>", "escape", escape)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{"<b>first</b>", "<b>last</b>"} {
			if escape {
				text = html.EscapeString(text)
			}
			if !strings.Contains(string(got), text) {
				t.Errorf("escape=%v: %s lacks %s", escape, got, text)
			}
		}
	}
	if _, err := h.Numbers("escape", "false"); err == nil {
		t.Fatal("escape must be a bool")
	}
}

func TestReview61FlashAdditionalVariablesAndOverrides(t *testing.T) {
	req := flashRequest(t)
	set := view.NewTemplates(fstest.MapFS{
		"element/custom.html": {Data: []byte(`{{.message}}|{{.key}}|{{.tone}}|{{.params.name}}`)},
	}, false)
	got, err := view.NewBuilder().Build(set, req).Flash().Render("flash", "element", "custom", "message", "<new>", "key", "other", "tone", "<info>", "params", map[string]any{"name": "Ada"})
	if err != nil || string(got) != "&lt;new&gt;|other|&lt;info&gt;|Ada" {
		t.Fatalf("%s, %v", got, err)
	}
}

func TestReview61ConfirmTemplateEscapesOnce(t *testing.T) {
	message := `"quoted" & <tag>`
	for _, postLink := range []bool{false, true} {
		f := view.NewBuilder().Build(nil, nil).Form()
		f.SetTemplates(map[string]string{"confirmJs": `ask('{{confirmMessage}}')`})
		var got string
		if postLink {
			out, err := f.PostLink("delete", "/delete", "confirm", message)
			if err != nil {
				t.Fatal(err)
			}
			got = string(out)
		} else {
			out, err := f.PostButton("delete", "/delete", "confirm", message)
			if err != nil {
				t.Fatal(err)
			}
			got = string(out)
		}
		want := `onclick="` + html.EscapeString("ask('"+message+"')") + `"`
		if !strings.Contains(got, want) {
			t.Errorf("postLink=%v: %s lacks %s", postLink, got, want)
		}
	}
}

func TestReview61FormSourcesUseOneValue(t *testing.T) {
	for _, source := range []string{"data", "query", "context"} {
		t.Run(source, func(t *testing.T) {
			req := formReq(t, "POST", "/?title=x&title=y", "title[]=x&title[]=y")
			f := view.NewBuilder().Build(nil, req).Form()
			if _, err := f.Create(view.NewArrayContext(map[string]any{"data": map[string]any{"title": []string{"x", "y"}}})); err != nil {
				t.Fatal(err)
			}
			f.SetValueSources([]string{source})
			raw, ok := f.GetSourceValue("title")
			if !ok || raw == nil {
				t.Fatal("missing source value")
			}
			for _, render := range []func() (string, error){
				func() (string, error) { out, err := f.Text("title"); return string(out), err },
				func() (string, error) { out, err := f.Control("title"); return string(out), err },
				func() (string, error) { out, err := f.Textarea("title"); return string(out), err },
			} {
				out, err := render()
				if err != nil || strings.Contains(out, "[x y]") || strings.Contains(out, `value="`) {
					t.Fatalf("%s, %v", out, err)
				}
			}
			out, err := f.Select("title", []view.Option{{Value: "x", Text: "x"}, {Value: "y", Text: "y"}}, "multiple", "true")
			if err != nil || strings.Count(string(out), `selected="selected"`) != 2 {
				t.Fatalf("select: %s, %v", out, err)
			}
		})
	}
}

func TestReview61ScalarInputDoesNotPrintRequestArray(t *testing.T) {
	got := renderForm(t, `{{(form).Control "title"}}`, formReq(t, "POST", "/", "title[]=x"), nil)
	if strings.Contains(got, "[x]") || strings.Contains(got, `value="`) {
		t.Fatalf("request array rendered in a scalar input: %s", got)
	}
}

func TestReview61RequiredFormTemplatesCannotBeRemoved(t *testing.T) {
	f := view.NewBuilder().Build(nil, nil).Form()
	f.SetTemplates(map[string]string{"confirmJs": ""})
	defer func() {
		if recover() == nil {
			t.Fatal("required form template removal must panic")
		}
	}()
	f.Templater().Remove("formStart")
}

// blockingTemplateFS pauses a read after choosing its source, so a configuration
// change lands between resolution and cache insertion without timing assumptions.
type blockingTemplateFS struct {
	fs.FS
	entered chan struct{}
	resume  chan struct{}
	once    sync.Once
	next    string
}

func (f *blockingTemplateFS) ReadFile(name string) ([]byte, error) {
	first := false
	f.once.Do(func() { first = true; close(f.entered); <-f.resume })
	if !first && f.next != "" {
		return []byte(f.next), nil
	}
	return fs.ReadFile(f.FS, name)
}

func TestReview61TemplateConfigurationDuringRender(t *testing.T) {
	for _, change := range []string{"set", "helper"} {
		t.Run(change, func(t *testing.T) {
			blocked := &blockingTemplateFS{FS: fstest.MapFS{"Pages/p.html": {Data: []byte("old")}}, entered: make(chan struct{}), resume: make(chan struct{})}
			var set *view.Templates
			if change == "set" {
				name := t.Name()
				view.RegisterTemplateSet(name, view.TemplateSet{Files: blocked})
				set = view.NewTemplates(fstest.MapFS{}, false).UseTemplateSet(name)
			} else {
				blocked.next = "{{newHelper}}"
				set = view.NewTemplates(blocked, false)
			}
			render := func() (string, error) {
				return view.NewBuilder().SetTemplatePath("Pages").SetTemplate("p").DisableAutoLayout().Build(set, nil).Render(context.Background())
			}
			finished := make(chan error, 1)
			go func() { _, err := render(); finished <- err }()
			<-blocked.entered
			if change == "set" {
				name := t.Name() + "/new"
				view.RegisterTemplateSet(name, view.TemplateSet{Files: fstest.MapFS{"Pages/p.html": {Data: []byte("new")}}})
				set.UseTemplateSet(name)
			} else {
				set.AddHelper("newHelper", func(*view.View) any { return "new" })
			}
			close(blocked.resume)
			if err := <-finished; err != nil {
				t.Fatal(err)
			}
			out, err := render()
			if err != nil || out != "new" {
				t.Fatalf("cached obsolete template: %q, %v", out, err)
			}
		})
	}
}
