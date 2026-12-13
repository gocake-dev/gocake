package cakehttp_test

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// proxyRequest is `new ServerRequest(['environment' => ...])` for the
// proxy tests: headers, and REMOTE_ADDR as the connection's address.
func proxyRequest(remoteAddr string, headers map[string]string) *cakehttp.ServerRequest {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remoteAddr
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	return cakehttp.NewServerRequest(r)
}

// The client's address decides rate limits and logs; a proxy's headers may
// name it only when the proxy is trusted, else any client could claim any
// address. Forwarded addresses are validated with net/netip (deviation from
// CakePHP, which returns arbitrary non-IP strings such as "real.ip").
//
// Ports: Http/ServerRequestTest::testClientIp
func TestClientIP(t *testing.T) {
	headers := map[string]string{
		"X-Forwarded-For": "192.168.1.5, 10.0.1.1, 203.0.113.10, 198.51.100.20",
		"X-Real-IP":       "192.168.1.1",
		"Client-IP":       "192.168.1.2",
	}
	req := proxyRequest("192.168.1.3:4711", headers).WithTrustProxy(true)
	if got := req.ClientIP(); got != "198.51.100.20" {
		t.Errorf("X-Forwarded-For: %q", got)
	}
	delete(headers, "X-Forwarded-For")
	req = proxyRequest("192.168.1.3:4711", headers).WithTrustProxy(true)
	if got := req.ClientIP(); got != "192.168.1.1" {
		t.Errorf("X-Real-IP: %q", got)
	}
	delete(headers, "X-Real-IP")
	req = proxyRequest("192.168.1.3:4711", headers).WithTrustProxy(true)
	if got := req.ClientIP(); got != "192.168.1.2" {
		t.Errorf("Client-IP: %q", got)
	}
	if got := req.WithTrustProxy(false).ClientIP(); got != "192.168.1.3" {
		t.Errorf("untrusted: %q", got)
	}
	if got := proxyRequest("192.168.1.3:4711", nil).ClientIP(); got != "192.168.1.3" {
		t.Errorf("no headers: %q", got)
	}
}

// Behind a chain of proxies, the client is the right-most address that is
// not one of the operator's proxies; anything left of it may be forged.
//
// Ports: Http/ServerRequestTest::testClientIpWithTrustedProxies, Http/ServerRequestTest::testClientIpWithTrustedProxiesUntrustedRemoteAddr
func TestClientIPWithTrustedProxies(t *testing.T) {
	proxies := []string{"192.168.1.0", "192.168.1.1", "192.168.1.2", "192.168.1.3", "192.168.1.4"}
	headers := map[string]string{
		"X-Forwarded-For": "203.0.113.1, 192.168.1.0, 192.168.1.2, 192.168.1.3",
		"X-Real-IP":       "192.168.1.1",
		"Client-IP":       "192.168.1.2",
	}
	req := proxyRequest("192.168.1.2:80", headers).WithTrustedProxies(proxies)
	if !req.TrustProxy() {
		t.Fatal("a request from a trusted proxy should trust the proxy headers")
	}
	if got := req.ClientIP(); got != "203.0.113.1" {
		t.Errorf("got %q", got)
	}
	headers["X-Forwarded-For"] = "198.51.100.9, 203.0.113.2, 192.168.1.0, 192.168.1.2, 192.168.1.3"
	req = proxyRequest("192.168.1.2:80", headers).WithTrustedProxies(proxies)
	if got := req.ClientIP(); got != "203.0.113.2" {
		t.Errorf("trusted proxies are skipped: got %q", got)
	}
	delete(headers, "X-Forwarded-For")
	req = proxyRequest("192.168.1.2:80", headers).WithTrustedProxies(proxies)
	if got := req.ClientIP(); got != "192.168.1.1" {
		t.Errorf("uses X-Real-IP: got %q", got)
	}
	if got := req.WithTrustProxy(false).ClientIP(); got != "192.168.1.2" {
		t.Errorf("uses the remote address when the proxy is not trusted: got %q", got)
	}

	untrusted := map[string]string{
		"X-Forwarded-For": "8.8.8.8, 192.168.1.0, 192.168.1.1",
		"X-Real-IP":       "192.168.1.1",
		"Client-IP":       "192.168.1.2",
	}
	two := []string{"192.168.1.0", "192.168.1.1"}
	if got := proxyRequest("192.168.1.10:80", untrusted).WithTrustedProxies(two).ClientIP(); got != "192.168.1.10" {
		t.Errorf("remote address not a trusted proxy: got %q", got)
	}
	if got := proxyRequest("192.168.1.1:80", untrusted).WithTrustedProxies(two).ClientIP(); got != "8.8.8.8" {
		t.Errorf("remote address is a trusted proxy: got %q", got)
	}
	// Not in PHP, which fails here: every forwarded address is trusted, so
	// the left-most, where the chain began, is the client.
	untrusted["X-Forwarded-For"] = "192.168.1.0, 192.168.1.1"
	if got := proxyRequest("192.168.1.1:80", untrusted).WithTrustedProxies(two).ClientIP(); got != "192.168.1.0" {
		t.Errorf("all trusted: got %q", got)
	}
}

