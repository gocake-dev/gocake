package controller_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// NotesController renders a form, so the page shows which template set
// wrote the controls.
type NotesController struct{ controller.BaseController }

func (c *NotesController) Add(_ context.Context) error { return nil }

// lookFiles are an application's templates that link no stylesheet: the
// layout of an application that opted out of the default look.
var lookFiles = fstest.MapFS{
	"layout/default.html": {Data: []byte(`<!DOCTYPE html><html lang="en"><head><title>{{fetch "title"}}</title>` +
		`<link rel="stylesheet" href="/css/site.css"></head><body>{{fetch "content"}}</body></html>`)},
	"Notes/add.html": {Data: []byte(`{{(form).Create nil}}{{(form).Control "title"}}{{(form).Control "body" "type" "textarea"}}` +
		`{{(form).Button "Save"}}{{(form).End}}`)},
}

func servePage(t *testing.T, templates *view.Templates) string {
	t.Helper()
	f := controller.NewFactory().SetTemplates(templates).
		Register("Notes", func() controller.Controller { return &NotesController{} })
	resp, err := f.Handle(request(routing.Params{Controller: "Notes", Action: "add"}))
	if err != nil {
		t.Fatal(err)
	}
	return string(resp.Body())
}

// An application opts out of the default look by not serving view.Assets,
// keeping the default template set and writing its own layout: then its
// pages carry CakePHP's own markup and nothing that needs Bootstrap. The
// same files with the bootstrap set get Bootstrap's form classes, which
// shows the template set is the one switch for the helpers' markup.
func TestOptingOutOfTheDefaultLook(t *testing.T) {
	plain := servePage(t, view.NewTemplates(lookFiles, false).UseTemplateSet(view.TemplateSetDefault))
	for _, unwanted := range []string{"bootstrap", view.BootstrapCSS, view.ConfirmScript, "form-control", "btn", "mb-3"} {
		if strings.Contains(plain, unwanted) {
			t.Errorf("a page of the default set contains %q:\n%s", unwanted, plain)
		}
	}
	for _, want := range []string{
		`<div class="input text"><label for="title">Title</label><input type="text" name="title" id="title"></div>`,
		`<link rel="stylesheet" href="/css/site.css">`,
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("a page of the default set lacks %q:\n%s", want, plain)
		}
	}

	styled := servePage(t, view.NewTemplates(lookFiles, false).UseTemplateSet(view.TemplateSetBootstrap))
	if !strings.Contains(styled, `class="form-control"`) {
		t.Errorf("the same page with the bootstrap set has no form-control:\n%s", styled)
	}
}
