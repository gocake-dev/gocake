package cakehttp

import (
	"context"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// ServerRequest is the request as the framework sees it: the net/http request
// plus attributes that middleware attach (the routing parameters, later the
// session and the identity). It ports CakePHP's ServerRequest. A
// ServerRequest is not changed after it is made: WithAttribute returns a
// copy, as PSR-7's with* methods do.
type ServerRequest struct {
	r               *http.Request
	attributes      map[string]any
	method          string
	originalMethod  string
	parsedBody      map[string]any
	query           url.Values
	queryParams     map[string]any
	cookies         map[string]string
	session         *Session
	flash           *FlashMessage
	trustProxy      bool
	trustedProxies  []string
	trustedPrefixes []netip.Prefix
	env             map[string]any
	params          map[string]any
	uploadedFiles   map[string]any
	protocol        string
	requestTarget   *string
	base            string
	webroot         string
	body            *Stream
}

// NewServerRequest wraps r, with the query string read within the default
// FormLimits. Its session is a new, empty one, whose memory store is made
// only if the session is used; the Server gives each request the
// application's session instead (WithSession).
func NewServerRequest(r *http.Request) *ServerRequest {
	return newServerRequest(r, FormLimits{}.withDefaults())
}

// newServerRequest is NewServerRequest with the query read within limits,
// which must have their defaults applied.
func newServerRequest(r *http.Request, limits FormLimits) *ServerRequest {
	req := &ServerRequest{r: r, method: strings.ToUpper(r.Method), originalMethod: r.Method}
	req.query = parseQuery(r.URL.RawQuery, limits.MaxInputVars)
	if id := RequestID(r.Context()); id != "" {
		req = req.WithAttribute(DefaultRequestIDAttribute, id)
	}
	return req.WithSession(NewSession(r.Context(), SessionConfig{}, ""))
}

// ServerRequestConfig describes a request built without a client, as
// CakePHP's `new ServerRequest(['url' => ..., 'environment' => [...]])` does.
// Application code and its tests use it where they have no *http.Request.
type ServerRequestConfig struct {
	// Method is the HTTP method; empty means GET (or Environment["REQUEST_METHOD"]).
	Method string
	// URL is the path and query string. A missing leading slash is added,
	// and empty means "/".
	URL string
	// URI, when non-nil, overrides URL/SAPI URI construction.
	URI *url.URL
	// Context is the request's context; nil means context.Background().
	Context context.Context
	// Environment holds SAPI/server parameters (e.g. HTTP_HOST, HTTPS, REQUEST_METHOD).
	Environment map[string]any
	// Query holds parsed query parameters (merged with any query string in URL).
	Query map[string]any
	// Post holds parsed body data.
	Post map[string]any
	// Cookies holds request cookies.
	Cookies map[string]string
	// Files holds normalized uploaded files.
	Files map[string]any
	// Params holds routing parameters.
	Params map[string]any
	// Base is the application's base path.
	Base string
	// Webroot is the application's webroot path.
	Webroot string
	// Input is raw request body text (simulating php://input).
	Input string
	// Session, when non-nil, attaches an existing Session.
	Session *Session
}

// NewServerRequestFromConfig builds a request from config, with a new,
// empty session as NewServerRequest gives. It fails when the URL or the
// method cannot be parsed.
func NewServerRequestFromConfig(config ServerRequestConfig) (*ServerRequest, error) {
	env := make(map[string]any, len(config.Environment)+2)
	for k, v := range config.Environment {
		env[strings.ToUpper(k)] = v
	}

	method := config.Method
	if method == "" {
		method = serverString(env, "REQUEST_METHOD")
	}
	if method == "" {
		method = http.MethodGet
	}
	env["REQUEST_METHOD"] = method

	queryParams := cloneAnyMap(config.Query)
	var u *url.URL
	if config.URI != nil {
		cp := *config.URI
		u = &cp
	} else if config.URL != "" {
		rawURL := config.URL
		if !strings.HasPrefix(rawURL, "/") {
			rawURL = "/" + rawURL
		}
		pathPart, queryPart, hasQuery := strings.Cut(rawURL, "?")
		if hasQuery {
			env["QUERY_STRING"] = queryPart
			parsedQ := ParseForm(queryPart, FormLimits{}.withDefaults())
			for k, v := range parsedQ {
				if _, exists := queryParams[k]; !exists {
					queryParams[k] = v
				}
			}
		}
		env["REQUEST_URI"] = pathPart
		parsed, err := url.Parse(rawURL)
		if err != nil {
			return nil, err
		}
		if parsed.Host == "" {
			parsed.Host = serverString(env, "HTTP_HOST")
		}
		if parsed.Host == "" {
			parsed.Host = "localhost"
		}
		if parsed.Scheme == "" {
			if https := serverString(env, "HTTPS"); https != "" && !strings.EqualFold(https, "off") {
				parsed.Scheme = "https"
			} else {
				parsed.Scheme = "http"
			}
		}
		u = parsed
	} else {
		u, _, _ = MarshalURIAndBaseFromSAPI(env)
	}

	ctx := config.Context
	if ctx == nil {
		ctx = context.Background()
	}
	var bodyReader *strings.Reader
	if config.Input != "" {
		bodyReader = strings.NewReader(config.Input)
	}
	var r *http.Request
	var err error
	if bodyReader != nil {
		r, err = http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	} else {
		r, err = http.NewRequestWithContext(ctx, method, u.String(), nil)
	}
	if err != nil {
		return nil, err
	}
	r.URL = u
	r.Host = u.Host
	r.RequestURI = u.RequestURI()
	applyEnvHeadersToHTTPRequest(r, env)
	if remote := serverString(env, "REMOTE_ADDR"); remote != "" {
		r.RemoteAddr = remote
	}

	req := NewServerRequest(r)
	req.env = env
	req.base = config.Base
	req.webroot = config.Webroot
	if config.Base != "" {
		req = req.WithAttribute("base", config.Base)
	}
	if config.Webroot != "" {
		req = req.WithAttribute("webroot", config.Webroot)
	}
	if len(queryParams) > 0 {
		req.queryParams = queryParams
		req.syncQueryValues()
	}
	if config.Post != nil {
		req.parsedBody = cloneAnyMap(config.Post)
	}
	if config.Cookies != nil {
		req.cookies = maps.Clone(config.Cookies)
	}
	if config.Files != nil {
		req.uploadedFiles = cloneAnyMap(config.Files)
	}
	if config.Params != nil {
		req.params = cloneAnyMap(config.Params)
	}
	if config.Input != "" {
		req.body = NewStream(config.Input)
	}
	if config.Session != nil {
		req = req.WithSession(config.Session)
	}
	return req, nil
}

// Session returns the request's session (ServerRequest::getSession).
func (r *ServerRequest) Session() *Session { return r.session }

// WithSession returns a copy of the request with session as its session,
// and a flash message stack on it.
func (r *ServerRequest) WithSession(session *Session) *ServerRequest {
	c := *r
	c.session = session
	c.flash = NewFlashMessage(session, FlashOptions{})
	return &c
}

// Flash returns the flash messages of the request's session
// (ServerRequest::getFlash).
func (r *ServerRequest) Flash() *FlashMessage { return r.flash }

// HTTPRequest returns the underlying net/http request.
func (r *ServerRequest) HTTPRequest() *http.Request { return r.r }

// Context returns the request's context. It is cancelled when the client
// goes away (not when the server shuts down: requests in flight run on
// for ServerConfig.ShutdownTimeout); pass it to database calls.
func (r *ServerRequest) Context() context.Context { return r.r.Context() }

// WithContext returns a copy of the request whose underlying *http.Request
// carries ctx.
func (r *ServerRequest) WithContext(ctx context.Context) *ServerRequest {
	c := *r
	c.r = r.r.WithContext(ctx)
	if id := RequestID(ctx); id != "" {
		return c.WithAttribute(DefaultRequestIDAttribute, id)
	}
	return &c
}

// Method returns the HTTP method in upper case: the one the client sent,
// or the one a `_method` field or X-Http-Method-Override header asked for
// (see ReadServerRequest). Routing, IsMethod, the CSRF middleware and
// every other layer therefore agree that a request line "post" is a POST
// (REV-83: CakePHP's router upper-cases while is() and its CSRF
// middleware compare as sent, so a lower-case method passed one layer as
// a POST and slipped past another).
func (r *ServerRequest) Method() string { return r.method }

// OriginalMethod returns the method the client sent, before any override
// and as it was written (CakePHP's ORIGINAL_REQUEST_METHOD server
// parameter).
func (r *ServerRequest) OriginalMethod() string { return r.originalMethod }

// WithMethod returns a copy of the request with the method set to method,
// upper-cased as Method always is.
func (r *ServerRequest) WithMethod(method string) *ServerRequest {
	c := *r
	c.method = strings.ToUpper(method)
	return &c
}

// IsMethod reports whether the request's method is one of methods
// (ServerRequest::is('post')), compared without case: Method is upper
// case, and each of methods is upper-cased.
func (r *ServerRequest) IsMethod(methods ...string) bool {
	for _, m := range methods {
		if r.method == strings.ToUpper(m) {
			return true
		}
	}
	return false
}

// AllowMethod returns nil when the request's method is one of methods
// (compared as IsMethod does), and otherwise a 405 HTTPError whose
// Allow header lists methods in upper case, ServerRequest::allowMethod.
// An action that accepts only some methods starts with it:
//
//	if err := c.Request().AllowMethod("post", "delete"); err != nil {
//		return err
//	}
func (r *ServerRequest) AllowMethod(methods ...string) error {
	if r.IsMethod(methods...) {
		return nil
	}
	err := NewHTTPError(http.StatusMethodNotAllowed, "")
	err.Headers = http.Header{"Allow": {strings.ToUpper(strings.Join(methods, ", "))}}
	return err
}

// Path returns the URL path still percent-encoded, as PSR-7's
// getUri()->getPath() does. Routing decodes it segment by segment.
func (r *ServerRequest) Path() string {
	if r.requestTarget != nil {
		p, _, _ := strings.Cut(*r.requestTarget, "?")
		return p
	}
	return r.r.URL.EscapedPath()
}

// RequestTarget returns the path and query, encoded.
func (r *ServerRequest) RequestTarget() string {
	if r.requestTarget != nil {
		return *r.requestTarget
	}
	return r.r.URL.RequestURI()
}

// HeaderLine returns the values of the header name joined with ", ", or
// "" when it is absent, as PSR-7's getHeaderLine does.
func (r *ServerRequest) HeaderLine(name string) string {
	return strings.Join(r.r.Header.Values(name), ", ")
}

// Query returns the parsed query string: its first MaxInputVars pairs of
// the server's FormLimits (by default 1000; the rest are ignored, as PHP
// cuts $_GET off), each name as sent. Bracketed names are not expanded
// into nested values, so a query string nests no deeper than one level.
// The values belong to the request: read them, do not change them.
func (r *ServerRequest) Query() url.Values { return r.query }

// parseQuery parses a raw query string into its first maxVars pairs,
// splitting and decoding them as ParseForm does (formPairs) but keeping
// bracketed names flat.
func parseQuery(raw string, maxVars int) url.Values {
	values := url.Values{}
	formPairs(raw, maxVars, func(name, value string) {
		values[name] = append(values[name], value)
	})
	return values
}

// ParsedBody returns the parsed request body (PSR-7's getParsedBody): the
// fields of a form, as ParseForm builds them, or an empty map. The map
// belongs to the request: read it, and use WithParsedBody or WithData to
// change it.
func (r *ServerRequest) ParsedBody() map[string]any {
	if r.parsedBody == nil {
		return map[string]any{}
	}
	return r.parsedBody
}

// WithParsedBody returns a copy of the request with body as its parsed
// body.
func (r *ServerRequest) WithParsedBody(body map[string]any) *ServerRequest {
	c := *r
	c.parsedBody = body
	return &c
}

// Data returns the request body's value at path, a dot-separated path
// into nested fields ("user.email"), or nil when there is none
// (ServerRequest::getData). The path "" returns the whole body.
func (r *ServerRequest) Data(path string) any {
	if path == "" {
		return r.ParsedBody()
	}
	var cur any = r.parsedBody
	for key := range strings.SplitSeq(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[key]
			if !ok {
				return nil
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(node) || strconv.Itoa(i) != key {
				return nil
			}
			cur = node[i]
		default:
			return nil
		}
	}
	return cur
}

// WithData returns a copy of the request whose body has value at the
// dot-separated path name (ServerRequest::withData).
func (r *ServerRequest) WithData(name string, value any) *ServerRequest {
	body := cloneAnyMap(r.ParsedBody())
	if !strings.Contains(name, ".") {
		body[name] = value
	} else {
		setDottedMapPath(body, name, value)
	}
	return r.WithParsedBody(body)
}

// WithoutData returns a copy of the request whose body lacks the
// dot-separated path name (ServerRequest::withoutData).
func (r *ServerRequest) WithoutData(name string) *ServerRequest {
	body := cloneAnyMap(r.ParsedBody())
	if !strings.Contains(name, ".") {
		delete(body, name)
	} else {
		deleteDottedMapPath(body, name)
	}
	return r.WithParsedBody(body)
}

// Attribute returns the attribute stored under name.
func (r *ServerRequest) Attribute(name string) (any, bool) {
	if v, ok := r.attributes[name]; ok {
		return v, true
	}
	switch name {
	case "session":
		if r.session != nil {
			return r.session, true
		}
	case "flash":
		if r.flash != nil {
			return r.flash, true
		}
	case "base":
		if r.base != "" {
			return r.base, true
		}
	case "webroot":
		if r.webroot != "" {
			return r.webroot, true
		}
	case "params":
		if r.params != nil {
			return r.params, true
		}
	case "here":
		return r.base + r.Path(), true
	}
	return nil, false
}

// WithAttribute returns a copy of the request with the attribute name set to
// value.
func (r *ServerRequest) WithAttribute(name string, value any) *ServerRequest {
	c := *r
	switch name {
	case "session":
		if s, ok := value.(*Session); ok {
			c.session = s
			c.flash = NewFlashMessage(s, FlashOptions{})
			return &c
		}
	case "flash":
		if f, ok := value.(*FlashMessage); ok {
			c.flash = f
			return &c
		}
	case "base":
		if s, ok := value.(string); ok {
			c.base = s
		}
	case "webroot":
		if s, ok := value.(string); ok {
			c.webroot = s
		}
	case "params":
		if m, ok := value.(map[string]any); ok {
			c.params = cloneAnyMap(m)
		}
	}
	c.attributes = maps.Clone(r.attributes)
	if c.attributes == nil {
		c.attributes = map[string]any{}
	}
	c.attributes[name] = value
	return &c
}

// WithoutAttribute returns a copy of the request without the attribute
// name.
func (r *ServerRequest) WithoutAttribute(name string) *ServerRequest {
	if _, ok := r.attributes[name]; !ok {
		return r
	}
	c := *r
	c.attributes = maps.Clone(r.attributes)
	delete(c.attributes, name)
	return &c
}
