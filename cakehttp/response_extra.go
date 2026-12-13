package cakehttp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/core"
)

// ErrInvalidStatusCode is returned by WithStatus for codes outside 100..599.
var ErrInvalidStatusCode = errors.New("invalid status code")

const (
	httpDateRFC7231 = "Mon, 02 Jan 2006 15:04:05 GMT"
)

var (
	weakETagPrefixRe = regexp.MustCompile(`^W/`)
	byteRangeRe      = regexp.MustCompile(`^bytes\s*=\s*(\d+)?\s*-\s*(\d+)?$`)
)

// ResponseConfig configures NewResponseFromConfig, porting CakePHP's
// Response::__construct($options).
type ResponseConfig struct {
	Status       int
	ReasonPhrase string
	Body         string
	Type         string
	Charset      string
}

// NewResponseFromConfig creates a Response configured from cfg.
func NewResponseFromConfig(cfg ResponseConfig) (*Response, error) {
	r := NewResponse()
	if cfg.Charset != "" {
		r.charset = cfg.Charset
	}
	if cfg.Status != 0 {
		var err error
		r, err = r.WithStatus(cfg.Status, cfg.ReasonPhrase)
		if err != nil {
			return nil, err
		}
	} else if cfg.ReasonPhrase != "" {
		r.reasonPhrase = cfg.ReasonPhrase
	}
	if cfg.Type != "" {
		if err := r.SetType(cfg.Type); err != nil {
			return nil, err
		}
	} else if cfg.Charset != "" && r.status != http.StatusNoContent && r.status != http.StatusNotModified {
		r.header.Set("Content-Type", "text/html; charset="+r.charset)
	}
	if cfg.Body != "" {
		r.SetBody(cfg.Body)
	}
	return r, nil
}

func (r *Response) clone() *Response {
	cp := &Response{
		status:              r.status,
		reasonPhrase:        r.reasonPhrase,
		protocol:            r.protocol,
		charset:             r.charset,
		header:              r.header.Clone(),
		stream:              r.stream,
		bodyStream:          r.bodyStream,
		cookies:             slices.Clone(r.cookies),
		cakeCookies:         r.cakeCookies,
		links:               r.links,
		cacheDirectives:     maps.Clone(r.cacheDirectives),
		cacheOrder:          slices.Clone(r.cacheOrder),
		filePath:            r.filePath,
		upgrade:             r.upgrade,
		streamHandler:       r.streamHandler,
		disableWriteTimeout: r.disableWriteTimeout,
	}
	if cp.protocol == "" {
		cp.protocol = "1.1"
	}
	if cp.charset == "" {
		cp.charset = "UTF-8"
	}
	cp.body.Write(r.body.Bytes())
	if r.fileRange != nil {
		fr := *r.fileRange
		cp.fileRange = &fr
	}
	return cp
}

// WithStatus returns a copy with status code (100..599) and optional reason phrase.
// Clears Content-Type for 204 and 304 responses.
func (r *Response) WithStatus(code int, reasonPhrase ...string) (*Response, error) {
	if code < 100 || code > 599 {
		return nil, fmt.Errorf("%w: invalid status code: %d; use a valid HTTP status code in range 1xx - 5xx", ErrInvalidStatusCode, code)
	}
	cp := r.clone()
	cp.status = code
	if len(reasonPhrase) > 0 && reasonPhrase[0] != "" {
		cp.reasonPhrase = reasonPhrase[0]
	} else {
		cp.reasonPhrase = ""
	}
	if code == http.StatusNoContent || code == http.StatusNotModified {
		cp.header.Del("Content-Type")
	}
	return cp, nil
}

// ProtocolVersion returns the HTTP protocol version ("1.1" by default).
func (r *Response) ProtocolVersion() string {
	if r.protocol == "" {
		return "1.1"
	}
	return r.protocol
}

// WithProtocolVersion returns a copy with the protocol version updated.
func (r *Response) WithProtocolVersion(version string) *Response {
	cp := r.clone()
	cp.protocol = version
	return cp
}

