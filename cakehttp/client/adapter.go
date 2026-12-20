package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Adapter sends a prepared Request and returns one or more Response objects
// (typically one, or multiple when an adapter records intermediate redirects).
type Adapter interface {
	Send(ctx context.Context, req *Request, options map[string]any) ([]*Response, error)
}

// AdapterFunc adapts a function to the Adapter interface.
type AdapterFunc func(ctx context.Context, req *Request, options map[string]any) ([]*Response, error)

// Send invokes f(ctx, req, options).
func (f AdapterFunc) Send(ctx context.Context, req *Request, options map[string]any) ([]*Response, error) {
	return f(ctx, req, options)
}

// TransportConfig captures the resolved transport, TLS, proxy, timeout, and
// request settings produced by HTTPAdapter.BuildTransportConfig.
type TransportConfig struct {
	URL                string
	Method             string
	ProtocolVersion    string
	Headers            []string
	HeaderString       string
	Body               string
	Timeout            time.Duration
	MaxRedirects       int
	IgnoreErrors       bool
	ProxyURL           string
	ProxyUser          string
	ProxyPass          string
	SSLVerifyPeer      bool
	SSLVerifyPeerName  bool
	SSLVerifyHost      bool
	SSLVerifyDepth     int
	SSLAllowSelfSigned bool
	SSLCAFile          string
	SSLPeerName        string
	SSLLocalCert       string
	SSLLocalPK         string
	SSLPassphrase      string
	ForceHTTP2         bool
	TLSConfig          *tls.Config
}

// HTTPAdapter sends requests using Go's stdlib net/http.Client, porting
// CakePHP's Curl and Stream adapter behavior (TLS options, proxies, timeouts,
// protocol versions, and no automatic redirect following).
type HTTPAdapter struct {
	// Transport optionally overrides the per-request net/http.Transport
	// (for example, to inject httptest.NewTLSServer().Client().Transport).
	Transport http.RoundTripper
	// DefaultCAFile optionally supplies a default CA bundle path when
	// options["ssl_cafile"] is not set.
	DefaultCAFile string
	// EgressPolicy optionally restricts outbound dials to prevent SSRF.
	// Can also be set per-client or per-request via options["egress_policy"].
	EgressPolicy *EgressPolicy
}

// NewHTTPAdapter creates a default net/http-backed Adapter.
func NewHTTPAdapter() *HTTPAdapter {
	return &HTTPAdapter{}
}

// BuildTransportConfig translates a Request and CakePHP client options into an
// inspectable TransportConfig and *tls.Config.
func (a *HTTPAdapter) BuildTransportConfig(req *Request, options map[string]any) (*TransportConfig, error) {
	ordered := req.OrderedHeaders()
	headerLines := make([]string, 0, len(ordered))
	for _, entry := range ordered {
		headerLines = append(headerLines, entry.Name+": "+strings.Join(entry.Values, ", "))
	}

	proto := req.ProtocolVersion()
	if proto == "" {
		proto = "1.1"
	}

	cfg := &TransportConfig{
		URL:               req.URIString(),
		Method:            req.Method(),
		ProtocolVersion:   proto,
		Headers:           headerLines,
		HeaderString:      strings.Join(headerLines, "\r\n"),
		Body:              req.StringBody(),
		MaxRedirects:      0,
		IgnoreErrors:      true,
		SSLVerifyPeer:     true,
		SSLVerifyPeerName: true,
		SSLVerifyHost:     true,
		SSLVerifyDepth:    5,
		SSLCAFile:         a.DefaultCAFile,
		ForceHTTP2:        proto == "2" || proto == "2.0",
	}

	if options != nil {
		if rawTimeout, ok := options["timeout"]; ok && rawTimeout != nil {
			cfg.Timeout = parseTimeoutOption(rawTimeout)
		}
		if v, ok := boolOpt(options, "ssl_verify_peer"); ok {
			cfg.SSLVerifyPeer = v
		}
		if v, ok := boolOpt(options, "ssl_verify_peer_name"); ok {
			cfg.SSLVerifyPeerName = v
		}
		if v, ok := boolOpt(options, "ssl_verify_host"); ok {
			cfg.SSLVerifyHost = v
		}
		if v, ok := boolOpt(options, "ssl_allow_self_signed"); ok {
			cfg.SSLAllowSelfSigned = v
		}
		if v, ok := intOpt(options, "ssl_verify_depth"); ok {
			cfg.SSLVerifyDepth = v
		}
		if v, ok := strOpt(options, "ssl_cafile"); ok && v != "" {
			cfg.SSLCAFile = v
		}
		if v, ok := strOpt(options, "ssl_local_cert"); ok && v != "" {
			cfg.SSLLocalCert = v
		}
		if v, ok := strOpt(options, "ssl_local_pk"); ok && v != "" {
			cfg.SSLLocalPK = v
		}
		if v, ok := strOpt(options, "ssl_passphrase"); ok && v != "" {
			cfg.SSLPassphrase = v
		}
		if rawProxy, ok := options["proxy"]; ok {
			if pm, ok := rawProxy.(map[string]any); ok {
				if p, ok := strOpt(pm, "proxy"); ok {
					cfg.ProxyURL = p
				}
				if u, ok := strOpt(pm, "username"); ok {
					cfg.ProxyUser = u
				}
				if p, ok := strOpt(pm, "password"); ok {
					cfg.ProxyPass = p
				}
			}
		}
	}

	if u := req.URI(); u != nil && strings.EqualFold(u.Scheme, "https") && cfg.SSLVerifyHost {
		cfg.SSLPeerName = u.Hostname()
	}

	tlsCfg, err := buildTLSConfig(cfg)
	if err != nil {
		return nil, err
	}
	cfg.TLSConfig = tlsCfg
	return cfg, nil
}

