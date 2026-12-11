package cakehttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

// Stream is a PSR-7 style seekable/readable stream wrapper used by
// StreamFactory, UploadedFile, ServerRequest, and Response.
type Stream struct {
	buf      []byte
	pos      int
	seekable bool
	callback func(w io.Writer) error
}

// NewStream creates a seekable in-memory Stream with content.
func NewStream(content string) *Stream {
	return &Stream{buf: []byte(content), seekable: true}
}

// NewStreamFromBytes creates a seekable in-memory Stream from b.
func NewStreamFromBytes(b []byte) *Stream {
	return &Stream{buf: append([]byte(nil), b...), seekable: true}
}

// NewStreamFromFile reads filename into a Stream.
func NewStreamFromFile(filename string) (*Stream, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return &Stream{buf: data, seekable: true}, nil
}

// NewStreamFromReader reads r into a Stream.
func NewStreamFromReader(r io.Reader) (*Stream, error) {
	if r == nil {
		return NewStream(""), nil
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return &Stream{buf: data, seekable: true}, nil
}

// NewCallbackStream wraps a streaming callback (CakePHP's CallbackStream).
func NewCallbackStream(cb func(w io.Writer) error) *Stream {
	return &Stream{callback: cb, seekable: false}
}

// IsCallback reports whether s is backed by a streaming callback.
func (s *Stream) IsCallback() bool { return s != nil && s.callback != nil }

// WriteTo executes a callback stream or writes the remaining bytes to w.
func (s *Stream) WriteTo(w io.Writer) (int64, error) {
	if s == nil {
		return 0, nil
	}
	if s.callback != nil {
		cw := &countingWriter{w: w}
		err := s.callback(cw)
		return cw.n, err
	}
	n, err := w.Write(s.buf[s.pos:])
	s.pos += n
	return int64(n), err
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// IsSeekable reports whether Seek/Rewind are supported.
func (s *Stream) IsSeekable() bool { return s != nil && s.seekable }

// Rewind resets the read cursor to 0.
func (s *Stream) Rewind() {
	if s != nil && s.seekable {
		s.pos = 0
	}
}

// Tell returns the current cursor offset.
func (s *Stream) Tell() int {
	if s == nil {
		return 0
	}
	return s.pos
}

// EOF reports whether the stream cursor has reached the end.
func (s *Stream) EOF() bool {
	if s == nil {
		return true
	}
	return s.pos >= len(s.buf)
}

// Seek sets the cursor offset.
func (s *Stream) Seek(offset int64, whence int) (int64, error) {
	if s == nil || !s.seekable {
		return 0, errors.New("stream is not seekable")
	}
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = int64(s.pos) + offset
	case io.SeekEnd:
		next = int64(len(s.buf)) + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if next < 0 {
		return 0, errors.New("negative seek position")
	}
	s.pos = int(next)
	return next, nil
}

// Read reads into p from the current cursor position.
func (s *Stream) Read(p []byte) (int, error) {
	if s == nil {
		return 0, io.EOF
	}
	if s.callback != nil {
		var buf bytes.Buffer
		if err := s.callback(&buf); err != nil {
			return 0, err
		}
		s.buf = buf.Bytes()
		s.callback = nil
		s.pos = 0
	}
	if s.pos >= len(s.buf) {
		return 0, io.EOF
	}
	n := copy(p, s.buf[s.pos:])
	s.pos += n
	return n, nil
}

// ReadBytes reads up to length bytes from the current position.
func (s *Stream) ReadBytes(length int) []byte {
	if s == nil || s.pos >= len(s.buf) || length <= 0 {
		return nil
	}
	end := min(s.pos+length, len(s.buf))
	out := append([]byte(nil), s.buf[s.pos:end]...)
	s.pos = end
	return out
}

// Write appends p to the stream at the current cursor position (PSR-7 StreamInterface::write).
func (s *Stream) Write(p []byte) (int, error) {
	if s == nil {
		return 0, errors.New("nil stream")
	}
	if s.pos >= len(s.buf) {
		s.buf = append(s.buf, p...)
		s.pos = len(s.buf)
		return len(p), nil
	}
	end := s.pos + len(p)
	if end > len(s.buf) {
		grown := make([]byte, end)
		copy(grown, s.buf)
		s.buf = grown
	}
	copy(s.buf[s.pos:], p)
	s.pos = end
	return len(p), nil
}

// Close implements io.Closer.
func (s *Stream) Close() error { return nil }

// Contents returns the remaining unread bytes as a string.
func (s *Stream) Contents() string {
	if s == nil {
		return ""
	}
	if s.callback != nil {
		var buf bytes.Buffer
		_ = s.callback(&buf)
		return buf.String()
	}
	if s.pos >= len(s.buf) {
		return ""
	}
	out := string(s.buf[s.pos:])
	s.pos = len(s.buf)
	return out
}

// Bytes returns the full underlying byte slice (invoking callback if needed).
func (s *Stream) Bytes() []byte {
	if s == nil {
		return nil
	}
	if s.callback != nil {
		var buf bytes.Buffer
		_ = s.callback(&buf)
		return buf.Bytes()
	}
	return append([]byte(nil), s.buf...)
}

// String returns the full contents as a string.
func (s *Stream) String() string { return string(s.Bytes()) }

// Size returns the stream length in bytes.
func (s *Stream) Size() int {
	if s == nil {
		return 0
	}
	return len(s.buf)
}

// StreamFactory ports CakePHP's Http\StreamFactory (PSR-17).
type StreamFactory struct{}

// NewStreamFactory returns a new StreamFactory.
func NewStreamFactory() *StreamFactory { return &StreamFactory{} }

// CreateStream creates a Stream from content.
func (*StreamFactory) CreateStream(content string) *Stream { return NewStream(content) }

// CreateStreamFromFile creates a Stream from a file path.
func (*StreamFactory) CreateStreamFromFile(filename string) (*Stream, error) {
	return NewStreamFromFile(filename)
}

// CreateStreamFromResource creates a Stream from an io.Reader.
func (*StreamFactory) CreateStreamFromResource(r io.Reader) (*Stream, error) {
	return NewStreamFromReader(r)
}

// UploadedFileFactory ports CakePHP's Http\UploadedFileFactory (PSR-17).
type UploadedFileFactory struct{}

// NewUploadedFileFactory returns a new UploadedFileFactory.
func NewUploadedFileFactory() *UploadedFileFactory { return &UploadedFileFactory{} }

// CreateUploadedFile constructs an UploadedFile from stream and metadata.
func (*UploadedFileFactory) CreateUploadedFile(stream *Stream, size int64, errCode int, clientFilename, clientMediaType string) *UploadedFile {
	return NewUploadedFile(stream, size, errCode, clientFilename, clientMediaType)
}

// RequestFactory ports CakePHP's Http\RequestFactory (PSR-17).
type RequestFactory struct{}

// NewRequestFactory returns a new RequestFactory.
func NewRequestFactory() *RequestFactory { return &RequestFactory{} }

// CreateRequest builds an *http.Request for method and uri (string or *url.URL).
func (*RequestFactory) CreateRequest(method string, uri any) (*http.Request, error) {
	var raw string
	switch u := uri.(type) {
	case string:
		raw = u
	case *url.URL:
		if u != nil {
			raw = u.String()
		}
	default:
		return nil, fmt.Errorf("invalid URI type %T", uri)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, raw, nil)
	if err != nil {
		return nil, err
	}
	if u, ok := uri.(*url.URL); ok && u != nil {
		req.URL = u
	}
	return req, nil
}

// ResponseFactory ports CakePHP's Http\ResponseFactory (PSR-17).
type ResponseFactory struct{}

// NewResponseFactory returns a new ResponseFactory.
func NewResponseFactory() *ResponseFactory { return &ResponseFactory{} }

// CreateResponse builds a Response with status code (default 200) and optional reason phrase.
func (*ResponseFactory) CreateResponse(code int, reasonPhrase ...string) *Response {
	if code == 0 {
		code = http.StatusOK
	}
	resp := NewResponse().SetStatus(code)
	if len(reasonPhrase) > 0 && reasonPhrase[0] != "" {
		resp.SetReasonPhrase(reasonPhrase[0])
	}
	return resp
}

// UriFactory ports CakePHP's Http\UriFactory (PSR-17).
type UriFactory struct{}

// NewUriFactory returns a new UriFactory.
func NewUriFactory() *UriFactory { return &UriFactory{} }

// CreateURI parses uri into a *url.URL.
func (*UriFactory) CreateURI(raw string) (*url.URL, error) {
	return url.Parse(raw)
}

var multiSlashRe = regexp.MustCompile(`/+`)

// MarshalURIAndBaseFromSAPI computes the virtual request URI, base path, and
// webroot from SAPI/CGI-style server parameters and App.* configuration,
// porting CakePHP's UriFactory::marshalUriAndBaseFromSapi.
func MarshalURIAndBaseFromSAPI(server map[string]any) (uri *url.URL, base string, webroot string) {
	scheme := "http"
	if https := serverString(server, "HTTPS"); https != "" && !strings.EqualFold(https, "off") {
		scheme = "https"
	} else if proto := serverString(server, "HTTP_X_FORWARDED_PROTO"); strings.EqualFold(proto, "https") {
		scheme = "https"
	}

	host := serverString(server, "HTTP_HOST")
	if host == "" {
		host = serverString(server, "SERVER_NAME")
	}
	if host == "" {
		host = "localhost"
	}
	if port := serverString(server, "SERVER_PORT"); port != "" && !strings.Contains(host, ":") {
		if (scheme == "http" && port != "80") || (scheme == "https" && port != "443") {
			host = host + ":" + port
		}
	}

	rawReqURI := serverString(server, "REQUEST_URI")
	rawQuery := serverString(server, "QUERY_STRING")
	rawPath := rawReqURI
	if idx := strings.Index(rawPath, "?"); idx >= 0 {
		if rawQuery == "" {
			rawQuery = rawPath[idx+1:]
		}
		rawPath = rawPath[:idx]
	}
	if rawPath == "" {
		rawPath = "/"
	}

	u := &url.URL{
		Scheme:   scheme,
		Host:     host,
		RawQuery: rawQuery,
	}
	setRawURLPath(u, rawPath)

	base, webroot = computeBaseAndWebroot(server)
	u = updateSAPIPath(base, u)
	if u.Host == "" {
		u.Host = "localhost"
	}
	return u, base, webroot
}

func setRawURLPath(u *url.URL, rawPath string) {
	decoded, err := url.PathUnescape(rawPath)
	if err != nil {
		u.Path = rawPath
		u.RawPath = rawPath
		return
	}
	u.Path = decoded
	u.RawPath = ""
	if u.EscapedPath() != rawPath {
		u.RawPath = rawPath
	}
}

func computeBaseAndWebroot(server map[string]any) (base, webroot string) {
	cfg := core.AppConfig()
	appBase := cfg.Read("App.base")
	appBaseURL := cfg.Read("App.baseUrl")
	appWebroot, _ := cfg.Read("App.webroot").(string)
	if appWebroot == "" {
		appWebroot = "webroot"
	}

	if appBase != nil {
		if b, ok := appBase.(bool); !ok || b {
			baseStr := fmt.Sprint(appBase)
			return baseStr, baseStr + "/"
		}
	}

	baseURLStr, _ := appBaseURL.(string)
	if baseURLStr == "" {
		phpSelf, hasSelf := server["PHP_SELF"]
		if !hasSelf || phpSelf == nil {
			return "", "/"
		}
		selfStr := fmt.Sprint(phpSelf)
		if selfStr == "" {
			return "", "/"
		}
		b := phpDirname(selfStr)
		b = multiSlashRe.ReplaceAllString(b, "/")
		if idx := strings.Index(b, "/index.php"); idx >= 0 {
			b = b[:idx]
		}
		if appWebroot == path.Base(b) {
			b = phpDirname(b)
		}
		if b == "/" || b == "." {
			b = ""
		}
		if b != "" {
			segs := strings.Split(b, "/")
			for i, seg := range segs {
				segs[i] = utility.RawURLEncode(seg)
			}
			b = strings.Join(segs, "/")
		}
		return b, b + "/"
	}

	file := "/" + path.Base(baseURLStr)
	b := phpDirname(baseURLStr)
	if b == "/" || b == "." {
		b = ""
	}
	webrootDir := b + "/"
	docRoot := serverString(server, "DOCUMENT_ROOT")
	if (b != "" || !strings.Contains(docRoot, appWebroot)) && !strings.Contains(webrootDir, "/"+appWebroot+"/") {
		webrootDir += appWebroot + "/"
	}
	return b + file, webrootDir
}

func phpDirname(p string) string {
	if p == "" || p == "/" {
		return "/"
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	idx := strings.LastIndex(p, "/")
	if idx < 0 {
		return "."
	}
	if idx == 0 {
		return "/"
	}
	return p[:idx]
}

func updateSAPIPath(base string, u *url.URL) *url.URL {
	rawPath := u.EscapedPath()
	if base != "" && strings.HasPrefix(rawPath, base) {
		rawPath = rawPath[len(base):]
	}

	appBaseURL, _ := core.AppConfig().Read("App.baseUrl").(string)
	if appBaseURL == "" {
		if rawPath == "" || rawPath == "//" {
			rawPath = "/"
		}
		cp := *u
		setRawURLPath(&cp, rawPath)
		return &cp
	}

	if rawPath == "/index.php" && u.RawQuery != "" {
		rawPath = u.RawQuery
	}
	if rawPath == "" || rawPath == "//" || rawPath == "/index.php" {
		rawPath = "/"
	}

	webroot, _ := core.AppConfig().Read("App.webroot").(string)
	if webroot == "" {
		webroot = "webroot"
	}
	search := ""
	if strings.HasPrefix(rawPath, "/") {
		search = "/"
	}
	search += webroot + "/index.php"
	if strings.HasPrefix(rawPath, search) {
		rawPath = rawPath[len(search):]
	} else if strings.HasSuffix(rawPath, search) {
		rawPath = "/"
	}
	if rawPath == "" {
		rawPath = "/"
	}
	cp := *u
	setRawURLPath(&cp, rawPath)
	return &cp
}

func serverString(server map[string]any, key string) string {
	if server == nil {
		return ""
	}
	v, ok := server[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// ServerRequestFactory ports CakePHP's Http\ServerRequestFactory.
type ServerRequestFactory struct{}

// NewServerRequestFactory returns a new ServerRequestFactory.
func NewServerRequestFactory() *ServerRequestFactory { return &ServerRequestFactory{} }

// CreateServerRequest builds a ServerRequest with method, uri (string or *url.URL),
// and serverParams without SAPI path rewriting, porting
// ServerRequestFactory::createServerRequest.
func (*ServerRequestFactory) CreateServerRequest(method string, uri any, serverParams map[string]any) (*ServerRequest, error) {
	env := make(map[string]any, len(serverParams)+1)
	for k, v := range serverParams {
		env[k] = v
	}
	env["REQUEST_METHOD"] = method

	var u *url.URL
	switch x := uri.(type) {
	case string:
		parsed, err := url.Parse(x)
		if err != nil {
			return nil, err
		}
		u = parsed
	case *url.URL:
		u = x
	default:
		return nil, fmt.Errorf("invalid URI type %T", uri)
	}

	return NewServerRequestFromConfig(ServerRequestConfig{
		Method:      method,
		URI:         u,
		Environment: env,
	})
}

// ServerRequestFromGlobals builds a ServerRequest from SAPI-style maps,
// porting CakePHP's ServerRequestFactory::fromGlobals.
func ServerRequestFromGlobals(
	server map[string]any,
	query map[string]any,
	parsedBody map[string]any,
	cookies map[string]string,
	files map[string]any,
) (*ServerRequest, error) {
	env := make(map[string]any, len(server))
	for k, v := range server {
		env[k] = v
	}
	u, base, webroot := MarshalURIAndBaseFromSAPI(env)

	sess := NewSession(context.Background(), SessionConfig{CookiePath: webroot}, "")
	input := serverString(env, "CAKEPHP_INPUT")
	method := serverString(env, "REQUEST_METHOD")
	if method == "" {
		method = http.MethodGet
	}

	req, err := NewServerRequestFromConfig(ServerRequestConfig{
		Method:      method,
		URI:         u,
		Environment: env,
		Query:       query,
		Cookies:     cookies,
		Base:        base,
		Webroot:     webroot,
		Session:     sess,
		Input:       input,
	})
	if err != nil {
		return nil, err
	}

	// Marshal body & method override
	body := cloneAnyMap(parsedBody)
	origMethod := req.Method()
	override := false
	if (origMethod == http.MethodPut || origMethod == http.MethodDelete || origMethod == http.MethodPatch) &&
		strings.HasPrefix(req.ContentType(), "application/x-www-form-urlencoded") {
		body = ParseForm(req.Body().String(), FormLimits{}.withDefaults())
	}
	if h := req.HeaderLine("X-Http-Method-Override"); h != "" {
		body["_method"] = h
		override = true
	}
	req = req.WithEnv("ORIGINAL_REQUEST_METHOD", origMethod)
	if m, ok := body["_method"].(string); ok && m != "" {
		delete(body, "_method")
		req = req.WithEnv("REQUEST_METHOD", m)
		override = true
	}
	if override {
		switch req.Method() {
		case http.MethodPut, http.MethodPost, http.MethodDelete, http.MethodPatch:
		default:
			body = map[string]any{}
		}
	}
	req = req.WithParsedBody(body)

	// Re-sync URI scheme: ignore X-Forwarded-Proto until trustProxy is enabled.
	syncedURI := *req.URI()
	if https := serverString(env, "HTTPS"); https != "" && !strings.EqualFold(https, "off") {
		syncedURI.Scheme = "https"
	} else {
		syncedURI.Scheme = "http"
	}
	req = req.WithURI(&syncedURI, true)

	// Normalize and merge uploaded files
	if len(files) > 0 {
		normFiles, err := NormalizeUploadedFiles(files)
		if err != nil {
			return nil, err
		}
		req, err = req.WithUploadedFiles(normFiles)
		if err != nil {
			return nil, err
		}
		merged := mergeMapsDeep(req.ParsedBody(), normFiles)
		req = req.WithParsedBody(merged)
	}

	return req, nil
}

func cloneAnyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCloneValue(v)
	}
	return out
}

func deepCloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneAnyMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = deepCloneValue(item)
		}
		return out
	default:
		return v
	}
}

// mergeMapsDeep merges src onto dst, replacing non-map values with src values
// (used when merging normalized UploadedFiles into POST data, like Hash::merge).
func mergeMapsDeep(dst, src map[string]any) map[string]any {
	out := cloneAnyMap(dst)
	for k, sv := range src {
		if sm, ok := sv.(map[string]any); ok {
			if dm, ok := out[k].(map[string]any); ok {
				out[k] = mergeMapsDeep(dm, sm)
				continue
			}
		}
		if ss, ok := sv.([]any); ok {
			if ds, ok := out[k].([]any); ok {
				maxLen := max(len(ds), len(ss))
				merged := make([]any, maxLen)
				copy(merged, ds)
				for i, item := range ss {
					if sm, ok := item.(map[string]any); ok {
						if dm, ok := merged[i].(map[string]any); ok {
							merged[i] = mergeMapsDeep(dm, sm)
							continue
						}
					}
					if item != nil {
						merged[i] = item
					}
				}
				out[k] = merged
				continue
			}
		}
		out[k] = sv
	}
	return out
}
