package helpertest

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

func setupAssetFixtures(t *testing.T) (*core.PluginCollection, *core.Configure, fstest.MapFS, time.Time) {
	t.Helper()
	mod := time.Unix(1700000000, 0)
	dir := t.TempDir()

	// Create real plugin webroot dirs for TestPlugin & TestTheme so routing.Asset's
	// os.OpenRoot finds plugin/theme files and timestamps.
	plugDir := filepath.Join(dir, "TestPlugin")
	themeDir := filepath.Join(dir, "TestTheme")
	for _, rel := range []string{
		"webroot/css/test_plugin_asset.css",
		"webroot/js/test_plugin/test.js",
		"webroot/img/cake.icon.png",
		"webroot/root.js",
	} {
		p := filepath.Join(plugDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, mod, mod)
	}
	for _, rel := range []string{
		"webroot/css/theme_webroot.css",
		"webroot/js/theme_webroot.js",
		"webroot/img/cake.power.gif",
		"webroot/favicon.ico",
	} {
		p := filepath.Join(themeDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, mod, mod)
	}

	cfg := core.NewConfigure()
	_ = cfg.Write("debug", true)
	_ = cfg.Write("Asset.timestamp", false)
	_ = cfg.Write("App.fullBaseUrl", "http://example.com")

	plugins := core.NewPluginCollection(cfg)
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "TestPlugin", Path: plugDir}))
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "TestTheme", Path: themeDir}))

	webroot := fstest.MapFS{
		"css/cake.generic.css":          {Data: []byte("body{}"), ModTime: mod},
		"js/script.js":                  {Data: []byte("1;"), ModTime: mod},
		"img/cake.icon.png":             {Data: []byte("png"), ModTime: mod},
		"test_theme/css/in_webroot.css": {Data: []byte("h1{}"), ModTime: mod},
		"favicon.ico":                   {Data: []byte("ico"), ModTime: mod},
	}
	return plugins, cfg, webroot, mod
}

func newTestRoutes() *routing.RouteCollection {
	rc := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(rc, "/", nil)
	b.Connect("/articles/{id}", map[string]string{"controller": "Articles", "action": "view"}, routing.RouteOptions{})
	b.Connect("/posts/{action}/*", map[string]string{"controller": "Posts"}, routing.RouteOptions{})
	b.Connect("/{controller}/{action}/*", nil, routing.RouteOptions{})
	return rc
}

// --- UrlHelperTest (26 cases) ---

// Ports: View/Helper/UrlHelperTest::testBuildUrlConversion, View/Helper/UrlHelperTest::testBuildUrlConversionUnescaped, View/Helper/UrlHelperTest::testBuildBasePath, View/Helper/UrlHelperTest::testBuildFromPath
func TestUrlHelperBuild(t *testing.T) {
	rc := newTestRoutes()
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles/1", nil)).
		WithAttribute("base", "/sub").
		WithAttribute("webroot", "/sub/").
		WithAttribute("routes", rc)

	v := view.NewBuilder().Build(nil, req)
	u := v.Url()

	// Conversion with query escaping by default.
	got, err := u.Build(map[string]any{"controller": "Posts", "action": "index", "?": map[string]string{"a": "1", "b": "2"}})
	if err != nil {
		t.Fatal(err)
	}
	if got != "/sub/posts/index?a=1&amp;b=2" {
		t.Fatalf("Build escaped = %q", got)
	}
	// Unescaped.
	got, err = u.Build(map[string]any{"controller": "Posts", "action": "index", "?": map[string]string{"a": "1", "b": "2"}}, map[string]any{"escape": false})
	if err != nil || got != "/sub/posts/index?a=1&b=2" {
		t.Fatalf("Build unescaped = %q, %v", got, err)
	}
	// Base path on string URL.
	got, err = u.Build("/pages/home")
	if err != nil || got != "/sub/pages/home" {
		t.Fatalf("Build base path = %q, %v", got, err)
	}
	// BuildFromPath.
	got, err = u.BuildFromPath("Articles::view", map[string]any{"id": 42})
	if err != nil || got != "/sub/articles/42" {
		t.Fatalf("BuildFromPath = %q, %v", got, err)
	}
}

