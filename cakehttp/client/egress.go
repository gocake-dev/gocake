package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrEgressBlocked is returned when an outbound HTTP request is denied by an
// EgressPolicy (blocked IP range, disallowed scheme/host/port, or blocked redirect).
var ErrEgressBlocked = errors.New("client: outbound egress blocked")

// ErrEgressRedirectBlocked is wrapped alongside ErrEgressBlocked when an
// outbound HTTP request attempts to follow a redirect disallowed by an EgressPolicy.
var ErrEgressRedirectBlocked = errors.New("redirects are blocked by egress policy")

// EgressResolver resolves hostnames to IP addresses for EgressPolicy checks.
// *net.Resolver satisfies this interface.
type EgressResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// EgressPolicy configures SSRF protection for outbound HTTP requests.
// When active, DNS is resolved at dial time, all resolved IPs are checked
// against private/loopback/link-local/CGNAT/metadata blocklists (unless
// explicitly permitted by AllowedCIDRs), and the validated IP literal is
// dialed directly to prevent DNS rebinding TOCTOU attacks.
type EgressPolicy struct {
	// AllowedHosts optionally restricts requests to matching hostnames
	// (case-insensitive exact match or "*.example.com" wildcard).
	AllowedHosts []string
	// AllowedSchemes optionally restricts URL schemes (case-insensitive, for
	// example []string{"https"}). When empty, both "http" and "https" are allowed.
	AllowedSchemes []string
	// AllowedCIDRs optionally permits specific IP prefixes even if they fall
	// within private/loopback ranges (for example, an internal webhook proxy
	// or 127.0.0.1/32 in tests).
	AllowedCIDRs []netip.Prefix
	// AllowedPorts restricts destination ports; defaults to [80, 443] when empty.
	AllowedPorts []int
	// BlockRedirects disables redirect following when the policy is active.
	// Redirects are blocked by default when an EgressPolicy is active unless
	// AllowRedirects is explicitly set to true.
	BlockRedirects bool
	// AllowRedirects opts in to following redirects when an EgressPolicy is
	// active (provided BlockRedirects is false). Each redirect target is still
	// validated by the safe dialer.
	AllowRedirects bool
	// Resolver overrides net.DefaultResolver for deterministic testing or
	// custom DNS resolution.
	Resolver EgressResolver
	// DialTimeout optionally overrides the underlying net.Dialer timeout
	// (defaults to 30s).
	DialTimeout time.Duration
}

// DefaultEgressPolicy returns a strict default EgressPolicy allowing only
// public IPs on ports 80 and 443 with redirects blocked.
func DefaultEgressPolicy() EgressPolicy {
	return EgressPolicy{
		AllowedPorts:   []int{80, 443},
		BlockRedirects: true,
	}
}

func (p EgressPolicy) blocksRedirects() bool {
	if p.BlockRedirects {
		return true
	}
	return !p.AllowRedirects
}

// ValidateURL verifies that rawURL is an absolute URL whose scheme and host
// satisfy p (AllowedSchemes defaults to ["http", "https"]; AllowedHosts is
// checked when non-empty). Destination IPs and ports are enforced at dial time
// by NewSafeDialContext.
func (p EgressPolicy) ValidateURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("%w: invalid URL %q", ErrEgressBlocked, rawURL)
	}
	scheme := strings.ToLower(u.Scheme)
	allowed := p.AllowedSchemes
	if len(allowed) == 0 {
		allowed = []string{"http", "https"}
	}
	schemeOK := false
	for _, s := range allowed {
		if strings.EqualFold(strings.TrimSpace(s), scheme) {
			schemeOK = true
			break
		}
	}
	if !schemeOK {
		return fmt.Errorf("%w: scheme %q is not allowed", ErrEgressBlocked, scheme)
	}
	if len(p.AllowedHosts) > 0 && !egressHostAllowed(u.Hostname(), p.AllowedHosts) {
		return fmt.Errorf("%w: host %q is not in AllowedHosts", ErrEgressBlocked, u.Hostname())
	}
	return nil
}