// HasHeader reports whether header name exists (case-insensitive).
func (r *Response) HasHeader(name string) bool {
	return len(r.header.Values(name)) > 0
}

// GetHeader returns all values of header name (case-insensitive).
func (r *Response) GetHeader(name string) []string {
	vals := r.header.Values(name)
	if vals == nil {
		return []string{}
	}
	return slices.Clone(vals)
}

// GetHeaderLine returns all values of header name joined with ", ".
func (r *Response) GetHeaderLine(name string) string {
	return strings.Join(r.header.Values(name), ", ")
}

// Headers returns a copy of all headers.
func (r *Response) Headers() http.Header { return r.header.Clone() }

// WithHeader returns a copy with header name set to values.
func (r *Response) WithHeader(name string, values ...string) *Response {
	cp := r.clone()
	cp.header[http.CanonicalHeaderKey(name)] = slices.Clone(values)
	return cp
}

// WithAddedHeader returns a copy with values appended to header name.
func (r *Response) WithAddedHeader(name string, values ...string) *Response {
	cp := r.clone()
	canon := http.CanonicalHeaderKey(name)
	cp.header[canon] = append(slices.Clone(cp.header[canon]), values...)
	return cp
}

// WithoutHeader returns a copy without header name.
func (r *Response) WithoutHeader(name string) *Response {
	cp := r.clone()
	cp.header.Del(name)
	return cp
}

// Charset returns the response character set ("UTF-8" by default).
func (r *Response) Charset() string {
	if r.charset == "" {
		return "UTF-8"
	}
	return r.charset
}

// WithCharset returns a copy with charset updated and Content-Type refreshed.
func (r *Response) WithCharset(charset string) *Response {
	cp := r.clone()
	cp.charset = charset
	t := cp.Type()
	if t != "" && cp.status != http.StatusNoContent && cp.status != http.StatusNotModified {
		if strings.HasPrefix(t, "text/") || slices.Contains(charsetTypes, t) {
			cp.header.Set("Content-Type", t+"; charset="+charset)
		}
	}
	return cp
}

// SetTypeMap registers MIME types for alias on the global MIME map (Response::setTypeMap).
func (*Response) SetTypeMap(alias string, mimeTypes ...string) {
	SetMimeTypes(alias, mimeTypes...)
}

// MapType maps a MIME type back to its alias (Response::mapType).
func (*Response) MapType(contentType string) string {
	ext, _ := MimeExtension(contentType)
	return ext
}

// MapTypes maps multiple MIME types back to aliases.
func (r *Response) MapTypes(contentTypes []string) []string {
	out := make([]string, len(contentTypes))
	for i, ct := range contentTypes {
		out[i] = r.MapType(ct)
	}
	return out
}

// WithStringBody returns a copy whose body is s (Response::withStringBody).
func (r *Response) WithStringBody(s string) *Response {
	cp := r.clone()
	cp.body.Reset()
	cp.body.WriteString(s)
	cp.stream = nil
	cp.bodyStream = NewStream(s)
	return cp
}

// WithBody returns a copy with s as the response body stream (PSR-7 withBody).
func (r *Response) WithBody(s *Stream) *Response {
	cp := r.clone()
	cp.body.Reset()
	cp.bodyStream = s
	cp.stream = s
	return cp
}

// BodyStream returns the response body as a *Stream (PSR-7 getBody).
func (r *Response) BodyStream() *Stream {
	if r.bodyStream != nil {
		return r.bodyStream
	}
	return NewStreamFromBytes(r.body.Bytes())
}

// WithUpgrade returns a copy with the post-middleware connection upgrade
// handoff set to fn.
func (r *Response) WithUpgrade(fn UpgradeFunc) *Response {
	cp := r.clone()
	cp.upgrade = fn
	return cp
}

// WithStreamHandler returns a copy with the post-middleware streaming callback
// set to fn.
func (r *Response) WithStreamHandler(fn func(ctx context.Context, w http.ResponseWriter) error) *Response {
	cp := r.clone()
	cp.streamHandler = fn
	return cp
}

