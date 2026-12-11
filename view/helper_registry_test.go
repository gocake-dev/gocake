package view_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/view"
)

// counter is an application helper that counts how often it is made.
type counter struct{ made *int }

func (c counter) Hello(name string) string { return "hello " + name }

// A helper added to the templates is reachable from templates, layouts
// and elements by its name, and is made once per view, lazily, as
// CakePHP's HelperRegistry loads a helper on first use. Plugins rely on
// this to offer their helpers (the authentication plugin's identity).
func TestAddHelper(t *testing.T) {
	fsys := fstest.MapFS{
		"layout/default.html": {Data: []byte(`{{(greet).Hello "layout"}}|{{fetch "content"}}`)},
		"Pages/home.html":     {Data: []byte(`{{(greet).Hello "<b>"}}|{{element "e"}}`)},
		"element/e.html":      {Data: []byte(`{{(greet).Hello "element"}}`)},
		"Pages/plain.html":    {Data: []byte(`plain`)},
	}
	made := 0
	set := view.NewTemplates(fsys, false).AddHelper("greet", func(*view.View) any {
		made++
		return counter{made: &made}
	})
	v := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("home").Build(set, nil)
	got, err := v.Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := "hello layout|hello &lt;b&gt;|hello element"; got != want {
		t.Errorf("rendered %q, want %q", got, want)
	}
	if made != 1 {
		t.Errorf("helper made %d times in one view, want 1", made)
	}
	if _, ok := v.Helper("greet").(counter); !ok || v.Helper("missing") != nil {
		t.Error("View.Helper did not return the added helper, or returned one that was not added")
	}
	made = 0
	if _, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("plain").DisableAutoLayout().Build(set, nil).Render(context.Background()); err != nil || made != 0 {
		t.Errorf("a view that never calls the helper made it %d times (err %v)", made, err)
	}
}

// Without the helper added, a template that calls it does not parse:
// the mistake shows at the first render, not as empty output.
func TestHelperNotAdded(t *testing.T) {
	fsys := fstest.MapFS{"Pages/home.html": {Data: []byte(`{{(greet).Hello "x"}}`)}}
	_, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("home").DisableAutoLayout().
		Build(view.NewTemplates(fsys, false), nil).Render(context.Background())
	if err == nil || !strings.Contains(err.Error(), `"greet" not defined`) {
		t.Errorf("err = %v", err)
	}
}

// Helper names are fixed when the application is built; a clash with a
// built-in function or another helper, or a name templates cannot call,
// is a programming error.
func TestAddHelperBadNames(t *testing.T) {
	for _, name := range []string{"form", "flash", "fetch", "len", "printf", "1st", "a-b", ""} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("AddHelper(%q) did not panic", name)
				}
			}()
			view.NewTemplates(fstest.MapFS{}, false).AddHelper(name, func(*view.View) any { return nil })
		}()
	}
	set := view.NewTemplates(fstest.MapFS{}, false).AddHelper("twice", func(*view.View) any { return nil })
	defer func() {
		if recover() == nil {
			t.Error("adding a helper twice did not panic")
		}
	}()
	set.AddHelper("twice", func(*view.View) any { return nil })
}
