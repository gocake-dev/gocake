package client_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp/client"
)

type stubResolver struct {
	records map[string][]net.IPAddr
	calls   int
}

func (r *stubResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	r.calls++
	ips, ok := r.records[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return ips, nil
}

func TestSafeDialContextBlocksPrivateAndSpecialIPs(t *testing.T) {
	blocked := []string{
		"127.0.0.1",
		"127.255.255.254",
		"10.0.0.1",
		"172.16.0.1",
		"172.31.255.254",
		"192.168.1.1",
		"169.254.169.254", // cloud metadata
		"100.64.0.1",      // CGNAT
		"0.0.0.0",
		"224.0.0.1", // multicast
		"::1",
		"fc00::1",
		"fd12:3456::1",
		"fe80::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:10.0.0.5",
	}

	dial := client.NewSafeDialContext(client.DefaultEgressPolicy())
	ctx := context.Background()
	for _, ip := range blocked {
		addr := net.JoinHostPort(ip, "443")
		conn, err := dial(ctx, "tcp", addr)
		if conn != nil {
			_ = conn.Close()
		}
		if !errors.Is(err, client.ErrEgressBlocked) {
			t.Errorf("dial(%s): err = %v, want ErrEgressBlocked", addr, err)
		}
	}
}

func TestSafeDialContextDNSResolutionPortsHostsAndCIDRs(t *testing.T) {
	ctx := context.Background()

	// 1. Host resolving to metadata IP or mixed public+private IP must be blocked.
	resolver := &stubResolver{
		records: map[string][]net.IPAddr{
			"rebind.example.com": {
				{IP: net.ParseIP("93.184.216.34")},
				{IP: net.ParseIP("169.254.169.254")},
			},
			"mapped.example.com": {
				{IP: net.ParseIP("::ffff:127.0.0.1")},
			},
		},
	}
	dial := client.NewSafeDialContext(client.EgressPolicy{
		Resolver: resolver,
	})
	for _, host := range []string{"rebind.example.com:443", "mapped.example.com:80"} {
		if _, err := dial(ctx, "tcp", host); !errors.Is(err, client.ErrEgressBlocked) {
			t.Errorf("dial(%s): err = %v, want ErrEgressBlocked", host, err)
		}
	}

	// 2. Disallowed port is blocked before DNS resolution.
	callsBefore := resolver.calls
	if _, err := dial(ctx, "tcp", "rebind.example.com:8080"); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("disallowed port err = %v, want ErrEgressBlocked", err)
	}
	if resolver.calls != callsBefore {
		t.Fatalf("expected port check before DNS lookup")
	}

	// 3. AllowedHosts enforcement (exact + wildcard).
	hostDial := client.NewSafeDialContext(client.EgressPolicy{
		AllowedHosts: []string{"api.trusted.example", "*.hooks.example"},
		Resolver:     resolver,
	})
	if _, err := hostDial(ctx, "tcp", "evil.example:443"); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("disallowed host err = %v, want ErrEgressBlocked", err)
	}
	if _, err := hostDial(ctx, "tcp", "hooks.example:443"); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("bare domain should not match *.hooks.example: err = %v", err)
	}

	// 4. AllowedCIDRs + AllowedPorts permits dialing a local test server via direct IP.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("ok:" + r.Host))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	// Default policy blocks 127.0.0.1 even with port allowed.
	blockedClient := client.New(map[string]any{
		"egress_policy": &client.EgressPolicy{
			AllowedPorts: []int{port},
		},
	})
	if _, err := blockedClient.Get(srv.URL+"/hello", nil); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("expected 127.0.0.1 blocked, got err = %v", err)
	}

	// Explicit AllowedCIDRs + Resolver mapping webhook.example -> 127.0.0.1 succeeds and dials IP directly.
	localResolver := &stubResolver{
		records: map[string][]net.IPAddr{
			"webhook.example": {{IP: net.ParseIP("127.0.0.1")}},
		},
	}
	allowedPolicy := &client.EgressPolicy{
		AllowedHosts: []string{"webhook.example"},
		AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		AllowedPorts: []int{port},
		Resolver:     localResolver,
	}
	okClient := client.New(map[string]any{
		"egress_policy": allowedPolicy,
		"redirect":      3,
	})
	resp, err := okClient.Get("http://webhook.example:"+u.Port()+"/hello", nil)
	if err != nil {
		t.Fatalf("allowed request failed: %v", err)
	}
	if resp.StringBody() != "ok:webhook.example:"+u.Port() {
		t.Fatalf("body = %q, want ok:webhook.example:%s", resp.StringBody(), u.Port())
	}

	// Redirects are blocked by default when policy is active.
	if _, err := okClient.Get("http://webhook.example:"+u.Port()+"/redirect", nil); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("redirect with default policy err = %v, want ErrEgressBlocked", err)
	}

	// Explicitly opting into AllowRedirects follows the redirect safely.
	redirPolicy := *allowedPolicy
	redirPolicy.AllowRedirects = true
	redirClient := client.New(map[string]any{
		"egress_policy": &redirPolicy,
		"redirect":      3,
	})
	resp2, err := redirClient.Get("http://webhook.example:"+u.Port()+"/redirect", nil)
	if err != nil {
		t.Fatalf("allowed redirect failed: %v", err)
	}
	if resp2.StatusCode() != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp2.StatusCode())
	}
}