func buildTLSConfig(cfg *TransportConfig) (*tls.Config, error) {
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	if cfg.SSLPeerName != "" {
		tlsCfg.ServerName = cfg.SSLPeerName
	}

	var roots *x509.CertPool
	if cfg.SSLCAFile != "" {
		if pemData, err := os.ReadFile(cfg.SSLCAFile); err == nil {
			pool := x509.NewCertPool()
			if pool.AppendCertsFromPEM(pemData) {
				roots = pool
				tlsCfg.RootCAs = pool
			}
		}
	}

	if cfg.SSLLocalCert != "" {
		keyFile := cfg.SSLLocalPK
		if keyFile == "" {
			keyFile = cfg.SSLLocalCert
		}
		if cert, err := tls.LoadX509KeyPair(cfg.SSLLocalCert, keyFile); err == nil {
			tlsCfg.Certificates = []tls.Certificate{cert}
		}
	}

	if !cfg.SSLVerifyPeer || cfg.SSLAllowSelfSigned {
		// Caller explicitly disabled TLS peer verification.
		tlsCfg.InsecureSkipVerify = true //nolint:gosec // caller explicitly disabled TLS peer verification
	} else if !cfg.SSLVerifyPeerName || !cfg.SSLVerifyHost {
		// Verify certificate chain without verifying peer hostname.
		tlsCfg.InsecureSkipVerify = true //nolint:gosec // VerifyConnection validates certificate chain without peer hostname
		tlsCfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no peer certificates")
			}
			opts := x509.VerifyOptions{
				Roots:         roots,
				Intermediates: x509.NewCertPool(),
			}
			for _, cert := range cs.PeerCertificates[1:] {
				opts.Intermediates.AddCert(cert)
			}
			_, err := cs.PeerCertificates[0].Verify(opts)
			return err
		}
	}

	return tlsCfg, nil
}

// Send executes req via net/http and converts the response into a client Response.
func (a *HTTPAdapter) Send(ctx context.Context, req *Request, options map[string]any) ([]*Response, error) {
	cfg, err := a.BuildTransportConfig(req, options)
	if err != nil {
		return nil, &RequestError{Message: err.Error(), Request: req, Err: err}
	}

	sendCtx := ctx
	var cancel context.CancelFunc
	if cfg.Timeout > 0 {
		sendCtx, cancel = context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()
	}

	var bodyReader io.Reader
	if cfg.Body != "" {
		bodyReader = bytes.NewReader([]byte(cfg.Body))
	}
	httpReq, err := http.NewRequestWithContext(sendCtx, req.Method(), req.URIString(), bodyReader)
	if err != nil {
		return nil, &RequestError{Message: err.Error(), Request: req, Err: err}
	}
	for _, entry := range req.OrderedHeaders() {
		httpReq.Header[entry.Name] = slices.Clone(entry.Values)
	}
	if cfg.ProtocolVersion == "1.0" {
		httpReq.Proto = "HTTP/1.0"
		httpReq.ProtoMajor = 1
		httpReq.ProtoMinor = 0
	}

	policy := resolveEgressPolicy(options, a.EgressPolicy)
	if policy != nil {
		if err := policy.ValidateURL(req.URIString()); err != nil {
			return nil, classifyTransportError(req, err)
		}
	}

	transport := a.Transport
	var ownedTransport *http.Transport
	if transport == nil {
		ownedTransport = &http.Transport{
			TLSClientConfig:   cfg.TLSConfig,
			ForceAttemptHTTP2: cfg.ForceHTTP2,
			// Preserve Content-Encoding: gzip when caller explicitly sets Accept-Encoding,
			// matching CakePHP's manual response gzip handling.
			DisableCompression: false,
		}
		if policy != nil {
			ownedTransport.DialContext = NewSafeDialContext(*policy)
		}
		if cfg.ProxyURL != "" {
			proxyStr := cfg.ProxyURL
			if !strings.Contains(proxyStr, "://") {
				proxyStr = "http://" + proxyStr
			}
			pu, parseErr := url.Parse(proxyStr)
			if parseErr != nil {
				return nil, &RequestError{Message: parseErr.Error(), Request: req, Err: parseErr}
			}
			if cfg.ProxyUser != "" {
				pu.User = url.UserPassword(cfg.ProxyUser, cfg.ProxyPass)
			}
			ownedTransport.Proxy = http.ProxyURL(pu)
		}
		transport = ownedTransport
		defer ownedTransport.CloseIdleConnections()
	} else if policy != nil {
		if base, ok := transport.(*http.Transport); ok {
			cloned := base.Clone()
			cloned.DialContext = NewSafeDialContext(*policy)
			transport = cloned
			defer cloned.CloseIdleConnections()
		}
	}

	httpClient := &http.Client{
		Transport: transport,
		Timeout:   cfg.Timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, classifyTransportError(req, err)
	}
	defer func() { _ = httpResp.Body.Close() }()

	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return nil, classifyTransportError(req, err)
	}

	clientResp, err := NewResponseFromHTTP(httpResp, respBody)
	if err != nil {
		return nil, &RequestError{Message: err.Error(), Request: req, Err: err}
	}
	return []*Response{clientResp}, nil
}

