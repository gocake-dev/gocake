// Package views holds tested samples for the view package documentation.
package views

import (
	"context"
	"io/fs"

	"github.com/gocake-dev/gocake/view"
)

// RenderArticle renders Articles/view.html inside layout/default.html with title and body vars.
func RenderArticle(ctx context.Context, fsys fs.FS, title, body string) (string, error) {
	templates := view.NewTemplates(fsys, false)
	v := view.NewBuilder().
		SetTemplate("view").
		SetTemplatePath("Articles").
		SetLayout("default").
		SetVar("title", title).
		SetVar("body", body).
		Build(templates, nil)
	return v.Render(ctx)
}
