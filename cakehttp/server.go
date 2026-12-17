package cakehttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// Application is an HTTP application, CakePHP's HttpApplicationInterface:
// it fills the middleware queue, and handles the requests that come out of
// the end of it (BaseApplication hands them to the controller factory).
type Application interface {
	Handler
	Middleware(queue *MiddlewareQueue) *MiddlewareQueue
}

// ServerConfig holds the limits of the HTTP server. The zero value of a
// field means "use the default".
type ServerConfig struct {
	// ReadHeaderTimeout limits reading the request line and headers.
	ReadHeaderTimeout time.Duration
	// ReadTimeout limits reading the whole request, body included.
	ReadTimeout time.Duration
	// WriteTimeout limits the time from the end of the request headers to
	// the end of the response.
	WriteTimeout time.Duration
	// IdleTimeout limits how long a keep-alive connection waits for the
	// next request.
	IdleTimeout time.Duration
	// MaxRequestBody is the largest request body in bytes, uploads
	// included. A larger body is answered with 413.
	MaxRequestBody int64
	// MaxHeaderBytes limits the size of the request headers.
	MaxHeaderBytes int
	// ShutdownTimeout is how long requests in flight may run on after the
	// server is told to stop.
	ShutdownTimeout time.Duration
	// Form limits the fields and the nesting of form bodies, and the
	// number of query string pairs (DefaultMaxInputVars and
	// DefaultMaxNestingLevel when zero). JSON bodies have their limits in
	// BodyParserConfig.Limits, since the middleware parses them.
	Form FormLimits
	// Session configures the sessions of requests; its zero fields take
	// SessionConfig's defaults, an in-memory store among them.
	Session SessionConfig
	// TrustProxy makes every request trust the headers of the reverse
	// proxy in front of the server (ServerRequest.WithTrustProxy):
	// X-Forwarded-Proto then decides whether cookies are Secure. Set it
	// only when a proxy that overwrites those headers is the sole way in.
	// When TrustedProxies is non-empty, it takes precedence over TrustProxy.
	TrustProxy bool
	// TrustedProxies is the CIDR/IP allowlist of reverse proxies whose
	// X-Forwarded-* headers the server trusts. When non-empty, ServeHTTP
	// trusts proxy headers only when the peer IP (r.RemoteAddr) matches
	// one of these prefixes.
	TrustedProxies []netip.Prefix
	// BasePath is the sub-path the application is mounted under, such as
	// "/shop". When non-empty, ServeHTTP strips it from incoming request
	// paths before routing, sets the "base" (routing.BaseAttribute) and
	// "webroot" attributes on each request, and answers 404 for paths
	// outside the mount prefix.
	BasePath string
}

// The defaults of ServerConfig: finite everywhere, so that a slow or
// hostile client cannot hold a connection or memory for long.
const (
	DefaultReadHeaderTimeout = 10 * time.Second
	DefaultReadTimeout       = 30 * time.Second
	DefaultWriteTimeout      = 60 * time.Second
	DefaultIdleTimeout       = 120 * time.Second
	DefaultMaxRequestBody    = 10 << 20
	DefaultMaxHeaderBytes    = 64 << 10
	DefaultShutdownTimeout   = 10 * time.Second
)

// withDefaults returns c with every zero field set to its default. The
// header timeout never exceeds the read timeout.
func (c ServerConfig) withDefaults() ServerConfig {
	set := func(d *time.Duration, def time.Duration) {
		if *d <= 0 {
			*d = def
		}
	}
	set(&c.ReadTimeout, DefaultReadTimeout)
	set(&c.ReadHeaderTimeout, min(DefaultReadHeaderTimeout, c.ReadTimeout))
	set(&c.WriteTimeout, DefaultWriteTimeout)
	set(&c.IdleTimeout, DefaultIdleTimeout)
	set(&c.ShutdownTimeout, DefaultShutdownTimeout)
	if c.MaxRequestBody <= 0 {
		c.MaxRequestBody = DefaultMaxRequestBody
	}
	if c.MaxHeaderBytes <= 0 {
		c.MaxHeaderBytes = DefaultMaxHeaderBytes
	}
	c.Form = c.Form.withDefaults()
	c.Session = c.Session.WithDefaults()
	if len(c.TrustedProxies) > 0 {
		normalized := make([]netip.Prefix, 0, len(c.TrustedProxies))
		for _, p := range c.TrustedProxies {
			if !p.IsValid() {
				continue
			}
			normalized = append(normalized, normalizeTrustedPrefix(p))
		}
		c.TrustedProxies = normalized
	}
	c.BasePath = normalizeBasePath(c.BasePath)
	return c
}

