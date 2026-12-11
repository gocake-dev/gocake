package utility

import "strings"

// PHP's four URL-coding functions. The framework uses them wherever
// CakePHP does, so that what gocake writes and reads byte for byte is
// what a CakePHP application would: cookies, query strings, route
// elements and redirect targets.

// URLEncode is PHP's urlencode: every byte but letters, digits and "-_."
// is percent-encoded with upper-case hexadecimal digits, and a space is
// "+". Unlike url.QueryEscape it encodes "~".
func URLEncode(s string) string { return phpEncode(s, true) }

// RawURLEncode is PHP's rawurlencode (RFC 3986): every byte but letters,
// digits and "-_.~" is percent-encoded, a space as "%20".
func RawURLEncode(s string) string { return phpEncode(s, false) }

// URLDecode is PHP's urldecode: "+" is a space and each valid "%XX" its
// byte. An invalid escape ("100%", "%zz") is kept as written, where
// url.QueryUnescape gives up on the whole string.
func URLDecode(s string) string { return phpDecode(s, true) }

// RawURLDecode is PHP's rawurldecode: URLDecode without turning "+" into
// a space.
func RawURLDecode(s string) string { return phpDecode(s, false) }

func phpEncode(s string, plus bool) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == '~' && !plus:
			b.WriteByte(c)
		case c == ' ' && plus:
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

func phpDecode(s string, plus bool) string {
	if !strings.ContainsRune(s, '%') && (!plus || !strings.ContainsRune(s, '+')) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '+' && plus:
			b.WriteByte(' ')
		case c == '%' && i+2 < len(s) && isHexDigit(s[i+1]) && isHexDigit(s[i+2]):
			b.WriteByte(unhex(s[i+1])<<4 | unhex(s[i+2]))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}