// Ports: View/Helper/UrlHelperTest::testAssetUrl, View/Helper/UrlHelperTest::testAssetUrlDataUri, View/Helper/UrlHelperTest::testAssetUrlFullBase, View/Helper/UrlHelperTest::testAssetUrlNoRewrite, View/Helper/UrlHelperTest::testAssetUrlPlugin, View/Helper/UrlHelperTest::testPluginAssetsPrependImageBaseUrl
func TestUrlHelperAssetURL(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	req := newReq().WithAttribute("webroot", "/")
	v := view.NewBuilder().Build(nil, req)
	u := view.NewUrlHelper(v, map[string]any{"plugins": plugins, "config": cfg, "webrootFS": webroot})

	if got := u.AssetURL("js/foo.js"); got != "/js/foo.js" {
		t.Fatalf("AssetURL = %q", got)
	}
	dataURI := "data:image/png;base64,iVBORw0KGgo="
	if got := u.AssetURL(dataURI); got != dataURI {
		t.Fatalf("data URI = %q", got)
	}
	if got := u.AssetURL("js/foo.js", map[string]any{"fullBase": "http://example.com"}); got != "http://example.com/js/foo.js" {
		t.Fatalf("fullBase = %q", got)
	}
	// NoRewrite (webroot /app/webroot/)
	reqNR := newReq().WithAttribute("webroot", "/app/webroot/")
	uNR := view.NewUrlHelper(view.NewBuilder().Build(nil, reqNR), map[string]any{"plugins": plugins, "config": cfg})
	if got := uNR.AssetURL("js/foo.js"); got != "/app/webroot/js/foo.js" {
		t.Fatalf("no rewrite = %q", got)
	}
	// Plugin asset & imageBaseUrl.
	if got := u.AssetURL("TestPlugin.root.js"); got != "/test_plugin/root.js" {
		t.Fatalf("plugin asset = %q", got)
	}
	_ = cfg.Write("App.imageBaseUrl", "images/")
	if got := u.Image("TestPlugin.cake.icon.png"); got != "/test_plugin/images/cake.icon.png" {
		t.Fatalf("plugin imageBaseUrl = %q", got)
	}
}

// Ports: View/Helper/UrlHelperTest::testAssetTimestamp, View/Helper/UrlHelperTest::testAssetTimestampConfigureOverride, View/Helper/UrlHelperTest::testAssetTimestampPluginsAndThemes, View/Helper/UrlHelperTest::testAssetUrlTimestampForce, View/Helper/UrlHelperTest::testWebrootPaths
func TestUrlHelperTimestampsAndWebroot(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	v := view.NewBuilder().SetTheme("TestTheme").Build(nil, newReq())
	u := view.NewUrlHelper(v, map[string]any{"plugins": plugins, "config": cfg, "webrootFS": webroot})

	// Timestamp off by default.
	if got := u.AssetTimestamp("/css/cake.generic.css"); got != "/css/cake.generic.css" {
		t.Fatalf("ts off = %q", got)
	}
	// Timestamp force.
	if got := u.AssetTimestamp("/css/cake.generic.css", "force"); got != "/css/cake.generic.css?1700000000" {
		t.Fatalf("ts force = %q", got)
	}
	if got := u.AssetURL("css/cake.generic.css", map[string]any{"timestamp": "force"}); got != "/css/cake.generic.css?1700000000" {
		t.Fatalf("AssetURL ts force = %q", got)
	}
	// Configure override.
	_ = cfg.Write("Asset.timestamp", true)
	if got := u.AssetTimestamp("/css/cake.generic.css"); got != "/css/cake.generic.css?1700000000" {
		t.Fatalf("ts configure true = %q", got)
	}
	if got := u.AssetTimestamp("/css/cake.generic.css", false); got != "/css/cake.generic.css" {
		t.Fatalf("ts override false = %q", got)
	}
	// Plugin & theme timestamps.
	if got := u.AssetURL("TestPlugin.css/test_plugin_asset.css"); got != "/test_plugin/css/test_plugin_asset.css?1700000000" {
		t.Fatalf("plugin ts = %q", got)
	}
	if got := u.CSS("theme_webroot"); got != "/test_theme/css/theme_webroot.css?1700000000" {
		t.Fatalf("theme ts = %q", got)
	}
	// Webroot paths.
	if got := u.Webroot("css/theme_webroot.css"); got != "/test_theme/css/theme_webroot.css" {
		t.Fatalf("themed webroot = %q", got)
	}
	if got := u.Webroot("css/not_themed.css"); got != "/css/not_themed.css" {
		t.Fatalf("app webroot = %q", got)
	}
}