// WithDisableWriteTimeout returns a copy with write-timeout clearing set to
// disable.
func (r *Response) WithDisableWriteTimeout(disable bool) *Response {
	cp := r.clone()
	cp.disableWriteTimeout = disable
	return cp
}

// WithLocation returns a copy with Location set and status 200 promoted to 302.
func (r *Response) WithLocation(u string) *Response {
	cp := r.clone()
	cp.SetLocation(u)
	return cp
}

// WithLength returns a copy with Content-Length set.
func (r *Response) WithLength(bytes int64) *Response {
	return r.WithHeader("Content-Length", strconv.FormatInt(bytes, 10))
}

// WithDownload returns a copy with Content-Disposition attachment header set.
func (r *Response) WithDownload(filename string) *Response {
	return r.WithHeader("Content-Disposition", `attachment; filename="`+filename+`"`)
}

// WithVary returns a copy with the Vary header set.
func (r *Response) WithVary(variances ...string) *Response {
	return r.WithHeader("Vary", variances...)
}

// WithEtag returns a copy with the ETag header set (optionally weak with W/).
func (r *Response) WithEtag(hash string, weak ...bool) *Response {
	prefix := ""
	if len(weak) > 0 && weak[0] {
		prefix = "W/"
	}
	return r.WithHeader("Etag", fmt.Sprintf(`%s"%s"`, prefix, hash))
}

// WithExpires returns a copy with the Expires header formatted per RFC 7231.
func (r *Response) WithExpires(t time.Time) *Response {
	return r.WithHeader("Expires", t.UTC().Format(httpDateRFC7231))
}

// WithModified returns a copy with the Last-Modified header formatted per RFC 7231.
func (r *Response) WithModified(t time.Time) *Response {
	return r.WithHeader("Last-Modified", t.UTC().Format(httpDateRFC7231))
}

// WithDisabledCache returns a copy with headers disabling client/proxy caching.
func (r *Response) WithDisabledCache() *Response {
	return r.WithHeader("Expires", "Mon, 26 Jul 1997 05:00:00 GMT").
		WithHeader("Last-Modified", time.Now().UTC().Format(httpDateRFC7231)).
		WithHeader("Cache-Control", "no-store, no-cache, must-revalidate, post-check=0, pre-check=0")
}

// WithCache returns a copy with Date, Last-Modified, Expires, and public max-age headers.
func (r *Response) WithCache(since, expiry time.Time) *Response {
	now := time.Now().UTC()
	maxAge := int(expiry.UTC().Sub(now).Seconds())
	return r.WithHeader("Date", now.Format(httpDateRFC7231)).
		WithModified(since).
		WithExpires(expiry).
		WithSharable(true).
		WithMaxAge(maxAge)
}

func (r *Response) setCacheDirective(key string, val any) {
	if r.cacheDirectives == nil {
		r.cacheDirectives = map[string]any{}
	}
	if _, exists := r.cacheDirectives[key]; !exists {
		r.cacheOrder = append(r.cacheOrder, key)
	}
	r.cacheDirectives[key] = val
	r.applyCacheControl()
}

func (r *Response) deleteCacheDirective(key string) {
	if r.cacheDirectives == nil {
		return
	}
	delete(r.cacheDirectives, key)
	out := make([]string, 0, len(r.cacheOrder))
	for _, k := range r.cacheOrder {
		if k != key {
			out = append(out, k)
		}
	}
	r.cacheOrder = out
	r.applyCacheControl()
}

func (r *Response) applyCacheControl() {
	parts := make([]string, 0, len(r.cacheOrder))
	for _, k := range r.cacheOrder {
		v, ok := r.cacheDirectives[k]
		if !ok {
			continue
		}
		if b, isBool := v.(bool); isBool && b {
			parts = append(parts, k)
		} else {
			parts = append(parts, fmt.Sprintf("%s=%v", k, v))
		}
	}
	r.header.Set("Cache-Control", strings.Join(parts, ", "))
}