// normalizeBasePath turns a mount path into "/shop" or "" for the root.
func normalizeBasePath(base string) string {
	base = strings.TrimSpace(base)
	base = strings.TrimRight(base, "/")
	if base == "" {
		return ""
	}
	if !strings.HasPrefix(base, "/") {
		base = "/" + base
	}
	return base
}

// stripBasePath removes base from r.URL.Path (and RawPath) on a shallow
// copy of r. It reports false when the path is not under base.
func stripBasePath(r *http.Request, base string) (*http.Request, bool) {
	p := r.URL.Path
	if p != base && !strings.HasPrefix(p, base+"/") {
		return nil, false
	}
	trimmed := strings.TrimPrefix(p, base)
	if trimmed == "" {
		trimmed = "/"
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = trimmed
	if r2.URL.RawPath != "" {
		if rp := strings.TrimPrefix(r2.URL.RawPath, base); rp != r2.URL.RawPath {
			if rp == "" {
				rp = "/"
			}
			r2.URL.RawPath = rp
		} else {
			r2.URL.RawPath = ""
		}
	}
	return r2, true
}

// ServerConfigFromEnv reads the server limits from the environment
// variables of an application's process contract: SERVER_READ_TIMEOUT,
// SERVER_WRITE_TIMEOUT and SERVER_IDLE_TIMEOUT (Go durations),
// MAX_REQUEST_BODY (bytes), TRUST_PROXY (a boolean as
// strconv.ParseBool reads it), TRUSTED_PROXIES (comma-separated IPs or
// CIDRs), and APP_BASE_PATH. Unset or empty variables keep their
// defaults; a value that does not parse, or is not positive, is an error.
func ServerConfigFromEnv(lookup func(string) (string, bool)) (ServerConfig, error) {
	var c ServerConfig
	durations := []struct {
		name string
		dst  *time.Duration
	}{
		{"SERVER_READ_TIMEOUT", &c.ReadTimeout},
		{"SERVER_WRITE_TIMEOUT", &c.WriteTimeout},
		{"SERVER_IDLE_TIMEOUT", &c.IdleTimeout},
	}
	for _, d := range durations {
		v, ok := lookup(d.name)
		if !ok || v == "" {
			continue
		}
		parsed, err := time.ParseDuration(v)
		if err != nil {
			return ServerConfig{}, fmt.Errorf("%s: %w", d.name, err)
		}
		if parsed <= 0 {
			return ServerConfig{}, fmt.Errorf("%s: must be positive, not %s", d.name, v)
		}
		*d.dst = parsed
	}
	if v, ok := lookup("MAX_REQUEST_BODY"); ok && v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return ServerConfig{}, fmt.Errorf("MAX_REQUEST_BODY: %w", err)
		}
		if n <= 0 {
			return ServerConfig{}, fmt.Errorf("MAX_REQUEST_BODY: must be positive, not %s", v)
		}
		c.MaxRequestBody = n
	}
	if v, ok := lookup("TRUST_PROXY"); ok && v != "" {
		trust, err := strconv.ParseBool(v)
		if err != nil {
			return ServerConfig{}, fmt.Errorf("TRUST_PROXY: %w", err)
		}
		c.TrustProxy = trust
	}
	if v, ok := lookup("TRUSTED_PROXIES"); ok && v != "" {
		prefixes, err := ParseTrustedProxies(v)
		if err != nil {
			return ServerConfig{}, fmt.Errorf("TRUSTED_PROXIES: %w", err)
		}
		c.TrustedProxies = prefixes
	}
	if v, ok := lookup("APP_BASE_PATH"); ok && v != "" {
		c.BasePath = v
	}
	if v, ok := lookup(DevCookieSuffixEnv); ok && v != "" {
		c.Session = c.Session.WithDevCookieSuffix(v)
	}
	return c.withDefaults(), nil
}

