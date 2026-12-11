package routing

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

const assetMTime = int64(1600000000)

func testAsset(t *testing.T) Asset {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range []string{"css/cake.generic.css", "js/script.js", "img/cake.icon.png", "test_theme/img/cake.power.gif"} {
		files[name] = &fstest.MapFile{ModTime: time.Unix(assetMTime, 0)}
	}
	return Asset{Files: files, Config: core.NewConfigure(), Plugins: core.NewPluginCollection(core.NewConfigure())}
}

func addAssetPlugin(t *testing.T, plugins *core.PluginCollection, name string, files ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range files {
		path := filepath.Join(dir, "webroot", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
		modified := time.Unix(assetMTime, 0)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	if err := plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: name, Path: dir})); err != nil {
		t.Fatal(err)
	}
}

func assetSetting(t *testing.T, a Asset, key string, value any) {
	t.Helper()
	if err := a.Config.Write(key, value); err != nil {
		t.Fatal(err)
	}
}
func assetString(s string) *string { return &s }

// Asset URLs encode filesystem path segments while preserving query strings, URI schemes and explicit bases.
//
// Ports: Routing/AssetTest::testAssetUrl, Routing/AssetTest::testAssetUrlFullBase, Routing/AssetTest::testAssetUrlDataUri, Routing/AssetTest::testAssetUrlNoRewrite
func TestAssetURLs(t *testing.T) {
	a := testAsset(t)
	setFullBase(t, "https://example.com")
	for _, tc := range []struct {
		path    string
		options AssetURLOptions
		want    string
	}{
		{"js/post.js", AssetURLOptions{Full: true}, "https://example.com/js/post.js"},
		{"foo.jpg", AssetURLOptions{PathPrefix: assetString("img/")}, "/img/foo.jpg"},
		{"foo.jpg", AssetURLOptions{Full: true}, "https://example.com/foo.jpg"},
		{"style", AssetURLOptions{Ext: assetString(".css")}, "/style.css"},
		{"dir/sub dir/my image", AssetURLOptions{Ext: assetString(".jpg")}, "/dir/sub%20dir/my%20image.jpg"},
		{"foo.jpg?one=two&three=four", AssetURLOptions{}, "/foo.jpg?one=two&three=four"},
		{`x:"><script>alert(1)</script>`, AssetURLOptions{}, `x:"><script>alert(1)</script>`},
		{"dir/big+tall/image", AssetURLOptions{Ext: assetString(".jpg")}, "/dir/big%2Btall/image.jpg"},
		{"/posts/index/adbirawwy/page:6/sort:type/", AssetURLOptions{}, "/posts/index/adbirawwy/page%3A6/sort%3Atype/"},
		{"img/foo.jpg", AssetURLOptions{Full: true}, "https://example.com/img/foo.jpg"},
		{"img/foo.jpg", AssetURLOptions{FullBase: "https://xyz/"}, "https://xyz/img/foo.jpg"},
	} {
		if got := a.URL(tc.path, tc.options); got != tc.want {
			t.Errorf("%q = %s, want %s", tc.path, got, tc.want)
		}
	}
	a.Request = routerRequest("/", "subdir", nil).WithAttribute("webroot", "subdir/")
	for _, uri := range []string{"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAUAAAAFCAYAAACNbyblAAAAHElEQVQI12P4/8/w38GIAXDIBKE0DHxgljNBAAO9TXL0Y4OHwAAAABJRU5ErkJggg==", "data:image/png;base64,<evil>"} {
		if got := a.URL(uri, AssetURLOptions{}); got != uri {
			t.Errorf("data URI = %q", got)
		}
	}
	a.Request = routerRequest("/cake_dev/index.php/tasks", "/cake_dev/index.php", nil).WithAttribute("webroot", "/cake_dev/app/webroot/")
	if got := a.URL("img/cake.icon.png", AssetURLOptions{Full: true}); got != "https://example.com/cake_dev/app/webroot/img/cake.icon.png" {
		t.Errorf("asset with front controller = %s", got)
	}
}

// Asset helpers apply their configured directory and file extension while preserving external image references.
//
// Ports: Routing/AssetTest::testImage, Routing/AssetTest::testCss, Routing/AssetTest::testScript
func TestAssetTypeURLs(t *testing.T) {
	a := testAsset(t)
	setFullBase(t, "https://example.com")
	for _, tc := range []struct {
		generate func(string, AssetURLOptions) string
		path     string
		full     bool
		want     string
	}{
		{a.ScriptURL, "post.js", true, "https://example.com/js/post.js"}, {a.CSSURL, "style", false, "/css/style.css"},
		{a.ImageURL, "foo.jpg", false, "/img/foo.jpg"}, {a.ImageURL, "foo.jpg", true, "https://example.com/img/foo.jpg"},
		{a.ImageURL, "dir/sub dir/my image.jpg", false, "/img/dir/sub%20dir/my%20image.jpg"}, {a.ImageURL, "foo.jpg?one=two&three=four", false, "/img/foo.jpg?one=two&three=four"},
		{a.ImageURL, "dir/big+tall/image.jpg", false, "/img/dir/big%2Btall/image.jpg"}, {a.ImageURL, "cid:foo.jpg", false, "cid:foo.jpg"}, {a.ImageURL, "CID:foo.jpg", false, "CID:foo.jpg"},
	} {
		if got := tc.generate(tc.path, AssetURLOptions{Full: tc.full}); got != tc.want {
			t.Errorf("%q = %s, want %s", tc.path, got, tc.want)
		}
	}
}