// Ports: View/Helper/UrlHelperTest::testCss, View/Helper/UrlHelperTest::testCssTimestampConfigureOverride, View/Helper/UrlHelperTest::testCssTimestampForce, View/Helper/UrlHelperTest::testImage, View/Helper/UrlHelperTest::testImageTimestampConfigureOverride, View/Helper/UrlHelperTest::testImageTimestampForce
func TestUrlHelperCssAndImage(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	v := view.NewBuilder().Build(nil, newReq())
	u := view.NewUrlHelper(v, map[string]any{"plugins": plugins, "config": cfg, "webrootFS": webroot})

	if got := u.CSS("cake.generic"); got != "/css/cake.generic.css" {
		t.Fatalf("CSS = %q", got)
	}
	if got := u.CSS("cake.generic", map[string]any{"timestamp": "force"}); got != "/css/cake.generic.css?1700000000" {
		t.Fatalf("CSS force = %q", got)
	}
	if got := u.Image("cake.icon.png"); got != "/img/cake.icon.png" {
		t.Fatalf("Image = %q", got)
	}
	if got := u.Image("cake.icon.png", map[string]any{"timestamp": "force"}); got != "/img/cake.icon.png?1700000000" {
		t.Fatalf("Image force = %q", got)
	}

	_ = cfg.Write("Asset.timestamp", "force")
	if got := u.CSS("cake.generic", map[string]any{"timestamp": false}); got != "/css/cake.generic.css" {
		t.Fatalf("CSS override false = %q", got)
	}
	if got := u.Image("cake.icon.png", map[string]any{"timestamp": false}); got != "/img/cake.icon.png" {
		t.Fatalf("Image override false = %q", got)
	}
}

// Ports: View/Helper/UrlHelperTest::testScript, View/Helper/UrlHelperTest::testScriptTimestampConfigureOverride, View/Helper/UrlHelperTest::testScriptTimestampForce, View/Helper/UrlHelperTest::testAppAssetPresent, View/Helper/UrlHelperTest::testAppAssetPresentWrong
func TestUrlHelperScriptAndCustomAssetBuilder(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	v := view.NewBuilder().Build(nil, newReq())
	u := view.NewUrlHelper(v, map[string]any{"plugins": plugins, "config": cfg, "webrootFS": webroot})

	if got := u.Script("script"); got != "/js/script.js" {
		t.Fatalf("Script = %q", got)
	}
	if got := u.Script("script", map[string]any{"timestamp": "force"}); got != "/js/script.js?1700000000" {
		t.Fatalf("Script force = %q", got)
	}
	_ = cfg.Write("Asset.timestamp", "force")
	if got := u.Script("script", map[string]any{"timestamp": false}); got != "/js/script.js" {
		t.Fatalf("Script override false = %q", got)
	}

	// Custom AssetURLBuilder (AppAsset equivalent).
	custom := stubAssetBuilder{prefix: "/cdn/"}
	u.SetAssetBuilder(custom)
	if got := u.Image("logo.png"); got != "/cdn/logo.png" {
		t.Fatalf("custom asset builder = %q", got)
	}
	// Passing wrong type in config falls back to default routing.Asset safely.
	uWrong := view.NewUrlHelper(v, map[string]any{"assetBuilder": "not-a-builder"})
	if got := uWrong.Script("app"); got != "/js/app.js" {
		t.Fatalf("wrong assetBuilder fallback = %q", got)
	}
}

type stubAssetBuilder struct{ prefix string }

func (s stubAssetBuilder) ImageURL(p string, _ routing.AssetURLOptions) string { return s.prefix + p }
func (s stubAssetBuilder) CSSURL(p string, _ routing.AssetURLOptions) string   { return s.prefix + p }
func (s stubAssetBuilder) ScriptURL(p string, _ routing.AssetURLOptions) string {
	return s.prefix + p
}
func (s stubAssetBuilder) URL(p string, _ routing.AssetURLOptions) string          { return s.prefix + p }
func (s stubAssetBuilder) Webroot(f, _ string) string                              { return s.prefix + f }
func (s stubAssetBuilder) Timestamp(p string, _ routing.AssetTimestampMode) string { return p }

// --- HtmlHelperTest (54 cases) ---

