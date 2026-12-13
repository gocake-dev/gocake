package cakehttp

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"unicode"
)

// This file ports the parts of CakePHP's ServerRequest that a reverse proxy
// changes: trustProxy, setTrustedProxies, scheme, host, port and clientIp.
// PHP reads them from the environment ($_SERVER); gocake reads the
// headers, the connection's TLS state, its remote address and the
// server's local address.

// TrustProxy reports whether the request believes the X-Forwarded-* and
// related headers a reverse proxy sets (ServerRequest::$trustProxy).
func (r *ServerRequest) TrustProxy() bool { return r.trustProxy }

// WithTrustProxy returns a copy of the request that trusts, or does not
// trust, the proxy headers. The Server sets it from ServerConfig.TrustProxy.
func (r *ServerRequest) WithTrustProxy(trust bool) *ServerRequest {
	c := *r
	c.trustProxy = trust
	return &c
}

// TrustedProxies returns the addresses given to WithTrustedProxies.
func (r *ServerRequest) TrustedProxies() []string { return slices.Clone(r.trustedProxies) }

// WithTrustedProxies returns a copy of the request that knows the
// addresses or CIDR prefixes of its trusted proxies
// (ServerRequest::setTrustedProxies). Entries are parsed with net/netip
// (single IPs and CIDR ranges); invalid entries are ignored for matching.
// When the request came from one of them, the copy trusts the proxy
// headers (and stops trusting them when the remote address does not match);
// ClientIP then skips the trusted addresses in X-Forwarded-For.
func (r *ServerRequest) WithTrustedProxies(proxies []string) *ServerRequest {
	c := r.cloneWithHTTPRequest()
	c.trustedProxies = slices.Clone(proxies)
	c.trustedPrefixes = parseTrustedProxies(proxies)
	c.trustProxy = IsTrustedProxy(r.r.RemoteAddr, c.trustedPrefixes)
	if c.r.URL != nil {
		c.r.URL.Scheme = c.Scheme()
	}
	return c
}

func (r *ServerRequest) withTrustedPrefixes(prefixes []netip.Prefix) *ServerRequest {
	c := *r
	c.trustedPrefixes = prefixes
	return &c
}

// Scheme returns "https" or "http": the first comma-separated X-Forwarded-Proto
// value when the proxy is trusted and the value is "http" or "https"
// (case-insensitive, normalized lowercase), else "https" when the connection
// is TLS.
func (r *ServerRequest) Scheme() string {
	if r.trustProxy {
		if p := r.HeaderLine("X-Forwarded-Proto"); p != "" {
			first, _, _ := strings.Cut(p, ",")
			first = strings.ToLower(strings.TrimSpace(first))
			if first == "http" || first == "https" {
				return first
			}
		}
	}
	if r.r.TLS != nil || strings.EqualFold(r.r.URL.Scheme, "https") {
		return "https"
	}
	if r.r.URL.Scheme != "" {
		return r.r.URL.Scheme
	}
	return "http"
}

// IsSecure reports whether the client's request reached the server, or the
// trusted proxy in front of it, over HTTPS: whether Scheme is "https",
// ignoring case. Cookies the framework sets are Secure when it is true.
func (r *ServerRequest) IsSecure() bool { return strings.EqualFold(r.Scheme(), "https") }

// Host returns the host the request was sent to, with its port when the
// client gave one: the first comma-separated entry of X-Forwarded-Host when
// the proxy is trusted and the value is syntactically valid (no whitespace,
// "/", "\", "@", "?", "#", or control characters), else the Host header.
func (r *ServerRequest) Host() string {
	if r.trustProxy {
		if h := r.HeaderLine("X-Forwarded-Host"); h != "" {
			first, _, _ := strings.Cut(h, ",")
			first = strings.TrimSpace(first)
			if isValidForwardedHost(first) {
				return first
			}
		}
	}
	return r.r.Host
}