// Server runs an Application behind net/http, CakePHP's Http\Server. It is
// an http.Handler: it applies the request body limit, passes each request
// through the application's middleware queue to the application, and
// writes the response. An error that no middleware turned into a response
// becomes a plain error page that names the status and nothing else; a
// panic becomes a 500 page and is logged with its stack.
type Server struct {
	app         Application
	queue       *MiddlewareQueue
	config      ServerConfig
	logger      *slog.Logger
	lastRequest *ServerRequest
}

// NewServer returns a Server for app. The middleware queue is built once,
// here: the application's, then, for a core.PluginApplication, its
// plugins' (PluginMiddleware). logger receives server errors (nil
// discards them).
func NewServer(app Application, config ServerConfig, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	pa, hasPlugins := app.(core.PluginApplication)
	ea, hasEvents := app.(event.DispatcherApplication)
	if hasPlugins && hasEvents {
		event.PluginEvents(pa.Plugins(), ea.EventManager())
	}
	queue := app.Middleware(NewMiddlewareQueue())
	if hasPlugins {
		queue = PluginMiddleware(pa.Plugins(), queue)
	}
	srv := &Server{
		app:    app,
		queue:  queue,
		config: config.withDefaults(),
		logger: logger,
	}
	if hasEvents {
		_ = ea.EventManager().Dispatch(context.Background(), event.New("Server.buildMiddleware", srv, map[string]any{"middleware": queue}))
	}
	return srv
}

// Config returns the server's limits, defaults applied.
func (s *Server) Config() ServerConfig { return s.config }

// App returns the Application served by s (Server::getApp).
func (s *Server) App() Application { return s.app }

// EventManager returns the application's event manager if the application
// implements event.DispatcherApplication, else the global event.Instance().
func (s *Server) EventManager() *event.Manager {
	if ea, ok := s.app.(event.DispatcherApplication); ok {
		return ea.EventManager()
	}
	return event.Instance()
}

// SetEventManager sets the event manager on the application when it implements
// EventManagerSetter, otherwise returning ErrNonEventedApplication.
func (s *Server) SetEventManager(em *event.Manager) error {
	setter, ok := s.app.(EventManagerSetter)
	if !ok {
		return ErrNonEventedApplication
	}
	setter.SetEventManager(em)
	return nil
}

// Run runs the application lifecycle for req (or a request built from empty
// globals when req is nil): bootstraps the app and its plugins, builds the
// middleware queue, dispatches Server.buildMiddleware, invokes the middleware
// pipeline, and closes the request's session. Ports CakePHP's Server::run.
func (s *Server) Run(req *ServerRequest) (*Response, error) {
	ctx := context.Background()
	if req != nil {
		ctx = req.Context()
	}
	if ba, ok := s.app.(BootstrapApplication); ok {
		if err := ba.Bootstrap(ctx); err != nil {
			return nil, err
		}
		if err := ba.PluginBootstrap(ctx); err != nil {
			return nil, err
		}
	}

	var container *core.Container
	if ca, ok := s.app.(core.ContainerApplication); ok {
		container = ca.Container()
	}
	queue := NewMiddlewareQueueWithContainer(container)
	queue = s.app.Middleware(queue)
	if pa, ok := s.app.(core.PluginApplication); ok {
		queue = PluginMiddleware(pa.Plugins(), queue)
	}
	if ea, ok := s.app.(event.DispatcherApplication); ok {
		_ = ea.EventManager().Dispatch(ctx, event.New("Server.buildMiddleware", s, map[string]any{"middleware": queue}))
	}

	if req == nil {
		var err error
		req, err = ServerRequestFromGlobals(nil, nil, nil, nil, nil)
		if err != nil {
			return nil, err
		}
	}
	if container != nil {
		req = WithContainer(req, container)
	}
	s.lastRequest = req

	resp, err := NewRunner().Run(queue, req, s.app)
	if req.Session() != nil {
		if cerr := req.Session().Close(); cerr != nil && err == nil {
			err = cerr
		}
	}
	return resp, err
}

