package validation

import "testing"

// IPv4 input has four decimal octets and must match the requested family.
// Ports: Validation/ValidationTest::testIpV4
func TestIPv4(t *testing.T) {
	cases := []struct {
		value  string
		family string
		want   bool
	}{
		{"0.0.0.0", "ipv4", true},
		{"192.168.1.156", "both", true},
		{"255.255.255.255", "both", true},
		{"127.0.0", "both", false},
		{"127.0.0.a", "both", false},
		{"127.0.0.256", "both", false},
		{"2001:0db8:85a3:0000:0000:8a2e:0370:7334", "ipv4", false},
	}
	for _, tc := range cases {
		if got := IP(tc.value, tc.family); got != tc.want {
			t.Errorf("IP(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// IPv6 addresses may compress zero groups and embed an IPv4 suffix.
// Ports: Validation/ValidationTest::testIpv6
func TestIPv6(t *testing.T) {
	cases := []struct {
		value  string
		family string
		want   bool
	}{
		{"2001:0db8:85a3:0000:0000:8a2e:0370:7334", "IPv6", true},
		{"2001:db8:85a3:0:0:8a2e:370:7334", "IPv6", true},
		{"2001:db8:85a3::8a2e:370:7334", "IPv6", true},
		{"2001:0db8:0000:0000:0000:0000:1428:57ab", "IPv6", true},
		{"2001:0db8:0000:0000:0000::1428:57ab", "IPv6", true},
		{"2001:0db8:0:0:0:0:1428:57ab", "IPv6", true},
		{"2001:0db8:0:0::1428:57ab", "IPv6", true},
		{"2001:0db8::1428:57ab", "IPv6", true},
		{"2001:db8::1428:57ab", "IPv6", true},
		{"0000:0000:0000:0000:0000:0000:0000:0001", "IPv6", true},
		{"::1", "IPv6", true},
		{"::ffff:12.34.56.78", "IPv6", true},
		{"::ffff:0c22:384e", "IPv6", true},
		{"2001:0db8:1234:0000:0000:0000:0000:0000", "IPv6", true},
		{"2001:0db8:1234:ffff:ffff:ffff:ffff:ffff", "IPv6", true},
		{"2001:db8:a::123", "IPv6", true},
		{"fe80::", "IPv6", true},
		{"::ffff:192.0.2.128", "IPv6", true},
		{"::ffff:c000:280", "IPv6", true},
		{"123", "IPv6", false},
		{"ldkfj", "IPv6", false},
		{"2001::FFD3::57ab", "IPv6", false},
		{"2001:db8:85a3::8a2e:37023:7334", "IPv6", false},
		{"2001:db8:85a3::8a2e:370k:7334", "IPv6", false},
		{"1:2:3:4:5:6:7:8:9", "IPv6", false},
		{"1::2::3", "IPv6", false},
		{"1:::3:4:5", "IPv6", false},
		{"1:2:3::4:5:6:7:8:9", "IPv6", false},
		{"::ffff:2.3.4", "IPv6", false},
		{"::ffff:257.1.2.3", "IPv6", false},
		{"255.255.255.255", "ipv6", false},
	}
	for _, tc := range cases {
		if got := IP(tc.value, tc.family); got != tc.want {
			t.Errorf("IP(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// A subnet mask must fit the address family.
// Ports: Validation/ValidationTest::testIpOrRange
func TestIPOrRange(t *testing.T) {
	cases := []struct {
		value  string
		family string
		want   bool
	}{
		{"192.168.1.0", "both", true},
		{"192.168.1.0/24", "both", true},
		{"2001:db8::", "both", true},
		{"2001:db8::/64", "both", true},
		{"192.168.1", "both", false},
		{"192.168.1.0/33", "both", false},
		{"2001:db8", "both", false},
		{"2001:db8::/1111", "both", false},
	}
	for _, tc := range cases {
		if got := IPOrRange(tc.value, tc.family); got != tc.want {
			t.Errorf("IPOrRange(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// URLs may use Unicode paths and hosts, while malformed host labels and escapes fail.
// Ports: Validation/ValidationTest::testUrl
func TestURL(t *testing.T) {
	cases := []struct {
		value  string
		strict bool
		want   bool
	}{
		{"http://www.cakephp.org", false, true},
		{"http://cakephp.org", false, true},
		{"http://www.cakephp.org/somewhere#anchor", false, true},
		{"http://192.168.0.1", false, true},
		{"https://www.cakephp.org", false, true},
		{"https://cakephp.org", false, true},
		{"https://www.cakephp.org/somewhere#anchor", false, true},
		{"https://192.168.0.1", false, true},
		{"https://example.com/kibana/app/kibana#/dashboard/4422c500-8e1b?_g=()", false, true},
		{"ftps://www.cakephp.org/pub/cake", false, true},
		{"ftps://cakephp.org/pub/cake", false, true},
		{"ftps://192.168.0.1/pub/cake", false, true},
		{"ftp://www.cakephp.org/pub/cake", false, true},
		{"ftp://cakephp.org/pub/cake", false, true},
		{"ftp://192.168.0.1/pub/cake", false, true},
		{"sftp://192.168.0.1/pub/cake", false, true},
		{"https://my.domain.com/gizmo/app?class=MySip;proc=start", false, true},
		{"www.domain.tld", false, true},
		{"http://123456789112345678921234567893123456789412345678951234567896123.com", false, true},
		{"http://www.domain.com/blogs/index.php?blog=6&tempskin=_rss2", false, true},
		{"http://www.domain.com/blogs/parenth()eses.php", false, true},
		{"http://www.domain.com/index.php?get=params&amp;get2=params", false, true},
		{"http://www.domain.com/ndex.php?get=params&amp;get2=params#anchor", false, true},
		{"http://www.domain.com/real%20url%20encodeing", false, true},
		{"http://en.wikipedia.org/wiki/Architectural_pattern_(computer_science)", false, true},
		{"http://www.cakephp.org", true, true},
		{"http://example.com/~userdir/", false, true},
		{"http://underscore_subdomain.example.org", false, true},
		{"http://_jabber._tcp.gmail.com", false, true},
		{"http://www.domain.longttldnotallowed", false, true},
		{"ftps://256.168.0.1/pub/cake", false, false},
		{"ftp://256.168.0.1/pub/cake", false, false},
		{"http://w_w.domain.co_m", false, false},
		{"http://www.domain.12com", false, false},
		{"http://www.-invaliddomain.tld", false, false},
		{"http://www.domain.-invalidtld", false, false},
		{"http://this-domain-is-too-loooooong-by-icann-rules-maximum-length-is-63.com", false, false},
		{"http://www.underscore_domain.org", false, false},
		{"http://_jabber._tcp.g_mail.com", false, false},
		{"http://en.(wikipedia).org/", false, false},
		{"http://www.domain.com/fakeenco%ode", false, false},
		{"--.example.com", false, false},
		{"www.cakephp.org", true, false},
		{"http://example.com/~userdir/subdir/index.html", false, true},
		{"http://www.zwischenraume.de", false, true},
		{"http://www.zwischenraume.cz", false, true},
		{"http://www.last.fm/music/浜崎あゆみ", false, true},
		{"http://www.electrohome.ro/images/239537750-284232-215_300[1].jpg", false, true},
		{"http://www.eräume.foo", false, true},
		{"http://äüö.eräume.foo", false, true},
		{"http://www.domain.com/👹/🧀", false, true},
		{"http://cakephp.org:80", false, true},
		{"http://cakephp.org:443", false, true},
		{"http://cakephp.org:2000", false, true},
		{"http://cakephp.org:27000", false, true},
		{"http://cakephp.org:65000", false, true},
		{"[2001:0db8::1428:57ab]", false, true},
		{"[::1]", false, true},
		{"[2001:0db8::1428:57ab]:80", false, true},
		{"[::1]:80", false, true},
		{"http://[2001:0db8::1428:57ab]", false, true},
		{"http://[::1]", false, true},
		{"http://[2001:0db8::1428:57ab]:80", false, true},
		{"http://[::1]:80", false, true},
		{"[1::2::3]", false, false},
	}
	for _, tc := range cases {
		if got := URL(tc.value, tc.strict); got != tc.want {
			t.Errorf("URL(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}