// WithSharable sets public/private Cache-Control directives and optional max-age.
func (r *Response) WithSharable(public bool, maxAge ...int) *Response {
	cp := r.clone()
	cp.deleteCacheDirective("private")
	cp.deleteCacheDirective("public")
	if public {
		cp.setCacheDirective("public", true)
	} else {
		cp.setCacheDirective("private", true)
	}
	if len(maxAge) > 0 {
		cp.setCacheDirective("max-age", maxAge[0])
	}
	return cp
}

// WithSharedMaxAge sets the s-maxage Cache-Control directive.
func (r *Response) WithSharedMaxAge(seconds int) *Response {
	cp := r.clone()
	cp.setCacheDirective("s-maxage", seconds)
	return cp
}

// WithMaxAge sets the max-age Cache-Control directive.
func (r *Response) WithMaxAge(seconds int) *Response {
	cp := r.clone()
	cp.setCacheDirective("max-age", seconds)
	return cp
}

// WithMustRevalidate sets or removes the must-revalidate Cache-Control directive.
func (r *Response) WithMustRevalidate(enable bool) *Response {
	cp := r.clone()
	if enable {
		cp.setCacheDirective("must-revalidate", true)
	} else {
		cp.deleteCacheDirective("must-revalidate")
	}
	return cp
}

// WithNotModified returns a 304 copy with body and entity headers removed.
func (r *Response) WithNotModified() *Response {
	cp := r.clone()
	cp.SetStatus(http.StatusNotModified)
	cp.body.Reset()
	cp.stream = nil
	cp.bodyStream = NewStream("")
	cp.upgrade = nil
	cp.streamHandler = nil
	cp.disableWriteTimeout = false
	for _, h := range []string{
		"Allow",
		"Content-Encoding",
		"Content-Language",
		"Content-Length",
		"Content-MD5",
		"Content-Type",
		"Last-Modified",
	} {
		cp.header.Del(h)
	}
	return cp
}

// IsNotModified checks If-None-Match (weak ETag comparison) and
// If-Modified-Since against the response's Etag and Last-Modified headers,
// porting CakePHP's Response::isNotModified.
func (r *Response) IsNotModified(req *ServerRequest) bool {
	inm := strings.TrimSpace(req.HeaderLine("If-None-Match"))
	var etags []string
	if inm != "" {
		for part := range strings.SplitSeq(inm, ",") {
			if p := strings.TrimSpace(part); p != "" {
				etags = append(etags, p)
			}
		}
	}
	respTag := r.GetHeaderLine("Etag")
	var etagMatches *bool
	if respTag != "" && len(etags) > 0 {
		opaque := make([]string, len(etags))
		for i, tag := range etags {
			opaque[i] = weakETagPrefixRe.ReplaceAllString(tag, "")
		}
		respOpaque := weakETagPrefixRe.ReplaceAllString(respTag, "")
		matched := slices.Contains(etags, "*") || slices.Contains(opaque, respOpaque)
		etagMatches = &matched
	}

	ims := req.HeaderLine("If-Modified-Since")
	var timeMatches *bool
	if ims != "" && r.HasHeader("Last-Modified") {
		if since, ok := parseHTTPDate(ims); ok {
			if mod, ok2 := parseHTTPDate(r.GetHeaderLine("Last-Modified")); ok2 {
				matched := !mod.After(since)
				timeMatches = &matched
			}
		}
	}

	if etagMatches == nil && timeMatches == nil {
		return false
	}
	if etagMatches != nil && !*etagMatches {
		return false
	}
	if timeMatches != nil && !*timeMatches {
		return false
	}
	return true
}

func parseHTTPDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if t, err := http.ParseTime(s); err == nil {
		return t.UTC(), true
	}
	if t, ok := parseCookieDate(s); ok && t != nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