func isValidForwardedHost(host string) bool {
	if host == "" {
		return false
	}
	for i := 0; i < len(host); i++ {
		b := host[i]
		if b <= 0x20 || b == 0x7f || b == '/' || b == '\\' || b == '@' || b == '?' || b == '#' {
			return false
		}
	}
	for _, r := range host {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Port returns the port the request was handled on: X-Forwarded-Port when
// the proxy is trusted and the header is present, else the port of the
// server's local address ("" when the request did not come through a
// net/http server, as PHP's SERVER_PORT can be unset).
func (r *ServerRequest) Port() string {
	if r.trustProxy {
		if p := r.r.Header.Get("X-Forwarded-Port"); p != "" {
			return p
		}
	}
	addr, ok := r.r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || addr == nil {
		return ""
	}
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return ""
	}
	return port
}

// ClientIP returns the IP the client is using, or says it is using.
//
// When the proxy is trusted: the last valid IP address in X-Forwarded-For,
// or, when trusted proxies are known, the right-most valid IP address in it
// that does not match any trusted proxy IP or CIDR (the left-most when all
// entries are valid trusted proxies); else a valid IP in X-Real-IP, else a
// valid IP in Client-IP. Forwarded addresses are validated with net/netip so
// non-IP values are ignored. Otherwise, and when none of those headers yields
// a valid IP, the connection's remote address without its port.
//
// Unlike PHP, an X-Forwarded-For that lists only trusted proxies, or has
// trusted ones between untrusted ones, does not fail: PHP's array_diff
// keeps the keys and then reads an index that may not exist.
func (r *ServerRequest) ClientIP() string {
	if r.trustProxy {
		if xff := r.HeaderLine("X-Forwarded-For"); xff != "" {
			addresses := strings.Split(xff, ",")
			if len(r.trustedPrefixes) == 0 {
				if addr, ok := parseProxyAddr(addresses[len(addresses)-1]); ok {
					return addr.String()
				}
				return r.remoteAddr()
			}
			var leftMost netip.Addr
			allTrusted := true
			for i := len(addresses) - 1; i >= 0; i-- {
				addr, ok := parseProxyAddr(addresses[i])
				if !ok {
					allTrusted = false
					break
				}
				if !matchesTrustedProxy(addr, r.trustedPrefixes) {
					return addr.String()
				}
				leftMost = addr
			}
			if allTrusted && leftMost.IsValid() {
				return leftMost.String()
			}
			return r.remoteAddr()
		}
		if ip := r.r.Header.Get("X-Real-IP"); ip != "" {
			if addr, ok := parseProxyAddr(ip); ok {
				return addr.String()
			}
		}
		if ip := r.r.Header.Get("Client-IP"); ip != "" {
			if addr, ok := parseProxyAddr(ip); ok {
				return addr.String()
			}
		}
	}
	return r.remoteAddr()
}

// parseProxyAddr parses s as an IPv4 or IPv6 address using net/netip,
// stripping optional brackets and IPv6 zones, and unmapping IPv4-mapped IPv6
// addresses.
func parseProxyAddr(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		s = s[1 : len(s)-1]
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

// ParseTrustedProxies parses a comma-separated list of IP addresses and CIDR
// prefixes into normalized netip.Prefix values (bare IPv4 becomes /32, bare
// IPv6 becomes /128, IPv4-mapped IPv6 is unmapped, and host bits are masked).
// An empty or whitespace-only string returns nil, nil. Any invalid entry
// returns an error.
func ParseTrustedProxies(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var prefixes []netip.Prefix
	for entry := range strings.SplitSeq(raw, ",") {
		s := strings.TrimSpace(entry)
		if s == "" {
			continue
		}
		p, err := parseTrustedProxyEntry(s)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", s, err)
		}
		prefixes = append(prefixes, p)
	}
	return prefixes, nil
}

// IsTrustedProxy reports whether remoteAddr (either "ip:port" or a bare IP)
// matches any prefix in prefixes.
func IsTrustedProxy(remoteAddr string, prefixes []netip.Prefix) bool {
	if len(prefixes) == 0 {
		return false
	}
	addr, ok := parseProxyAddr(splitRemoteHost(remoteAddr))
	if !ok {
		return false
	}
	return matchesTrustedProxy(addr, prefixes)
}

func parseTrustedProxyEntry(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return normalizeTrustedPrefix(p), nil
	} else if strings.Contains(s, "/") {
		return netip.Prefix{}, err
	}
	if a, ok := parseProxyAddr(s); ok {
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	return netip.Prefix{}, fmt.Errorf("invalid IP or CIDR %q", s)
}

func normalizeTrustedPrefix(p netip.Prefix) netip.Prefix {
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p.Masked()
}

// parseTrustedProxies parses IP addresses and CIDR prefixes with net/netip.
// Unparseable entries are ignored.
func parseTrustedProxies(proxies []string) []netip.Prefix {
	if len(proxies) == 0 {
		return nil
	}
	prefixes := make([]netip.Prefix, 0, len(proxies))
	for _, entry := range proxies {
		if p, err := parseTrustedProxyEntry(entry); err == nil {
			prefixes = append(prefixes, p)
		}
	}
	return prefixes
}

func matchesTrustedProxy(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if !p.IsValid() {
			continue
		}
		if normalizeTrustedPrefix(p).Contains(addr) {
			return true
		}
	}
	return false
}

func splitRemoteHost(remoteAddr string) string {
	trimmed := strings.TrimSpace(remoteAddr)
	host, _, err := net.SplitHostPort(trimmed)
	if err != nil {
		return trimmed
	}
	return host
}

// remoteAddr is REMOTE_ADDR: the connection's remote address without its
// port.
func (r *ServerRequest) remoteAddr() string {
	return splitRemoteHost(r.r.RemoteAddr)
}
