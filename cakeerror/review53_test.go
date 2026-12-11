package cakeerror_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/view"
)

// A handler that panics with an HTTP error means that error: the page has
// its status, and errors.Is sees both ErrPanic and the cause, so a panic
// is not turned into a 500 that hides a 404.
func TestPanicWithAnErrorKeepsItsStatus(t *testing.T) {
	notFound := cakehttp.NewNotFoundError("no such article")
	resp, _, err := run(t, cakeerror.Config{}, "/", "", func() (*cakehttp.Response, error) {
		panic(notFound)
	})
	body(t, resp, err)
	if resp.StatusCode() != http.StatusNotFound {
		t.Errorf("status %d, want 404", resp.StatusCode())
	}
	// The error itself, as the JSON path hands it on.
	_, _, err = run(t, cakeerror.Config{}, "/", "application/json", func() (*cakehttp.Response, error) {
		panic(notFound)
	})
	if !errors.Is(err, cakeerror.ErrPanic) || !errors.Is(err, notFound) {
		t.Errorf("error %v: want ErrPanic wrapping the panic value", err)
	}
}

// A client that went away cancels the request context; the handler's
// context error is no server error. It is not logged at error level and
// no page is rendered (rendering would only fail on the dead context and
// log a second error): the error goes back to the server.
func TestCancelledRequestIsNotAServerError(t *testing.T) {
	var log bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/slow", nil)
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	app := fstest.MapFS{"Error/error500.html": {Data: []byte(`rendered`)}}
	mw := cakeerror.NewMiddleware(cakeerror.Config{
		Templates: view.NewTemplates(app, false),
		Logger:    slog.New(slog.NewTextHandler(&log, nil)),
	})
	resp, err := mw.Process(req, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		cancel()
		return nil, req.Context().Err()
	}))
	if resp != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, %v; want the cancellation back unrendered", resp, err)
	}
	if strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("a cancelled request was logged as an error: %q", log.String())
	}
}