func TestClientIPCIDRAndNetIPValidation(t *testing.T) {
	t.Run("CIDR ranges match IPv4, IPv6, and IPv4-mapped IPv6", func(t *testing.T) {
		cidrs := []string{"10.0.0.0/8", "192.168.1.0/24", "2001:db8::/32", "not-a-cidr"}
		headers := map[string]string{
			"X-Forwarded-For": "203.0.113.55, 192.168.1.42, 10.20.30.40",
		}
		req := proxyRequest("10.1.2.3:443", headers).WithTrustedProxies(cidrs)
		if !req.TrustProxy() {
			t.Fatal("expected 10.1.2.3 to match 10.0.0.0/8")
		}
		if got := req.ClientIP(); got != "203.0.113.55" {
			t.Errorf("IPv4 CIDR: got %q, want 203.0.113.55", got)
		}

		// IPv6 canonicalization and CIDR matching.
		v6Headers := map[string]string{
			"X-Forwarded-For": "2001:0db9::0001, 2001:db8:abcd::1",
		}
		v6Req := proxyRequest("[2001:db8::1]:443", v6Headers).WithTrustedProxies(cidrs)
		if !v6Req.TrustProxy() {
			t.Fatal("expected 2001:db8::1 to match 2001:db8::/32")
		}
		if got := v6Req.ClientIP(); got != "2001:db9::1" {
			t.Errorf("IPv6 CIDR: got %q, want 2001:db9::1", got)
		}

		// IPv4-mapped IPv6 remote address matches IPv4 CIDR.
		mappedReq := proxyRequest("[::ffff:10.9.8.7]:443", headers).WithTrustedProxies(cidrs)
		if !mappedReq.TrustProxy() {
			t.Fatal("expected ::ffff:10.9.8.7 to match 10.0.0.0/8")
		}
		if got := mappedReq.ClientIP(); got != "203.0.113.55" {
			t.Errorf("IPv4-mapped IPv6: got %q, want 203.0.113.55", got)
		}
	})

	t.Run("non-IP forwarded addresses are rejected", func(t *testing.T) {
		// Invalid right-most XFF without fallback headers returns remoteAddr.
		req := proxyRequest("10.0.0.1:80", map[string]string{
			"X-Forwarded-For": "192.168.1.5, proxy.com, real.ip",
		}).WithTrustProxy(true)
		if got := req.ClientIP(); got != "10.0.0.1" {
			t.Errorf("invalid XFF: got %q, want 10.0.0.1", got)
		}

		// Invalid entry before trusted proxy stops scanning so spoofed left IP is not trusted.
		req = proxyRequest("10.0.0.1:80", map[string]string{
			"X-Forwarded-For": "198.51.100.9, not-an-ip, 10.0.0.2",
		}).WithTrustedProxies([]string{"10.0.0.0/8"})
		if got := req.ClientIP(); got != "10.0.0.1" {
			t.Errorf("invalid hop before trusted proxy: got %q, want 10.0.0.1", got)
		}

		// Invalid X-Real-IP and Client-IP fall back to remoteAddr.
		req = proxyRequest("10.0.0.1:80", map[string]string{
			"X-Real-IP": "spoofed.host",
			"Client-IP": "not_an_ip",
		}).WithTrustedProxies([]string{"10.0.0.0/8"})
		if got := req.ClientIP(); got != "10.0.0.1" {
			t.Errorf("invalid X-Real-IP/Client-IP: got %q, want 10.0.0.1", got)
		}
	})

	t.Run("X-Real-IP and Client-IP honoured only from a trusted proxy", func(t *testing.T) {
		headers := map[string]string{
			"X-Real-IP": "203.0.113.11",
			"Client-IP": "203.0.113.22",
		}
		// Direct untrusted request ignores both headers.
		if got := proxyRequest("198.51.100.5:9000", headers).ClientIP(); got != "198.51.100.5" {
			t.Errorf("untrusted direct: got %q, want 198.51.100.5", got)
		}
		// Untrusted remoteAddr with WithTrustedProxies ignores both headers even if WithTrustProxy(true) was called earlier.
		req := proxyRequest("198.51.100.5:9000", headers).WithTrustProxy(true).WithTrustedProxies([]string{"10.0.0.0/8"})
		if req.TrustProxy() {
			t.Error("WithTrustedProxies should clear TrustProxy when remoteAddr is outside trusted proxies")
		}
		if got := req.ClientIP(); got != "198.51.100.5" {
			t.Errorf("untrusted remote with trusted list: got %q, want 198.51.100.5", got)
		}
		// Trusted proxy honours X-Real-IP, and falls back to Client-IP when X-Real-IP is absent.
		trusted := proxyRequest("10.0.0.5:9000", headers).WithTrustedProxies([]string{"10.0.0.0/8"})
		if got := trusted.ClientIP(); got != "203.0.113.11" {
			t.Errorf("trusted X-Real-IP: got %q, want 203.0.113.11", got)
		}
		delete(headers, "X-Real-IP")
		trusted = proxyRequest("10.0.0.5:9000", headers).WithTrustedProxies([]string{"10.0.0.0/8"})
		if got := trusted.ClientIP(); got != "203.0.113.22" {
			t.Errorf("trusted Client-IP: got %q, want 203.0.113.22", got)
		}
	})
}

