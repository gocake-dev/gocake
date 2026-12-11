package viewtest

import (
	"context"
	"errors"
	"html/template"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/view"
)

func TestBuilderSetClassNameCaseInsensitiveBuiltins(t *testing.T) {
	fsys := fstest.MapFS{
		"layout/default.html": {Data: []byte(`{{fetch "content"}}`)},
		"layout/ajax.html":    {Data: []byte(`ajax:{{fetch "content"}}`)},
		"Pages/show.html":     {Data: []byte(`hi {{.name}}`)},
	}
	tmpls := view.NewTemplates(fsys, false)

	for _, name := range []string{"json", "Json", "JSON", "JsonView", "jsonView"} {
		v, err := view.NewBuilder().
			SetClassName(name).
			SetVar("name", "Ada").
			SetOption("serialize", []string{"name"}).
			BuildWith(tmpls, nil, nil, nil)
		if err != nil {
			t.Fatalf("SetClassName(%q): %v", name, err)
		}
		out, err := v.Render(context.Background())
		if err != nil || !strings.Contains(out, `"name": "Ada"`) && !strings.Contains(out, `"name":"Ada"`) {
			t.Fatalf("SetClassName(%q) render = %q, err=%v", name, out, err)
		}
	}

	for _, name := range []string{"xml", "Xml", "XML"} {
		v, err := view.NewBuilder().
			SetClassName(name).
			SetVar("item", "ok").
			SetOption("serialize", []string{"item"}).
			BuildWith(tmpls, nil, nil, nil)
		if err != nil {
			t.Fatalf("SetClassName(%q): %v", name, err)
		}
		out, err := v.Render(context.Background())
		if err != nil || !strings.Contains(out, "<item>ok</item>") {
			t.Fatalf("SetClassName(%q) render = %q, err=%v", name, out, err)
		}
	}

	for _, name := range []string{"ajax", "Ajax", "html", "Html"} {
		v, err := view.NewBuilder().
			SetClassName(name).
			SetTemplate("show").
			SetTemplatePath("Pages").
			SetVar("name", "Ada").
			BuildWith(tmpls, nil, nil, nil)
		if err != nil {
			t.Fatalf("SetClassName(%q): %v", name, err)
		}
		out, err := v.Render(context.Background())
		if err != nil || !strings.Contains(out, "hi Ada") {
			t.Fatalf("SetClassName(%q) render = %q, err=%v", name, out, err)
		}
	}

	if _, err := view.NewBuilder().SetClassName("NoSuchView").BuildWith(tmpls, nil, nil, nil); !errors.Is(err, view.ErrMissingView) {
		t.Fatalf("unknown class name: err = %v, want ErrMissingView", err)
	}
}

func TestTemplatesFuncsPureHelpers(t *testing.T) {
	fsys := fstest.MapFS{
		"layout/default.html": {Data: []byte(`{{fetch "content"}}`)},
		"Items/show.html":     {Data: []byte(`{{shout .name}}|{{addOne .count}}`)},
	}
	tmpls := view.NewTemplates(fsys, false).Funcs(template.FuncMap{
		"shout":  strings.ToUpper,
		"addOne": func(n int) int { return n + 1 },
	})
	v := view.NewBuilder().
		SetTemplate("show").
		SetTemplatePath("Items").
		SetVar("name", "gocake").
		SetVar("count", 41).
		Build(tmpls, nil)
	out, err := v.Render(context.Background())
	if err != nil {
		t.Fatalf("Render with custom Funcs: %v", err)
	}
	if out != "GOCAKE|42" {
		t.Fatalf("Render = %q, want GOCAKE|42", out)
	}

	// Built-in shadowing panics cleanly.
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		tmpls.Funcs(template.FuncMap{"fetch": func() string { return "" }})
	}()
	if !panicked {
		t.Fatal("expected Funcs shadowing built-in 'fetch' to panic")
	}
}