// Emit emits resp through emitter (defaulting to NewResponseEmitter()) and
// dispatches the Server.terminate event, porting CakePHP's Server::emit.
func (s *Server) Emit(resp *Response, emitter ...*ResponseEmitter) (*EmittedResponse, error) {
	em := NewResponseEmitter()
	if len(emitter) > 0 && emitter[0] != nil {
		em = emitter[0]
	}
	captured := em.EmitCaptured(resp)

	req := s.lastRequest
	if req == nil {
		if ca, ok := s.app.(core.ContainerApplication); ok {
			if c := ca.Container(); c != nil && c.Has("ServerRequest") {
				if v, err := c.Get(context.Background(), "ServerRequest"); err == nil {
					req, _ = v.(*ServerRequest)
				}
			}
		}
	}
	_ = s.EventManager().Dispatch(context.Background(), event.New("Server.terminate", s, map[string]any{
		"request":  req,
		"response": resp,
	}))
	return captured, nil
}

// ServeHTTP handles one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	headerSent := false
	defer func() {
		if p := recover(); p != nil {
			if p == http.ErrAbortHandler { //nolint:errorlint,err113 // net/http's sentinel panic value is compared as it documents
				panic(p)
			}
			s.logger.Error("panic serving request", "method", r.Method, "path", r.URL.EscapedPath(),
				"panic", fmt.Sprint(p), "stack", string(debug.Stack()))
			if headerSent {
				// The status line and part of the body are gone: a second
				// status or an error page appended to the body would make
				// a broken response look whole. Abort the connection so
				// the client sees it was cut off.
				panic(http.ErrAbortHandler)
			}
			s.writeError(w, r, http.StatusInternalServerError, "")
		}
	}()
	if r.ContentLength > s.config.MaxRequestBody {
		s.writeError(w, r, http.StatusRequestEntityTooLarge, "")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.config.MaxRequestBody)

	reqHTTP := r
	if s.config.BasePath != "" {
		var ok bool
		reqHTTP, ok = stripBasePath(r, s.config.BasePath)
		if !ok {
			s.writeError(w, r, http.StatusNotFound, "")
			return
		}
	}
	var (
		resp   *Response
		cookie *http.Cookie
	)
	req, err := ReadServerRequest(reqHTTP, s.config.Form)
	if err == nil {
		if len(s.config.TrustedProxies) > 0 {
			trusted := IsTrustedProxy(r.RemoteAddr, s.config.TrustedProxies)
			req = req.withTrustedPrefixes(s.config.TrustedProxies).WithTrustProxy(trusted)
		} else {
			req = req.WithTrustProxy(s.config.TrustProxy)
		}
		if s.config.BasePath != "" {
			req = req.WithAttribute("base", s.config.BasePath).WithAttribute("webroot", s.config.BasePath+"/")
		}
		reqCtx := r.Context()
		if ca, ok := s.app.(interface {
			ContainerContext(context.Context) *core.Container
		}); ok {
			if c := ca.ContainerContext(reqCtx); c != nil {
				reqCtx = WithContainerContext(reqCtx, c)
				req = req.WithAttribute(DefaultContainerAttribute, c).WithContext(reqCtx)
			}
		} else if ca, ok := s.app.(core.ContainerApplication); ok {
			if c := ca.Container(); c != nil {
				reqCtx = WithContainerContext(reqCtx, c)
				req = req.WithAttribute(DefaultContainerAttribute, c).WithContext(reqCtx)
			}
		}
		resp, cookie, err = s.runWithSession(reqCtx, req)
	}
	if err == nil && resp == nil {
		err = ErrNoResponse
	}
	if err == nil && cookie != nil {
		// A session cookie name the configuration got wrong.
		if err = resp.SetCookie(cookie); err != nil {
			cookie = nil
		}
	}
	if err != nil {
		if resp != nil {
			// A response returned together with an error is not sent;
			// its stream must still be released.
			_ = resp.Close()
		}
		status, message, header := PublicError(err)
		if ctxErr := r.Context().Err(); ctxErr != nil && errors.Is(err, ctxErr) {
			// The client is gone; its cancelled request is not a server
			// error.
			s.logger.Debug("request cancelled", "method", r.Method, "path", r.URL.EscapedPath(), "error", err.Error())
		} else if status >= 500 {
			s.logger.Error("error serving request", "method", r.Method, "path", r.URL.EscapedPath(), "error", err.Error())
		}
		for k, v := range header {
			// Copies: the session cookie below is added to these values.
			w.Header()[k] = slices.Clone(v)
		}
		if cookie != nil {
			// The session was stored: the error page carries its cookie,
			// as PHP sends it from session_start whatever the page is.
			// SetCookie did not refuse it, so it can be written.
			w.Header().Add("Set-Cookie", cookieHeader(cookie))
		}
		s.writeError(w, r, status, message)
		return
	}
	h := w.Header()
	for k, v := range resp.Header() {
		if strings.EqualFold(k, "Set-Cookie") {
			continue
		}
		h[k] = slices.Clone(v)
	}
	for _, raw := range resp.Header().Values("Set-Cookie") {
		h.Add("Set-Cookie", raw)
	}
	for _, c := range resp.Cookies() {
		if v := cookieHeader(c); v != "" {
			h.Add("Set-Cookie", v)
		}
	}
	if resp.links != nil {
		for _, link := range resp.links.Links() {
			h.Add("Link", FormatLinkHeader(link))
		}
	}
	if resp.DisableWriteTimeout() {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
	if upgradeFn := resp.Upgrade(); upgradeFn != nil {
		headerSent = true
		streamCtx, cancelStream := s.streamContext(r.Context())
		defer cancelStream()
		defer func() { _ = resp.Close() }()
		if err := upgradeFn(streamCtx, w, reqHTTP.WithContext(streamCtx)); err != nil {
			s.logStreamError("error upgrading connection", r, streamCtx, err)
		}
		return
	}
	w.WriteHeader(resp.StatusCode())
	headerSent = true
	if streamFn := resp.StreamHandler(); streamFn != nil {
		_ = http.NewResponseController(w).Flush()
		streamCtx, cancelStream := s.streamContext(r.Context())
		defer cancelStream()
		defer func() { _ = resp.Close() }()
		if err := streamFn(streamCtx, w); err != nil {
			s.logStreamError("error streaming response", r, streamCtx, err)
		}
		return
	}
	if resp.DisableWriteTimeout() && resp.bodyStream != nil && resp.bodyStream.IsCallback() {
		_ = http.NewResponseController(w).Flush()
	}
	if _, err := resp.WriteTo(w); err != nil {
		// The status line is gone; all that is left is to log it.
		s.logger.Error("error writing response", "method", r.Method, "path", r.URL.EscapedPath(), "error", err.Error())
	}
}

