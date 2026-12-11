package cakehttp

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

var (
	// ErrInvalidMethod is returned by WithValidatedMethod for invalid HTTP method tokens.
	ErrInvalidMethod = errors.New("unsupported HTTP method")
	// ErrInvalidProtocolVersion is returned by WithProtocolVersion for unsupported versions.
	ErrInvalidProtocolVersion = errors.New("unsupported protocol version")
	// ErrUnknownDetector is returned by Is/IsAny/IsAll when no detector is registered for a type.
	ErrUnknownDetector = errors.New("no detector set for type")
	// ErrInvalidFilterArgs is returned by FilteredQueryParams when both only and exclude are supplied.
	ErrInvalidFilterArgs = errors.New("specify either `$only` or `$exclude`, not both")
	// ErrEmulatedAttribute is returned by WithoutAttributeStrict for required CakePHP attributes.
	ErrEmulatedAttribute = errors.New("cannot unset required CakePHP attribute")

	validMethodRe   = regexp.MustCompile(`(?i)^[!#$%&'*+.^_` + "`" + `|~0-9a-z-]+$`)
	validProtocolRe = regexp.MustCompile(`^(1\.[01]|[23])$`)
	serverProtoRe   = regexp.MustCompile(`^HTTP/([\d.]+)$`)
)

// DetectorFunc is a custom request detector closure (ServerRequest::addDetector).
type DetectorFunc func(req *ServerRequest, args ...any) bool

// DetectorConfig defines a declarative request detector (env, header, accept, param).
type DetectorConfig struct {
	Env     string
	Header  map[string]any // value may be string or func(string) bool
	Accept  []string
	Exclude []string
	Param   string
	Value   string
	HasVal  bool
	Pattern string
	Options []string
}

var (
	detectorsMu sync.RWMutex
	detectors   = defaultDetectors()
)

func defaultDetectors() map[string]any {
	return map[string]any{
		"get":     DetectorConfig{Env: "REQUEST_METHOD", Value: "GET", HasVal: true},
		"post":    DetectorConfig{Env: "REQUEST_METHOD", Value: "POST", HasVal: true},
		"put":     DetectorConfig{Env: "REQUEST_METHOD", Value: "PUT", HasVal: true},
		"patch":   DetectorConfig{Env: "REQUEST_METHOD", Value: "PATCH", HasVal: true},
		"delete":  DetectorConfig{Env: "REQUEST_METHOD", Value: "DELETE", HasVal: true},
		"head":    DetectorConfig{Env: "REQUEST_METHOD", Value: "HEAD", HasVal: true},
		"options": DetectorConfig{Env: "REQUEST_METHOD", Value: "OPTIONS", HasVal: true},
		"https":   DetectorConfig{Env: "HTTPS", Options: []string{"1", "on"}},
		"ajax":    DetectorConfig{Env: "HTTP_X_REQUESTED_WITH", Value: "XMLHttpRequest", HasVal: true},
		"json":    DetectorConfig{Accept: []string{"application/json"}, Param: "_ext", Value: "json", HasVal: true},
		"xml":     DetectorConfig{Accept: []string{"application/xml", "text/xml"}, Exclude: []string{"text/html"}, Param: "_ext", Value: "xml", HasVal: true},
	}
}

// AddDetector registers a custom detector (DetectorFunc or DetectorConfig) by
// case-insensitive name, porting ServerRequest::addDetector.
func AddDetector(name string, detector any) {
	name = strings.ToLower(name)
	detectorsMu.Lock()
	defer detectorsMu.Unlock()
	if fn, ok := detector.(func(*ServerRequest, ...any) bool); ok {
		detectors[name] = DetectorFunc(fn)
		return
	}
	if fn, ok := detector.(DetectorFunc); ok {
		detectors[name] = fn
		return
	}
	if cfg, ok := detector.(DetectorConfig); ok {
		if cfg.Value != "" {
			cfg.HasVal = true
		}
		if existing, ok := detectors[name].(DetectorConfig); ok && len(cfg.Options) > 0 {
			merged := existing
			if cfg.Env != "" {
				merged.Env = cfg.Env
			}
			if cfg.Param != "" {
				merged.Param = cfg.Param
			}
			merged.Options = append(slices.Clone(existing.Options), cfg.Options...)
			detectors[name] = merged
			return
		}
		detectors[name] = cfg
	}
}