// Ports: View/Helper/HtmlHelperTest::testCharsetTag, View/Helper/HtmlHelperTest::testMeta, View/Helper/HtmlHelperTest::testMetaCustomWithBlock, View/Helper/HtmlHelperTest::testMetaIcon, View/Helper/HtmlHelperTest::testMetaIconWithTheme, View/Helper/HtmlHelperTest::testMetaLinks
func TestHtmlHelperCharsetAndMeta(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	req := newReq().WithAttribute(cakehttp.CsrfAttribute, "tok123")
	v := view.NewBuilder().Build(nil, req)
	v.Helpers().Set("Url", view.NewUrlHelper(v, map[string]any{"plugins": plugins, "config": cfg, "webrootFS": webroot}))
	h := v.Html()

	if got := string(h.Charset()); got != `<meta charset="utf-8">` {
		t.Fatalf("Charset default = %q", got)
	}
	if got := string(h.Charset("ISO-8859-1")); got != `<meta charset="ISO-8859-1">` {
		t.Fatalf("Charset custom = %q", got)
	}
	if got, err := h.Meta("keywords", "cake, go"); err != nil || string(got) != `<meta content="cake, go" name="keywords">` {
		t.Fatalf("Meta keywords = %q, %v", got, err)
	}
	if got, err := h.Meta("csrf-token", nil); err != nil || !strings.Contains(string(got), `content="tok123"`) {
		t.Fatalf("Meta csrf-token = %q, %v", got, err)
	}
	if got, err := h.Meta("icon", nil); err != nil || !strings.Contains(string(got), `href="/favicon.ico"`) || !strings.Contains(string(got), `rel="icon"`) {
		t.Fatalf("Meta icon = %q, %v", got, err)
	}
	if got, err := h.Meta("canonical", "https://example.com/p"); err != nil || string(got) != `<link href="https://example.com/p" rel="canonical">` {
		t.Fatalf("Meta canonical = %q, %v", got, err)
	}
	// Custom meta with block.
	if got, err := h.Meta("custom", "val", map[string]any{"block": true}); err != nil || got != "" {
		t.Fatalf("Meta block return = %q, %v", got, err)
	}
	if blk := v.Fetch("meta"); !strings.Contains(blk, `name="custom"`) {
		t.Fatalf("meta block = %q", blk)
	}
	// Theme icon.
	vThemed := view.NewBuilder().SetTheme("TestTheme").Build(nil, newReq())
	_ = vThemed.Url().SetConfig("plugins", plugins)
	_ = vThemed.Url().SetConfig("config", cfg)
	_ = vThemed.Url().SetConfig("webrootFS", webroot)
	if got, err := vThemed.Html().Meta("icon", nil); err != nil || !strings.Contains(string(got), `/test_theme/favicon.ico`) {
		t.Fatalf("themed icon = %q, %v", got, err)
	}
}

// Ports: View/Helper/HtmlHelperTest::testMetaWithBlocks, View/Helper/HtmlHelperTest::testLink, View/Helper/HtmlHelperTest::testLinkFromPath, View/Helper/HtmlHelperTest::testTag, View/Helper/HtmlHelperTest::testDiv, View/Helper/HtmlHelperTest::testPara
func TestHtmlHelperLinksAndBasicTags(t *testing.T) {
	rc := newTestRoutes()
	req := newReq().WithAttribute("routes", rc)
	v := view.NewBuilder().Build(nil, req)
	h := v.Html()

	// Meta with named block.
	_, _ = h.Meta("description", "desc", map[string]any{"block": "customMeta"})
	if !strings.Contains(v.Fetch("customMeta"), `name="description"`) {
		t.Fatalf("customMeta block = %q", v.Fetch("customMeta"))
	}

	// Link variations: normal, escapeTitle=false, confirm, nil target.
	if got, err := h.Link("<b>Hi</b>", "/posts"); err != nil || string(got) != `<a href="/posts">&lt;b&gt;Hi&lt;/b&gt;</a>` {
		t.Fatalf("Link escaped = %q, %v", got, err)
	}
	if got, err := h.Link("<b>Hi</b>", "/posts", map[string]any{"escapeTitle": false}); err != nil || string(got) != `<a href="/posts"><b>Hi</b></a>` {
		t.Fatalf("Link unescaped = %q, %v", got, err)
	}
	if got, err := h.Link("Delete", "/posts/del", map[string]any{"confirm": "Sure?"}); err != nil || !strings.Contains(string(got), `data-confirm-message="Sure?"`) || !strings.Contains(string(got), `onclick="if (confirm`) {
		t.Fatalf("Link confirm = %q, %v", got, err)
	}
	if got, err := h.Link("http://example.com", nil); err != nil || string(got) != `<a href="http://example.com">http://example.com</a>` {
		t.Fatalf("Link nil target = %q, %v", got, err)
	}
	// LinkFromPath.
	if got, err := h.LinkFromPath("View", "Articles::view", map[string]any{"id": 7}); err != nil || string(got) != `<a href="/articles/7">View</a>` {
		t.Fatalf("LinkFromPath = %q, %v", got, err)
	}
	// Tag, Div, Para.
	if got := string(h.Tag("span", "Hi", map[string]any{"class": "x"})); got != `<span class="x">Hi</span>` {
		t.Fatalf("Tag = %q", got)
	}
	if got := string(h.Tag("span", nil, map[string]any{"id": "s"})); got != `<span id="s">` {
		t.Fatalf("Tag start = %q", got)
	}
	if got := string(h.Div("box", "body")); got != `<div class="box">body</div>` {
		t.Fatalf("Div = %q", got)
	}
	if got := string(h.Para("lead", "hello")); got != `<p class="lead">hello</p>` {
		t.Fatalf("Para = %q", got)
	}
	if got := string(h.Para("lead", nil)); got != `<p class="lead">` {
		t.Fatalf("Para start = %q", got)
	}
}

