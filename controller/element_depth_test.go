package controller_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// An element that renders itself, directly or through another element,
// would overflow the goroutine stack, which is fatal to the whole server:
// one request with a cyclic comment tree would take every other request
// down with it. The render stops at view.MaxElementDepth instead, and the
// error handler answers that request with a 500 page while the process
// carries on.
func TestRecursiveElementIsA500(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"self": {
			"Posts/index.html":  {Data: []byte(`{{element "loop"}}`)},
			"element/loop.html": {Data: []byte(`<li>{{element "loop"}}</li>`)},
		},
		"pair": {
			"Posts/index.html": {Data: []byte(`{{element "a"}}`)},
			"element/a.html":   {Data: []byte(`a{{element "b"}}`)},
			"element/b.html":   {Data: []byte(`b{{element "a"}}`)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			files["layout/default.html"] = &fstest.MapFile{Data: []byte(`{{fetch "content"}}`)}
			f := controller.NewFactory().SetTemplates(view.NewTemplates(files, false)).
				Register("Posts", func() controller.Controller { return &PostsController{} })
			req := request(routing.Params{Controller: "Posts", Action: "index"})

			_, err := f.Handle(req)
			if !errors.Is(err, view.ErrElementDepth) {
				t.Fatalf("Handle error = %v, want ErrElementDepth", err)
			}

			var log bytes.Buffer
			mw := cakeerror.NewMiddleware(cakeerror.Config{
				Logger:    slog.New(slog.NewTextHandler(&log, nil)),
				Templates: view.NewTemplates(fstest.MapFS{}, false),
			})
			resp, err := mw.Process(req, cakehttp.HandlerFunc(f.Handle))
			if err != nil {
				t.Fatalf("middleware error = %v, want a rendered page", err)
			}
			if resp.StatusCode() != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500", resp.StatusCode())
			}
		})
	}
}
