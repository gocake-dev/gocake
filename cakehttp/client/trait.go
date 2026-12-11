package client

import (
	"fmt"
	"testing"
)

// NewClientResponse constructs a Response with the given HTTP status code,
// header lines, and body string, porting HttpClientTrait::newClientResponse().
func NewClientResponse(code int, headers []string, body string) *Response {
	if code == 0 {
		code = 200
	}
	all := make([]string, 0, len(headers)+1)
	all = append(all, fmt.Sprintf("HTTP/1.1 %d", code))
	all = append(all, headers...)
	return MustResponse(all, body)
}

// MockClientGet registers a mock response for a GET request, porting
// HttpClientTrait::mockClientGet().
func MockClientGet(rawURL string, resp *Response, opts ...MockOptions) {
	AddMockResponse(MethodGet, rawURL, resp, opts...)
}

// MockClientPost registers a mock response for a POST request, porting
// HttpClientTrait::mockClientPost().
func MockClientPost(rawURL string, resp *Response, opts ...MockOptions) {
	AddMockResponse(MethodPost, rawURL, resp, opts...)
}

// MockClientPut registers a mock response for a PUT request, porting
// HttpClientTrait::mockClientPut().
func MockClientPut(rawURL string, resp *Response, opts ...MockOptions) {
	AddMockResponse(MethodPut, rawURL, resp, opts...)
}

// MockClientPatch registers a mock response for a PATCH request, porting
// HttpClientTrait::mockClientPatch().
func MockClientPatch(rawURL string, resp *Response, opts ...MockOptions) {
	AddMockResponse(MethodPatch, rawURL, resp, opts...)
}

// MockClientDelete registers a mock response for a DELETE request, porting
// HttpClientTrait::mockClientDelete().
func MockClientDelete(rawURL string, resp *Response, opts ...MockOptions) {
	AddMockResponse(MethodDelete, rawURL, resp, opts...)
}

// CleanupMockResponses clears all process-wide mock responses, porting
// HttpClientTrait::cleanupMockResponses().
func CleanupMockResponses() {
	ClearMockResponses()
}

// RegisterMockCleanup ensures CleanupMockResponses runs when t completes.
func RegisterMockCleanup(t testing.TB) {
	t.Helper()
	t.Cleanup(CleanupMockResponses)
}