// Ports: View/Helper/HtmlHelperTest::testCssLink, View/Helper/HtmlHelperTest::testCssLinkOnce, View/Helper/HtmlHelperTest::testCssTimestamping, View/Helper/HtmlHelperTest::testCssWithCspNonce, View/Helper/HtmlHelperTest::testCssWithFullBase, View/Helper/HtmlHelperTest::testCssWithPreloadAndAs
func TestHtmlHelperCss(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	req := newReq().WithAttribute("cspStyleNonce", "style-nonce-1")
	v := view.NewBuilder().Build(nil, req)
	_ = v.Url().SetConfig("plugins", plugins)
	_ = v.Url().SetConfig("config", cfg)
	_ = v.Url().SetConfig("webrootFS", webroot)
	h := v.Html()

	// Basic link + CSP nonce.
	got := string(h.CSS("cake.generic"))
	if !strings.Contains(got, `rel="stylesheet"`) || !strings.Contains(got, `href="/css/cake.generic.css"`) || !strings.Contains(got, `nonce="style-nonce-1"`) {
		t.Fatalf("CSS basic = %q", got)
	}
	// Once deduplication.
	if dup := string(h.CSS("cake.generic")); dup != "" {
		t.Fatalf("CSS once duplicate should be empty, got %q", dup)
	}
	if again := string(h.CSS("cake.generic", map[string]any{"once": false})); again == "" {
		t.Fatal("CSS once=false should emit")
	}
	// @import rel.
	if imp := string(h.CSS("imp", map[string]any{"rel": "import", "nonce": false})); !strings.Contains(imp, "@import url(/css/imp.css);") {
		t.Fatalf("CSS import = %q", imp)
	}
	// Preload + as.
	if pre := string(h.CSS("pre", map[string]any{"rel": "preload", "as": "style", "nonce": false})); pre != `<link rel="preload" href="/css/pre.css" as="style">` {
		t.Fatalf("CSS preload = %q", pre)
	}
	// FullBase.
	if fb := string(h.CSS("fb", map[string]any{"fullBase": "http://example.com", "nonce": false})); fb != `<link rel="stylesheet" href="http://example.com/css/fb.css">` {
		t.Fatalf("CSS fullBase = %q", fb)
	}
	// Timestamping.
	if ts := string(h.CSS("cake.generic", map[string]any{"once": false, "timestamp": "force", "nonce": false})); ts != `<link rel="stylesheet" href="/css/cake.generic.css?1700000000">` {
		t.Fatalf("CSS timestamp = %q", ts)
	}
}

// Ports: View/Helper/HtmlHelperTest::testPluginCssLink, View/Helper/HtmlHelperTest::testPluginCssTimestamping, View/Helper/HtmlHelperTest::testCssAndScriptWithSameName, View/Helper/HtmlHelperTest::testBufferedCssAndScriptWithIdenticalResourceName, View/Helper/HtmlHelperTest::testThemeAssetsInMainWebrootPath
func TestHtmlHelperPluginCssAndSameName(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	v := view.NewBuilder().SetTheme("TestTheme").Build(nil, newReq())
	_ = v.Url().SetConfig("plugins", plugins)
	_ = v.Url().SetConfig("config", cfg)
	_ = v.Url().SetConfig("webrootFS", webroot)
	h := v.Html()

	if got := string(h.CSS("TestPlugin.test_plugin_asset")); got != `<link rel="stylesheet" href="/test_plugin/css/test_plugin_asset.css">` {
		t.Fatalf("plugin css = %q", got)
	}
	if got := string(h.CSS("TestPlugin.test_plugin_asset", map[string]any{"once": false, "timestamp": "force"})); got != `<link rel="stylesheet" href="/test_plugin/css/test_plugin_asset.css?1700000000">` {
		t.Fatalf("plugin css ts = %q", got)
	}
	// Same name for CSS and Script.
	if c := string(h.CSS("same")); !strings.Contains(c, "/css/same.css") {
		t.Fatalf("same css = %q", c)
	}
	if s := string(h.Script("same")); !strings.Contains(s, "/js/same.js") {
		t.Fatalf("same script = %q", s)
	}
	// Buffered CSS and Script with identical name.
	h.CSS("bufsame", map[string]any{"block": true})
	h.Script("bufsame", map[string]any{"block": true})
	if !strings.Contains(v.Fetch("css"), "/css/bufsame.css") {
		t.Fatalf("css block = %q", v.Fetch("css"))
	}
	if !strings.Contains(v.Fetch("script"), "/js/bufsame.js") {
		t.Fatalf("script block = %q", v.Fetch("script"))
	}
	// Theme asset in main webroot path (test_theme/css/in_webroot.css).
	if got := string(h.CSS("in_webroot")); got != `<link rel="stylesheet" href="/test_theme/css/in_webroot.css">` {
		t.Fatalf("theme in main webroot = %q", got)
	}
}

