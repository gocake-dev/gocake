package client

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

// Client event names matching Cake\Http\Client.
const (
	EventBeforeSend = "HttpClient.beforeSend"
	EventAfterSend  = "HttpClient.afterSend"
)

// Options holds per-request options for Client convenience methods.
type Options struct {
	Headers  any
	Cookies  map[string]string
	Type     string
	Auth     map[string]any
	NoAuth   bool
	Proxy    map[string]any
	Redirect int
	Timeout  any
	Extra    map[string]any
}

var (
	globalMockMu      sync.RWMutex
	globalMockAdapter *MockAdapter
)

// AddMockResponse registers a process-wide mock response checked before any
// network adapter is called, porting Client::addMockResponse().
func AddMockResponse(method, rawURL string, resp *Response, opts ...MockOptions) {
	globalMockMu.Lock()
	defer globalMockMu.Unlock()
	if globalMockAdapter == nil {
		globalMockAdapter = NewMockAdapter()
	}
	var match MockMatchFunc
	if len(opts) > 0 {
		match = opts[0].Match
	}
	req, err := NewRequest(rawURL, method, nil, nil)
	if err != nil {
		req = &Request{method: method, rawURI: rawURL, uri: &url.URL{}}
	}
	globalMockAdapter.AddResponse(req, resp, match)
}

// ClearMockResponses removes all process-wide mock responses, porting
// Client::clearMockResponses().
func ClearMockResponses() {
	globalMockMu.Lock()
	defer globalMockMu.Unlock()
	globalMockAdapter = nil
}

// Client is CakePHP 5's HTTP client ported to Go over net/http.
type Client struct {
	config  map[string]any
	adapter Adapter
	cookies *cakehttp.CookieCollection
	events  *event.Manager
}

func defaultClientConfig() map[string]any {
	return map[string]any{
		"auth":                 nil,
		"adapter":              nil,
		"host":                 nil,
		"port":                 nil,
		"scheme":               "http",
		"basePath":             "",
		"timeout":              30,
		"ssl_verify_peer":      true,
		"ssl_verify_peer_name": true,
		"ssl_verify_depth":     5,
		"ssl_verify_host":      true,
		"redirect":             false,
		"protocolVersion":      "1.1",
	}
}

// New creates a Client with optional configuration keys matching CakePHP's
// Client::$_defaultConfig (host, port, scheme, basePath, timeout, adapter,
// cookieJar, auth, proxy, headers, redirect, protocolVersion, ssl_*).
func New(configs ...map[string]any) *Client {
	cfg := defaultClientConfig()
	for _, c := range configs {
		for k, v := range c {
			cfg[k] = v
		}
	}

	var adapter Adapter
	if a, ok := cfg["adapter"].(Adapter); ok && a != nil {
		adapter = a
	} else {
		adapter = NewHTTPAdapter()
	}

	var cookies *cakehttp.CookieCollection
	if jar, ok := cfg["cookieJar"].(*cakehttp.CookieCollection); ok && jar != nil {
		cookies = jar
		delete(cfg, "cookieJar")
	} else {
		cookies = cakehttp.NewCookieCollection()
	}

	return &Client{
		config:  cfg,
		adapter: adapter,
		cookies: cookies,
		events:  event.NewManager(),
	}
}

// CreateFromURL creates a Client scoped to the scheme, host, port, and path of
// rawURL, porting Client::createFromUrl().
func CreateFromURL(rawURL string, configs ...map[string]any) (*Client, error) {
	if rawURL == "" || strings.HasSuffix(rawURL, "://") {
		return nil, fmt.Errorf("%w: String `%s` did not parse", ErrInvalidURL, rawURL)
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: String `%s` did not parse", ErrInvalidURL, rawURL)
	}
	if parsed.Scheme == "" || parsed.Hostname() == "" {
		return nil, fmt.Errorf("%w: The URL was parsed but did not contain a scheme or host", ErrInvalidURL)
	}

	urlCfg := map[string]any{
		"scheme": parsed.Scheme,
		"host":   parsed.Hostname(),
	}
	if p := parsed.Port(); p != "" {
		if portNum, convErr := strconv.Atoi(p); convErr == nil {
			urlCfg["port"] = portNum
		}
	}
	if parsed.Path != "" {
		urlCfg["basePath"] = parsed.Path
	}

	all := make([]map[string]any, 0, len(configs)+1)
	all = append(all, urlCfg)
	all = append(all, configs...)
	return New(all...), nil
}

