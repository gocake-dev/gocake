package testsuite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/utility/cakehash"
	"github.com/gocake-dev/gocake/view"
)

// UploadedFile describes a file upload attached to a simulated request.
type UploadedFile struct {
	Filename    string
	ContentType string
	Content     []byte
}

// RequestConfig holds per-request overrides applied by ConfigRequest or
// ReplaceRequest.
type RequestConfig struct {
	Headers     map[string]string
	Cookies     map[string]string
	Environment map[string]string
	URL         string
	Query       url.Values
	Input       string
	Files       map[string]any
	TrustProxy  bool
}

// IntegrationOption configures an IntegrationTest.
type IntegrationOption func(*IntegrationTest)

// WithServerConfig overrides the cakehttp.ServerConfig used for in-process
// requests.
func WithServerConfig(cfg cakehttp.ServerConfig) IntegrationOption {
	return func(it *IntegrationTest) { it.serverConfig = cfg }
}

// WithRoutes attaches a RouteCollection for resolving routing.URLArray targets
// and redirect comparisons.
func WithRoutes(routes *routing.RouteCollection) IntegrationOption {
	return func(it *IntegrationTest) { it.routes = routes }
}

// WithCookieEncryptionKey sets the default AES encryption key (32+ bytes) used
// by CookieEncrypted and AssertCookieEncrypted.
func WithCookieEncryptionKey(key []byte) IntegrationOption {
	return func(it *IntegrationTest) { it.cookieEncryptionKey = append([]byte(nil), key...) }
}

// WithDebug toggles FormProtector debug tokens and verbose body output on
// assertion failures.
func WithDebug(debug bool) IntegrationOption {
	return func(it *IntegrationTest) { it.debug = debug }
}

// IntegrationTest drives in-process HTTP requests against a cakehttp.Application
// using net/http/httptest, porting CakePHP 5's IntegrationTestTrait.
type IntegrationTest struct {
	t            testing.TB
	app          cakehttp.Application
	appFactory   func() cakehttp.Application
	serverConfig cakehttp.ServerConfig
	sessionStore *cakehttp.MemorySessionHandler
	sessionID    string
	routes       *routing.RouteCollection
	mockServices map[string]any

	requestCfg          RequestConfig
	sessionData         map[string]any
	cookies             map[string]string
	cookieEncryptionKey []byte

	csrfEnabled         bool
	csrfCookieName      string
	securityEnabled     bool
	unlockedFields      []string
	retainFlashMessages bool
	disableErrorHandler bool
	debug               bool

	// Captured state from the most recent request.
	response        *cakehttp.Response
	rawRecorder     *httptest.ResponseRecorder
	lastRequest     *cakehttp.ServerRequest
	lastErr         error
	controller      controller.Controller
	viewVars        map[string]any
	viewName        string
	layoutName      string
	filePath        string
	fileCloser      io.Closer
	sessionSnapshot map[string]any
	hasSession      bool
	retainedFlash   map[string]any
}

// NewIntegrationTest creates an IntegrationTest for app and registers Cleanup
// via t.Cleanup.
func NewIntegrationTest(t testing.TB, app cakehttp.Application, opts ...IntegrationOption) *IntegrationTest {
	t.Helper()
	store := cakehttp.NewMemorySessionHandler()
	it := &IntegrationTest{
		t:              t,
		app:            app,
		sessionStore:   store,
		mockServices:   map[string]any{},
		sessionData:    map[string]any{},
		cookies:        map[string]string{},
		csrfCookieName: "csrfToken",
		debug:          true,
		serverConfig: cakehttp.ServerConfig{
			Session: cakehttp.SessionConfig{
				Handler: store,
			},
		},
	}
	for _, opt := range opts {
		opt(it)
	}
	if it.serverConfig.Session.Handler == nil {
		it.serverConfig.Session.Handler = it.sessionStore
	}
	t.Cleanup(it.Cleanup)
	return it
}

// NewIntegrationTestFactory creates an IntegrationTest that invokes factory
// for each request (matching CakePHP's createApp per request).
func NewIntegrationTestFactory(t testing.TB, factory func() cakehttp.Application, opts ...IntegrationOption) *IntegrationTest {
	t.Helper()
	it := NewIntegrationTest(t, nil, opts...)
	it.appFactory = factory
	return it
}

type handlerApp struct {
	handler cakehttp.Handler
}

func (a handlerApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.handler.Handle(req)
}