func TestEgressPolicyAllowedSchemesAndSafeHTTPClient(t *testing.T) {
	// ValidateURL checks schemes (default http/https; explicit https-only).
	strict := client.DefaultEgressPolicy()
	strict.AllowedSchemes = []string{"https"}
	if err := strict.ValidateURL("https://api.example.com/v1"); err != nil {
		t.Fatalf("https should be allowed: %v", err)
	}
	if err := strict.ValidateURL("http://api.example.com/v1"); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("http under https-only policy err = %v, want ErrEgressBlocked", err)
	}
	if err := client.DefaultEgressPolicy().ValidateURL("ftp://files.example.com/a"); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("ftp under default policy err = %v, want ErrEgressBlocked", err)
	}

	// Local test server for NewSafeHTTPClient behavior.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("safe-ok"))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Default NewSafeHTTPClient blocks loopback.
	defaultHTTP := client.NewSafeHTTPClient(client.DefaultEgressPolicy())
	defer defaultHTTP.CloseIdleConnections()
	if _, err := defaultHTTP.Get(srv.URL + "/ok"); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("default SafeHTTPClient loopback err = %v, want ErrEgressBlocked", err)
	}

	// 2. https-only policy rejects plain http before dialing.
	httpsOnly := client.EgressPolicy{
		AllowedSchemes: []string{"https"},
		AllowedCIDRs:   []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		AllowedPorts:   []int{port},
	}
	httpsClient := client.NewSafeHTTPClient(httpsOnly)
	defer httpsClient.CloseIdleConnections()
	if _, err := httpsClient.Get(srv.URL + "/ok"); !errors.Is(err, client.ErrEgressBlocked) {
		t.Fatalf("https-only SafeHTTPClient on http URL err = %v, want ErrEgressBlocked", err)
	}

	// 3. Allowed local CIDR + port succeeds, while redirects fail with ErrEgressRedirectBlocked & ErrEgressBlocked.
	localPolicy := client.EgressPolicy{
		AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		AllowedPorts: []int{port},
	}
	localHTTP := client.NewSafeHTTPClient(localPolicy, client.WithResponseHeaderTimeout(5*time.Second))
	defer localHTTP.CloseIdleConnections()
	resp, err := localHTTP.Get(srv.URL + "/ok")
	if err != nil {
		t.Fatalf("allowed SafeHTTPClient request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	_, err = localHTTP.Get(srv.URL + "/redirect")
	if !errors.Is(err, client.ErrEgressBlocked) || !errors.Is(err, client.ErrEgressRedirectBlocked) {
		t.Fatalf("blocked redirect err = %v, want ErrEgressBlocked + ErrEgressRedirectBlocked", err)
	}

	// 4. AllowRedirects follows the redirect safely.
	redirPolicy := localPolicy
	redirPolicy.AllowRedirects = true
	redirHTTP := client.NewSafeHTTPClient(redirPolicy)
	defer redirHTTP.CloseIdleConnections()
	resp2, err := redirHTTP.Get(srv.URL + "/redirect")
	if err != nil {
		t.Fatalf("allowed redirect failed: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("redirect status = %d, want 200", resp2.StatusCode)
	}
}