// ResetDetectors restores the default ServerRequest detectors.
func ResetDetectors() {
	detectorsMu.Lock()
	defer detectorsMu.Unlock()
	detectors = defaultDetectors()
}

// Is evaluates the named detector against r, porting ServerRequest::is($type, ...$args).
func (r *ServerRequest) Is(typeName string, args ...any) (bool, error) {
	key := strings.ToLower(typeName)
	detectorsMu.RLock()
	det, ok := detectors[key]
	detectorsMu.RUnlock()
	if !ok {
		return false, fmt.Errorf("%w: no detector set for type `%s`", ErrUnknownDetector, key)
	}
	switch d := det.(type) {
	case DetectorFunc:
		return d(r, args...), nil
	case DetectorConfig:
		if d.Env != "" && r.matchEnvDetector(d) {
			return true, nil
		}
		if len(d.Header) > 0 && r.matchHeaderDetector(d) {
			return true, nil
		}
		if len(d.Accept) > 0 && r.matchAcceptDetector(d) {
			return true, nil
		}
		if d.Param != "" && r.matchParamDetector(d) {
			return true, nil
		}
		return false, nil
	default:
		return false, nil
	}
}

// IsAny reports whether r matches any of types (ServerRequest::is([...])).
func (r *ServerRequest) IsAny(types ...string) (bool, error) {
	for _, t := range types {
		ok, err := r.Is(t)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// IsAll reports whether r matches all of types (ServerRequest::isAll([...])).
func (r *ServerRequest) IsAll(types ...string) (bool, error) {
	for _, t := range types {
		ok, err := r.Is(t)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func (r *ServerRequest) matchEnvDetector(d DetectorConfig) bool {
	val, _ := r.Env(d.Env)
	if d.HasVal {
		return val == d.Value
	}
	if d.Pattern != "" {
		re, err := compilePHPPattern(d.Pattern)
		if err != nil {
			return false
		}
		return re.MatchString(val)
	}
	if len(d.Options) > 0 {
		if strings.EqualFold(d.Env, "HTTPS") {
			for _, opt := range d.Options {
				if strings.EqualFold(val, opt) {
					return true
				}
			}
			return false
		}
		re, err := regexp.Compile("(?i)" + strings.Join(d.Options, "|"))
		if err != nil {
			return false
		}
		return re.MatchString(val)
	}
	return false
}

func compilePHPPattern(p string) (*regexp.Regexp, error) {
	if len(p) >= 2 && (p[0] == '/' || p[0] == '#' || p[0] == '@') {
		delim := p[0]
		if last := strings.LastIndexByte(p[1:], delim); last >= 0 {
			body := p[1 : 1+last]
			flags := p[2+last:]
			prefix := ""
			if strings.Contains(flags, "i") {
				prefix += "(?i)"
			}
			return regexp.Compile(prefix + body)
		}
	}
	return regexp.Compile(p)
}

func (r *ServerRequest) matchHeaderDetector(d DetectorConfig) bool {
	for name, expected := range d.Header {
		val, ok := r.Env("HTTP_" + strings.ReplaceAll(strings.ToUpper(name), "-", "_"))
		if !ok {
			continue
		}
		switch exp := expected.(type) {
		case func(string) bool:
			return exp(val)
		case string:
			return val == exp
		default:
			return val == fmt.Sprint(exp)
		}
	}
	return false
}

func (r *ServerRequest) matchAcceptDetector(d DetectorConfig) bool {
	opts := slices.Clone(d.Accept)
	if len(d.Exclude) > 0 {
		opts = append(opts, d.Exclude...)
	}
	preferred := PreferredType(r, opts...)
	if preferred == "" {
		return false
	}
	if len(d.Exclude) > 0 && slices.Contains(d.Exclude, preferred) {
		return false
	}
	return true
}

func (r *ServerRequest) matchParamDetector(d DetectorConfig) bool {
	v := r.Param(d.Param)
	if v == nil {
		return false
	}
	s := fmt.Sprint(v)
	if d.HasVal {
		return s == d.Value
	}
	if len(d.Options) > 0 {
		return slices.Contains(d.Options, s)
	}
	return false
}

// ContentType returns the request's Content-Type header (ServerRequest::contentType).
func (r *ServerRequest) ContentType() string {
	if ct, ok := r.Env("CONTENT_TYPE"); ok && ct != "" {
		return ct
	}
	if ct, ok := r.Env("HTTP_CONTENT_TYPE"); ok && ct != "" {
		return ct
	}
	return r.r.Header.Get("Content-Type")
}

// ServerParams returns a copy of the request's environment/server map.
func (r *ServerRequest) ServerParams() map[string]any {
	return cloneAnyMap(r.env)
}

// Env reads a case-insensitive environment/server parameter (ServerRequest::getEnv),
// falling back to HTTP headers, request method, and os.LookupEnv.
func (r *ServerRequest) Env(key string) (string, bool) {
	k := strings.ToUpper(key)
	if r.env != nil {
		if raw, exists := r.env[k]; exists {
			if raw == nil {
				return "", false
			}
			switch v := raw.(type) {
			case string:
				return v, true
			case []string:
				return strings.Join(v, ", "), true
			default:
				return fmt.Sprint(v), true
			}
		}
	}
	switch k {
	case "REQUEST_METHOD":
		return r.originalMethod, r.originalMethod != ""
	case "HTTP_HOST":
		if r.r.Host != "" {
			return r.r.Host, true
		}
	case "CONTENT_TYPE":
		if v := r.r.Header.Get("Content-Type"); v != "" {
			return v, true
		}
	case "CONTENT_LENGTH":
		if v := r.r.Header.Get("Content-Length"); v != "" {
			return v, true
		}
	case "HTTPS":
		if r.r.TLS != nil {
			return "on", true
		}
	default:
		if strings.HasPrefix(k, "HTTP_") {
			hdr := strings.ReplaceAll(strings.TrimPrefix(k, "HTTP_"), "_", "-")
			if vals := r.r.Header.Values(hdr); len(vals) > 0 {
				return strings.Join(vals, ", "), true
			}
		}
	}
	if v, ok := os.LookupEnv(k); ok {
		return v, true
	}
	return "", false
}

// EnvOr returns Env(key) or def when absent.
func (r *ServerRequest) EnvOr(key, def string) string {
	if v, ok := r.Env(key); ok {
		return v
	}
	return def
}

// WithEnv returns a copy with environment key set to value (ServerRequest::withEnv).
func (r *ServerRequest) WithEnv(key, value string) *ServerRequest {
	c := r.cloneWithHTTPRequest()
	k := strings.ToUpper(key)
	if c.env == nil {
		c.env = map[string]any{}
	} else {
		c.env = cloneAnyMap(c.env)
	}
	c.env[k] = value
	switch k {
	case "REQUEST_METHOD":
		c.originalMethod = value
		c.method = strings.ToUpper(value)
		c.r.Method = value
	case "HTTP_HOST":
		c.r.Host = value
		c.r.Header.Set("Host", value)
	case "CONTENT_TYPE":
		c.r.Header.Set("Content-Type", value)
	case "CONTENT_LENGTH":
		c.r.Header.Set("Content-Length", value)
	case "HTTPS":
		if value != "" && !strings.EqualFold(value, "off") {
			c.r.URL.Scheme = "https"
		} else {
			c.r.URL.Scheme = "http"
		}
	default:
		if strings.HasPrefix(k, "HTTP_") {
			hdr := strings.ReplaceAll(strings.TrimPrefix(k, "HTTP_"), "_", "-")
			c.r.Header.Set(hdr, value)
		}
	}
	return c
}

func (r *ServerRequest) cloneWithHTTPRequest() *ServerRequest {
	c := *r
	r2 := r.r.Clone(r.r.Context())
	c.r = r2
	return &c
}

func applyEnvHeadersToHTTPRequest(r *http.Request, env map[string]any) {
	for k, raw := range env {
		if raw == nil {
			continue
		}
		var vals []string
		switch v := raw.(type) {
		case string:
			vals = []string{v}
		case []string:
			vals = v
		default:
			vals = []string{fmt.Sprint(v)}
		}
		switch {
		case k == "HTTP_HOST":
			if len(vals) > 0 {
				r.Host = vals[0]
				r.Header["Host"] = slices.Clone(vals)
			}
		case k == "CONTENT_TYPE":
			r.Header["Content-Type"] = slices.Clone(vals)
		case k == "CONTENT_LENGTH":
			r.Header["Content-Length"] = slices.Clone(vals)
		case strings.HasPrefix(k, "HTTP_"):
			hdr := http.CanonicalHeaderKey(strings.ReplaceAll(strings.TrimPrefix(k, "HTTP_"), "_", "-"))
			r.Header[hdr] = slices.Clone(vals)
		}
	}
}

func normalizeEnvHeaderKey(name string) string {
	upper := strings.ReplaceAll(strings.ToUpper(name), "-", "_")
	if upper == "CONTENT_LENGTH" || upper == "CONTENT_TYPE" {
		return upper
	}
	return "HTTP_" + upper
}

// Headers returns a copy of all HTTP headers on the request (PSR-7 getHeaders).
func (r *ServerRequest) Headers() http.Header {
	return r.r.Header.Clone()
}

// HasHeader reports whether header name is present (case-insensitive).
func (r *ServerRequest) HasHeader(name string) bool {
	return len(r.r.Header.Values(name)) > 0
}

// Header returns all values of header name (case-insensitive), or an empty slice.
func (r *ServerRequest) Header(name string) []string {
	vals := r.r.Header.Values(name)
	if vals == nil {
		return []string{}
	}
	return slices.Clone(vals)
}

// WithHeader returns a copy with header name replaced by values (PSR-7 withHeader).
func (r *ServerRequest) WithHeader(name string, values ...string) *ServerRequest {
	c := r.cloneWithHTTPRequest()
	c.r.Header[http.CanonicalHeaderKey(name)] = slices.Clone(values)
	if strings.EqualFold(name, "Host") && len(values) > 0 {
		c.r.Host = values[0]
	}
	c.env = cloneAnyMap(c.env)
	if len(values) == 1 {
		c.env[normalizeEnvHeaderKey(name)] = values[0]
	} else {
		c.env[normalizeEnvHeaderKey(name)] = slices.Clone(values)
	}
	return c
}

// WithAddedHeader returns a copy with values appended to header name (PSR-7 withAddedHeader).
func (r *ServerRequest) WithAddedHeader(name string, values ...string) *ServerRequest {
	c := r.cloneWithHTTPRequest()
	canon := http.CanonicalHeaderKey(name)
	existing := slices.Clone(c.r.Header[canon])
	existing = append(existing, values...)
	c.r.Header[canon] = existing
	c.env = cloneAnyMap(c.env)
	c.env[normalizeEnvHeaderKey(name)] = slices.Clone(existing)
	return c
}

// WithoutHeader returns a copy without header name (PSR-7 withoutHeader).
func (r *ServerRequest) WithoutHeader(name string) *ServerRequest {
	c := r.cloneWithHTTPRequest()
	c.r.Header.Del(name)
	if strings.EqualFold(name, "Host") {
		c.r.Host = ""
	}
	c.env = cloneAnyMap(c.env)
	delete(c.env, normalizeEnvHeaderKey(name))
	return c
}

// WithValidatedMethod validates method as an RFC 7230 token and returns a copy,
// porting ServerRequest::withMethod.
func (r *ServerRequest) WithValidatedMethod(method string) (*ServerRequest, error) {
	if !validMethodRe.MatchString(method) {
		return nil, fmt.Errorf("%w: unsupported HTTP method `%s` provided", ErrInvalidMethod, method)
	}
	return r.WithEnv("REQUEST_METHOD", method), nil
}

// ProtocolVersion returns the HTTP protocol version (e.g. "1.1", "1.0", "2", "3").
func (r *ServerRequest) ProtocolVersion() string {
	if r.protocol != "" {
		return r.protocol
	}
	if sp, ok := r.Env("SERVER_PROTOCOL"); ok {
		if m := serverProtoRe.FindStringSubmatch(sp); len(m) == 2 {
			return m[1]
		}
	}
	if r.r.ProtoMajor > 0 {
		if r.r.ProtoMajor >= 2 && r.r.ProtoMinor == 0 {
			return strconv.Itoa(r.r.ProtoMajor)
		}
		return fmt.Sprintf("%d.%d", r.r.ProtoMajor, r.r.ProtoMinor)
	}
	return "1.1"
}

// WithProtocolVersion validates version ("1.0", "1.1", "2", "3") and returns a copy.
func (r *ServerRequest) WithProtocolVersion(version string) (*ServerRequest, error) {
	if !validProtocolRe.MatchString(version) {
		return nil, fmt.Errorf("%w: unsupported protocol version `%s` provided", ErrInvalidProtocolVersion, version)
	}
	c := *r
	c.protocol = version
	return &c, nil
}

// Referer returns the HTTP Referer, stripped to a local path when local is true
// (default) or raw when local is false, porting ServerRequest::referer.
func (r *ServerRequest) Referer(local ...bool) string {
	isLocal := true
	if len(local) > 0 {
		isLocal = local[0]
	}
	ref, _ := r.Env("HTTP_REFERER")
	fullBase, _ := core.AppConfig().Read("App.fullBaseUrl").(string)
	webroot := r.webroot
	if webroot == "" {
		webroot = "/"
	}
	base := fullBase + webroot
	if ref == "" || base == "" {
		return ""
	}
	if isLocal && strings.HasPrefix(ref, base) {
		rel := ref[len(base):]
		if rel == "" || strings.HasPrefix(rel, "//") {
			return "/"
		}
		if !strings.HasPrefix(rel, "/") {
			return "/" + rel
		}
		return rel
	}
	if isLocal {
		return ""
	}
	return ref
}

func (r *ServerRequest) hostName() string {
	h := r.Host()
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "[") {
		if end := strings.IndexByte(h, ']'); end >= 0 {
			return h[:end+1]
		}
		return h
	}
	if colon := strings.LastIndexByte(h, ':'); colon >= 0 {
		return h[:colon]
	}
	return h
}

func isIPHost(host string) bool {
	if strings.HasPrefix(host, "[") {
		return true
	}
	return net.ParseIP(host) != nil
}

// Domain returns the host's domain name keeping tldLength TLD segments (default 1),
// stripping ports and keeping IP addresses whole (ServerRequest::domain).
func (r *ServerRequest) Domain(tldLength ...int) string {
	tld := 1
	if len(tldLength) > 0 {
		tld = tldLength[0]
	}
	host := r.hostName()
	if host == "" {
		return ""
	}
	if isIPHost(host) {
		return host
	}
	segs := strings.Split(host, ".")
	need := tld + 1
	if len(segs) <= need {
		return host
	}
	return strings.Join(segs[len(segs)-need:], ".")
}

// Subdomains returns the subdomain labels of the host (ServerRequest::subdomains).
func (r *ServerRequest) Subdomains(tldLength ...int) []string {
	tld := 1
	if len(tldLength) > 0 {
		tld = tldLength[0]
	}
	host := r.hostName()
	if host == "" || isIPHost(host) {
		return []string{}
	}
	segs := strings.Split(host, ".")
	need := tld + 1
	if len(segs) <= need {
		return []string{}
	}
	return slices.Clone(segs[:len(segs)-need])
}

// AcceptedTypes returns all MIME types from the Accept header in preference order
// (ServerRequest::accepts() with no argument).
func (r *ServerRequest) AcceptedTypes() []string {
	var out []string
	for _, g := range ParseAcceptHeader(r) {
		out = append(out, g.Values...)
	}
	return out
}

// AcceptsType reports whether the client accepts contentType (ServerRequest::accepts($type)).
func (r *ServerRequest) AcceptsType(contentType string) bool {
	return PreferredType(r, contentType) != ""
}

// AcceptedLanguages returns the accepted languages in preference order.
func (r *ServerRequest) AcceptedLanguages() []string {
	return AcceptedLanguages(r)
}

// AcceptLanguage reports whether the client accepts language.
func (r *ServerRequest) AcceptLanguage(language string) bool {
	return AcceptLanguage(r, language)
}

// QueryParams returns the request's query parameters as a nested map (PSR-7 getQueryParams).
func (r *ServerRequest) QueryParams() map[string]any {
	if r.queryParams != nil {
		return cloneAnyMap(r.queryParams)
	}
	out := make(map[string]any, len(r.query))
	for k, vals := range r.query {
		if len(vals) == 1 {
			out[k] = vals[0]
		} else if len(vals) > 1 {
			out[k] = slices.Clone(vals)
		}
	}
	return out
}

// GetQuery reads a dot-separated query parameter or returns def if absent
// (ServerRequest::getQuery). Empty path returns all query parameters.
func (r *ServerRequest) GetQuery(path string, def ...any) any {
	var d any
	if len(def) > 0 {
		d = def[0]
	}
	qp := r.QueryParams()
	if path == "" {
		return qp
	}
	return cakehash.Get(qp, path, d)
}

// WithQueryParams returns a copy with query parameters replaced (PSR-7 withQueryParams).
func (r *ServerRequest) WithQueryParams(params map[string]any) *ServerRequest {
	c := *r
	c.queryParams = cloneAnyMap(params)
	c.syncQueryValues()
	return &c
}

func (r *ServerRequest) syncQueryValues() {
	vals := url.Values{}
	for k, v := range r.queryParams {
		switch x := v.(type) {
		case string:
			vals.Set(k, x)
		case []string:
			vals[k] = slices.Clone(x)
		case nil:
		default:
			vals.Set(k, fmt.Sprint(x))
		}
	}
	r.query = vals
}

// FilteredQueryParams returns query params filtered by only OR exclude
// (ServerRequest::getFilteredQueryParams).
func (r *ServerRequest) FilteredQueryParams(only, exclude []string) (map[string]any, error) {
	if len(only) > 0 && len(exclude) > 0 {
		return nil, ErrInvalidFilterArgs
	}
	params := r.QueryParams()
	if len(only) > 0 {
		out := make(map[string]any, len(only))
		for _, k := range only {
			if v, ok := params[k]; ok {
				out[k] = v
			}
		}
		return out, nil
	}
	if len(exclude) > 0 {
		for _, k := range exclude {
			delete(params, k)
		}
	}
	return params, nil
}

// Param reads a routing parameter by dotted path, returning def if absent
// (ServerRequest::getParam).
func (r *ServerRequest) Param(name string, def ...any) any {
	var d any
	if len(def) > 0 {
		d = def[0]
	}
	if r.params != nil {
		if v := cakehash.Get(r.params, name, nil); v != nil {
			return v
		}
	}
	if attr, ok := r.attributes["params"]; ok {
		if m, ok := attr.(map[string]any); ok {
			if v := cakehash.Get(m, name, nil); v != nil {
				return v
			}
		}
		if g, ok := attr.(interface{ Get(string) (string, bool) }); ok {
			if v, found := g.Get(name); found {
				return v
			}
		}
	}
	return d
}

// WithParam returns a copy with routing parameter name set to value
// (ServerRequest::withParam), supporting dotted paths.
func (r *ServerRequest) WithParam(name string, value any) *ServerRequest {
	c := *r
	if c.params == nil {
		c.params = defaultParamsMap()
	} else {
		c.params = cloneAnyMap(c.params)
	}
	if !strings.Contains(name, ".") {
		c.params[name] = value
	} else {
		setDottedMapPath(c.params, name, value)
	}
	return &c
}

func defaultParamsMap() map[string]any {
	return map[string]any{
		"plugin":     nil,
		"controller": nil,
		"action":     nil,
		"_ext":       nil,
		"pass":       []any{},
	}
}

// DataOr returns the parsed body value at dotted path, or def if absent.
func (r *ServerRequest) DataOr(path string, def any) any {
	if path == "" {
		return r.ParsedBody()
	}
	if v := r.Data(path); v != nil {
		return v
	}
	return def
}

// GetCookie returns the cookie value for key or def when not present.
func (r *ServerRequest) GetCookie(key string, def ...string) string {
	if v, ok := r.Cookie(key); ok {
		return v
	}
	if len(def) > 0 {
		return def[0]
	}
	return ""
}

// CookieCollection returns a CookieCollection built from the request's cookies.
func (r *ServerRequest) CookieCollection() *CookieCollection {
	return CreateCookieCollectionFromServerRequest(r)
}

// WithCookieCollection returns a copy whose cookies come from cc.
func (r *ServerRequest) WithCookieCollection(cc *CookieCollection) *ServerRequest {
	m := map[string]string{}
	if cc != nil {
		for c := range cc.Iter() {
			m[c.Name()] = c.ScalarValue()
		}
	}
	return r.WithCookies(m)
}

// Attributes returns all attributes including CakePHP's emulated attributes
// (params, webroot, base, here).
func (r *ServerRequest) Attributes() map[string]any {
	out := maps.Clone(r.attributes)
	if out == nil {
		out = map[string]any{}
	}
	if _, ok := out["params"]; !ok {
		if r.params != nil {
			out["params"] = cloneAnyMap(r.params)
		} else {
			out["params"] = defaultParamsMap()
		}
	}
	if _, ok := out["webroot"]; !ok {
		out["webroot"] = r.webroot
	}
	if _, ok := out["base"]; !ok {
		out["base"] = r.base
	}
	if _, ok := out["here"]; !ok {
		out["here"] = r.base + r.Path()
	}
	return out
}

// GetAttribute returns the attribute value (including emulated attributes) or
// def when not set.
func (r *ServerRequest) GetAttribute(name string, def ...any) any {
	var d any
	if len(def) > 0 {
		d = def[0]
	}
	switch name {
	case "session":
		return r.session
	case "flash":
		return r.flash
	case "webroot":
		if v, ok := r.attributes["webroot"]; ok {
			return v
		}
		return r.webroot
	case "base":
		if v, ok := r.attributes["base"]; ok {
			return v
		}
		return r.base
	case "params":
		if v, ok := r.attributes["params"]; ok {
			return v
		}
		if r.params != nil {
			return r.params
		}
		return defaultParamsMap()
	case "here":
		return r.base + r.Path()
	}
	if v, ok := r.attributes[name]; ok {
		return v
	}
	return d
}

var emulatedAttributes = []string{"session", "flash", "webroot", "base", "params", "here"}

// WithoutAttributeStrict removes name or returns ErrEmulatedAttribute if name
// is one of CakePHP's required emulated attributes.
func (r *ServerRequest) WithoutAttributeStrict(name string) (*ServerRequest, error) {
	if slices.Contains(emulatedAttributes, name) {
		return nil, fmt.Errorf("%w: you cannot unset '%s'; it is a required CakePHP attribute", ErrEmulatedAttribute, name)
	}
	return r.WithoutAttribute(name), nil
}

// UploadedFiles returns a copy of the request's uploaded files map.
func (r *ServerRequest) UploadedFiles() map[string]any {
	return cloneAnyMap(r.uploadedFiles)
}

// UploadedFile returns the *UploadedFile at dotted path, or nil.
func (r *ServerRequest) UploadedFile(path string) *UploadedFile {
	if r.uploadedFiles == nil {
		return nil
	}
	v := cakehash.Get(r.uploadedFiles, path, nil)
	uf, _ := v.(*UploadedFile)
	return uf
}

// WithUploadedFiles validates that every leaf is an *UploadedFile and returns
// a copy of the request with the uploaded files replaced.
func (r *ServerRequest) WithUploadedFiles(files map[string]any) (*ServerRequest, error) {
	if err := validateUploadedFilesMap(files, ""); err != nil {
		return nil, err
	}
	c := *r
	c.uploadedFiles = cloneAnyMap(files)
	return &c, nil
}

// Body returns the request body as a *Stream (PSR-7 getBody).
func (r *ServerRequest) Body() *Stream {
	if r.body != nil {
		return r.body
	}
	if r.r.Body != nil {
		s, _ := NewStreamFromReader(r.r.Body)
		return s
	}
	return NewStream("")
}

// WithBody returns a copy with body set as the request's stream (PSR-7 withBody).
func (r *ServerRequest) WithBody(body *Stream) *ServerRequest {
	c := r.cloneWithHTTPRequest()
	c.body = body
	if body != nil {
		c.r.Body = io.NopCloser(strings.NewReader(body.String()))
	}
	return c
}

// URI returns a copy of the request's *url.URL (PSR-7 getUri).
func (r *ServerRequest) URI() *url.URL {
	if r.r.URL == nil {
		return &url.URL{Scheme: "http", Host: "localhost", Path: "/"}
	}
	u := *r.r.URL
	if u.Scheme == "" {
		u.Scheme = r.Scheme()
	}
	return &u
}

// WithURI returns a copy with the URI updated (PSR-7 withUri). Unless
// preserveHost is true and a Host header already exists, Host is updated from u.
func (r *ServerRequest) WithURI(u *url.URL, preserveHost ...bool) *ServerRequest {
	preserve := len(preserveHost) > 0 && preserveHost[0]
	c := r.cloneWithHTTPRequest()
	cp := *u
	c.r.URL = &cp
	if preserve && r.HasHeader("Host") {
		return c
	}
	if cp.Host != "" {
		c.r.Host = cp.Host
		c.r.Header.Set("Host", cp.Host)
		c.env = cloneAnyMap(c.env)
		c.env["HTTP_HOST"] = cp.Host
	}
	return c
}

// WithRequestTarget returns a copy with an explicit request-target override.
func (r *ServerRequest) WithRequestTarget(target string) *ServerRequest {
	c := *r
	t := target
	c.requestTarget = &t
	return &c
}

func setDottedMapPath(m map[string]any, path string, value any) {
	parts := strings.Split(path, ".")
	cur := m
	for i := 0; i < len(parts)-1; i++ {
		next, ok := cur[parts[i]].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[parts[i]] = next
		}
		cur = next
	}
	cur[parts[len(parts)-1]] = value
}

func deleteDottedMapPath(m map[string]any, path string) {
	parts := strings.Split(path, ".")
	cur := m
	for i := 0; i < len(parts)-1; i++ {
		next, ok := cur[parts[i]].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
	delete(cur, parts[len(parts)-1])
}