func (a handlerApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue { return q }

// NewIntegrationTestHandler creates an IntegrationTest wrapping a bare
// cakehttp.Handler (such as a *controller.Factory or cakehttp.HandlerFunc).
func NewIntegrationTestHandler(t testing.TB, handler cakehttp.Handler, opts ...IntegrationOption) *IntegrationTest {
	t.Helper()
	return NewIntegrationTest(t, handlerApp{handler: handler}, opts...)
}

// ConfigApplication configures an application factory called before each
// request.
func (it *IntegrationTest) ConfigApplication(factory func() cakehttp.Application) *IntegrationTest {
	it.appFactory = factory
	it.app = nil
	return it
}

// MockService registers a replacement concrete value or core.Factory for id on
// applications implementing core.ContainerApplication.
func (it *IntegrationTest) MockService(id string, concrete any) *IntegrationTest {
	it.mockServices[id] = concrete
	return it
}

// RemoveMockService removes a previously registered mock service override.
func (it *IntegrationTest) RemoveMockService(id string) *IntegrationTest {
	delete(it.mockServices, id)
	return it
}

// Cleanup resets request, session, cookie, and response state and closes any
// captured file response handle.
func (it *IntegrationTest) Cleanup() {
	if it.fileCloser != nil {
		_ = it.fileCloser.Close()
		it.fileCloser = nil
	}
	it.requestCfg = RequestConfig{}
	it.sessionData = map[string]any{}
	it.cookies = map[string]string{}
	it.response = nil
	it.rawRecorder = nil
	it.lastRequest = nil
	it.lastErr = nil
	it.controller = nil
	it.viewVars = nil
	it.viewName = ""
	it.layoutName = ""
	it.filePath = ""
	it.sessionSnapshot = nil
	it.hasSession = false
	it.retainedFlash = nil
	it.csrfEnabled = false
	it.securityEnabled = false
	it.retainFlashMessages = false
	it.disableErrorHandler = false
}

// ConfigRequest merges cfg into the pending request configuration.
func (it *IntegrationTest) ConfigRequest(cfg RequestConfig) *IntegrationTest {
	if len(cfg.Headers) > 0 {
		if it.requestCfg.Headers == nil {
			it.requestCfg.Headers = map[string]string{}
		}
		for k, v := range cfg.Headers {
			it.requestCfg.Headers[k] = v
		}
	}
	if len(cfg.Cookies) > 0 {
		if it.requestCfg.Cookies == nil {
			it.requestCfg.Cookies = map[string]string{}
		}
		for k, v := range cfg.Cookies {
			it.requestCfg.Cookies[k] = v
		}
	}
	if len(cfg.Environment) > 0 {
		if it.requestCfg.Environment == nil {
			it.requestCfg.Environment = map[string]string{}
		}
		for k, v := range cfg.Environment {
			it.requestCfg.Environment[k] = v
		}
	}
	if len(cfg.Query) > 0 {
		if it.requestCfg.Query == nil {
			it.requestCfg.Query = url.Values{}
		}
		for k, vals := range cfg.Query {
			it.requestCfg.Query[k] = append([]string(nil), vals...)
		}
	}
	if len(cfg.Files) > 0 {
		if it.requestCfg.Files == nil {
			it.requestCfg.Files = map[string]any{}
		}
		for k, v := range cfg.Files {
			it.requestCfg.Files[k] = v
		}
	}
	if cfg.URL != "" {
		it.requestCfg.URL = cfg.URL
	}
	if cfg.Input != "" {
		it.requestCfg.Input = cfg.Input
	}
	if cfg.TrustProxy {
		it.requestCfg.TrustProxy = true
	}
	return it
}

// ReplaceRequest replaces the pending request configuration with cfg.
func (it *IntegrationTest) ReplaceRequest(cfg RequestConfig) *IntegrationTest {
	it.requestCfg = cfg
	return it
}

// RequestAsJSON sets Accept and Content-Type request headers to application/json.
func (it *IntegrationTest) RequestAsJSON() *IntegrationTest {
	return it.ConfigRequest(RequestConfig{
		Headers: map[string]string{
			"Accept":       "application/json",
			"Content-Type": "application/json",
		},
	})
}

// Session writes data into the session before the next request (new top-level
// keys override earlier ones).
func (it *IntegrationTest) Session(data map[string]any) *IntegrationTest {
	if it.sessionData == nil {
		it.sessionData = map[string]any{}
	}
	for k, v := range data {
		it.sessionData[k] = v
	}
	return it
}

// Cookie adds a request cookie for subsequent requests.
func (it *IntegrationTest) Cookie(name, value string) *IntegrationTest {
	if it.cookies == nil {
		it.cookies = map[string]string{}
	}
	it.cookies[name] = value
	return it
}

// CookieEncrypted encrypts value using utility.EncryptCookie (AES-CBC with
// CakePHP's "Q2FrZQ==." prefix) and adds it to the request cookie jar.
// Arrays/maps are JSON-encoded via utility.ImplodeCookieValue first.
func (it *IntegrationTest) CookieEncrypted(name string, value any, key ...[]byte) error {
	encKey, err := it.resolveCookieKey(key...)
	if err != nil {
		return err
	}
	if len(key) > 0 && len(key[0]) > 0 {
		it.cookieEncryptionKey = append([]byte(nil), key[0]...)
	}
	imploded, err := utility.ImplodeCookieValue(value)
	if err != nil {
		return err
	}
	encrypted, err := utility.EncryptCookie(imploded, encKey)
	if err != nil {
		return err
	}
	it.Cookie(name, encrypted)
	return nil
}

func (it *IntegrationTest) resolveCookieKey(key ...[]byte) ([]byte, error) {
	if len(key) > 0 && len(key[0]) > 0 {
		return key[0], nil
	}
	if len(it.cookieEncryptionKey) > 0 {
		return it.cookieEncryptionKey, nil
	}
	salt, err := utility.Salt()
	if err != nil {
		return nil, err
	}
	return []byte(salt), nil
}

// EnableCsrfToken enables automatic CSRF cookie/session and _csrfToken field
// injection for subsequent requests. cookieName defaults to "csrfToken".
func (it *IntegrationTest) EnableCsrfToken(cookieName ...string) *IntegrationTest {
	it.csrfEnabled = true
	if len(cookieName) > 0 && cookieName[0] != "" {
		it.csrfCookieName = cookieName[0]
	} else {
		it.csrfCookieName = "csrfToken"
	}
	return it
}

// EnableSecurityToken enables automatic form.FormProtector _Token generation
// for subsequent requests.
func (it *IntegrationTest) EnableSecurityToken() *IntegrationTest {
	it.securityEnabled = true
	return it
}

// SetUnlockedFields sets top-level field names excluded from FormProtector
// token signing.
func (it *IntegrationTest) SetUnlockedFields(fields ...string) *IntegrationTest {
	it.unlockedFields = append([]string(nil), fields...)
	return it
}

// EnableRetainFlashMessages preserves Flash messages across rendering so
// AssertFlashMessage* assertions can inspect them even after a template
// consumes Flash from the session.
func (it *IntegrationTest) EnableRetainFlashMessages() *IntegrationTest {
	it.retainFlashMessages = true
	return it
}

// DisableErrorHandlerMiddleware removes cakeerror.Middleware from the
// middleware queue and causes SendRequest to return unhandled errors directly
// instead of rendering an error response.
func (it *IntegrationTest) DisableErrorHandlerMiddleware() *IntegrationTest {
	it.disableErrorHandler = true
	return it
}

// SetDebug configures whether FormProtector includes _Token.debug and whether
// body assertions include response dumps on failure.
func (it *IntegrationTest) SetDebug(debug bool) *IntegrationTest {
	it.debug = debug
	return it
}

// Response returns the most recent *cakehttp.Response, or nil.
func (it *IntegrationTest) Response() *cakehttp.Response { return it.response }

// LastRequest returns the most recent *cakehttp.ServerRequest, or nil.
func (it *IntegrationTest) LastRequest() *cakehttp.ServerRequest { return it.lastRequest }

// LastError returns the last error produced during request dispatch, or nil.
func (it *IntegrationTest) LastError() error { return it.lastErr }

// Controller returns the controller captured during the last request, or nil.
func (it *IntegrationTest) Controller() controller.Controller { return it.controller }

// ViewVariable returns the view variable named name from the captured
// controller/view, or nil when absent.
func (it *IntegrationTest) ViewVariable(name string) any {
	if it.viewVars != nil {
		if v, ok := it.viewVars[name]; ok {
			return v
		}
	}
	if it.controller != nil {
		if b := extractViewBuilder(it.controller); b != nil {
			return b.Var(name)
		}
	}
	return nil
}

// GetSession returns a read-only TestSession view over the session snapshot
// captured at the end of the last request (or pre-configured session data).
func (it *IntegrationTest) GetSession() *TestSession {
	if it.hasSession {
		return NewTestSession(it.sessionSnapshot)
	}
	return NewTestSession(nil)
}

// SetResponseFile records a file path (and optional io.Closer) on req so
// AssertFileResponse can verify that the response sent that file and close its
// handle afterward.
func SetResponseFile(req *cakehttp.ServerRequest, path string, closer io.Closer) {
	if req == nil {
		return
	}
	if raw, ok := req.Attribute(integrationAttrKey); ok {
		if it, ok := raw.(*IntegrationTest); ok {
			it.filePath = path
			it.fileCloser = closer
		}
	}
}

// SetViewMetadata allows custom handlers or spy wrappers to record template,
// layout, and view variables on req for AssertTemplate, AssertLayout, and
// ViewVariable.
func SetViewMetadata(req *cakehttp.ServerRequest, template, layout string, vars map[string]any) {
	if req == nil {
		return
	}
	if raw, ok := req.Attribute(integrationAttrKey); ok {
		if it, ok := raw.(*IntegrationTest); ok {
			if it.viewName == "" && template != "" {
				it.viewName = template
			}
			if layout != "" {
				it.layoutName = layout
			}
			if vars != nil {
				it.viewVars = maps.Clone(vars)
			}
		}
	}
}

const integrationAttrKey = "_testsuite_integration"

// CaptureFlash snapshots current Flash messages from req.Session() into the
// active IntegrationTest when EnableRetainFlashMessages is enabled.
func CaptureFlash(req *cakehttp.ServerRequest) {
	if it, ok := IntegrationFromRequest(req); ok && it.retainFlashMessages {
		it.captureFlashFromRequest(req)
	}
}

// SpyFactory wraps a *controller.Factory so IntegrationTest automatically
// captures the controller, view variables, template name, layout name, and
// retained Flash messages.
func SpyFactory(f *controller.Factory) cakehttp.Handler {
	return cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		it, _ := IntegrationFromRequest(req)
		c, err := f.Create(req)
		if err != nil {
			return nil, err
		}
		if it != nil {
			it.controller = c
		}
		resp, err := controller.Invoke(req.Context(), c)
		if it != nil {
			it.captureControllerState(c)
		}
		return resp, err
	})
}

