// Package core holds what every other gocake package builds on: configuration
// helpers such as DSN parsing.
package core

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalidDSN is wrapped by every error ParseDSN returns.
var ErrInvalidDSN = errors.New("invalid DSN")

// dsnPattern is CakePHP's DSN regular expression. Every part is optional
// except the scheme; the underscore groups say whether a part was present at
// all, so that "user:@host" keeps an empty password while "user@host" has none.
var dsnPattern = regexp.MustCompile(`^` +
	`(?P<_scheme>(?P<scheme>[\w\\]+)://)` +
	`(?P<_username>(?P<username>.*?)(?P<_password>:(?P<password>.*?))?@)?` +
	`(?P<_host>(?P<host>\[[^\]]+\]|[^?#/:@]+)(?P<_port>:(?P<port>\d+))?)?` +
	`(?P<_path>(?P<path>/[^?#]*))?` +
	`(?P<_query>\?(?P<query>[^#]*))?` +
	`(?P<_fragment>#(?P<fragment>.*))?` +
	`$`)

// The credentials of a DSN, in its user-info, shorthand host/user, or query arguments.
var (
	dsnUserInfoPassword = regexp.MustCompile(`^([^:/?#]*://[^:@/?#]*:)[^/?#]*@`)
	dsnQuerySecret      = regexp.MustCompile(`(?i)([?&](?:password|api_?key|token|server_?token|secret)(?:\[[^\]=&#]*\])*=)[^&#]*`)
	dsnShorthandToken   = regexp.MustCompile(`(?i)^((?:resend|sendgrid|postmark)://)(?:([^:@/?#]+)@|([^/?#:@]+))`)
)

func isCanonicalHTTPMailerHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "api.resend.com", "api.sendgrid.com", "api.postmarkapp.com":
		return true
	default:
		return false
	}
}

// redactDSN hides passwords, API keys, tokens, secrets, and shorthand mailer
// credentials in dsn so that an error about a malformed DSN can be logged
// safely. m is dsnPattern's submatch index of dsn, or nil when dsn did not
// match: when it matched, the password group is cut out by position, since a
// password may hold "/", "?" or "#".
func redactDSN(dsn string, m []int) string {
	if i := dsnPattern.SubexpIndex("password"); m != nil && m[2*i] >= 0 {
		dsn = dsn[:m[2*i]] + "*****" + dsn[m[2*i+1]:]
	} else {
		dsn = dsnUserInfoPassword.ReplaceAllString(dsn, "${1}*****@")
	}
	if sm := dsnShorthandToken.FindStringSubmatchIndex(dsn); sm != nil {
		if sm[4] >= 0 {
			dsn = dsn[:sm[4]] + "*****" + dsn[sm[5]:]
		} else if sm[6] >= 0 && !isCanonicalHTTPMailerHost(dsn[sm[6]:sm[7]]) {
			dsn = dsn[:sm[6]] + "*****" + dsn[sm[7]:]
		}
	}
	return dsnQuerySecret.ReplaceAllString(dsn, "${1}*****")
}

// ParseDSN turns a DSN URL such as "mysql://user:pass@host:3306/db?log=1"
// into a configuration map, the way CakePHP's StaticConfigTrait::parseDsn
// does. The keys are scheme, username, password, host, port, path, fragment
// and every query-string argument; query arguments win over URL parts. The
// username and password in user-info are percent-decoded with
// url.PathUnescape (deviation from CakePHP, which leaves them raw), keeping
// "+" literal. The query values "true", "false" and "null" become true,
// false and nil, and "a[]=x&a[]=y" becomes a list as PHP's parse_str makes
// it.
//
// Unless the query names a className, className is classMap[scheme], or the
// scheme itself when the map has no entry. The port is an int.
//
// An empty DSN gives an empty map and no error.
func ParseDSN(dsn string, classMap map[string]string) (map[string]any, error) {
	if dsn == "" {
		return map[string]any{}, nil
	}
	m := dsnPattern.FindStringSubmatchIndex(dsn)
	if m == nil {
		return nil, fmt.Errorf("%w: the DSN string `%s` could not be parsed", ErrInvalidDSN, redactDSN(dsn, m))
	}
	names := dsnPattern.SubexpNames()
	group := func(name string) (string, bool) {
		i := dsnPattern.SubexpIndex(name)
		if m[2*i] < 0 {
			return "", false
		}
		return dsn[m[2*i]:m[2*i+1]], true
	}
	parsed := map[string]any{}
	query := ""
	for _, name := range names {
		if name == "" || strings.HasPrefix(name, "_") {
			continue
		}
		v, _ := group(name)
		outer, _ := group("_" + name)
		if v == "" && outer == "" {
			continue
		}
		switch name {
		case "query":
			query = v
		case "port":
			port, err := strconv.Atoi(v)
			if err != nil || port > 65535 {
				return nil, fmt.Errorf("%w: the DSN string `%s` has an invalid port", ErrInvalidDSN, redactDSN(dsn, m))
			}
			parsed[name] = port
		case "username", "password":
			decoded, err := url.PathUnescape(v)
			if err != nil {
				return nil, fmt.Errorf("%w: the DSN string `%s` has an invalid percent-escape in %s", ErrInvalidDSN, redactDSN(dsn, m), name)
			}
			parsed[name] = decoded
		default:
			parsed[name] = v
		}
	}

	args, err := parseQueryString(query)
	if err != nil {
		return nil, fmt.Errorf("%w: the DSN string `%s` could not be parsed: %w", ErrInvalidDSN, redactDSN(dsn, m), err)
	}
	for k, v := range args {
		if s, ok := v.(string); ok {
			switch s {
			case "true":
				v = true
			case "false":
				v = false
			case "null":
				v = nil
			}
		}
		parsed[k] = v
	}

	if Empty(parsed["className"]) {
		scheme, _ := parsed["scheme"].(string)
		parsed["className"] = scheme
		if class, ok := classMap[scheme]; ok {
			parsed["className"] = class
		}
	}
	return parsed, nil
}