// Links and redirects use the host the client asked for, which a trusted
// proxy forwards in X-Forwarded-Host.
//
// Ports: Http/ServerRequestTest::testHost
func TestHost(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
	r.Header.Set("X-Forwarded-Host", "cakephp.org")
	req := cakehttp.NewServerRequest(r)
	if got := req.Host(); got != "localhost" {
		t.Errorf("got %q", got)
	}
	if got := req.WithTrustProxy(true).Host(); got != "cakephp.org" {
		t.Errorf("trusted: got %q", got)
	}
}

// Ports: Http/ServerRequestTest::testPort
func TestPort(t *testing.T) {
	local := func(port int) context.Context {
		return context.WithValue(context.Background(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	}
	r := httptest.NewRequestWithContext(local(80), http.MethodGet, "/", nil)
	if got := cakehttp.NewServerRequest(r).Port(); got != "80" {
		t.Errorf("got %q", got)
	}
	r = httptest.NewRequestWithContext(local(443), http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-Port", "80")
	req := cakehttp.NewServerRequest(r)
	if got := req.Port(); got != "443" {
		t.Errorf("untrusted: got %q", got)
	}
	if got := req.WithTrustProxy(true).Port(); got != "80" {
		t.Errorf("trusted: got %q", got)
	}
	if got := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)).Port(); got != "" {
		t.Errorf("no local address: got %q", got)
	}
}

// A proxy that terminates TLS says so in X-Forwarded-Proto; only then can
// the application know that its cookies may be Secure.
//
// Ports: Http/ServerRequestTest::testScheme
func TestScheme(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.TLS = &tls.ConnectionState{}
	if got := cakehttp.NewServerRequest(r).Scheme(); got != "https" {
		t.Errorf("TLS: got %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	req := cakehttp.NewServerRequest(r)
	if req.Scheme() != "http" || req.IsSecure() {
		t.Errorf("untrusted: got %q", req.Scheme())
	}
	if req = req.WithTrustProxy(true); req.Scheme() != "https" || !req.IsSecure() {
		t.Errorf("trusted: got %q", req.Scheme())
	}
}

type cookieApp struct{}

func (cookieApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}))
}