type viewBuilderController interface {
	ViewBuilder() *view.Builder
}

func extractViewBuilder(c controller.Controller) *view.Builder {
	if vbc, ok := c.(viewBuilderController); ok {
		return vbc.ViewBuilder()
	}
	return nil
}

// IntegrationFromRequest retrieves the active *IntegrationTest from req, if any.
func IntegrationFromRequest(req *cakehttp.ServerRequest) (*IntegrationTest, bool) {
	if req == nil {
		return nil, false
	}
	raw, ok := req.Attribute(integrationAttrKey)
	if !ok {
		return nil, false
	}
	it, ok := raw.(*IntegrationTest)
	return it, ok
}

func (it *IntegrationTest) captureControllerState(c controller.Controller) {
	if c == nil {
		return
	}
	it.controller = c
	if vb := extractViewBuilder(c); vb != nil {
		it.viewVars = maps.Clone(vb.Vars())
		if it.viewName == "" && vb.Template() != "" {
			it.viewName = vb.Template()
		}
		if it.layoutName == "" && vb.Layout() != "" {
			it.layoutName = vb.Layout()
		}
	}
}

// Get performs an in-process GET request to target (string URL or routing.URLArray).
func (it *IntegrationTest) Get(ctx context.Context, target any) error {
	return it.SendRequest(ctx, http.MethodGet, target, nil)
}

