package routing

import (
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// urldecodeSegments decodes each "/"-separated segment of url with PHP's
// urldecode ("+" is a space) and re-encodes a decoded "/" as "%2f", so that
// an encoded slash never separates segments. It ports Cake\Routing's
// urldecodeSegments.
func urldecodeSegments(url string) string {
	parts := strings.Split(url, "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(utility.URLDecode(p), "/", "%2f")
	}
	return strings.Join(parts, "/")
}