func (cookieApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	req.Session().Write("seen", true)
	return cakehttp.NewResponse(), nil
}

// With ServerConfig.TrustProxy, a request the proxy received over HTTPS
// gets Secure session and CSRF cookies; a plain one, or one whose header
// the server does not trust, does not. Both always state SameSite.
func TestServerCookiesSecureBehindTrustedProxy(t *testing.T) {
	cases := []struct {
		trust, forwarded, secure bool
	}{
		{trust: true, forwarded: true, secure: true},
		{trust: true, forwarded: false, secure: false},
		{trust: false, forwarded: true, secure: false},
	}
	for _, tc := range cases {
		s := cakehttp.NewServer(cookieApp{}, cakehttp.ServerConfig{TrustProxy: tc.trust}, nil)
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.forwarded {
			r.Header.Set("X-Forwarded-Proto", "https")
		}
		cookies := serve(t, s, r).Cookies()
		if len(cookies) != 2 {
			t.Fatalf("%+v: want the session and CSRF cookies, got %v", tc, cookies)
		}
		for _, c := range cookies {
			if c.Secure != tc.secure {
				t.Errorf("%+v: cookie %s Secure = %v", tc, c.Name, c.Secure)
			}
			if c.SameSite != http.SameSiteLaxMode {
				t.Errorf("%+v: cookie %s SameSite = %v", tc, c.Name, c.SameSite)
			}
		}
	}
}

func TestParseTrustedProxies(t *testing.T) {
	got, err := cakehttp.ParseTrustedProxies("")
	if err != nil || got != nil {
		t.Fatalf("empty: got (%v, %v), want (nil, nil)", got, err)
	}
	got, err = cakehttp.ParseTrustedProxies("   ")
	if err != nil || got != nil {
		t.Fatalf("whitespace: got (%v, %v), want (nil, nil)", got, err)
	}

	got, err = cakehttp.ParseTrustedProxies("10.0.0.0/8, 127.0.0.1, ::1, 192.168.1.42/24, ::ffff:172.16.0.5, 2001:db8::/32, ")
	if err != nil {
		t.Fatalf("valid list: %v", err)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("192.168.1.0/24"),
		netip.MustParsePrefix("172.16.0.5/32"),
		netip.MustParsePrefix("2001:db8::/32"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ParseTrustedProxies = %v, want %v", got, want)
	}

	for _, bad := range []string{"not-an-ip", "10.0.0.0/33", "10.0.0.1,invalid", "127.0.0.1:8080", "2001:db8::/129"} {
		if _, err := cakehttp.ParseTrustedProxies(bad); err == nil {
			t.Errorf("ParseTrustedProxies(%q) succeeded, want error", bad)
		}
	}
}

func TestIsTrustedProxy(t *testing.T) {
	prefixes, err := cakehttp.ParseTrustedProxies("10.0.0.0/8,127.0.0.1,2001:db8::/32")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		remoteAddr string
		prefixes   []netip.Prefix
		want       bool
	}{
		{"10.1.2.3:54321", prefixes, true},
		{"10.1.2.3", prefixes, true},
		{"127.0.0.1:8080", prefixes, true},
		{"[::ffff:127.0.0.1]:8080", prefixes, true},
		{"[2001:db8::42]:443", prefixes, true},
		{"2001:db8::42", prefixes, true},
		{"198.51.100.10:54321", prefixes, false},
		{"[::1]:54321", prefixes, false},
		{"", prefixes, false},
		{"not-an-ip:1234", prefixes, false},
		{"10.1.2.3:54321", nil, false},
	}
	for _, tc := range cases {
		if got := cakehttp.IsTrustedProxy(tc.remoteAddr, tc.prefixes); got != tc.want {
			t.Errorf("IsTrustedProxy(%q, %v) = %v, want %v", tc.remoteAddr, tc.prefixes, got, tc.want)
		}
	}
}