// GetWithData performs an in-process GET request with data (used to test token
// injection behavior on GET requests with non-empty data).
func (it *IntegrationTest) GetWithData(ctx context.Context, target any, data any) error {
	return it.SendRequest(ctx, http.MethodGet, target, data)
}

// Post performs an in-process POST request to target with optional body data.
func (it *IntegrationTest) Post(ctx context.Context, target any, data ...any) error {
	var body any
	if len(data) > 0 {
		body = data[0]
	}
	return it.SendRequest(ctx, http.MethodPost, target, body)
}

// Put performs an in-process PUT request to target with optional body data.
func (it *IntegrationTest) Put(ctx context.Context, target any, data ...any) error {
	var body any
	if len(data) > 0 {
		body = data[0]
	}
	return it.SendRequest(ctx, http.MethodPut, target, body)
}

// Patch performs an in-process PATCH request to target with optional body data.
func (it *IntegrationTest) Patch(ctx context.Context, target any, data ...any) error {
	var body any
	if len(data) > 0 {
		body = data[0]
	}
	return it.SendRequest(ctx, http.MethodPatch, target, body)
}

// Delete performs an in-process DELETE request to target.
func (it *IntegrationTest) Delete(ctx context.Context, target any) error {
	return it.SendRequest(ctx, http.MethodDelete, target, nil)
}

// Head performs an in-process HEAD request to target.
func (it *IntegrationTest) Head(ctx context.Context, target any) error {
	return it.SendRequest(ctx, http.MethodHead, target, nil)
}

// Options performs an in-process OPTIONS request to target.
func (it *IntegrationTest) Options(ctx context.Context, target any) error {
	return it.SendRequest(ctx, http.MethodOptions, target, nil)
}

// ResolveURL resolves target (a string or routing.URLArray) into a URL string.
func (it *IntegrationTest) ResolveURL(target any) (string, error) {
	switch u := target.(type) {
	case string:
		return u, nil
	case routing.URLArray:
		routes := it.routes
		if routes == nil {
			app := it.peekApp()
			if ra, ok := app.(routing.RoutingApplication); ok {
				routes = routing.LoadRoutes(nil, ra)
			}
		}
		if routes == nil {
			return "", fmt.Errorf("%w: no routes available to resolve URLArray", ErrTestSuite)
		}
		return routes.URL(u, routing.MatchContext{})
	default:
		return "", fmt.Errorf("%w: unsupported URL target type %T", ErrTestSuite, target)
	}
}

func (it *IntegrationTest) peekApp() cakehttp.Application {
	if it.app != nil {
		return it.app
	}
	if it.appFactory != nil {
		return it.appFactory()
	}
	return nil
}

func (it *IntegrationTest) resolveApp(ctx context.Context) (cakehttp.Application, error) {
	app := it.app
	if it.appFactory != nil {
		app = it.appFactory()
	}
	if app == nil {
		return nil, fmt.Errorf("%w: cannot load application for integration testing", ErrTestSuite)
	}
	if len(it.mockServices) > 0 {
		if ca, ok := app.(core.ContainerApplication); ok && ca.Container() != nil {
			applyMockServices(ctx, ca.Container(), it.mockServices)
		}
	}
	return app, nil
}

var trailingNumericRe = regexp.MustCompile(`(\.\d+)+$`)

// CastDataToString recursively casts scalar values in data to strings,
// matching CakePHP's IntegrationTestTrait::_castToString: false becomes "0",
// true becomes "1", UploadedFile values and PHP-style upload maps containing
// "error", "tmp_name", and "size" are preserved unchanged.
func CastDataToString(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = castValueToString(v)
	}
	return out
}