// WithAddedLink appends an RFC 5988 Link header value to the response.
func (r *Response) WithAddedLink(href string, options map[string]string) *Response {
	val := "<" + href + ">"
	if len(options) > 0 {
		keys := slices.Sorted(maps.Keys(options))
		params := make([]string, 0, len(keys))
		for _, k := range keys {
			params = append(params, fmt.Sprintf(`%s="%s"`, k, options[k]))
		}
		val += "; " + strings.Join(params, "; ")
	}
	return r.WithAddedHeader("Link", val)
}

// Links returns the PSR-13 LinkProvider attached to r.
func (r *Response) Links() *LinkProvider {
	if r.links == nil {
		return NewLinkProvider()
	}
	return r.links
}

// WithLink returns a copy with link added to its LinkProvider.
func (r *Response) WithLink(link LinkInterface) *Response {
	cp := r.clone()
	cp.links = cp.Links().WithLink(link)
	return cp
}

// WithoutLink returns a copy with link removed from its LinkProvider.
func (r *Response) WithoutLink(link LinkInterface) *Response {
	cp := r.clone()
	cp.links = cp.Links().WithoutLink(link)
	return cp
}

// WithLinkProvider returns a copy with links replaced by p.
func (r *Response) WithLinkProvider(p *LinkProvider) *Response {
	cp := r.clone()
	cp.links = p
	return cp
}

// CookieCollection returns the CakePHP CookieCollection for r, syncing any
// cookies previously added via SetCookie.
func (r *Response) CookieCollection() *CookieCollection {
	if r.cakeCookies != nil {
		return r.cakeCookies
	}
	var list []*Cookie
	for _, hc := range r.cookies {
		if c, err := CookieFromHTTPCookie(hc); err == nil {
			list = append(list, c)
		}
	}
	return NewCookieCollection(list...)
}

// WithCookieCollection returns a copy with its cookies replaced by cc.
func (r *Response) WithCookieCollection(cc *CookieCollection) *Response {
	cp := r.clone()
	cp.cakeCookies = cc
	cp.cookies = nil
	if cc != nil {
		for c := range cc.Iter() {
			cp.cookies = append(cp.cookies, c.ToHTTPCookie())
		}
	}
	return cp
}

// WithCakeCookie returns a copy with c added to its CookieCollection.
func (r *Response) WithCakeCookie(c *Cookie) *Response {
	return r.WithCookieCollection(r.CookieCollection().Add(c))
}

// WithExpiredCookie returns a copy with c expired and added to its CookieCollection.
func (r *Response) WithExpiredCookie(c *Cookie) *Response {
	return r.WithCakeCookie(c.WithExpired())
}

// GetCakeCookie returns the cookie named name from the CookieCollection, or nil.
func (r *Response) GetCakeCookie(name string) *Cookie {
	return r.CookieCollection().Lookup(name)
}

// CakeCookies returns all cookies as name -> ToArray() maps (Response::getCookies).
func (r *Response) CakeCookies() map[string]map[string]any {
	cc := r.CookieCollection()
	out := make(map[string]map[string]any, cc.Count())
	for c := range cc.Iter() {
		out[c.Name()] = c.ToArray()
	}
	return out
}

// Cors creates a CorsBuilder bound to r and req's Origin and HTTPS status.
func (r *Response) Cors(req *ServerRequest) *CorsBuilder {
	return NewCorsBuilder(r, req.HeaderLine("Origin"), req.IsSecure())
}

// FileOptions configures Response.WithFile.
type FileOptions struct {
	Name     string
	Download *bool
	Range    string
}