func TestServerTrustedProxiesSecurity(t *testing.T) {
	proxies, err := cakehttp.ParseTrustedProxies("10.0.0.0/8,127.0.0.1,2001:db8::/32")
	if err != nil {
		t.Fatal(err)
	}

	type observed struct {
		trustProxy bool
		isSecure   bool
		clientIP   string
		host       string
	}
	var got observed
	app := &middlewareApp{handle: func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		got = observed{
			trustProxy: req.TrustProxy(),
			isSecure:   req.IsSecure(),
			clientIP:   req.ClientIP(),
			host:       req.Host(),
		}
		req.Session().Write("seen", true)
		return cakehttp.NewResponse(), nil
	}}

	// Even if TrustProxy is true, TrustedProxies restricts trust to matching CIDRs.
	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{
		TrustProxy:     true,
		TrustedProxies: proxies,
	}, nil)

	newSpoofedReq := func(remoteAddr, xff string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "http://app.example/", nil)
		r.RemoteAddr = remoteAddr
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-For", xff)
		r.Header.Set("X-Forwarded-Host", "evil.example")
		return r
	}

	// Untrusted peer IP: spoofed X-Forwarded-* headers must be ignored and cookies stay non-Secure.
	resp := serve(t, srv, newSpoofedReq("198.51.100.77:54321", "1.2.3.4"))
	if got.trustProxy || got.isSecure || got.clientIP != "198.51.100.77" || got.host != "app.example" {
		t.Fatalf("untrusted peer observed = %+v, want trustProxy=false, isSecure=false, clientIP=198.51.100.77, host=app.example", got)
	}
	for _, c := range resp.Cookies() {
		if c.Secure {
			t.Errorf("untrusted peer got Secure cookie %s", c.Name)
		}
	}

	// Trusted IPv4 CIDR peer: forwarded headers are honored and session cookie is Secure.
	resp = serve(t, srv, newSpoofedReq("10.20.30.40:54321", "1.2.3.4"))
	if !got.trustProxy || !got.isSecure || got.clientIP != "1.2.3.4" || got.host != "evil.example" {
		t.Fatalf("trusted IPv4 peer observed = %+v", got)
	}
	if len(resp.Cookies()) == 0 || !resp.Cookies()[0].Secure {
		t.Fatalf("trusted IPv4 peer expected Secure session cookie, got %v", resp.Cookies())
	}

	// Trusted multi-hop X-Forwarded-For skips trusted proxy hops and picks the client IP.
	_ = serve(t, srv, newSpoofedReq("127.0.0.1:41000", "203.0.113.9, 10.9.8.7"))
	if got.clientIP != "203.0.113.9" {
		t.Fatalf("multi-hop clientIP = %q, want 203.0.113.9", got.clientIP)
	}

	// Trusted IPv6 CIDR peer is also honored.
	_ = serve(t, srv, newSpoofedReq("[2001:db8::99]:443", "203.0.113.55"))
	if !got.trustProxy || !got.isSecure || got.clientIP != "203.0.113.55" {
		t.Fatalf("trusted IPv6 peer observed = %+v", got)
	}

	// Backwards compatibility: empty TrustedProxies falls back to TrustProxy.
	legacySrv := cakehttp.NewServer(app, cakehttp.ServerConfig{TrustProxy: true}, nil)
	_ = serve(t, legacySrv, newSpoofedReq("198.51.100.77:54321", "1.2.3.4"))
	if !got.trustProxy || !got.isSecure || got.clientIP != "1.2.3.4" {
		t.Fatalf("legacy TrustProxy=true observed = %+v", got)
	}
}