func castValueToString(v any) any {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return val
	case bool:
		if val {
			return "1"
		}
		return "0"
	case int:
		return strconv.Itoa(val)
	case int64:
		return strconv.FormatInt(val, 10)
	case uint64:
		return strconv.FormatUint(val, 10)
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(val), 'f', -1, 32)
	case UploadedFile, *UploadedFile:
		return val
	case map[string]any:
		if isUploadFileMap(val) {
			return val
		}
		return CastDataToString(val)
	case []any:
		cp := make([]any, len(val))
		for i, elem := range val {
			cp[i] = castValueToString(elem)
		}
		return cp
	default:
		return val
	}
}

func isUploadFileMap(m map[string]any) bool {
	_, hasErr := m["error"]
	_, hasTmp := m["tmp_name"]
	_, hasSize := m["size"]
	return hasErr && hasTmp && hasSize
}

// SendRequest builds and dispatches an in-process HTTP request through
// cakehttp.Server and httptest.ResponseRecorder, capturing response, headers,
// cookies, session, flash, controller/view metadata, and errors.
func (it *IntegrationTest) SendRequest(ctx context.Context, method string, target any, data any) error {
	it.t.Helper()
	if it.fileCloser != nil {
		_ = it.fileCloser.Close()
		it.fileCloser = nil
	}
	it.response = nil
	it.rawRecorder = nil
	it.lastRequest = nil
	it.lastErr = nil
	it.controller = nil
	it.viewVars = nil
	it.viewName = ""
	it.layoutName = ""
	it.filePath = ""
	it.retainedFlash = nil

	app, err := it.resolveApp(ctx)
	if err != nil {
		it.lastErr = err
		return err
	}

	resolvedURL, err := it.ResolveURL(target)
	if err != nil {
		it.lastErr = err
		return err
	}

	parsedURL, err := url.Parse(resolvedURL)
	if err != nil {
		it.lastErr = err
		return err
	}
	if parsedURL.Path == "" {
		parsedURL.Path = "/"
	}
	q := parsedURL.Query()
	for k, vals := range it.requestCfg.Query {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	parsedURL.RawQuery = q.Encode()

	tokenURL := parsedURL.EscapedPath()
	if parsedURL.RawQuery != "" {
		tokenURL += "?" + parsedURL.RawQuery
	}

	// Build request body and headers.
	headers := http.Header{}
	for k, v := range it.requestCfg.Headers {
		headers.Set(k, v)
	}
	for k, v := range it.requestCfg.Environment {
		switch strings.ToUpper(k) {
		case "HTTP_REFERER":
			headers.Set("Referer", v)
		case "HTTP_HOST":
			if parsedURL.Host == "" {
				parsedURL.Host = v
			}
		case "HTTPS":
			if strings.EqualFold(v, "on") || v == "1" {
				parsedURL.Scheme = "https"
			}
		case "CONTENT_TYPE":
			headers.Set("Content-Type", v)
		case "HTTP_ACCEPT":
			headers.Set("Accept", v)
		default:
			if strings.HasPrefix(strings.ToUpper(k), "HTTP_") {
				hdr := strings.ReplaceAll(strings.TrimPrefix(strings.ToUpper(k), "HTTP_"), "_", "-")
				headers.Set(hdr, v)
			}
		}
	}

	// Merge cookies from cookie jar and ConfigRequest.Cookies.
	reqCookies := maps.Clone(it.cookies)
	if reqCookies == nil {
		reqCookies = map[string]string{}
	}
	for k, v := range it.requestCfg.Cookies {
		reqCookies[k] = v
	}

	bodyReader, contentType, err := it.buildBody(method, tokenURL, data, headers.Get("Content-Type"), reqCookies)
	if err != nil {
		it.lastErr = err
		return err
	}
	if contentType != "" && headers.Get("Content-Type") == "" {
		headers.Set("Content-Type", contentType)
	}

	scheme := parsedURL.Scheme
	if scheme == "" {
		scheme = "http"
	}
	host := parsedURL.Host
	if host == "" {
		host = "localhost"
	}
	reqTarget := parsedURL.RequestURI()
	fullURL := scheme + "://" + host + reqTarget

	httpReq := httptest.NewRequestWithContext(ctx, strings.ToUpper(method), fullURL, bodyReader)
	httpReq.Host = host
	for k, vals := range headers {
		httpReq.Header[k] = append([]string(nil), vals...)
	}
	if user, ok := it.requestCfg.Environment["PHP_AUTH_USER"]; ok {
		httpReq.SetBasicAuth(user, it.requestCfg.Environment["PHP_AUTH_PW"])
	}
	if it.sessionID != "" {
		sessionCookieName := it.serverConfig.Session.WithDefaults().Cookie
		if _, exists := reqCookies[sessionCookieName]; !exists {
			reqCookies[sessionCookieName] = it.sessionID
		}
	}
	var cookiePairs []string
	cookieNames := make([]string, 0, len(reqCookies))
	for k := range reqCookies {
		cookieNames = append(cookieNames, k)
	}
	sort.Strings(cookieNames)
	for _, k := range cookieNames {
		cookiePairs = append(cookiePairs, k+"="+utility.RawURLEncode(reqCookies[k]))
	}
	if len(cookiePairs) > 0 {
		httpReq.Header.Set("Cookie", strings.Join(cookiePairs, "; "))
	}

	// Hook global event manager listeners for controller/view spying (mirroring
	// CakePHP's controllerSpy) for the duration of this request.
	unsub := it.attachEventSpies()
	defer unsub()

	wrapped := &spyApplication{
		inner:               app,
		it:                  it,
		disableErrorHandler: it.disableErrorHandler,
	}

	cfg := it.serverConfig
	if it.requestCfg.TrustProxy {
		cfg.TrustProxy = true
	}
	srv := cakehttp.NewServer(wrapped, cfg, nil) //nolint:contextcheck // cakehttp.NewServer builds server middleware outside request context
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httpReq)
	it.rawRecorder = rec

	// If ErrorHandlerMiddleware was disabled and an error occurred, return it
	// directly rather than keeping a synthetic 500 response.
	if it.disableErrorHandler && it.lastErr != nil {
		it.response = nil
		return it.lastErr
	}

	// Build/sync the captured response from recorder when spy did not get one
	// (e.g., error rendered by Server or middleware).
	if it.response == nil {
		it.response = responseFromRecorder(rec)
	} else {
		// Ensure Set-Cookie headers written by Server (e.g. session cookie)
		// are visible on it.response too.
		mergeRecorderCookies(it.response, rec.Result().Cookies())
	}

	// Persist session cookie ID across requests in the same test.
	sessionCookieName := cfg.Session.WithDefaults().Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookieName && c.Value != "" {
			it.sessionID = c.Value
		}
	}

	// Retain flash messages if enabled.
	if it.retainFlashMessages && len(it.retainedFlash) > 0 {
		if it.sessionSnapshot == nil {
			it.sessionSnapshot = map[string]any{}
		}
		it.sessionSnapshot["Flash"] = it.retainedFlash
		it.hasSession = true
	}

	return nil
}

