package look

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

func TestMain(m *testing.M) {
	RegisterCompact()
	RegisterPlain()
	os.Exit(m.Run())
}

// note is an entity whose title failed validation.
type note struct {
	orm.Entity
	Title string
}

// invalidNote returns a note whose title is blank, with the message the
// form shows.
func invalidNote() *note {
	n := &note{}
	n.SetFieldErrors("title", validation.FieldErrors{{Rule: "notBlank", Message: "Give the note a title"}}, false)
	return n
}

// render renders the page src with the template set named set, with the
// note in the view variable "note" and the flash message "Saved" in the
// session.
func render(t *testing.T, set, src string) string {
	t.Helper()
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/notes", nil))
	req.Session().Write("Flash", map[string]any{"flash": []any{
		map[string]any{"key": "flash", "message": "Saved", "element": "flash/success", "params": map[string]any{}},
	}})
	templates := view.NewTemplates(fstest.MapFS{"Notes/add.html": {Data: []byte(src)}}, false).UseTemplateSet(set)
	out, err := view.NewBuilder().SetTemplatePath("Notes").SetTemplate("add").DisableAutoLayout().
		SetVar("note", invalidNote()).Build(templates, req).Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// form is a page with a flash message and a form for a note.
const form = `{{(flash).Render "flash"}}{{(form).Create .note "url" "/notes"}}{{(form).Control "title"}}{{(form).Submit "Save"}}{{(form).End}}`

// The default set is CakePHP's own markup: an application that keeps it
// and writes its own layout and stylesheet needs nothing of Bootstrap.
// Its flash elements are the application's (templates/element/flash/).
func TestTheDefaultSetIsCakePHPsMarkup(t *testing.T) {
	got := render(t, view.TemplateSetDefault, `{{(form).Create .note}}{{(form).Control "title"}}{{(form).End}}`)
	want := `<div class="input text error"><label for="title">Title</label>` +
		`<input type="text" name="title" id="title" class="form-error" aria-invalid="true" aria-describedby="title-error" value="">` +
		`<div class="error-message" id="title-error">Give the note a title</div></div>`
	if !strings.Contains(got, want) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// The bootstrap set writes Bootstrap's form classes, and its flash
// elements are alerts.
func TestTheBootstrapSet(t *testing.T) {
	got := render(t, view.TemplateSetBootstrap, form)
	for _, want := range []string{
		`<div class="alert alert-success" role="alert">Saved</div>`,
		`<div class="mb-3 text error"><label for="title" class="form-label">Title</label>` +
			`<input type="text" name="title" id="title" class="form-control is-invalid" aria-invalid="true" aria-describedby="title-error" value="">` +
			`<div class="invalid-feedback" id="title-error">Give the note a title</div></div>`,
		`<div class="mb-3"><input type="submit" value="Save" class="btn btn-primary"></div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// The compact look changes only the classes it sets; the rest, the flash
// alerts included, is the bootstrap set's.
func TestTheCompactLook(t *testing.T) {
	got := render(t, Compact, form)
	for _, want := range []string{
		`<div class="alert alert-success" role="alert">Saved</div>`,
		`<div class="mb-2 text error"><label for="title" class="form-label small">Title</label>` +
			`<input type="text" name="title" id="title" class="form-control form-control-sm is-invalid" aria-invalid="true" aria-describedby="title-error" value="">` +
			`<div class="invalid-feedback" id="title-error">Give the note a title</div></div>`,
		`<div class="mb-2"><input type="submit" value="Save" class="btn btn-primary btn-sm"></div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// The plain look replaces the templates it names and keeps CakePHP's for
// the others; its flash elements come from its own files.
func TestThePlainLook(t *testing.T) {
	got := render(t, Plain, form)
	for _, want := range []string{
		`<p class="flash flash-success" role="status">Saved</p>`,
		`<p class="field text"><label for="title">Title</label>` +
			`<input type="text" name="title" id="title" class="invalid" aria-invalid="true" aria-describedby="title-error" value="">` +
			`<span class="field-error" id="title-error">Give the note a title</span></p>`,
		`<p class="actions"><input type="submit" value="Save"></p>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// fence matches an HTML or CSS block of a documentation page.
var fence = regexp.MustCompile("(?s)```(html|css)\n(.*?)```\n")

// The documentation's checker compiles only the Go samples. This test
// holds the HTML and CSS blocks of the pages that show markup to files
// that the applications and the framework render and test, so a page
// cannot show markup that is no longer written.
func TestPagesQuoteTestedFiles(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	var files []string
	for _, dir := range []string{"examples", filepath.Join("docs", "samples"), filepath.Join("view", "templatesets")} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || (filepath.Ext(p) != ".html" && filepath.Ext(p) != ".css") {
				return err
			}
			body, err := os.ReadFile(p)
			files = append(files, string(body))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, page := range []string{"front-end", "tutorial", "scaffolding", "quickstart"} {
		text, err := os.ReadFile(filepath.Join(root, "docs", "content", page+".md"))
		if err != nil {
			t.Fatal(err)
		}
		blocks := fence.FindAllStringSubmatch(string(text), -1)
		if len(blocks) == 0 {
			t.Errorf("%s.md has no HTML or CSS blocks", page)
		}
	blocks:
		for _, b := range blocks {
			for _, f := range files {
				if strings.Contains(f, b[2]) {
					continue blocks
				}
			}
			t.Errorf("%s.md: this %s block is not an excerpt of a file under examples/, docs/samples/ or view/templatesets/:\n%s", page, b[1], b[2])
		}
	}
}