type serverShutdownContextKey struct{}

func (s *Server) streamContext(reqCtx context.Context) (context.Context, context.CancelFunc) {
	streamCtx, cancel := context.WithCancel(reqCtx)
	shutdownCtx, _ := reqCtx.Value(serverShutdownContextKey{}).(context.Context)
	if shutdownCtx == nil {
		return streamCtx, cancel
	}
	if shutdownCtx.Err() != nil {
		cancel()
		return streamCtx, cancel
	}
	stop := context.AfterFunc(shutdownCtx, cancel)
	return streamCtx, func() {
		stop()
		cancel()
	}
}

func (s *Server) logStreamError(msg string, r *http.Request, streamCtx context.Context, err error) {
	if ctxErr := streamCtx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
		s.logger.Debug("stream closed", "method", r.Method, "path", r.URL.EscapedPath(), "error", err.Error())
		return
	}
	s.logger.Error(msg, "method", r.Method, "path", r.URL.EscapedPath(), "error", err.Error())
}

// runWithSession gives req the session its cookie names, runs the
// application, then stores the session. It returns the application's
// response and error, and the session cookie to send whatever the
// response is (nil when the client has it already or the session could
// not be stored). A failure to store the session is the request's error.
func (s *Server) runWithSession(ctx context.Context, req *ServerRequest) (*Response, *http.Cookie, error) {
	cookieID, _ := req.Cookie(s.config.Session.Cookie)
	session := NewSession(ctx, s.config.Session, cookieID)
	defer func() { //nolint:contextcheck // Close stores the session under the request context without its cancellation, on purpose (REV-3)
		// A panicking application still retires the ids that Renew and
		// Destroy replaced (a logout that fails while rendering), as PHP
		// writes and closes the session at shutdown; ServeHTTP turns the
		// panic into the 500.
		if p := recover(); p != nil {
			_ = session.Close()
			panic(p)
		}
	}()
	resp, err := s.queue.RunContext(ctx, req.WithSession(session), s.app)
	if cerr := session.Close(); cerr != nil { //nolint:contextcheck // Close stores the session under the request context without its cancellation, on purpose (REV-3)
		if err == nil {
			err = cerr
		}
		return resp, nil, err
	}
	return resp, session.Cookie(req.IsSecure()), err
}