func (it *IntegrationTest) buildBody(method, tokenURL string, data any, existingContentType string, reqCookies map[string]string) (io.Reader, string, error) {
	if it.requestCfg.Input != "" && data == nil {
		return strings.NewReader(it.requestCfg.Input), existingContentType, nil
	}
	switch v := data.(type) {
	case nil:
		if len(it.requestCfg.Files) > 0 {
			return encodeMultipart(nil, it.requestCfg.Files)
		}
		if strings.ToUpper(method) != http.MethodGet && (it.csrfEnabled || it.securityEnabled) {
			m := map[string]any{}
			if err := it.addTokens(tokenURL, m, method, reqCookies); err != nil {
				return nil, "", err
			}
			if len(m) > 0 {
				return strings.NewReader(encodeFormMap(CastDataToString(m))), "application/x-www-form-urlencoded", nil
			}
		}
		return nil, "", nil
	case string:
		return strings.NewReader(v), existingContentType, nil
	case []byte:
		return bytes.NewReader(v), existingContentType, nil
	case url.Values:
		return strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", nil
	case map[string]any:
		payload := maps.Clone(v)
		lowerCT := strings.ToLower(existingContentType)
		isJSON := strings.Contains(lowerCT, "application/json")
		isExplicitForm := strings.Contains(lowerCT, "application/x-www-form-urlencoded")
		hasFiles := len(it.requestCfg.Files) > 0 || mapContainsUploads(payload)

		if !isJSON && !isExplicitForm && (strings.ToUpper(method) != http.MethodGet || len(payload) > 0) {
			if err := it.addTokens(tokenURL, payload, method, reqCookies); err != nil {
				return nil, "", err
			}
		}

		if isJSON {
			raw, err := json.Marshal(payload)
			if err != nil {
				return nil, "", err
			}
			return bytes.NewReader(raw), "application/json", nil
		}
		if hasFiles {
			files := maps.Clone(it.requestCfg.Files)
			if files == nil {
				files = map[string]any{}
			}
			extractUploads(payload, files)
			return encodeMultipart(CastDataToString(payload), files)
		}
		return strings.NewReader(encodeFormMap(CastDataToString(payload))), "application/x-www-form-urlencoded", nil
	default:
		return nil, "", fmt.Errorf("%w: unsupported request body type %T", ErrTestSuite, data)
	}
}

