package testsuite

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// StubResponse describes a canned HTTP response for MockClient, porting
// CakePHP's HttpClientTrait::newClientResponse helper.
type StubResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}

// NewStubResponse builds a StubResponse with status code (defaulting to 200),
// optional headers, and body string.
func NewStubResponse(code int, headers map[string]string, body string) *StubResponse {
	if code == 0 {
		code = http.StatusOK
	}
	h := http.Header{}
	for k, v := range headers {
		h.Add(k, v)
	}
	return &StubResponse{
		StatusCode: code,
		Headers:    h,
		Body:       []byte(body),
	}
}

// NewClientResponse constructs an *http.Response directly with status code,
// headers, and body.
func NewClientResponse(code int, headers map[string]string, body string) *http.Response {
	return NewStubResponse(code, headers, body).ToHTTPResponse(nil)
}

// ToHTTPResponse materializes a fresh *http.Response for req so a stub can be
// returned safely across multiple calls.
func (s *StubResponse) ToHTTPResponse(req *http.Request) *http.Response {
	code := s.StatusCode
	if code == 0 {
		code = http.StatusOK
	}
	h := http.Header{}
	for k, vals := range s.Headers {
		h[k] = append([]string(nil), vals...)
	}
	return &http.Response{
		StatusCode:    code,
		Status:        fmt.Sprintf("%d %s", code, http.StatusText(code)),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(s.Body)),
		ContentLength: int64(len(s.Body)),
		Request:       req,
	}
}

// MockOption customizes how MockClient matches an outgoing *http.Request.
type MockOption func(*mockStub)

type mockStub struct {
	method  string
	url     string
	resp    *StubResponse
	matcher func(*http.Request) bool
	used    bool
	once    bool
}

// WithRequestMatcher adds a custom predicate that must return true for the
// stub to match an outgoing *http.Request.
func WithRequestMatcher(fn func(*http.Request) bool) MockOption {
	return func(s *mockStub) { s.matcher = fn }
}

// WithHeaderMatch restricts a stub to requests whose header name equals value.
func WithHeaderMatch(name, value string) MockOption {
	return func(s *mockStub) {
		prev := s.matcher
		s.matcher = func(r *http.Request) bool {
			if prev != nil && !prev(r) {
				return false
			}
			return r.Header.Get(name) == value
		}
	}
}

// Once marks a stub as consumed after its first match so sequential responses
// can be registered for the same method and URL.
func Once() MockOption {
	return func(s *mockStub) { s.once = true }
}

// MockClient is an in-process http.RoundTripper and *http.Client test stub,
// porting CakePHP's HttpClientTrait.
type MockClient struct {
	mu       sync.Mutex
	stubs    []*mockStub
	requests []*http.Request
}

// NewMockClient creates a MockClient and, when t is non-nil, clears stubs and
// recorded requests in t.Cleanup.
func NewMockClient(t testing.TB) *MockClient {
	mc := &MockClient{}
	if t != nil {
		t.Cleanup(mc.Clear)
	}
	return mc
}

// Client returns an *http.Client backed by this MockClient as its Transport.
func (m *MockClient) Client() *http.Client {
	return &http.Client{Transport: m}
}

// Mock registers a stub response for HTTP method and url (supporting trailing
// "*" prefix wildcards).
func (m *MockClient) Mock(method, url string, resp *StubResponse, opts ...MockOption) *MockClient {
	stub := &mockStub{
		method: strings.ToUpper(method),
		url:    url,
		resp:   resp,
	}
	for _, opt := range opts {
		opt(stub)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stubs = append(m.stubs, stub)
	return m
}

// MockGet registers a stub response for GET requests to url.
func (m *MockClient) MockGet(url string, resp *StubResponse, opts ...MockOption) *MockClient {
	return m.Mock(http.MethodGet, url, resp, opts...)
}

// MockPost registers a stub response for POST requests to url.
func (m *MockClient) MockPost(url string, resp *StubResponse, opts ...MockOption) *MockClient {
	return m.Mock(http.MethodPost, url, resp, opts...)
}

// MockPut registers a stub response for PUT requests to url.
func (m *MockClient) MockPut(url string, resp *StubResponse, opts ...MockOption) *MockClient {
	return m.Mock(http.MethodPut, url, resp, opts...)
}

// MockPatch registers a stub response for PATCH requests to url.
func (m *MockClient) MockPatch(url string, resp *StubResponse, opts ...MockOption) *MockClient {
	return m.Mock(http.MethodPatch, url, resp, opts...)
}

// MockDelete registers a stub response for DELETE requests to url.
func (m *MockClient) MockDelete(url string, resp *StubResponse, opts ...MockOption) *MockClient {
	return m.Mock(http.MethodDelete, url, resp, opts...)
}

// Clear removes all registered stubs and recorded requests.
func (m *MockClient) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stubs = nil
	m.requests = nil
}

// Requests returns a copy of all *http.Request values observed by RoundTrip.
func (m *MockClient) Requests() []*http.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*http.Request, len(m.requests))
	copy(out, m.requests)
	return out
}

// RoundTrip implements http.RoundTripper, matching req against registered stubs.
func (m *MockClient) RoundTrip(req *http.Request) (*http.Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, req)

	method := strings.ToUpper(req.Method)
	reqURL := req.URL.String()

	for _, stub := range m.stubs {
		if stub.once && stub.used {
			continue
		}
		if stub.method != "" && stub.method != method {
			continue
		}
		if !mockURLMatches(stub.url, reqURL) {
			continue
		}
		if stub.matcher != nil && !stub.matcher(req) {
			continue
		}
		stub.used = true
		return stub.resp.ToHTTPResponse(req), nil
	}
	return nil, fmt.Errorf("%w: %s %s", ErrNoMockResponse, method, reqURL)
}

func mockURLMatches(pattern, target string) bool {
	if pattern == "*" || pattern == target {
		return true
	}
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(target, prefix)
	}
	return false
}