// WithFile returns a copy configured to serve the file at filePath, setting
// MIME type, Content-Disposition (when Download is true or extension is empty),
// Accept-Ranges, Content-Length, and Content-Range / 206 / 416 for Range requests.
func (r *Response) WithFile(filePath string, opts FileOptions) (*Response, error) {
	if strings.Contains(filePath, "../") || strings.Contains(filePath, `..\`) {
		return nil, NewNotFoundError("The requested file contains `..` and will not be read.")
	}
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		if debugOn, _ := core.AppConfig().Read("debug").(bool); debugOn {
			return nil, NewNotFoundError(fmt.Sprintf("The requested file %s was not found or not readable", filePath))
		}
		return nil, NewNotFoundError("The requested file was not found")
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, NewNotFoundError("The requested file was not found")
	}

	cp := r.clone()
	ext := strings.TrimPrefix(filepath.Ext(filePath), ".")
	download := false
	if opts.Download != nil {
		download = *opts.Download
	} else if ext == "" {
		download = true
	}

	mapped := ""
	if ext != "" {
		if mt, ok := MimeType(strings.ToLower(ext)); ok {
			mapped = mt
		}
	}
	if mapped == "" {
		mapped = http.DetectContentType(data)
		if mapped == "" || strings.HasPrefix(mapped, "text/plain") {
			if ext == "" {
				mapped = "application/octet-stream"
			}
		}
	}
	if mapped != "" {
		_ = cp.SetType(mapped)
	}

	if download {
		name := opts.Name
		if name == "" {
			name = filepath.Base(filePath)
		}
		cp = cp.WithDownload(name).WithHeader("Content-Transfer-Encoding", "binary")
	}

	cp = cp.WithHeader("Accept-Ranges", "bytes")
	fileSize := int64(len(data))
	httpRange := opts.Range
	if httpRange == "" {
		httpRange = os.Getenv("HTTP_RANGE")
	}
	if httpRange != "" {
		cp.applyFileRange(fileSize, httpRange)
	} else {
		cp = cp.WithHeader("Content-Length", strconv.FormatInt(fileSize, 10))
	}
	cp.filePath = filePath
	cp.bodyStream = NewStreamFromBytes(data)
	cp.stream = bytes.NewReader(data)
	cp.body.Reset()
	return cp, nil
}

func (r *Response) applyFileRange(fileSize int64, httpRange string) {
	lastByte := fileSize - 1
	start := int64(0)
	var end int64
	startStr := ""
	endStr := ""
	hasStart := false
	hasEnd := false

	if m := byteRangeRe.FindStringSubmatch(strings.TrimSpace(httpRange)); len(m) == 3 {
		startStr = m[1]
		endStr = m[2]
		hasStart = startStr != ""
		hasEnd = endStr != ""
	} else {
		// Unmatched range syntax: fall back to 0..lastByte as PHP does, or 416 if invalid
		r.SetStatus(http.StatusRequestedRangeNotSatisfiable)
		r.header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", lastByte, fileSize))
		return
	}

	if !hasStart && !hasEnd {
		r.SetStatus(http.StatusRequestedRangeNotSatisfiable)
		r.header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", lastByte, fileSize))
		return
	}

	if !hasStart {
		suffix, _ := strconv.ParseInt(endStr, 10, 64)
		start = max(0, fileSize-suffix)
		end = lastByte
	} else {
		start, _ = strconv.ParseInt(startStr, 10, 64)
		if !hasEnd {
			end = lastByte
		} else {
			end, _ = strconv.ParseInt(endStr, 10, 64)
			if end > lastByte {
				end = lastByte
			}
		}
	}

	if start > end || end > lastByte || start > lastByte {
		r.SetStatus(http.StatusRequestedRangeNotSatisfiable)
		r.header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", lastByte, fileSize))
		return
	}

	r.header.Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	r.header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, fileSize))
	r.SetStatus(http.StatusPartialContent)
	fr := [2]int64{start, end}
	r.fileRange = &fr
}

// FilePath returns the file path attached by WithFile, or "".
func (r *Response) FilePath() string { return r.filePath }

// DebugInfo returns a structured summary of r, porting Response::__debugInfo.
func (r *Response) DebugInfo() map[string]any {
	return map[string]any{
		"status":          r.status,
		"contentType":     r.Type(),
		"headers":         r.header.Clone(),
		"file":            r.filePath,
		"fileRange":       r.fileRange,
		"cookies":         r.CookieCollection(),
		"links":           r.Links(),
		"cacheDirectives": maps.Clone(r.cacheDirectives),
		"body":            r.BodyStream().String(),
	}
}