// Timestamps require a local file and honor debug mode, force mode, explicit overrides and mounted webroots.
//
// Ports: Routing/AssetTest::testAssetTimestamp, Routing/AssetTest::testAssetTimestampConfigureOverride
func TestAssetTimestamp(t *testing.T) {
	a := testAsset(t)
	file := "css/cake.generic.css"
	stamp := "?" + strconv.FormatInt(assetMTime, 10)
	for _, tc := range []struct {
		setting             any
		debug               bool
		mode                AssetTimestampMode
		webroot, path, want string
	}{
		{false, true, TimestampDefault, "/", file, file}, {true, false, TimestampDefault, "/", "/%3Cb%3E/cake.generic.css", "/%3Cb%3E/cake.generic.css"},
		{true, false, TimestampDefault, "/", file, file}, {true, true, TimestampDefault, "/", file, file + stamp}, {"force", false, TimestampDefault, "/", file, file + stamp},
		{"force", false, TimestampDefault, "/", file + "?someparam", file + "?someparam"}, {"force", false, TimestampDefault, "/some/dir/", "/some/dir/" + file, "/some/dir/" + file + stamp},
		{"force", false, TimestampOff, "/", file, file},
	} {
		assetSetting(t, a, "Asset.timestamp", tc.setting)
		assetSetting(t, a, "debug", tc.debug)
		a.Request = routerRequest("/", "", nil).WithAttribute("webroot", tc.webroot)
		if got := a.Timestamp(tc.path, tc.mode); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.path, got, tc.want)
		}
	}
}

// Force mode versions generic assets and every typed asset helper using the file modification time.
//
// Ports: Routing/AssetTest::testAssetUrlTimestampForce, Routing/AssetTest::testCssTimestampForce, Routing/AssetTest::testImageTimestampForce, Routing/AssetTest::testScriptTimestampForce
func TestAssetForcedTimestamps(t *testing.T) {
	a := testAsset(t)
	assetSetting(t, a, "Asset.timestamp", "force")
	for _, tc := range []struct {
		generate func(string, AssetURLOptions) string
		file     string
		opts     AssetURLOptions
		path     string
	}{
		{a.URL, "cake.generic.css", AssetURLOptions{PathPrefix: assetString("css/")}, "/css/cake.generic.css"},
		{a.CSSURL, "cake.generic", AssetURLOptions{}, "/css/cake.generic.css"}, {a.ImageURL, "cake.icon.png", AssetURLOptions{}, "/img/cake.icon.png"}, {a.ScriptURL, "script.js", AssetURLOptions{}, "/js/script.js"},
	} {
		if got := tc.generate(tc.file, tc.opts); got != tc.path+"?1600000000" {
			t.Errorf("versioned URL = %q", got)
		}
	}
}

// Individual URLs can disable configured timestamps for each asset type.
//
// Ports: Routing/AssetTest::testCssTimestampConfigureOverride, Routing/AssetTest::testImageTimestampConfigureOverride, Routing/AssetTest::testScriptTimestampConfigureOverride
func TestAssetTimestampOverrides(t *testing.T) {
	a := testAsset(t)
	assetSetting(t, a, "Asset.timestamp", "force")
	for _, tc := range []struct {
		generate   func(string, AssetURLOptions) string
		file, path string
	}{
		{a.CSSURL, "cake.generic", "/css/cake.generic.css"}, {a.ImageURL, "cake.icon.png", "/img/cake.icon.png"}, {a.ScriptURL, "script.js", "/js/script.js"},
	} {
		if got := tc.generate(tc.file, AssetURLOptions{Timestamp: TimestampOff}); got != tc.path {
			t.Errorf("unversioned URL = %s", got)
		}
	}
}

// Only loaded plugins consume a dotted prefix, and CDN templates decide where that prefix appears.
//
// Ports: Routing/AssetTest::testAssetUrlPlugin, Routing/AssetTest::testPluginAssetsPrependImageBaseUrl
func TestAssetPluginURLs(t *testing.T) {
	a := testAsset(t)
	addAssetPlugin(t, a.Plugins, "TestPlugin")
	addAssetPlugin(t, a.Plugins, "TestTheme")
	for _, tc := range []struct {
		disable bool
		path    string
	}{{false, "/test_plugin/style.css"}, {true, "/TestPlugin.style.css"}} {
		if got := a.URL("TestPlugin.style", AssetURLOptions{Ext: assetString(".css"), NoPlugin: tc.disable}); got != tc.path {
			t.Errorf("plugin URL = %q", got)
		}
	}
	const cdn = "https://cdn.example.com/"
	for _, tc := range []struct {
		key, prefix string
		generate    func(string, AssetURLOptions) string
		file, want  string
	}{
		{"App.imageBaseUrl", "{plugin}img/", a.ImageURL, "TestTheme.text.jpg", "test_theme/img/text.jpg"},
		{"App.jsBaseUrl", "{plugin}js/", a.ScriptURL, "TestTheme.app.js", "test_theme/js/app.js"},
		{"App.cssBaseUrl", "", a.CSSURL, "TestTheme.app.css", "app.css"},
	} {
		assetSetting(t, a, tc.key, cdn+tc.prefix)
		if got := tc.generate(tc.file, AssetURLOptions{}); got != cdn+tc.want {
			t.Errorf("CDN URL = %s", got)
		}
	}
}