// Config returns the entire configuration map when called with no arguments,
// or the value for key when one argument is passed.
func (c *Client) Config(key ...string) any {
	if len(key) == 0 {
		out := make(map[string]any, len(c.config))
		maps.Copy(out, c.config)
		return out
	}
	return c.config[key[0]]
}

// SetConfig merges updates into the client configuration and returns c.
func (c *Client) SetConfig(updates map[string]any) *Client {
	for k, v := range updates {
		if k == "adapter" {
			if a, ok := v.(Adapter); ok && a != nil {
				c.adapter = a
			}
		}
		if k == "cookieJar" {
			if jar, ok := v.(*cakehttp.CookieCollection); ok && jar != nil {
				c.cookies = jar
				continue
			}
		}
		c.config[k] = v
	}
	return c
}

// Cookies returns the client's CookieCollection jar.
func (c *Client) Cookies() *cakehttp.CookieCollection {
	return c.cookies
}

// AddCookie adds cookie to the client's cookie jar. Both domain and path must
// be non-empty.
func (c *Client) AddCookie(cookie *cakehttp.Cookie) error {
	if cookie == nil || cookie.Domain() == "" || cookie.Path() == "" {
		return fmt.Errorf("%w: cookie must have a domain and a path set", ErrInvalidCookie)
	}
	c.cookies = c.cookies.Add(cookie)
	return nil
}

// EventManager returns the client's event manager.
func (c *Client) EventManager() *event.Manager {
	if c.events == nil {
		c.events = event.NewManager()
	}
	return c.events
}

// SetEventManager replaces the client's event manager.
func (c *Client) SetEventManager(em *event.Manager) {
	c.events = em
}

// BuildURL builds a full URL from rawURL, optional query data (string, map,
// []Field, or cakehash.Container), and options (host, port, scheme, basePath,
// protocolRelative).
func (c *Client) BuildURL(rawURL string, query any, options map[string]any) string {
	hasQuery := !isEmptyQuery(query)
	if len(options) == 0 && !hasQuery {
		return rawURL
	}

	scheme := "http"
	if s, ok := strOpt(options, "scheme"); ok && s != "" {
		scheme = s
	}
	host, _ := strOpt(options, "host")
	basePath, _ := strOpt(options, "basePath")
	protocolRelative, _ := boolOpt(options, "protocolRelative")
	portStr := ""
	if rawPort, ok := options["port"]; ok && rawPort != nil {
		portStr = formatScalar(rawPort)
	}

	result := rawURL
	if hasQuery {
		sep := "?"
		if strings.Contains(result, "?") {
			sep = "&"
		}
		if qs, ok := query.(string); ok {
			result += sep + qs
		} else {
			result += sep + encodeQueryRFC3986(query)
		}
	}

	if protocolRelative && strings.HasPrefix(result, "//") {
		result = scheme + ":" + result
	}
	lower := strings.ToLower(result)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return result
	}

	out := scheme + "://" + host
	if portStr != "" {
		portNum, err := strconv.Atoi(portStr)
		isDefault := (scheme == "http" && portNum == 80) || (scheme == "https" && portNum == 443)
		if err == nil && portNum > 0 && !isDefault {
			out += ":" + portStr
		}
	}
	if basePath != "" {
		trimmed := strings.Trim(basePath, "/")
		if trimmed != "" {
			out += "/" + trimmed
		}
	}
	out += "/" + strings.TrimLeft(result, "/")
	return out
}

func isEmptyQuery(query any) bool {
	if query == nil {
		return true
	}
	switch q := query.(type) {
	case string:
		return q == ""
	case map[string]any:
		return len(q) == 0
	case map[string]string:
		return len(q) == 0
	case []Field:
		return len(q) == 0
	case cakehash.Container:
		for range cakehash.Each(q) {
			return false
		}
		return true
	}
	return false
}

