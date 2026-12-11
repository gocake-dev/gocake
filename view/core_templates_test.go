package view_test

import (
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/view"
)

// The framework ships templates (the scaffold's pages) that an
// application without such files still renders, while a file of the same
// name in the application wins, as CakePHP searches the app's template
// paths before its core View directory.
func TestCoreTemplatesFallBack(t *testing.T) {
	view.AddCoreTemplates(fstest.MapFS{
		"CoreTest/shipped.html":    {Data: []byte(`core {{.x}}`)},
		"CoreTest/overridden.html": {Data: []byte(`core version`)},
	})
	app := site()
	app["CoreTest/overridden.html"] = &fstest.MapFile{Data: []byte(`app version`)}
	set := view.NewTemplates(app, false)

	for name, want := range map[string]string{"shipped": "<main>core &lt;b&gt;</main>", "overridden": "<main>app version</main>"} {
		b := view.NewBuilder().SetTemplatePath("CoreTest").SetTemplate(name).SetVar("x", "<b>")
		got, err := render(t, b, set)
		if err != nil {
			t.Fatal(err)
		}
		if want = "<title>CoreTest</title>" + want; got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]bool{
		"CoreTest/shipped": true, "CoreTest/overridden": true, "Articles/index": true,
		"CoreTest/missing": false, "../CoreTest/shipped": false, "/CoreTest/shipped": false,
	} {
		if got := set.HasTemplate(name); got != want {
			t.Errorf("HasTemplate(%q) = %v, want %v", name, got, want)
		}
	}
}