// Empty reports whether v is what PHP's empty() treats as empty: nil, "",
// "0", false, 0 and empty lists and maps. Configuration code uses it where
// CakePHP tests a setting with empty().
func Empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == "" || x == "0"
	case bool:
		return !x
	case int:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// maxQueryArgs bounds the work a hostile query string can cause.
const maxQueryArgs = 1000

// parseQueryString decodes a query string as PHP's parse_str does: "+" and
// percent escapes are decoded, dots and spaces in top-level names become
// underscores, "a[]=x" appends to a list and "a[k]=x" sets a key of a map.
// Later values replace earlier ones.
func parseQueryString(query string) (map[string]any, error) {
	out := map[string]any{}
	if query == "" {
		return out, nil
	}
	pairs := strings.Split(query, "&")
	if len(pairs) > maxQueryArgs {
		return nil, fmt.Errorf("more than %d query arguments", maxQueryArgs)
	}
	for _, pair := range pairs {
		if pair == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			return nil, err
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			return nil, err
		}
		path := splitQueryKey(key)
		if path == nil {
			continue
		}
		assignQueryValue(out, path, value)
	}
	return out, nil
}

// splitQueryKey splits "a[b][]" into ["a", "b", ""]. Leading spaces are
// stripped from the key name, and dots, spaces and an unclosed "[" in the
// top-level name become underscores, as PHP's parse_str does.
func splitQueryKey(key string) []string {
	key = strings.TrimLeft(key, " ")
	base, rest, found := strings.Cut(key, "[")
	if !found || !strings.Contains(rest, "]") {
		base = strings.ReplaceAll(key, "[", "_")
		rest = ""
	} else {
		rest = "[" + rest
	}
	base = strings.NewReplacer(".", "_", " ", "_").Replace(base)
	if base == "" {
		return nil
	}
	path := []string{base}
	for strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end < 0 {
			break
		}
		path = append(path, rest[1:end])
		rest = rest[end+1:]
	}
	return path
}

// assignQueryValue stores value at path inside m, creating lists and maps.
func assignQueryValue(m map[string]any, path []string, value string) {
	if len(path) == 1 {
		m[path[0]] = value
		return
	}
	next := path[1]
	if next == "" {
		if existing, isMap := m[path[0]].(map[string]any); isMap {
			idx := strconv.FormatInt(nextIntKey(existing), 10)
			if len(path) == 2 {
				existing[idx] = value
				return
			}
			child := map[string]any{}
			assignQueryValue(child, path[2:], value)
			existing[idx] = child
			return
		}
		list, _ := m[path[0]].([]any)
		if len(path) == 2 {
			m[path[0]] = append(list, value)
			return
		}
		child := map[string]any{}
		assignQueryValue(child, path[2:], value)
		m[path[0]] = append(list, child)
		return
	}
	child, ok := m[path[0]].(map[string]any)
	if !ok {
		child = map[string]any{}
		if list, isList := m[path[0]].([]any); isList {
			for i, v := range list {
				child[strconv.Itoa(i)] = v
			}
		}
		m[path[0]] = child
	}
	assignQueryValue(child, path[1:], value)
}