func encodeQueryRFC3986(query any) string {
	var pairs []string
	var walk func(prefix string, val any)
	walk = func(prefix string, val any) {
		switch v := val.(type) {
		case []Field:
			for _, f := range v {
				k := f.Name
				if prefix != "" {
					k = prefix + "[" + k + "]"
				}
				walk(k, f.Value)
			}
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				key := k
				if prefix != "" {
					key = prefix + "[" + k + "]"
				}
				walk(key, v[k])
			}
		case map[string]string:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				key := k
				if prefix != "" {
					key = prefix + "[" + k + "]"
				}
				walk(key, v[k])
			}
		case []any:
			for i, item := range v {
				walk(prefix+"["+strconv.Itoa(i)+"]", item)
			}
		case []int:
			for i, item := range v {
				walk(prefix+"["+strconv.Itoa(i)+"]", item)
			}
		case []string:
			for i, item := range v {
				walk(prefix+"["+strconv.Itoa(i)+"]", item)
			}
		case cakehash.Container:
			for k, item := range cakehash.Each(v) {
				key := k
				if prefix != "" {
					key = prefix + "[" + k + "]"
				}
				walk(key, item)
			}
		default:
			pairs = append(pairs, utility.RawURLEncode(prefix)+"="+utility.RawURLEncode(formatScalar(v)))
		}
	}
	walk("", query)
	return strings.Join(pairs, "&")
}

// Get sends a GET request. data may be query parameters or a map containing
// "_content" for a GET request body.
func (c *Client) Get(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.GetContext(context.Background(), rawURL, data, opts...)
}

// GetContext sends a GET request using ctx.
func (c *Client) GetContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	var body any
	query := data
	if m, ok := data.(map[string]any); ok {
		if content, has := m["_content"]; has {
			body = content
			rest := make(map[string]any, len(m)-1)
			for k, v := range m {
				if k != "_content" {
					rest[k] = v
				}
			}
			query = rest
		}
	}
	fullURL := c.BuildURL(rawURL, query, merged)
	return c.doRequest(ctx, MethodGet, fullURL, body, merged)
}

// Post sends a POST request.
func (c *Client) Post(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.PostContext(context.Background(), rawURL, data, opts...)
}

// PostContext sends a POST request using ctx.
func (c *Client) PostContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	fullURL := c.BuildURL(rawURL, nil, merged)
	return c.doRequest(ctx, MethodPost, fullURL, data, merged)
}

// Put sends a PUT request.
func (c *Client) Put(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.PutContext(context.Background(), rawURL, data, opts...)
}

// PutContext sends a PUT request using ctx.
func (c *Client) PutContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	fullURL := c.BuildURL(rawURL, nil, merged)
	return c.doRequest(ctx, MethodPut, fullURL, data, merged)
}

// Patch sends a PATCH request.
func (c *Client) Patch(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.PatchContext(context.Background(), rawURL, data, opts...)
}

// PatchContext sends a PATCH request using ctx.
func (c *Client) PatchContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	fullURL := c.BuildURL(rawURL, nil, merged)
	return c.doRequest(ctx, MethodPatch, fullURL, data, merged)
}

// Delete sends a DELETE request.
func (c *Client) Delete(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.DeleteContext(context.Background(), rawURL, data, opts...)
}

// DeleteContext sends a DELETE request using ctx.
func (c *Client) DeleteContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	fullURL := c.BuildURL(rawURL, nil, merged)
	return c.doRequest(ctx, MethodDelete, fullURL, data, merged)
}

// Head sends a HEAD request.
func (c *Client) Head(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.HeadContext(context.Background(), rawURL, data, opts...)
}

// HeadContext sends a HEAD request using ctx.
func (c *Client) HeadContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	fullURL := c.BuildURL(rawURL, data, merged)
	return c.doRequest(ctx, MethodHead, fullURL, "", merged)
}

// Options sends an HTTP OPTIONS request.
func (c *Client) Options(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.OptionsContext(context.Background(), rawURL, data, opts...)
}

// OptionsContext sends an HTTP OPTIONS request using ctx.
func (c *Client) OptionsContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	fullURL := c.BuildURL(rawURL, nil, merged)
	return c.doRequest(ctx, MethodOptions, fullURL, data, merged)
}