// Ports: View/Helper/HtmlHelperTest::testScript, View/Helper/HtmlHelperTest::testScriptWithBlocks, View/Helper/HtmlHelperTest::testScriptWithFullBase, View/Helper/HtmlHelperTest::testScriptTimestamping, View/Helper/HtmlHelperTest::testScriptCspNonce, View/Helper/HtmlHelperTest::testScriptInTheme
func TestHtmlHelperScript(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	req := newReq().WithAttribute("cspScriptNonce", "js-nonce-1")
	v := view.NewBuilder().SetTheme("TestTheme").Build(nil, req)
	_ = v.Url().SetConfig("plugins", plugins)
	_ = v.Url().SetConfig("config", cfg)
	_ = v.Url().SetConfig("webrootFS", webroot)
	h := v.Html()

	if got := string(h.Script("script")); got != `<script src="/js/script.js" nonce="js-nonce-1"></script>` {
		t.Fatalf("Script = %q", got)
	}
	if got := string(h.Script("script", map[string]any{"once": false, "timestamp": "force", "nonce": false})); got != `<script src="/js/script.js?1700000000"></script>` {
		t.Fatalf("Script ts = %q", got)
	}
	if got := string(h.Script("theme_webroot", map[string]any{"nonce": false})); got != `<script src="/test_theme/js/theme_webroot.js"></script>` {
		t.Fatalf("Script theme = %q", got)
	}
	if got := string(h.Script("fb", map[string]any{"fullBase": "http://example.com", "nonce": false})); got != `<script src="http://example.com/js/fb.js"></script>` {
		t.Fatalf("Script fullBase = %q", got)
	}
	h.Script("blk", map[string]any{"block": "customScript", "nonce": false})
	if v.Fetch("customScript") != `<script src="/js/blk.js"></script>` {
		t.Fatalf("Script block = %q", v.Fetch("customScript"))
	}
}