func (it *IntegrationTest) addTokens(tokenURL string, data map[string]any, method string, reqCookies map[string]string) error {
	if it.securityEnabled {
		filtered := maps.Clone(data)
		for _, unlocked := range it.unlockedFields {
			delete(filtered, unlocked)
		}
		flat := cakehash.Flatten(filtered, ".")
		keys := make([]string, 0, len(flat))
		for k := range flat {
			keys = append(keys, trailingNumericRe.ReplaceAllString(k, ""))
		}
		sort.Strings(keys)

		fp := form.NewFormProtector(it.debug, it.unlockedFields...)
		for _, k := range keys {
			fp.AddField(k, true, nil)
		}
		sessID := it.sessionID
		if sessID == "" {
			sessID = "cli"
		}
		tokData, err := fp.BuildTokenData(tokenURL, sessID)
		if err != nil {
			return err
		}
		if !it.debug {
			delete(tokData, "debug")
		}
		data["_Token"] = tokData
	}

	if it.csrfEnabled {
		keyName := it.csrfCookieName
		if keyName == "" {
			keyName = "csrfToken"
		}
		token := reqCookies[keyName]
		if token == "" {
			if s, ok := it.sessionData[keyName].(string); ok && s != "" {
				token = s
			}
		}
		if token == "" {
			var err error
			token, err = cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}).CreateToken()
			if err != nil {
				return err
			}
		}
		reqCookies[keyName] = token
		it.cookies[keyName] = token
		it.sessionData[keyName] = token

		upperMethod := strings.ToUpper(method)
		if _, exists := data["_csrfToken"]; !exists && upperMethod != http.MethodGet && upperMethod != http.MethodOptions {
			data["_csrfToken"] = token
		}
	}
	return nil
}

func encodeFormMap(data map[string]any) string {
	var pairs []string
	encodeFormRecursive("", data, &pairs)
	return strings.Join(pairs, "&")
}

func encodeFormRecursive(prefix string, val any, pairs *[]string) {
	switch v := val.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			next := k
			if prefix != "" {
				next = prefix + "[" + k + "]"
			}
			encodeFormRecursive(next, v[k], pairs)
		}
	case []any:
		for i, elem := range v {
			next := fmt.Sprintf("%s[%d]", prefix, i)
			encodeFormRecursive(next, elem, pairs)
		}
	default:
		if prefix != "" {
			*pairs = append(*pairs, url.QueryEscape(prefix)+"="+url.QueryEscape(fmt.Sprint(v)))
		}
	}
}

func mapContainsUploads(m map[string]any) bool {
	for _, v := range m {
		switch val := v.(type) {
		case UploadedFile, *UploadedFile:
			return true
		case map[string]any:
			if isUploadFileMap(val) || mapContainsUploads(val) {
				return true
			}
		}
	}
	return false
}

func extractUploads(data, files map[string]any) {
	for k, v := range data {
		switch val := v.(type) {
		case UploadedFile, *UploadedFile:
			files[k] = val
			delete(data, k)
		case map[string]any:
			if isUploadFileMap(val) {
				files[k] = val
				delete(data, k)
			}
		}
	}
}

func encodeMultipart(fields map[string]any, files map[string]any) (io.Reader, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	var pairs []string
	encodeFormRecursive("", fields, &pairs)
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		uk, _ := url.QueryUnescape(k)
		uv, _ := url.QueryUnescape(v)
		if err := w.WriteField(uk, uv); err != nil {
			return nil, "", err
		}
	}

	if err := writeMultipartFiles(w, "", files); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

