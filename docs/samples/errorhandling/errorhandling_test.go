package errorhandling

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestErrorHandlingSamples(t *testing.T) {
	mw := NewErrorMiddleware(fstest.MapFS{}, false)
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/missing", nil))
	resp, err := mw.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("Article not found")
	}))
	if err != nil || resp.StatusCode() != http.StatusNotFound {
		t.Fatalf("middleware = %d, %v", resp.StatusCode(), err)
	}

	dumped := SafeDebugDump(map[string]any{"user": "ada", "password": "secret", "api_key": "k-1"})
	if strings.Contains(dumped, "secret") || strings.Contains(dumped, "k-1") || !strings.Contains(dumped, "ada") {
		t.Errorf("SafeDebugDump leaked secret or dropped user: %s", dumped)
	}

	rendered, err := RenderErrorResponse(cakehttp.NewNotFoundError("Missing item"), req, true)
	if err != nil || rendered.StatusCode() != http.StatusNotFound || !strings.Contains(string(rendered.Body()), "Missing item") {
		t.Fatalf("RenderErrorResponse = %d, %v", rendered.StatusCode(), err)
	}
}