// Trace sends an HTTP TRACE request.
func (c *Client) Trace(rawURL string, data any, opts ...Options) (*Response, error) {
	return c.TraceContext(context.Background(), rawURL, data, opts...)
}

// TraceContext sends an HTTP TRACE request using ctx.
func (c *Client) TraceContext(ctx context.Context, rawURL string, data any, opts ...Options) (*Response, error) {
	merged := c.mergeOptions(opts)
	fullURL := c.BuildURL(rawURL, nil, merged)
	return c.doRequest(ctx, MethodTrace, fullURL, data, merged)
}

// SendRequest sends a pre-built Request using the client's stored config.
func (c *Client) SendRequest(req *Request) (*Response, error) {
	return c.SendRequestContext(context.Background(), req)
}

// SendRequestContext sends a pre-built Request using ctx and the client's config.
func (c *Client) SendRequestContext(ctx context.Context, req *Request) (*Response, error) {
	cfg := make(map[string]any, len(c.config))
	maps.Copy(cfg, c.config)
	return c.SendContext(ctx, req, cfg)
}

// Send dispatches req through beforeSend/afterSend events, the mock or network
// adapter, cookie jar updates, and redirect handling.
func (c *Client) Send(req *Request, options map[string]any) (*Response, error) {
	return c.SendContext(context.Background(), req, options)
}

// SendContext is like Send with an explicit context.
func (c *Client) SendContext(ctx context.Context, req *Request, options map[string]any) (*Response, error) {
	opts := make(map[string]any, len(options))
	maps.Copy(opts, options)

	redirects := 0
	if rawRedir, ok := opts["redirect"]; ok {
		switch r := rawRedir.(type) {
		case int:
			redirects = r
		case bool:
			if r {
				redirects = 1
			}
		}
		delete(opts, "redirect")
	}

	var resp *Response
	for {
		beforeEv := event.New(EventBeforeSend, c, map[string]any{
			"request":        req,
			"adapterOptions": opts,
			"redirects":      redirects,
		})
		if err := c.EventManager().Dispatch(ctx, beforeEv); err != nil {
			return nil, err
		}
		if updatedReq, ok := beforeEv.Data("request").(*Request); ok && updatedReq != nil {
			req = updatedReq
		}
		adapterOpts := opts
		if updatedOpts, ok := beforeEv.Data("adapterOptions").(map[string]any); ok && updatedOpts != nil {
			adapterOpts = updatedOpts
		}

		requestSent := false
		if shortResp, ok := beforeEv.Result().(*Response); ok && shortResp != nil {
			resp = shortResp
		} else {
			requestSent = true
			var err error
			resp, err = c.sendSingle(ctx, req, adapterOpts)
			if err != nil {
				return nil, err
			}
		}

		afterEv := event.New(EventAfterSend, c, map[string]any{
			"request":        req,
			"adapterOptions": opts,
			"redirects":      redirects,
			"requestSent":    requestSent,
		})
		afterEv.SetResult(resp)
		if err := c.EventManager().Dispatch(ctx, afterEv); err != nil {
			return nil, err
		}
		if modifiedResp, ok := afterEv.Result().(*Response); ok && modifiedResp != nil {
			resp = modifiedResp
		}

		handleRedirect := resp.IsRedirect() && redirects > 0
		if handleRedirect {
			var adapterPolicy *EgressPolicy
			if ha, ok := c.adapter.(*HTTPAdapter); ok {
				adapterPolicy = ha.EgressPolicy
			}
			if policy := resolveEgressPolicy(adapterOpts, adapterPolicy); policy != nil && policy.blocksRedirects() {
				return nil, fmt.Errorf("%w: redirects are blocked by egress policy", ErrEgressBlocked)
			}
		}
		redirects--
		if !handleRedirect {
			break
		}

		curURL := req.URI()
		location := resp.HeaderLine("Location")
		buildOpts := map[string]any{
			"host":             curURL.Hostname(),
			"scheme":           curURL.Scheme,
			"protocolRelative": true,
		}
		if p := curURL.Port(); p != "" {
			buildOpts["port"] = p
		}
		locationURL := c.BuildURL(location, nil, buildOpts)
		nextURI, err := url.Parse(locationURL)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidURL, err)
		}

		if !strings.EqualFold(nextURI.Scheme, curURL.Scheme) ||
			!strings.EqualFold(nextURI.Hostname(), curURL.Hostname()) ||
			nextURI.Port() != curURL.Port() {
			req = req.WithoutHeader("Authorization").WithoutHeader("Cookie")
		}
		req = req.WithURI(nextURI)
		req = c.applyCookiesToRequest(req, nil)
	}

	return resp, nil
}

