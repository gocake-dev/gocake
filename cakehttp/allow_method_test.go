package cakehttp_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Ports: Http/ServerRequestTest::testAllowMethod, Http/ServerRequestTest::testAllowMethodException
// An action that accepts only some methods refuses the others with a 405
// that tells the client, in the Allow header, what it may use instead.
func TestAllowMethod(t *testing.T) {
	put := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPut, "/posts/edit/1", nil))
	if err := put.AllowMethod("put"); err != nil {
		t.Errorf("put: %v", err)
	}
	del := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodDelete, "/posts/edit/1", nil))
	if err := del.AllowMethod("post", "delete"); err != nil {
		t.Errorf("delete: %v", err)
	}

	err := put.AllowMethod("POST", "DELETE")
	var httpErr *cakehttp.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("err = %v", err)
	}
	if got := httpErr.Headers.Values("Allow"); len(got) != 1 || got[0] != "POST, DELETE" {
		t.Errorf("Allow = %v", got)
	}
	if err := put.AllowMethod("post"); cakehttp.ErrorStatus(err) != http.StatusMethodNotAllowed {
		t.Errorf("single method: %v", err)
	}
}
