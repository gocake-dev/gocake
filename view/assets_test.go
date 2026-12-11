package view_test

import (
	"bytes"
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// The embedded files are copies of the operator's vendored Bootstrap; a
// copy that drifts from third_party/bootstrap would serve a different
// version than the one the repository declares and checksums.
func TestAssetsAreCopiesOfThirdPartyBootstrap(t *testing.T) {
	for name, url := range map[string]string{
		"bootstrap.min.css":       view.BootstrapCSS,
		"bootstrap.bundle.min.js": view.BootstrapJS,
	} {
		want, err := os.ReadFile("../third_party/bootstrap/" + name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(view.Assets(), strings.TrimPrefix(url, "/"))
		if err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from third_party/bootstrap/%s; copy the file again", url, name)
		}
		if path.Base(url) != name {
			t.Errorf("%s is not named %s", url, name)
		}
	}
	if !strings.Contains(view.BootstrapCSS, "/"+view.BootstrapVersion+"/") {
		t.Errorf("BootstrapCSS %q does not carry the version", view.BootstrapCSS)
	}
}

// An application serves the embedded files itself, so a page loads
// nothing from another host; the versioned URL lets browsers keep them a
// year, and the content types must be right for a browser that refuses
// sniffing (X-Content-Type-Options: nosniff).
func TestAssetsAreServedWithTypesAndLongCaching(t *testing.T) {
	m := routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime})
	wantText := map[string]string{
		view.BootstrapCSS:  "Bootstrap",
		view.BootstrapJS:   "Bootstrap",
		view.ConfirmScript: "data-confirm-message",
	}
	next := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetStatus(http.StatusNotFound), nil
	})
	for url, wantType := range map[string]string{
		view.BootstrapCSS:  "text/css",
		view.BootstrapJS:   "application/javascript",
		view.ConfirmScript: "application/javascript",
	} {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		r.Header.Set("If-Modified-Since", "Mon, 01 Jan 0001 00:00:00 GMT")
		resp, err := m.Process(cakehttp.NewServerRequest(r), next)
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		if _, err := resp.WriteTo(&body); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode() != http.StatusOK || !strings.Contains(body.String(), wantText[url]) {
			t.Errorf("%s: %d, %d bytes", url, resp.StatusCode(), body.Len())
		}
		if got := resp.Header().Get("Content-Type"); !strings.HasPrefix(got, wantType) {
			t.Errorf("%s: Content-Type %q, want %s", url, got, wantType)
		}
		year := strconv.Itoa(int(view.AssetCacheTime.Seconds()))
		if got := resp.Header().Get("Cache-Control"); got != "public,max-age="+year {
			t.Errorf("%s: Cache-Control %q", url, got)
		}
		if got := resp.Header().Get("Last-Modified"); got != "" {
			t.Errorf("%s: embedded files have no modification time, got Last-Modified %q", url, got)
		}
	}
}

func TestAssetURLAndTemplateFunc(t *testing.T) {
	for name, want := range map[string]string{
		"bootstrap":     view.BootstrapCSS,
		"bootstrap.css": view.BootstrapCSS,
		"bootstrap.js":  view.BootstrapJS,
		"confirm":       view.ConfirmScript,
		"confirm.js":    view.ConfirmScript,
	} {
		got, err := view.AssetURL(name)
		if err != nil || got != want {
			t.Errorf("AssetURL(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := view.AssetURL("missing"); err == nil {
		t.Error("AssetURL(\"missing\") should fail")
	}

	templates := view.NewTemplates(fstest.MapFS{
		"layout/default.html": {Data: []byte(`<link href="{{asset "bootstrap"}}"><script src="{{asset "bootstrap.js"}}"></script><script src="{{asset "confirm"}}"></script>{{fetch "content"}}`)},
		"Pages/home.html":     {Data: []byte(`ok`)},
	}, false)

	// Root mount.
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	b := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("home")
	out, err := b.Build(templates, req).Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{view.BootstrapCSS, view.BootstrapJS, view.ConfirmScript} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered layout lacks %q:\n%s", want, out)
		}
	}

	// Sub-path mount (/crm).
	mounted := req.WithAttribute("base", "/crm")
	out, err = b.Build(templates, mounted).Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "/crm"+view.BootstrapCSS) || !strings.Contains(out, "/crm"+view.ConfirmScript) {
		t.Errorf("mounted layout did not prefix base path:\n%s", out)
	}
}
