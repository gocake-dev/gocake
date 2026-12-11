// Package look is the sample of the documentation's user-interface page:
// two template sets an application defines itself, one derived from the
// bootstrap set and one written from scratch for a stylesheet of its own.
package look

import (
	"embed"
	"io/fs"

	"github.com/gocake-dev/gocake/view"
)

// The names the looks of this package are registered under.
const (
	Compact = "compact"
	Plain   = "plain"
)

// RegisterCompact registers the compact look: the bootstrap set with
// small controls and less space between them. Register template sets
// once, at start-up, before a Templates uses them.
func RegisterCompact() {
	set, _ := view.LookupTemplateSet(view.TemplateSetBootstrap)
	set.Form["containerClass"] = "mb-2"
	set.Form["labelClass"] = "form-label small"
	set.Form["inputClass"] = "form-control form-control-sm"
	set.Form["textareaClass"] = "form-control form-control-sm"
	set.Form["selectClass"] = "form-select form-select-sm"
	set.Form["buttonClass"] = "btn btn-primary btn-sm"
	set.Form["submitClass"] = "btn btn-primary btn-sm"
	set.Form["submitContainer"] = `<div class="mb-2">{{content}}</div>`
	view.RegisterTemplateSet(Compact, set)
}

// plainFiles are the plain look's template files: its flash elements.
//
//go:embed templates
var plainFiles embed.FS

// RegisterPlain registers the plain look, written from scratch for the
// application's own stylesheet: each control in a paragraph, an invalid
// one marked with the class "invalid" and followed by its message, the
// current page of a pagination marked for assistive technology, and flash
// messages as paragraphs.
func RegisterPlain() {
	files, err := fs.Sub(plainFiles, "templates")
	if err != nil {
		panic(err)
	}
	view.RegisterTemplateSet(Plain, view.TemplateSet{
		Form: map[string]string{
			"inputContainer":      `<p class="field {{type}}{{required}}">{{content}}</p>`,
			"inputContainerError": `<p class="field {{type}}{{required}}">{{content}}{{error}}</p>`,
			"error":               `<span class="field-error" id="{{id}}">{{content}}</span>`,
			"submitContainer":     `<p class="actions">{{content}}</p>`,
			"errorClass":          "invalid",
		},
		Paginator: map[string]string{
			"current": `<li><a aria-current="page" href="{{url}}">{{text}}</a></li>`,
		},
		Files: files,
	})
}