func classifyTransportError(req *Request, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &NetworkError{
			Message: "Connection timed out " + req.URIString(),
			Request: req,
			Err:     err,
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &NetworkError{
			Message: "Connection timed out " + req.URIString(),
			Request: req,
			Err:     err,
		}
	}
	return &NetworkError{
		Message: err.Error(),
		Request: req,
		Err:     err,
	}
}

// ParseRawResponses splits raw HTTP response headers (potentially containing
// multiple HTTP/x.y status blocks from redirects) and a final body into a slice
// of Response values, porting Cake\Http\Client\Adapter\Stream::createResponses.
func ParseRawResponses(headers []string, content string) ([]*Response, error) {
	var indexes []int
	for i, h := range headers {
		if len(h) >= 5 && strings.EqualFold(h[:5], "HTTP/") {
			indexes = append(indexes, i)
		}
	}
	if len(indexes) == 0 {
		resp, err := NewResponse(headers, content)
		if err != nil {
			return nil, err
		}
		return []*Response{resp}, nil
	}

	responses := make([]*Response, 0, len(indexes))
	last := len(indexes) - 1
	for i, start := range indexes {
		end := len(headers)
		if i < last {
			end = indexes[i+1]
		}
		body := ""
		if i == last {
			body = content
		}
		resp, err := NewResponse(headers[start:end], body)
		if err != nil {
			return nil, err
		}
		responses = append(responses, resp)
	}
	return responses, nil
}

func parseTimeoutOption(v any) time.Duration {
	switch t := v.(type) {
	case time.Duration:
		return t
	case int:
		return time.Duration(t) * time.Second
	case int64:
		return time.Duration(t) * time.Second
	case float64:
		return time.Duration(t * float64(time.Second))
	default:
		return 0
	}
}

func boolOpt(m map[string]any, key string) (bool, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func intOpt(m map[string]any, key string) (int, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	n, ok := v.(int)
	return n, ok
}

func strOpt(m map[string]any, key string) (string, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// MockMatchFunc optionally filters whether a mocked response matches a request.
type MockMatchFunc func(req *Request, options map[string]any) bool

// MockOptions configures mock matching in AddMockResponse.
type MockOptions struct {
	Match MockMatchFunc
}

type mockEntry struct {
	request  *Request
	response *Response
	match    MockMatchFunc
}

// MockAdapter serves pre-registered stubbed responses, porting
// Cake\Http\Client\Adapter\Mock. It is safe for concurrent use.
type MockAdapter struct {
	mu        sync.Mutex
	responses []mockEntry
}

// NewMockAdapter creates an empty MockAdapter.
func NewMockAdapter() *MockAdapter {
	return &MockAdapter{}
}

// AddResponse registers a mocked response for request and optional match func.
func (m *MockAdapter) AddResponse(req *Request, resp *Response, match MockMatchFunc) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.responses = append(m.responses, mockEntry{
		request:  req,
		response: resp,
		match:    match,
	})
}

// Send returns the first matching stubbed response (rotating it to the back of
// the list so multiple mocks for the same URL cycle), or MissingResponseError.
func (m *MockAdapter) Send(_ context.Context, req *Request, options map[string]any) ([]*Response, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	method := req.Method()
	reqURI := req.URIString()
	found := -1

	for i, entry := range m.responses {
		if entry.request.Method() != method {
			continue
		}
		if !mockURLMatches(reqURI, entry.request.URIString()) {
			continue
		}
		if entry.match != nil && !entry.match(req, options) {
			continue
		}
		found = i
		break
	}

	if found >= 0 {
		matched := m.responses[found]
		m.responses = append(m.responses[:found], m.responses[found+1:]...)
		m.responses = append(m.responses, matched)
		return []*Response{matched.response}, nil
	}

	return nil, &MissingResponseError{
		Method: method,
		URL:    reqURI,
	}
}

func mockURLMatches(requestURI, mockURI string) bool {
	if requestURI == mockURI {
		return true
	}
	if prefix, ok := strings.CutSuffix(mockURI, "/*"); ok {
		return strings.HasPrefix(requestURI, prefix)
	}
	if prefix, ok := strings.CutSuffix(mockURI, "/%2A"); ok {
		return strings.HasPrefix(requestURI, prefix)
	}
	return false
}