func writeMultipartFiles(w *multipart.Writer, prefix string, files map[string]any) error {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fieldName := k
		if prefix != "" {
			fieldName = prefix + "[" + k + "]"
		}
		switch f := files[k].(type) {
		case UploadedFile:
			part, err := w.CreateFormFile(fieldName, f.Filename)
			if err != nil {
				return err
			}
			if _, err := part.Write(f.Content); err != nil {
				return err
			}
		case *UploadedFile:
			if f == nil {
				continue
			}
			part, err := w.CreateFormFile(fieldName, f.Filename)
			if err != nil {
				return err
			}
			if _, err := part.Write(f.Content); err != nil {
				return err
			}
		case map[string]any:
			if isUploadFileMap(f) {
				filename := fmt.Sprint(f["name"])
				if filename == "" || filename == "<nil>" {
					filename = "upload.bin"
				}
				var content []byte
				if tmpPath, ok := f["tmp_name"].(string); ok && tmpPath != "" {
					if data, err := os.ReadFile(tmpPath); err == nil {
						content = data
					}
				}
				part, err := w.CreateFormFile(fieldName, filename)
				if err != nil {
					return err
				}
				if _, err := part.Write(content); err != nil {
					return err
				}
			} else {
				if err := writeMultipartFiles(w, fieldName, f); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (it *IntegrationTest) attachEventSpies() func() {
	em := event.Instance()
	initL := event.Func(func(_ context.Context, e *event.Event) error {
		if c, ok := e.Subject().(controller.Controller); ok {
			it.controller = c
		}
		return nil
	})
	beforeRenderL := event.Func(func(_ context.Context, e *event.Event) error {
		if it.retainFlashMessages {
			if req, ok := e.Data("request").(*cakehttp.ServerRequest); ok {
				it.captureFlashFromRequest(req)
			}
		}
		return nil
	})
	viewRenderL := event.Func(func(_ context.Context, e *event.Event) error {
		if it.viewName == "" {
			if name, ok := e.Data("viewFile").(string); ok && name != "" {
				it.viewName = name
			}
		}
		return nil
	})
	viewLayoutL := event.Func(func(_ context.Context, e *event.Event) error {
		if name, ok := e.Data("layoutFile").(string); ok && name != "" {
			it.layoutName = name
		}
		return nil
	})

	em.On("Controller.initialize", initL)
	em.On("Controller.beforeRender", beforeRenderL, event.Priority(-100))
	em.On("Controller.beforeRedirect", beforeRenderL, event.Priority(-100))
	em.On("View.beforeRender", viewRenderL)
	em.On("View.beforeLayout", viewLayoutL)

	return func() {
		em.Off("Controller.initialize", initL)
		em.Off("Controller.beforeRender", beforeRenderL)
		em.Off("Controller.beforeRedirect", beforeRenderL)
		em.Off("View.beforeRender", viewRenderL)
		em.Off("View.beforeLayout", viewLayoutL)
	}
}

func (it *IntegrationTest) captureFlashFromRequest(req *cakehttp.ServerRequest) {
	if req == nil || req.Session() == nil {
		return
	}
	raw := req.Session().Read("Flash")
	if m, ok := raw.(map[string]any); ok && len(m) > 0 {
		if it.retainedFlash == nil {
			it.retainedFlash = map[string]any{}
		}
		for k, v := range m {
			it.retainedFlash[k] = v
		}
	}
}

func responseFromRecorder(rec *httptest.ResponseRecorder) *cakehttp.Response {
	res := rec.Result()
	defer func() { _ = res.Body.Close() }()
	resp := cakehttp.NewResponse().SetStatus(res.StatusCode)
	for k, vals := range res.Header {
		if strings.EqualFold(k, "Set-Cookie") {
			continue
		}
		resp.Header()[k] = append([]string(nil), vals...)
	}
	for _, c := range res.Cookies() {
		dec, err := url.PathUnescape(c.Value)
		if err == nil {
			c.Value = dec
		}
		_ = resp.SetCookie(c)
	}
	body, _ := io.ReadAll(res.Body)
	resp.SetBody(string(body))
	return resp
}

func mergeRecorderCookies(resp *cakehttp.Response, cookies []*http.Cookie) {
	for _, c := range cookies {
		if resp.Cookie(c.Name) == nil {
			cp := *c //nolint:gosec // copying response cookie returned by application under test
			if dec, err := url.PathUnescape(cp.Value); err == nil {
				cp.Value = dec
			}
			_ = resp.SetCookie(&cp)
		}
	}
}

type spyApplication struct {
	inner               cakehttp.Application
	it                  *IntegrationTest
	disableErrorHandler bool
}

func (s *spyApplication) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return s.inner.Handle(req)
}

func (s *spyApplication) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	innerQueue := s.inner.Middleware(cakehttp.NewMiddlewareQueue())
	out := cakehttp.NewMiddlewareQueue()

	// Outer spy runs first: injects session data, attaches integration test
	// attribute, captures final response, session snapshot, and errors.
	out.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		req = req.WithAttribute(integrationAttrKey, s.it)
		if len(s.it.sessionData) > 0 && req.Session() != nil {
			req.Session().WriteMany(s.it.sessionData)
			if s.it.retainFlashMessages {
				s.it.captureFlashFromRequest(req)
			}
		}
		if s.it.sessionID == "" && req.Session() != nil {
			if id := req.Session().ID(); id != "" {
				s.it.sessionID = id
			}
		}
		s.it.lastRequest = req

		resp, err := next.Handle(req)
		if err != nil {
			s.it.lastErr = err
		}
		if resp != nil {
			s.it.response = resp
		}
		if req.Session() != nil {
			if s.it.retainFlashMessages {
				s.it.captureFlashFromRequest(req)
			}
			s.it.sessionSnapshot = req.Session().ReadAll()
			s.it.hasSession = true
			if id := req.Session().ID(); id != "" {
				s.it.sessionID = id
			}
		}
		return resp, err
	}))

	for _, m := range innerQueue.All() {
		if s.disableErrorHandler {
			if _, isErrMw := m.(*cakeerror.Middleware); isErrMw {
				continue
			}
		}
		out.Add(m)
	}
	return out
}

// Forward optional interfaces so cakehttp.NewServer runs plugin/event hooks.
func (s *spyApplication) Plugins() *core.PluginCollection {
	if pa, ok := s.inner.(core.PluginApplication); ok && pa.Plugins() != nil {
		return pa.Plugins()
	}
	return core.NewPluginCollection(nil)
}

func (s *spyApplication) EventManager() *event.Manager {
	if ea, ok := s.inner.(event.DispatcherApplication); ok {
		return ea.EventManager()
	}
	return event.Instance()
}

// FormatVerboseError builds CakePHP's "Possibly related to ..." / "Caused by ..."
// error chain string for verbose integration assertion failures.
func FormatVerboseError(err error) string {
	if err == nil {
		return ""
	}
	var b strings.Builder
	cur := err
	for idx := 0; cur != nil; idx++ {
		if idx == 0 {
			fmt.Fprintf(&b, "\nPossibly related to `%T`: %q\n", cur, cur.Error())
		} else {
			fmt.Fprintf(&b, "Caused by `%T`: %q\n", cur, cur.Error())
		}
		cur = errors.Unwrap(cur)
	}
	return b.String()
}
