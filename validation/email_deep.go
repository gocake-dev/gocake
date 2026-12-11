package validation

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"
)

// EmailResolver supplies the DNS lookups used in deep email validation.
// A *net.Resolver implements it.
type EmailResolver interface {
	LookupMX(context.Context, string) ([]*net.MX, error)
	LookupIP(context.Context, string, string) ([]net.IP, error)
}

// EmailLookupTimeout bounds each deep email validation, including MX fallback.
const EmailLookupTimeout = 5 * time.Second

// EmailDeep checks syntax and DNS. Use EmailDeepResult to distinguish resolver
// failures from an invalid address; this compatibility helper returns false on errors.
func EmailDeep(ctx context.Context, check any, resolver EmailResolver) bool {
	valid, _ := EmailDeepResult(ctx, check, resolver)
	return valid
}

// EmailDeepResult checks MX records, falling back to IPv4 on absent MX records.
// Absolute DNS names prevent search-suffix matches. Resolver failures other than
// not-found are errors. Resolvers must honor context cancellation.
func EmailDeepResult(ctx context.Context, check any, resolver EmailResolver) (bool, error) {
	if !Email(check) {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, EmailLookupTimeout)
	defer cancel()
	host := strings.TrimSuffix(strings.SplitN(check.(string), "@", 2)[1], "\n")
	host = strings.TrimSuffix(host, ".") + "."
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	mx, err := resolver.LookupMX(ctx, host)
	if err != nil && !dnsNotFound(err) {
		return false, err
	}
	if len(mx) != 0 && err == nil {
		return true, nil
	}
	ips, err := resolver.LookupIP(ctx, "ip4", host)
	if err != nil && !dnsNotFound(err) {
		return false, err
	}
	return err == nil && len(ips) != 0, nil
}

func dnsNotFound(err error) bool {
	var dns *net.DNSError
	return errors.As(err, &dns) && dns.IsNotFound
}