// SafeHTTPClientOption configures the *http.Client returned by NewSafeHTTPClient.
type SafeHTTPClientOption func(*safeHTTPClientConfig)

type safeHTTPClientConfig struct {
	timeout               time.Duration
	responseHeaderTimeout time.Duration
	tlsConfig             *tls.Config
}

// WithTimeout sets http.Client.Timeout on a client created by NewSafeHTTPClient.
func WithTimeout(d time.Duration) SafeHTTPClientOption {
	return func(c *safeHTTPClientConfig) { c.timeout = d }
}

// WithResponseHeaderTimeout sets http.Transport.ResponseHeaderTimeout on a
// client created by NewSafeHTTPClient.
func WithResponseHeaderTimeout(d time.Duration) SafeHTTPClientOption {
	return func(c *safeHTTPClientConfig) { c.responseHeaderTimeout = d }
}

// WithTLSConfig sets http.Transport.TLSClientConfig on a client created by
// NewSafeHTTPClient.
func WithTLSConfig(cfg *tls.Config) SafeHTTPClientOption {
	return func(c *safeHTTPClientConfig) { c.tlsConfig = cfg }
}

type safeRoundTripper struct {
	policy EgressPolicy
	base   *http.Transport
}

func (rt *safeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("%w: missing request URL", ErrEgressBlocked)
	}
	if err := rt.policy.ValidateURL(req.URL.String()); err != nil {
		return nil, err
	}
	return rt.base.RoundTrip(req)
}

// CloseIdleConnections forwards to the underlying *http.Transport so
// http.Client.CloseIdleConnections releases idle sockets cleanly.
func (rt *safeRoundTripper) CloseIdleConnections() {
	rt.base.CloseIdleConnections()
}

// NewSafeHTTPClient returns a standard library *http.Client guarded by policy,
// suitable for passing to third-party SDKs (such as LLM or webhook clients).
// Every request is validated against policy.ValidateURL, dialed through
// NewSafeDialContext with proxies disabled, and has redirects blocked unless
// policy.AllowRedirects is true (and policy.BlockRedirects is false).
func NewSafeHTTPClient(policy EgressPolicy, opts ...SafeHTTPClientOption) *http.Client {
	var cfg safeHTTPClientConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           NewSafeDialContext(policy),
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: cfg.responseHeaderTimeout,
		TLSClientConfig:       cfg.tlsConfig,
	}
	return &http.Client{
		Transport: &safeRoundTripper{policy: policy, base: transport},
		Timeout:   cfg.timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if policy.blocksRedirects() {
				return fmt.Errorf("%w: %w", ErrEgressBlocked, ErrEgressRedirectBlocked)
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if req.URL == nil {
				return fmt.Errorf("%w: missing redirect URL", ErrEgressBlocked)
			}
			return policy.ValidateURL(req.URL.String())
		},
	}
}

var blockedEgressPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this" network
	netip.MustParsePrefix("10.0.0.0/8"),      // RFC 1918
	netip.MustParsePrefix("100.64.0.0/10"),   // RFC 6598 CGNAT
	netip.MustParsePrefix("127.0.0.0/8"),     // loopback
	netip.MustParsePrefix("169.254.0.0/16"),  // link-local / cloud metadata
	netip.MustParsePrefix("172.16.0.0/12"),   // RFC 1918
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("192.168.0.0/16"),  // RFC 1918
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("224.0.0.0/4"),     // multicast
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved + broadcast
	netip.MustParsePrefix("::/128"),          // unspecified
	netip.MustParsePrefix("::1/128"),         // loopback
	netip.MustParsePrefix("100::/64"),        // discard-only
	netip.MustParsePrefix("2001:db8::/32"),   // documentation
	netip.MustParsePrefix("fc00::/7"),        // unique local (ULA)
	netip.MustParsePrefix("fe80::/10"),       // link-local
	netip.MustParsePrefix("ff00::/8"),        // multicast
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known prefix
}

