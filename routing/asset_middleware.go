package routing

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

// DefaultAssetCacheTime is how long a browser may cache an asset when
// AssetOptions.CacheTime is zero, CakePHP's '+1 day'.
const DefaultAssetCacheTime = 24 * time.Hour

// AssetOptions configures an AssetMiddleware.
type AssetOptions struct {
	// Plugins supplies plugin webroots. Nil uses the application plugin collection.
	Plugins *core.PluginCollection
	// CacheTime is how long a browser may cache an asset (Cache-Control
	// max-age and Expires). Zero means DefaultAssetCacheTime.
	CacheTime time.Duration
	// Now is the clock; nil means time.Now. Tests set a fixed time, as
	// CakePHP's DateTime::setTestNow does.
	Now func() time.Time
}

// AssetMiddleware serves the files under a webroot, CakePHP's
// AssetMiddleware. A PHP application leaves its own webroot to the web
// server (or to PHP's built-in server under `cake server`), and the
// middleware serves plugin webroots; a Go binary is its own web server, so
// the middleware checks plugin webroots first and then the application's
// webroot. Requests for missing files go on to the next handler.
//
// Only a path that names a regular file is served: a path with "..", a
// hidden segment ("/."), an empty segment, a backslash or a NUL, a path
// without a "." anywhere, and a path that does not decode are passed on.
// The webroot is an fs.FS; give it an os.Root's FS so that symbolic links
// cannot lead out of it either.
//
// A file without a modification time (an embed.FS, such as view.Assets)
// is sent without Last-Modified and never answered with 304: its URL
// should carry a version and its CacheTime be long.
type AssetMiddleware struct {
	plugins   *core.PluginCollection
	webroot   fs.FS
	cacheTime time.Duration
	now       func() time.Time
}

// NewAssetMiddleware returns the middleware serving webroot.
func NewAssetMiddleware(webroot fs.FS, options AssetOptions) *AssetMiddleware {
	m := &AssetMiddleware{webroot: webroot, plugins: options.Plugins, cacheTime: options.CacheTime, now: options.Now}
	if m.plugins == nil {
		m.plugins = core.AppPlugins()
	}
	if m.cacheTime <= 0 {
		m.cacheTime = DefaultAssetCacheTime
	}
	if m.now == nil {
		m.now = time.Now
	}
	return m
}

// Process serves the asset the request names, or passes the request on.
func (m *AssetMiddleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	name, ok := assetName(req.Path())
	if !ok {
		return next.Handle(req)
	}
	files := m.webroot
	var info fs.FileInfo
	if root, rel := pluginAssetRoot(m.plugins, name); root != nil {
		defer func() { _ = root.Close() }()
		if pluginFile, found := regularAsset(root.FS(), rel); found {
			files, name, info = root.FS(), rel, pluginFile
		}
	}
	if info == nil {
		info, ok = regularAsset(files, name)
		if !ok {
			return next.Handle(req)
		}
	}
	modified := info.ModTime()
	if !modified.IsZero() && isNotModified(req, modified) {
		resp := cakehttp.NewResponse().SetStatus(http.StatusNotModified)
		resp.Header().Del("Content-Type")
		resp.Header().Set("Last-Modified", httpTime(modified))
		return resp, nil
	}
	resp, err := m.deliver(files, name, modified)
	if errors.Is(err, fs.ErrNotExist) {
		// Removed between Stat and Open: no file, so not an asset.
		return next.Handle(req)
	}
	return resp, err
}

// assetName turns an escaped request path into a name in the webroot, and
// reports false for a path that must not be served from it.
func assetName(escaped string) (string, bool) {
	path, err := url.PathUnescape(escaped)
	if err != nil {
		return "", false
	}
	if strings.Contains(path, "..") || !strings.Contains(path, ".") || strings.Contains(path, "/.") ||
		strings.Contains(path, "//") || strings.ContainsAny(path, "\\\x00") {
		return "", false
	}
	name := strings.TrimPrefix(path, "/")
	if !fs.ValidPath(name) || name == "." {
		return "", false
	}
	return name, true
}

// isNotModified reports whether If-Modified-Since names the file's
// modification time, to the second, as CakePHP compares it.
func isNotModified(req *cakehttp.ServerRequest, modified time.Time) bool {
	since := req.HeaderLine("If-Modified-Since")
	if since == "" {
		return false
	}
	t, err := http.ParseTime(since)
	return err == nil && t.Unix() == modified.Unix()
}

// deliver answers with the file and its caching headers. The file is
// streamed, not read into memory.
func (m *AssetMiddleware) deliver(files fs.FS, name string, modified time.Time) (*cakehttp.Response, error) {
	f, err := files.Open(name)
	if err != nil {
		return nil, fmt.Errorf("cannot open resource `%s`: %w", name, err)
	}
	now := m.now()
	expire := now.Add(m.cacheTime)
	resp := cakehttp.NewResponse().SetBodyStream(f)
	h := resp.Header()
	h.Set("Content-Type", cakehttp.MimeTypeForFile(files, name, "application/octet-stream"))
	h.Set("Cache-Control", "public,max-age="+strconv.FormatInt(expire.Unix()-now.Unix(), 10))
	h.Set("Date", httpTime(now))
	if !modified.IsZero() {
		h.Set("Last-Modified", httpTime(modified))
	}
	h.Set("Expires", httpTime(expire))
	return resp, nil
}

// httpTime formats t as RFC 7231 wants it, in GMT.
func httpTime(t time.Time) string { return t.UTC().Format(http.TimeFormat) }