// Ports: View/Helper/HtmlHelperTest::testPluginScript, View/Helper/HtmlHelperTest::testPluginScriptTimestamping, View/Helper/HtmlHelperTest::testScriptBlock, View/Helper/HtmlHelperTest::testScriptBlockCspNonce, View/Helper/HtmlHelperTest::testImportmap
func TestHtmlHelperPluginScriptBlockAndImportmap(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	req := newReq().WithAttribute("cspScriptNonce", "blk-nonce")
	v := view.NewBuilder().Build(nil, req)
	_ = v.Url().SetConfig("plugins", plugins)
	_ = v.Url().SetConfig("config", cfg)
	_ = v.Url().SetConfig("webrootFS", webroot)
	h := v.Html()

	if got := string(h.Script("TestPlugin.test_plugin/test", map[string]any{"nonce": false})); got != `<script src="/test_plugin/js/test_plugin/test.js"></script>` {
		t.Fatalf("plugin script = %q", got)
	}
	if got := string(h.Script("TestPlugin.test_plugin/test", map[string]any{"once": false, "timestamp": "force", "nonce": false})); got != `<script src="/test_plugin/js/test_plugin/test.js?1700000000"></script>` {
		t.Fatalf("plugin script ts = %q", got)
	}
	if got := string(h.ScriptBlock("alert(1);")); got != `<script nonce="blk-nonce">alert(1);</script>` {
		t.Fatalf("ScriptBlock nonce = %q", got)
	}
	if got := string(h.ScriptBlock("alert(1);", map[string]any{"nonce": false})); got != `<script>alert(1);</script>` {
		t.Fatalf("ScriptBlock no nonce = %q", got)
	}
	im, err := h.Importmap(map[string]any{
		"imports": map[string]string{
			"app":  "app",
			"lib/": "lib/",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(im), `type="importmap"`) || !strings.Contains(string(im), `"/js/app.js"`) || !strings.Contains(string(im), `"/js/lib/"`) {
		t.Fatalf("Importmap = %q", im)
	}
}

// Ports: View/Helper/HtmlHelperTest::testScriptStartAndScriptEnd, View/Helper/HtmlHelperTest::testScriptStartAndScriptEndDoesNotStripTagsWithAttributes, View/Helper/HtmlHelperTest::testScriptStartAndScriptEndEmptyTags, View/Helper/HtmlHelperTest::testScriptStartAndScriptEndMultilineContent, View/Helper/HtmlHelperTest::testScriptStartAndScriptEndNestedScriptStrings, View/Helper/HtmlHelperTest::testScriptStartAndScriptEndRemoveSimpleTag
func TestHtmlHelperScriptStartEnd(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	h := v.Html()

	h.ScriptStart()
	h.WriteScript("console.log(1);")
	if got := string(h.ScriptEnd()); got != `<script>console.log(1);</script>` {
		t.Fatalf("basic = %q", got)
	}

	// Removes simple <script>...</script> wrapper.
	h.ScriptStart()
	h.WriteScript("<script>var a = 1;</script>")
	if got := string(h.ScriptEnd()); got != `<script>var a = 1;</script>` {
		t.Fatalf("strip simple = %q", got)
	}

	// Does NOT strip tags with attributes.
	h.ScriptStart()
	h.WriteScript(`<script type="text/plain">x</script>`)
	if got := string(h.ScriptEnd()); got != `<script><script type="text/plain">x</script></script>` {
		t.Fatalf("with attrs = %q", got)
	}

	// Empty tags.
	h.ScriptStart()
	h.WriteScript("<script></script>")
	if got := string(h.ScriptEnd()); got != `<script></script>` {
		t.Fatalf("empty = %q", got)
	}

	// Multiline.
	h.ScriptStart()
	h.WriteScript("<script>\nvar a = 1;\nvar b = 2;\n</script>")
	if got := string(h.ScriptEnd()); got != "<script>\nvar a = 1;\nvar b = 2;\n</script>" {
		t.Fatalf("multiline = %q", got)
	}

	// Nested script strings inside JS.
	h.ScriptStart()
	h.WriteScript(`var s = "<script>hi</script>";`)
	if got := string(h.ScriptEnd()); got != `<script>var s = "<script>hi</script>";</script>` {
		t.Fatalf("nested = %q", got)
	}
}

// Ports: View/Helper/HtmlHelperTest::testScriptStartAndScriptEndWithBlockOption, View/Helper/HtmlHelperTest::testScriptStartAndScriptEndWithCustomBlockOption, View/Helper/HtmlHelperTest::testImageTag, View/Helper/HtmlHelperTest::testImageDataUriBaseDir, View/Helper/HtmlHelperTest::testImagePathPrefix, View/Helper/HtmlHelperTest::testImageQueryString
func TestHtmlHelperScriptBlocksAndImages(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	h := v.Html()

	h.ScriptStart(map[string]any{"block": true})
	h.WriteScript("x=1;")
	if ret := h.ScriptEnd(); ret != "" || v.Fetch("script") != `<script>x=1;</script>` {
		t.Fatalf("block=true ret=%q blk=%q", ret, v.Fetch("script"))
	}

	h.ScriptStart(map[string]any{"block": "footerScript"})
	h.WriteScript("y=2;")
	h.ScriptEnd()
	if v.Fetch("footerScript") != `<script>y=2;</script>` {
		t.Fatalf("custom block = %q", v.Fetch("footerScript"))
	}

	if got, err := h.Image("test.gif", map[string]any{"alt": "Test"}); err != nil || string(got) != `<img src="/img/test.gif" alt="Test">` {
		t.Fatalf("Image = %q, %v", got, err)
	}
	if got, err := h.Image("test.gif", map[string]any{"url": "/home"}); err != nil || string(got) != `<a href="/home"><img src="/img/test.gif" alt=""></a>` {
		t.Fatalf("Image with url = %q, %v", got, err)
	}
	if got, err := h.Image("data:image/png;base64,abc"); err != nil || string(got) != `<img src="data:image/png;base64,abc" alt="">` {
		t.Fatalf("Image data URI = %q, %v", got, err)
	}
	if got, err := h.Image("pic.png", map[string]any{"pathPrefix": "assets/"}); err != nil || string(got) != `<img src="/assets/pic.png" alt="">` {
		t.Fatalf("Image pathPrefix = %q, %v", got, err)
	}
	if got, err := h.Image("pic.png?v=2"); err != nil || string(got) != `<img src="/img/pic.png?v=2" alt="">` {
		t.Fatalf("Image query string = %q, %v", got, err)
	}
}

// Ports: View/Helper/HtmlHelperTest::testImageTagWithTheme, View/Helper/HtmlHelperTest::testImageWithFullBase, View/Helper/HtmlHelperTest::testImageWithTimestampping, View/Helper/HtmlHelperTest::testStyle, View/Helper/HtmlHelperTest::testTableHeaders, View/Helper/HtmlHelperTest::testTableCells
func TestHtmlHelperImageThemeStyleAndTables(t *testing.T) {
	plugins, cfg, webroot, _ := setupAssetFixtures(t)
	v := view.NewBuilder().SetTheme("TestTheme").Build(nil, newReq())
	_ = v.Url().SetConfig("plugins", plugins)
	_ = v.Url().SetConfig("config", cfg)
	_ = v.Url().SetConfig("webrootFS", webroot)
	h := v.Html()

	if got, err := h.Image("cake.power.gif"); err != nil || string(got) != `<img src="/test_theme/img/cake.power.gif" alt="">` {
		t.Fatalf("Image theme = %q, %v", got, err)
	}
	if got, err := h.Image("cake.icon.png", map[string]any{"fullBase": "http://example.com"}); err != nil || string(got) != `<img src="http://example.com/img/cake.icon.png" alt="">` {
		t.Fatalf("Image fullBase = %q, %v", got, err)
	}
	if got, err := h.Image("cake.icon.png", map[string]any{"timestamp": "force"}); err != nil || string(got) != `<img src="/img/cake.icon.png?1700000000" alt="">` {
		t.Fatalf("Image ts = %q, %v", got, err)
	}

	// Style
	if got := h.Style([][2]string{{"display", "none"}, {"color", "red"}}); got != "display:none; color:red;" {
		t.Fatalf("Style oneLine = %q", got)
	}
	if got := h.Style([][2]string{{"display", "none"}, {"color", "red"}}, false); got != "display:none;\ncolor:red;" {
		t.Fatalf("Style multiLine = %q", got)
	}

	// TableHeaders & TableCells
	th := string(h.TableHeaders([]any{"ID", view.TableCellDef{Content: "Name", Attrs: map[string]any{"class": "wide"}}}, map[string]any{"class": "head"}, nil))
	if th != `<tr class="head"><th>ID</th> <th class="wide">Name</th></tr>` {
		t.Fatalf("TableHeaders = %q", th)
	}
	tc := string(h.TableCells([][]any{{"1", "Alice"}, {"2", "Bob"}}, map[string]any{"class": "odd"}, map[string]any{"class": "even"}, true, false))
	if !strings.Contains(tc, `<tr class="odd"><td class="column-1">1</td> <td class="column-2">Alice</td></tr>`) ||
		!strings.Contains(tc, `<tr class="even"><td class="column-1">2</td> <td class="column-2">Bob</td></tr>`) {
		t.Fatalf("TableCells = %q", tc)
	}
}

// Ports: View/Helper/HtmlHelperTest::testMedia, View/Helper/HtmlHelperTest::testNestedList
func TestHtmlHelperMediaAndNestedList(t *testing.T) {
	v := view.NewBuilder().Build(nil, newReq())
	h := v.Html()

	// Single video file with poster.
	vid := string(h.Media("clip.mp4", map[string]any{"poster": "thumb.jpg", "controls": true}))
	if !strings.HasPrefix(vid, "<video ") || !strings.Contains(vid, `src="/files/clip.mp4"`) || !strings.Contains(vid, `poster="/img/thumb.jpg"`) {
		t.Fatalf("Media video = %q", vid)
	}
	// Multiple audio sources.
	aud := string(h.Media([]any{"song.mp3", view.MediaSource{Src: "song.ogg", Type: "audio/ogg"}}, map[string]any{"text": "Fallback"}))
	if !strings.HasPrefix(aud, "<audio>") || !strings.Contains(aud, `<source src="/files/song.mp3" type="audio/mpeg"/>`) || !strings.Contains(aud, "Fallback</audio>") {
		t.Fatalf("Media audio = %q", aud)
	}

	// NestedList
	items := []view.ListItem{
		{Label: "Item 1"},
		{Label: "Item 2", Children: []view.ListItem{{Label: "Sub 1"}}},
	}
	nl := string(h.NestedList(items, map[string]any{"tag": "ol"}, map[string]any{"odd": "o", "even": "e"}))
	if !strings.HasPrefix(nl, "<ol>") || !strings.Contains(nl, `<li class="o">Item 1</li>`) || !strings.Contains(nl, `<li class="e">Item 2<ol><li class="o">Sub 1</li></ol></li>`) {
		t.Fatalf("NestedList = %q", nl)
	}
}