func TestProxyHeaderHardening(t *testing.T) {
	t.Run("malformed X-Forwarded-For does not fall through to X-Real-IP or Client-IP", func(t *testing.T) {
		headers := map[string]string{
			"X-Forwarded-For": "203.0.113.5, not-an-ip, 10.0.0.2",
			"X-Real-IP":       "198.51.100.99",
			"Client-IP":       "198.51.100.88",
		}
		req := proxyRequest("10.0.0.1:8080", headers).WithTrustedProxies([]string{"10.0.0.0/8"})
		if got := req.ClientIP(); got != "10.0.0.1" {
			t.Fatalf("ClientIP with trustedPrefixes + malformed XFF = %q, want 10.0.0.1", got)
		}

		reqNoPrefix := proxyRequest("10.0.0.1:8080", map[string]string{
			"X-Forwarded-For": "198.51.100.1, spoofed.host",
			"X-Real-IP":       "198.51.100.99",
			"Client-IP":       "198.51.100.88",
		}).WithTrustProxy(true)
		if got := reqNoPrefix.ClientIP(); got != "10.0.0.1" {
			t.Fatalf("ClientIP without trustedPrefixes + malformed XFF = %q, want 10.0.0.1", got)
		}
	})

	t.Run("multi-hop and invalid X-Forwarded-Proto", func(t *testing.T) {
		for _, tc := range []struct {
			header   string
			tls      bool
			want     string
			isSecure bool
		}{
			{header: "https, http", want: "https", isSecure: true},
			{header: "HTTP, https", want: "http", isSecure: false},
			{header: "  HTTPS  ", want: "https", isSecure: true},
			{header: "javascript", want: "http", isSecure: false},
			{header: "javascript", tls: true, want: "https", isSecure: true},
			{header: ", https", want: "http", isSecure: false},
			{header: "ftp, https", tls: true, want: "https", isSecure: true},
		} {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.tls {
				r.TLS = &tls.ConnectionState{}
			}
			r.Header.Set("X-Forwarded-Proto", tc.header)
			req := cakehttp.NewServerRequest(r).WithTrustProxy(true)
			if got := req.Scheme(); got != tc.want || req.IsSecure() != tc.isSecure {
				t.Errorf("X-Forwarded-Proto=%q (tls=%v): got (%q, %v), want (%q, %v)",
					tc.header, tc.tls, got, req.IsSecure(), tc.want, tc.isSecure)
			}
		}
	})

	t.Run("multi-hop and malformed X-Forwarded-Host", func(t *testing.T) {
		for _, tc := range []struct {
			xfh  string
			want string
		}{
			{xfh: "app.example.com:8443, proxy.internal", want: "app.example.com:8443"},
			{xfh: "[2001:db8::1]:8443, proxy.internal", want: "[2001:db8::1]:8443"},
			{xfh: "evil.example/path", want: "fallback.local"},
			{xfh: `evil.example\path`, want: "fallback.local"},
			{xfh: "user@evil.example", want: "fallback.local"},
			{xfh: "evil.example bad", want: "fallback.local"},
			{xfh: "evil.example\tbad", want: "fallback.local"},
			{xfh: ", evil.example", want: "fallback.local"},
			{xfh: "evil.example?q=1", want: "fallback.local"},
			{xfh: "evil.example#frag", want: "fallback.local"},
		} {
			r := httptest.NewRequest(http.MethodGet, "http://fallback.local/", nil)
			r.Header.Set("X-Forwarded-Host", tc.xfh)
			req := cakehttp.NewServerRequest(r).WithTrustProxy(true)
			if got := req.Host(); got != tc.want {
				t.Errorf("X-Forwarded-Host=%q: got %q, want %q", tc.xfh, got, tc.want)
			}
		}
	})
}