func (c *Client) sendSingle(ctx context.Context, req *Request, options map[string]any) (*Response, error) {
	globalMockMu.RLock()
	mock := globalMockAdapter
	globalMockMu.RUnlock()

	var (
		responses []*Response
		err       error
	)
	if mock != nil {
		responses, err = mock.Send(ctx, req, options)
		if err != nil {
			return nil, err
		}
	}
	if len(responses) == 0 {
		responses, err = c.adapter.Send(ctx, req, options)
		if err != nil {
			return nil, err
		}
	}

	u := req.URI()
	host := ""
	path := "/"
	if u != nil {
		host = u.Hostname()
		if u.Path != "" {
			path = u.Path
		}
	}
	for _, r := range responses {
		setCookies := r.Header("Set-Cookie")
		if len(setCookies) > 0 {
			c.cookies = c.cookies.AddFromHeaders(setCookies, host, path)
		}
	}
	if len(responses) == 0 {
		return MustResponse(nil, ""), nil
	}
	return responses[len(responses)-1], nil
}

func (c *Client) doRequest(ctx context.Context, method, fullURL string, data any, options map[string]any) (*Response, error) {
	req, err := c.createRequest(ctx, method, fullURL, data, options)
	if err != nil {
		return nil, err
	}
	return c.SendContext(ctx, req, options)
}

func (c *Client) createRequest(ctx context.Context, method, fullURL string, data any, options map[string]any) (*Request, error) {
	var entries []HeaderEntry
	hasContentType := false

	appendHeader := func(k string, vals []string) {
		if strings.EqualFold(k, "Content-Type") {
			hasContentType = true
		}
		entries = append(entries, HeaderEntry{Name: k, Values: vals})
	}

	if rawHeaders, ok := options["headers"]; ok && rawHeaders != nil {
		switch h := rawHeaders.(type) {
		case []HeaderEntry:
			for _, e := range h {
				appendHeader(e.Name, e.Values)
			}
		case map[string]string:
			keys := make([]string, 0, len(h))
			for k := range h {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				appendHeader(k, []string{h[k]})
			}
		case map[string][]string:
			keys := make([]string, 0, len(h))
			for k := range h {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				appendHeader(k, h[k])
			}
		case map[string]any:
			keys := make([]string, 0, len(h))
			for k := range h {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				appendHeader(k, []string{formatScalar(h[k])})
			}
		}
	}

	if typeOpt, ok := strOpt(options, "type"); ok && typeOpt != "" {
		mimeType, err := resolveTypeAlias(typeOpt)
		if err != nil {
			return nil, err
		}
		appendHeader("Accept", []string{mimeType})
		appendHeader("Content-Type", []string{mimeType})
	}

	if s, isStr := data.(string); isStr && !hasContentType {
		// Note: CakePHP sets form-urlencoded even for empty string when data is a string,
		// except HEAD passes '' without Content-Type or GET has nil data.
		if method != MethodHead || s != "" {
			appendHeader("Content-Type", []string{"application/x-www-form-urlencoded"})
		}
	}

	req, err := NewRequest(fullURL, method, entries, data)
	if err != nil {
		return nil, err
	}

	if pv, ok := strOpt(c.config, "protocolVersion"); ok && pv != "" {
		req = req.WithProtocolVersion(pv)
	}

	var extraCookies map[string]string
	if rawCookies, ok := options["cookies"]; ok && rawCookies != nil {
		switch cm := rawCookies.(type) {
		case map[string]string:
			extraCookies = cm
		case map[string]any:
			extraCookies = make(map[string]string, len(cm))
			for k, v := range cm {
				extraCookies[k] = formatScalar(v)
			}
		}
	}
	req = c.applyCookiesToRequest(req, extraCookies)

	if noAuth, _ := boolOpt(options, "_noAuth"); !noAuth {
		if authCfg, ok := options["auth"].(map[string]any); ok && authCfg != nil {
			req, err = c.applyAuth(ctx, req, authCfg)
			if err != nil {
				return nil, err
			}
		}
	}

	if proxyCfg, ok := options["proxy"].(map[string]any); ok && proxyCfg != nil {
		if _, hasUser := credString(proxyCfg, "username"); hasUser {
			req, err = c.applyProxyAuth(ctx, req, proxyCfg)
			if err != nil {
				return nil, err
			}
		}
	}

	return req, nil
}

