package validation

import (
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"
)

// IP checks a literal IP address. The optional family is "ipv4", "ipv6", or "both".
func IP(check any, family ...string) bool {
	s, ok := check.(string)
	if !ok {
		return false
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return false
	}
	if len(family) != 0 {
		switch strings.ToLower(family[0]) {
		case "ipv4":
			return addr.Is4()
		case "ipv6":
			return addr.Is6()
		}
	}
	return true
}

// IPOrRange accepts an IP address with an optional numeric subnet mask.
func IPOrRange(check any, family ...string) bool {
	s, ok := check.(string)
	if !ok {
		return false
	}
	host, mask, hasMask := strings.Cut(s, "/")
	if !hasMask {
		return IP(host, family...)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return false
	}
	wanted := "ipv6"
	if addr.Is4() {
		wanted = "ipv4"
	}
	if len(family) != 0 && family[0] != "both" && family[0] != wanted {
		return false
	}
	// CakePHP checks a numeric range, which also admits fractional masks.
	n, ok := numberOf(mask)
	return ok && n.float() >= 0 && n.float() <= float64(addr.BitLen())
}

const (
	urlIPv4Octet = `(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])`
	urlIPv4      = `(?:` + urlIPv4Octet + `\.){3}` + urlIPv4Octet

	// CakePHP's bracketed-address pattern also accepts zero-padded octets.
	urlEmbeddedOctet = `(?:25[0-5]|2[0-4][0-9]|[01]?[0-9]{1,2})`
	urlEmbeddedIPv4  = urlEmbeddedOctet + `(?:\.` + urlEmbeddedOctet + `){3}`

	urlAlpha      = `\p{L}\p{N}\x{1F190}-\x{1F9EF}`
	urlDelimiters = `/!"$&'()*+,.@_:;=~\[\]-`
	urlPathChar   = `(?:[` + urlAlpha + urlDelimiters + `]|%[0-9a-f]{2})`
	urlQueryChar  = `(?:[?` + urlAlpha + urlDelimiters + `]|%[0-9a-f]{2})`
)

var urlRegexp = regexp.MustCompile(`(?i)^(?:(https?|ftps?|sftp|file|news|gopher)://)?(?:` +
	urlIPv4 + `|\[([a-f0-9:.]+(?:%[^\n]+)?)\]|` + hostnamePattern + `)(?::[1-9][0-9]{0,4})?` +
	`(?:/` + urlPathChar + `*)?(?:\?` + urlQueryChar + `*)?(?:#` + urlQueryChar + `*)?\n?\z`)

var embeddedIPv4Regexp = regexp.MustCompile(`^` + urlEmbeddedIPv4 + `$`)

// URL checks a supported network URL. With strict set, the scheme is required.
func URL(check any, strict ...bool) bool {
	s, ok := check.(string)
	if !ok || !utf8.ValidString(s) {
		return false
	}
	m := urlRegexp.FindStringSubmatch(s)
	if m == nil || (len(strict) != 0 && strict[0] && m[1] == "") {
		return false
	}
	if m[2] == "" {
		return true
	}

	// The bracketed branch in _populateIp permits a zone or dotted IPv4
	// suffix. Normalize padded IPv4 octets before asking netip to parse it.
	address, zone, hasZone := strings.Cut(m[2], "%")
	if hasZone && zone == "" {
		return false
	}
	lastColon := strings.LastIndexByte(address, ':')
	tail := address[lastColon+1:]
	if strings.Contains(tail, ".") {
		if !embeddedIPv4Regexp.MatchString(tail) {
			return false
		}
		octets := strings.Split(tail, ".")
		for i, octet := range octets {
			octets[i] = octet[len(octet)-1:]
			if unpadded := strings.TrimLeft(octet, "0"); unpadded != "" {
				octets[i] = unpadded
			}
		}
		address = address[:lastColon+1] + strings.Join(octets, ".")
	}
	_, err := netip.ParseAddr(address)
	return err == nil
}