// writeError writes a minimal error page, JSON when the client prefers
// JSON (WantsJSONError) and HTML otherwise; message is what PublicError
// allows to show, "" for the status's own message. It is the last resort:
// an application that renders its error pages with templates does so in
// its middleware (cakeerror.Middleware), and only what that middleware
// lets through, or a panic outside it, reaches this page.
func (s *Server) writeError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if message == "" {
		message = statusMessage(status)
	}
	detail := GenericErrorMessage
	if status < 500 {
		detail = "The requested address <strong>'" + html.EscapeString(r.URL.RequestURI()) +
			"'</strong> was not found on this server."
		if status != http.StatusNotFound {
			detail = html.EscapeString(message)
		}
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	if status == http.StatusRequestEntityTooLarge {
		h.Set("Connection", "close")
	}
	if WantsJSONError(r) {
		h.Set("Content-Type", "application/json")
		w.WriteHeader(status)
		// WebExceptionRenderer's serialized variables, url escaped as h()
		// escapes it. Encoding three plain values cannot fail.
		_ = json.NewEncoder(w).Encode(errorBody{Message: message, URL: html.EscapeString(r.URL.RequestURI()), Code: status})
		return
	}
	h.Set("Content-Type", "text/html; charset=UTF-8")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<!DOCTYPE html>\n<html>\n<head><meta charset=\"utf-8\"><title>%s</title></head>\n"+
		"<body>\n<h2>%s</h2>\n<p class=\"error\"><strong>Error: </strong>%s</p>\n</body>\n</html>\n",
		html.EscapeString(message), html.EscapeString(message), detail)
}

// errorBody is the JSON error page: CakePHP serializes message, url and
// code (file and line only in debug mode, which this page has not).
type errorBody struct {
	Message string `json:"message"`
	URL     string `json:"url"`
	Code    int    `json:"code"`
}

// WantsJSONError reports whether the error page is JSON: ErrorController
// offers JsonView besides HTML, so the Accept header chooses JSON when
// application/json is its preferred acceptable type, unless HTML is among
// the client's first choices and JSON is not (a browser's */*), as
// Controller::chooseViewClass decides.
func WantsJSONError(r *http.Request) bool {
	groups := ParseAccept(r.Header.Get("Accept"))
	if len(groups) == 0 {
		return false
	}
	containsType := func(vals []string, want string) bool {
		return slices.ContainsFunc(vals, func(v string) bool { return strings.EqualFold(v, want) })
	}
	if !slices.ContainsFunc(groups, func(g AcceptGroup) bool { return containsType(g.Values, "application/json") }) {
		return false
	}
	top := groups[0].Values
	if containsType(top, "application/json") {
		return true
	}
	return !containsType(top, "text/html") && !containsType(top, "application/xhtml+xml")
}

// ListenAndServe listens on addr ("host:port") and serves until ctx is
// cancelled, then stops accepting connections and waits up to
// ShutdownTimeout for requests in flight. ready, when not nil, is called
// with the address actually listened on (useful with port 0). It returns
// nil after a clean shutdown.
func (s *Server) ListenAndServe(ctx context.Context, addr string, ready func(net.Addr)) error {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	streamShutdownCtx, cancelStreams := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelStreams()
	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: s.config.ReadHeaderTimeout,
		ReadTimeout:       s.config.ReadTimeout,
		WriteTimeout:      s.config.WriteTimeout,
		IdleTimeout:       s.config.IdleTimeout,
		MaxHeaderBytes:    s.config.MaxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(s.logger.Handler(), slog.LevelWarn),
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(context.WithoutCancel(ctx), serverShutdownContextKey{}, streamShutdownCtx)
		},
	}
	if ready != nil {
		ready(l.Addr())
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(l) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	cancelStreams()
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.config.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("shutting down: %w", err)
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
