package testingsamples

import (
	"context"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/testsuite"
)

// AssertHealthEndpoint exercises a handler in-process using testsuite.IntegrationTest.
func AssertHealthEndpoint(t *testing.T, handler cakehttp.Handler) {
	t.Helper()
	it := testsuite.NewIntegrationTestHandler(t, handler)
	if err := it.Get(context.Background(), "/health"); err != nil {
		t.Fatal(err)
	}
	it.AssertResponseOk()
	it.AssertResponseContains("ok")
}

// NewHealthHandler returns a minimal cakehttp.Handler that responds 200 OK.
func NewHealthHandler() cakehttp.Handler {
	return cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetStatus(http.StatusOK).SetBody("ok"), nil
	})
}
