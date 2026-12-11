package routing_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// webroot opens testdata/webroot as an os.Root, the way an application
// opens its own webroot.
func webroot(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot("testdata/webroot")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// passedOn is the next handler: it answers 404 with an empty body, as
// CakePHP's TestRequestHandler answers with an empty response.
var passedOn = cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return cakehttp.NewResponse().SetStatus(http.StatusNotFound), nil
})

func serveAsset(t *testing.T, m *routing.AssetMiddleware, target string, header http.Header) (*cakehttp.Response, string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for name, values := range header {
		r.Header[name] = values
	}
	resp, err := m.Process(cakehttp.NewServerRequest(r), passedOn)
	if err != nil {
		t.Fatalf("%s: %v", target, err)
	}
	var body bytes.Buffer
	if _, err := resp.WriteTo(&body); err != nil {
		t.Fatal(err)
	}
	return resp, body.String()
}

// Ports: Routing/Middleware/AssetMiddlewareTest::testCheckIfModifiedHeader
//
// A browser revalidating an unchanged asset gets a bodiless 304, which is
// what makes cached stylesheets cheap.
func TestAssetIfModifiedSinceIs304(t *testing.T) {
	root := webroot(t)
	info, err := root.Stat("root.js")
	if err != nil {
		t.Fatal(err)
	}
	m := routing.NewAssetMiddleware(root.FS(), routing.AssetOptions{})
	header := http.Header{"If-Modified-Since": {info.ModTime().UTC().Format(http.TimeFormat)}}
	resp, body := serveAsset(t, m, "/root.js", header)
	if body != "" || resp.StatusCode() != http.StatusNotModified {
		t.Fatalf("got %d %q, want an empty 304", resp.StatusCode(), body)
	}
	if resp.Header().Get("Last-Modified") == "" {
		t.Error("a 304 must carry Last-Modified")
	}
	// A different time is a full answer.
	header.Set("If-Modified-Since", info.ModTime().Add(-time.Hour).UTC().Format(http.TimeFormat))
	if resp, _ := serveAsset(t, m, "/root.js", header); resp.StatusCode() != http.StatusOK {
		t.Errorf("stale If-Modified-Since: got %d, want 200", resp.StatusCode())
	}
}

// Ports: Routing/Middleware/AssetMiddlewareTest::testMissingPluginAsset
//
// A missing file is not an error of the middleware: the request goes on,
// so that a route may still answer it.
func TestAssetMissingFileIsPassedOn(t *testing.T) {
	m := routing.NewAssetMiddleware(webroot(t).FS(), routing.AssetOptions{})
	for _, target := range []string{"/not_found.js", "/js", "/js/"} {
		if resp, body := serveAsset(t, m, target, nil); body != "" || resp.StatusCode() != http.StatusNotFound {
			t.Errorf("%s: got %d %q, want it passed on", target, resp.StatusCode(), body)
		}
	}
}

// The application's files are served from the root of the webroot and
// from its subdirectories, with percent-encoded names decoded.
func TestAssetServesWebrootFiles(t *testing.T) {
	m := routing.NewAssetMiddleware(webroot(t).FS(), routing.AssetOptions{})
	for target, want := range map[string]string{
		"/root.js":       "alert(\"root\");\n",
		"/js/alert.js":   "alert(\"alert\");\n",
		"/js/%61lert.js": "alert(\"alert\");\n",
	} {
		resp, body := serveAsset(t, m, target, nil)
		if resp.StatusCode() != http.StatusOK || body != want {
			t.Errorf("%s: got %d %q, want %q", target, resp.StatusCode(), body, want)
		}
	}
}

// Ports: Routing/Middleware/AssetMiddlewareTest::testPluginAssetHeaders
//
// The caching headers let browsers keep assets for the configured time.
func TestAssetHeaders(t *testing.T) {
	root := webroot(t)
	info, err := root.Stat("root.js")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := routing.NewAssetMiddleware(root.FS(), routing.AssetOptions{CacheTime: 4 * time.Hour, Now: func() time.Time { return now }})
	resp, _ := serveAsset(t, m, "/root.js", nil)
	h := resp.Header()
	for name, want := range map[string]string{
		"Content-Type":  "application/javascript",
		"Date":          now.UTC().Format(http.TimeFormat),
		"Cache-Control": "public,max-age=14400",
		"Last-Modified": info.ModTime().UTC().Format(http.TimeFormat),
		"Expires":       now.Add(4 * time.Hour).UTC().Format(http.TimeFormat),
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// Ports: Routing/Middleware/AssetMiddlewareTest::testPluginAssetHeadersWithTestNow
//
// The headers come from the middleware's clock, so they can be tested.
func TestAssetHeadersUseTheClock(t *testing.T) {
	now := time.Date(2021, 3, 4, 5, 6, 7, 0, time.UTC)
	m := routing.NewAssetMiddleware(webroot(t).FS(), routing.AssetOptions{CacheTime: 4 * time.Hour, Now: func() time.Time { return now }})
	resp, _ := serveAsset(t, m, "/root.js", nil)
	for name, want := range map[string]string{
		"Date":          "Thu, 04 Mar 2021 05:06:07 GMT",
		"Cache-Control": "public,max-age=14400",
		"Expires":       "Thu, 04 Mar 2021 09:06:07 GMT",
	} {
		if got := resp.Header().Get(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// Ports: Routing/Middleware/AssetMiddlewareTest::test404OnDoubleSlash, Routing/Middleware/AssetMiddlewareTest::test404OnDoubleDot, Routing/Middleware/AssetMiddlewareTest::test404OnHiddenFile, Routing/Middleware/AssetMiddlewareTest::test404OnHiddenFolder
//
// No spelling of a path may read a file outside the webroot or a hidden
// file inside it; such requests are never served.
func TestAssetRefusesUnsafePaths(t *testing.T) {
	m := routing.NewAssetMiddleware(webroot(t).FS(), routing.AssetOptions{})
	for _, target := range []string{
		"//root.js",
		"/js//alert.js",
		"/js/../root.js",
		"/js/%2e%2e/root.js",
		"/js/..%2froot.js",
		"/js/..%5croot.js",
		"/js%5calert.js",
		"/root.js%00",
		"/.hiddenfile",
		"/.hiddenfolder/some.js",
		"/%2ehiddenfile",
		"/../routing/testdata/webroot/root.js",
	} {
		if resp, body := serveAsset(t, m, target, nil); body != "" || resp.StatusCode() != http.StatusNotFound {
			t.Errorf("%s: got %d %q, want it passed on", target, resp.StatusCode(), body)
		}
	}
}

// A symbolic link inside the webroot cannot lead out of it when the
// webroot is an os.Root.
func TestAssetSymlinkCannotEscapeWebroot(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/outside.txt", []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir+"/webroot", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside.txt", dir+"/webroot/link.txt"); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir + "/webroot")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	m := routing.NewAssetMiddleware(root.FS(), routing.AssetOptions{})
	if resp, body := serveAsset(t, m, "/link.txt", nil); body != "" || resp.StatusCode() != http.StatusNotFound {
		t.Errorf("got %d %q, want it passed on", resp.StatusCode(), body)
	}
}