// Plugin and theme timestamps depend on regular files under the corresponding loaded plugin's webroot.
//
// Ports: Routing/AssetTest::testAssetTimestampPluginsAndThemes
func TestAssetPluginTimestamps(t *testing.T) {
	a := testAsset(t)
	assetSetting(t, a, "Asset.timestamp", "force")
	addAssetPlugin(t, a.Plugins, "TestPlugin", "css/test_plugin_asset.css")
	addAssetPlugin(t, a.Plugins, "Company/TestPluginThree", "css/company.css")
	addAssetPlugin(t, a.Plugins, "TestTheme", "js/theme.js")
	for _, tc := range []struct {
		path   string
		exists bool
	}{{"/test_plugin/css/test_plugin_asset.css", true}, {"/company/test_plugin_three/css/company.css", true}, {"/test_plugin/css/i_dont_exist.css", false}, {"/test_theme/js/theme.js", true}, {"/test_theme/js/nonexistent.js", false}} {
		want := tc.path
		if tc.exists {
			want += "?1600000000"
		}
		if got := a.Timestamp(tc.path, TimestampDefault); got != want {
			t.Errorf("%s = %s", tc.path, got)
		}
	}
}

// Theme assets resolve from either the app or plugin webroot and missing overrides fall back to the original path.
//
// Ports: Routing/AssetTest::testWebrootPaths
func TestAssetWebroot(t *testing.T) {
	a := testAsset(t)
	addAssetPlugin(t, a.Plugins, "TestTheme", "img/test.jpg", "img/cake.power.gif")
	for _, tc := range []struct {
		path, theme, want string
		dashed, emptyRoot bool
	}{
		{"/img/cake.power.gif", "", "/img/cake.power.gif", false, false}, {"/img/cake.power.gif", "TestTheme", "/test_theme/img/cake.power.gif", false, false},
		{"/img/test.jpg", "TestTheme", "/test-theme/img/test.jpg", true, false}, {"/img/cake.power.gif", "TestTheme", "/test_theme/img/cake.power.gif", false, true},
		{"/img/test.jpg", "TestTheme", "/test_theme/img/test.jpg", false, true}, {"/img/cake.icon.gif", "TestTheme", "/img/cake.icon.gif", false, true}, {"/img/cake.icon.gif?some=param", "TestTheme", "/img/cake.icon.gif?some=param", false, true},
	} {
		current := a
		if tc.dashed {
			current.Inflect = utility.Dasherize
		}
		if tc.emptyRoot {
			current.Files = fstest.MapFS{}
		}
		if got := current.Webroot(tc.path, tc.theme); got != tc.want {
			t.Errorf("webroot(%s) = %s, want %s", tc.path, got, tc.want)
		}
	}
}

// Plugin URLs serve the selected webroot's file even when the path repeats the plugin name or includes a vendor.
// Ports: Routing/Middleware/AssetMiddlewareTest::testPluginAsset
func TestAssetMiddlewareServesPluginFiles(t *testing.T) {
	a := testAsset(t)
	addAssetPlugin(t, a.Plugins, "TestPlugin", "root.js", "js/alert.js", "js/test_plugin/test.js")
	addAssetPlugin(t, a.Plugins, "Company/TestPluginThree", "css/company.css")
	files := fstest.MapFS{
		"test_plugin/root.js": &fstest.MapFile{Data: []byte("app copy")},
		"test_plugin/app.js":  &fstest.MapFile{Data: []byte("app fallback")},
	}
	middleware := NewAssetMiddleware(files, AssetOptions{Plugins: a.Plugins})
	for _, tc := range []struct{ path, want string }{
		{"/test_plugin/root.js", "root.js"},
		{"/test_plugin/js/alert.js", "js/alert.js"},
		{"/test_plugin/js/test_plugin/test.js", "js/test_plugin/test.js"},
		{"/company/test_plugin_three/css/company.css", "css/company.css"},
		{"/test_plugin/app.js", "app fallback"},
	} {
		resp, err := middleware.Process(routerRequest(tc.path, "", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			t.Fatalf("%s fell through to the next handler", tc.path)
			return nil, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		if _, err := resp.WriteTo(&body); err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode() != http.StatusOK || body.String() != tc.want {
			t.Errorf("%s: got %d %q, want 200 %q", tc.path, resp.StatusCode(), body.String(), tc.want)
		}
	}
}
