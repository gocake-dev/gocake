package view

import "context"

// TypeMatchAll is the content type of a view class that renders whatever
// type the client asks for, View::TYPE_MATCH_ALL. The controller falls
// back to such a class when no other one matches the Accept header.
const TypeMatchAll = "_match_all_"

// Class is a kind of view, CakePHP's View subclasses: how a View turns its
// variables into the response body, and the content type of the result.
// HTMLView (templates in a layout) and JSONView are built in; an
// application can write its own. A controller chooses among the classes it
// was given (controller.BaseController.AddViewClasses) by the request's
// extension or Accept header, or uses Builder.SetClass.
type Class interface {
	// ContentType is the MIME type the class renders, View::contentType:
	// "" for none in particular (the HTML view), or TypeMatchAll.
	ContentType() string
	// Render renders v.
	Render(ctx context.Context, v *View) (string, error)
}

// HTMLView is the default view class, CakePHP's View: the template, then
// the layout around it.
var HTMLView Class = htmlView{}

type htmlView struct{}

func (htmlView) ContentType() string { return "" }

func (htmlView) Render(ctx context.Context, v *View) (string, error) {
	return v.RenderTemplate(ctx)
}
