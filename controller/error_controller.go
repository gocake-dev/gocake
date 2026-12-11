package controller

import (
	"context"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/view"
)

// ErrorController renders error views, CakePHP's ErrorController. It
// negotiates JSON via view.JSONView and adjusts its template path to
// "Error" (or "<Prefix>/Error" for prefixed error400/error500 templates)
// during Controller.beforeRender.
type ErrorController struct {
	BaseController
}

// NewErrorController creates an ErrorController for req and templates.
func NewErrorController(req *cakehttp.ServerRequest, templates *view.Templates) *ErrorController {
	c := &ErrorController{}
	c.self = c
	c.name = "Error"
	if req != nil {
		c.SetRequest(req)
	}
	c.response = cakehttp.NewResponse()
	c.templates = templates
	c.AddViewClasses(view.JSONView)
	c.ensureSubscribed()
	return c
}

// BeforeRender sets the template path to "Error", or preserves the routing
// prefix before "Error" when rendering "error400" or "error500", matching
// CakePHP's ErrorController::beforeRender.
func (c *ErrorController) BeforeRender(_ context.Context, _ *event.Event) error {
	builder := c.ViewBuilder()
	templatePath := "Error"

	if p := c.params(); p != nil && p.Prefix != "" {
		tmpl := builder.Template()
		if tmpl == "error400" || tmpl == "error500" {
			parts := strings.Split(builder.TemplatePath(), "/")
			if len(parts) > 1 {
				templatePath = strings.Join(parts[:len(parts)-1], "/") + "/Error"
			}
		}
	}

	builder.SetTemplatePath(templatePath)
	return nil
}