// NewSafeDialContext returns a DialContext function suitable for
// http.Transport.DialContext that enforces policy at dial time and connects
// directly to the validated IP literal to prevent DNS rebinding TOCTOU.
func NewSafeDialContext(policy EgressPolicy) func(ctx context.Context, network, address string) (net.Conn, error) {
	timeout := policy.DialTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}
	ports := policy.AllowedPorts
	if len(ports) == 0 {
		ports = []int{80, 443}
	}
	resolver := policy.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}

	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, portStr, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid address %q: %w", ErrEgressBlocked, address, err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || !slices.Contains(ports, port) {
			return nil, fmt.Errorf("%w: port %q is not allowed", ErrEgressBlocked, portStr)
		}
		if len(policy.AllowedHosts) > 0 && !egressHostAllowed(host, policy.AllowedHosts) {
			return nil, fmt.Errorf("%w: host %q is not in AllowedHosts", ErrEgressBlocked, host)
		}

		var targets []netip.Addr
		if parsed, parseErr := netip.ParseAddr(host); parseErr == nil {
			addr := parsed.Unmap()
			if err := checkEgressAddr(addr, policy.AllowedCIDRs); err != nil {
				return nil, err
			}
			targets = []netip.Addr{addr}
		} else {
			ips, lookupErr := resolver.LookupIPAddr(ctx, host)
			if lookupErr != nil {
				return nil, fmt.Errorf("client: resolve %q: %w", host, lookupErr)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("%w: host %q resolved to no IP addresses", ErrEgressBlocked, host)
			}
			targets = make([]netip.Addr, 0, len(ips))
			for _, ipAddr := range ips {
				addr, ok := netip.AddrFromSlice(ipAddr.IP)
				if !ok {
					return nil, fmt.Errorf("%w: invalid resolved IP %q for %q", ErrEgressBlocked, ipAddr.IP, host)
				}
				addr = addr.Unmap()
				if ipAddr.Zone != "" && addr.Is6() {
					addr = addr.WithZone(ipAddr.Zone)
				}
				if err := checkEgressAddr(addr, policy.AllowedCIDRs); err != nil {
					return nil, err
				}
				targets = append(targets, addr)
			}
		}

		var lastErr error
		for _, target := range targets {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(target.String(), portStr))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

func checkEgressAddr(addr netip.Addr, allowedCIDRs []netip.Prefix) error {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return fmt.Errorf("%w: invalid IP address", ErrEgressBlocked)
	}
	for _, prefix := range allowedCIDRs {
		if prefix.Contains(addr) {
			return nil
		}
	}
	if addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return fmt.Errorf("%w: destination IP %s is not permitted", ErrEgressBlocked, addr)
	}
	for _, blocked := range blockedEgressPrefixes {
		if blocked.Contains(addr) {
			return fmt.Errorf("%w: destination IP %s is in blocked range %s", ErrEgressBlocked, addr, blocked)
		}
	}
	return nil
}

func egressHostAllowed(host string, allowed []string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	for _, pat := range allowed {
		p := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(pat), "."))
		if p == "" {
			continue
		}
		if suffix, isWild := strings.CutPrefix(p, "*."); isWild {
			if h != suffix && strings.HasSuffix(h, "."+suffix) {
				return true
			}
			continue
		}
		if h == p {
			return true
		}
	}
	return false
}

func resolveEgressPolicy(options map[string]any, fallback *EgressPolicy) *EgressPolicy {
	if options != nil {
		if raw, ok := options["egress_policy"]; ok && raw != nil {
			switch p := raw.(type) {
			case *EgressPolicy:
				if p != nil {
					return p
				}
			case EgressPolicy:
				cp := p
				return &cp
			}
		}
	}
	return fallback
}