func (c *Client) applyCookiesToRequest(req *Request, extra map[string]string) *Request {
	u := req.URI()
	scheme := "http"
	host := ""
	path := "/"
	if u != nil {
		if u.Scheme != "" {
			scheme = u.Scheme
		}
		host = u.Hostname()
		if u.Path != "" {
			path = u.Path
		}
	}

	var extraPairs []cakehttp.CookiePair
	if len(extra) > 0 {
		keys := make([]string, 0, len(extra))
		for k := range extra {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			extraPairs = append(extraPairs, cakehttp.CookiePair{Name: k, Value: extra[k]})
		}
	}

	header, _ := c.cookies.BuildCookieHeader(scheme, host, path, extraPairs...)
	if header != "" {
		return req.WithHeader("Cookie", header)
	}
	return req
}

func (c *Client) applyAuth(ctx context.Context, req *Request, authCfg map[string]any) (*Request, error) {
	if rawType, hasType := authCfg["type"]; hasType && rawType == nil {
		return req, nil
	}
	strategy, err := c.createAuthStrategy(authCfg)
	if err != nil {
		return nil, err
	}
	return strategy.Authentication(ctx, req, authCfg)
}

func (c *Client) applyProxyAuth(ctx context.Context, req *Request, proxyCfg map[string]any) (*Request, error) {
	strategy, err := c.createAuthStrategy(proxyCfg)
	if err != nil {
		return nil, err
	}
	if pa, ok := strategy.(ProxyAuthStrategy); ok {
		return pa.ProxyAuthentication(ctx, req, proxyCfg)
	}
	return req, nil
}

func (c *Client) createAuthStrategy(authCfg map[string]any) (AuthStrategy, error) {
	if custom, ok := authCfg["strategy"].(AuthStrategy); ok && custom != nil {
		return custom, nil
	}
	authType, _ := strOpt(authCfg, "type")
	if authType == "" {
		authType = "basic"
	}
	switch strings.ToLower(authType) {
	case "basic":
		return &BasicAuth{}, nil
	case "digest":
		return NewDigestAuth(c), nil
	case "oauth":
		return &OAuth{}, nil
	default:
		return nil, fmt.Errorf("%w: invalid authentication type `%s`", ErrInvalidAuth, authType)
	}
}

func resolveTypeAlias(t string) (string, error) {
	if strings.Contains(t, "/") {
		return t, nil
	}
	switch t {
	case "json":
		return "application/json", nil
	case "xml":
		return "application/xml", nil
	default:
		return "", fmt.Errorf("%w: unknown type alias `%s`", ErrInvalidType, t)
	}
}

func (c *Client) mergeOptions(opts []Options) map[string]any {
	merged := make(map[string]any, len(c.config)+4)
	maps.Copy(merged, c.config)
	if len(opts) == 0 {
		return merged
	}
	o := opts[0]
	if o.Headers != nil {
		merged["headers"] = o.Headers
	}
	if o.Cookies != nil {
		merged["cookies"] = o.Cookies
	}
	if o.Type != "" {
		merged["type"] = o.Type
	}
	if o.NoAuth {
		merged["_noAuth"] = true
	} else if o.Auth != nil {
		merged["auth"] = o.Auth
	}
	if o.Proxy != nil {
		merged["proxy"] = o.Proxy
	}
	if o.Redirect > 0 {
		merged["redirect"] = o.Redirect
	}
	if o.Timeout != nil {
		merged["timeout"] = o.Timeout
	}
	for k, v := range o.Extra {
		merged[k] = v
	}
	return merged
}
