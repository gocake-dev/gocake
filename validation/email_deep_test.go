package validation

import (
	"context"
	"net"
	"testing"
)

type testEmailDNS struct {
	mx   map[string][]*net.MX
	ipv4 map[string][]net.IP
}

func (r testEmailDNS) LookupMX(_ context.Context, host string) ([]*net.MX, error) {
	return r.mx[host], nil
}

func (r testEmailDNS) LookupIP(_ context.Context, network, host string) ([]net.IP, error) {
	if network == "ip4" {
		return r.ipv4[host], nil
	}
	return nil, nil
}

// Deep validation distinguishes routable domains without relying on live public DNS.
// Ports: Validation/ValidationTest::testEmailDeep
func TestEmailDeep(t *testing.T) {
	resolver := testEmailDNS{
		mx:   map[string][]*net.MX{"cakephp.org.": {{Host: "mx.cakephp.org."}}},
		ipv4: map[string][]net.IP{"ipv4.example.": {net.IPv4(192, 0, 2, 1)}},
	}
	for _, tc := range []struct {
		email string
		want  bool
	}{{"abc.efg@cakephp.org", true}, {"abc.efg@caphpkeinvalid.com", false}, {"abc@ipv4.example", true}} {
		if got := EmailDeep(t.Context(), tc.email, resolver); got != tc.want {
			t.Errorf("EmailDeep(%q) = %t, want %t", tc.email, got, tc.want)
		}
	}
}
