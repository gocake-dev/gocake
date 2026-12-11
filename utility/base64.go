package utility

import "encoding/base64"

// Base64Decode is PHP's base64_decode($s, true): spaces, tabs and
// line breaks are skipped, padding may be left out but must be right
// when present ("VV==", "VVV="), and any other character outside the
// alphabet, data after padding or a lone character in the last group
// fails. Unused bits of the last character are not checked.
func Base64Decode(s string) ([]byte, bool) {
	clean := make([]byte, 0, len(s))
	padding := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '=':
			padding++
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		case padding > 0:
			return nil, false
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
			clean = append(clean, c)
		default:
			return nil, false
		}
	}
	n := len(clean)
	if n%4 == 1 || padding > 2 || (padding > 0 && (n+padding)%4 != 0) {
		return nil, false
	}
	decoded, err := base64.RawStdEncoding.DecodeString(string(clean))
	if err != nil {
		return nil, false
	}
	return decoded, true
}
