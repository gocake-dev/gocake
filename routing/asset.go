package routing

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

// Asset generates public URLs for files in the application and its loaded plugins.
// Files is the application's rooted webroot. Config and Plugins default to the application's instances.
type Asset struct {
	Files   fs.FS
	Plugins *core.PluginCollection
	Config  *core.Configure
	Request *cakehttp.ServerRequest
	Inflect func(string) string
}

// AssetTimestampMode selects when file modification times should version asset URLs.
type AssetTimestampMode uint8

const (
	TimestampDefault AssetTimestampMode = iota
	TimestampOff
	TimestampDebug
	TimestampForce
)

// AssetURLOptions customizes one generated URL. Nil prefix and extension use the asset type's defaults.
type AssetURLOptions struct {
	PathPrefix, Ext *string
	Theme           string
	NoPlugin        bool
	Timestamp       AssetTimestampMode
	Full            bool
	FullBase        string
}

func (a Asset) config() *core.Configure {
	if a.Config != nil {
		return a.Config
	}
	return core.AppConfig()
}
func (a Asset) plugins() *core.PluginCollection {
	if a.Plugins != nil {
		return a.Plugins
	}
	return core.AppPlugins()
}
func (a Asset) requestWebroot() string {
	if a.Request != nil {
		v, _ := a.Request.Attribute("webroot")
		if s, ok := v.(string); ok {
			return s
		}
	}
	return "/"
}
func (a Asset) inflect(name string) string {
	if a.Inflect != nil {
		return a.Inflect(name)
	}
	return utility.Underscore(name)
}

// ImageURL generates an image URL under App.imageBaseUrl.
func (a Asset) ImageURL(path string, o AssetURLOptions) string {
	return a.assetURL(path, o, "App.imageBaseUrl", "img/", "")
}

// CSSURL generates a stylesheet URL under App.cssBaseUrl.
func (a Asset) CSSURL(path string, o AssetURLOptions) string {
	return a.assetURL(path, o, "App.cssBaseUrl", "css/", ".css")
}

// ScriptURL generates a JavaScript URL under App.jsBaseUrl.
func (a Asset) ScriptURL(path string, o AssetURLOptions) string {
	return a.assetURL(path, o, "App.jsBaseUrl", "js/", ".js")
}

// URL generates a public URL for an arbitrary asset.
func (a Asset) URL(path string, o AssetURLOptions) string { return a.assetURL(path, o, "", "", "") }

var assetScheme = regexp.MustCompile(`^[A-Za-z]+:`)
var assetCDN = regexp.MustCompile(`^([a-z0-9]+:)?//`)

func (a Asset) assetURL(path string, o AssetURLOptions, prefixKey, prefix, ext string) string {
	if assetScheme.MatchString(path) || hasScheme(path) {
		return path
	}
	var plugin string
	if !o.NoPlugin {
		name, file := core.PluginSplit(path, false, "")
		if name != "" && a.plugins().Has(name) {
			plugin = a.inflect(name)
			path = file
		}
	}
	if o.PathPrefix != nil {
		prefix = *o.PathPrefix
	} else if prefixKey != "" {
		if v, ok := a.config().Read(prefixKey).(string); ok {
			prefix = v
		}
	}
	if prefix != "" && !strings.HasPrefix(path, "/") {
		placeholder := plugin
		if o.Theme != "" {
			placeholder = a.inflect(o.Theme)
		}
		if placeholder != "" {
			placeholder += "/"
		}
		path = strings.ReplaceAll(prefix, "{plugin}", placeholder) + path
	}
	if o.Ext != nil {
		ext = *o.Ext
	}
	if ext != "" && !strings.Contains(path, "?") && !strings.HasSuffix(path, ext) {
		path += ext
	}
	if assetCDN.MatchString(path) {
		return URL(path, false)
	}
	if plugin != "" {
		path = plugin + "/" + path
	}
	web := a.Timestamp(a.Webroot(path, o.Theme), o.Timestamp)
	pathname, suffix := web, ""
	if i := strings.IndexAny(web, "?#"); i >= 0 {
		pathname, suffix = web[:i], web[i:]
	}
	parts := strings.Split(pathname, "/")
	for i, v := range parts {
		parts[i] = utility.RawURLEncode(utility.RawURLDecode(v))
	}
	web = strings.Join(parts, "/") + suffix
	if o.Full || o.FullBase != "" {
		base := o.FullBase
		if base == "" {
			base = FullBaseURL()
		}
		web = strings.TrimRight(base, "/") + "/" + strings.TrimLeft(web, "/")
	}
	return web
}

// Webroot resolves the request webroot and uses a themed path only when the file exists.
func (a Asset) Webroot(file, theme string) string {
	path, query, hasQuery := strings.Cut(file, "?")
	web := a.requestWebroot() + path
	if theme != "" {
		name := strings.Trim(path, "/")
		themeDir := a.inflect(theme) + "/"
		_, inApp := regularAsset(a.Files, themeDir+name)
		if inApp || pluginHasAsset(a.plugins(), theme, name) {
			web = a.requestWebroot() + themeDir + path
		}
	}
	web = strings.ReplaceAll(web, "//", "/")
	if hasQuery {
		web += "?" + query
	}
	return web
}

// Timestamp appends a regular file's modification time when enabled and no query already exists.
func (a Asset) Timestamp(path string, mode AssetTimestampMode) string {
	if strings.Contains(path, "?") {
		return path
	}
	if mode == TimestampDefault {
		switch a.config().Read("Asset.timestamp") {
		case true:
			mode = TimestampDebug
		case "force":
			mode = TimestampForce
		}
	}
	if mode != TimestampForce && (mode != TimestampDebug || a.config().Read("debug") != true) {
		return path
	}
	name := strings.TrimLeft(strings.TrimPrefix(utility.URLDecode(path), a.requestWebroot()), "/")
	info, ok := regularAsset(a.Files, name)
	if !ok {
		root, rel := pluginAssetRoot(a.plugins(), name)
		if root == nil {
			return path
		}
		defer func() { _ = root.Close() }()
		info, ok = regularAsset(root.FS(), rel)
	}
	if ok && !info.ModTime().IsZero() {
		return path + "?" + strconv.FormatInt(info.ModTime().Unix(), 10)
	}
	return path
}

func regularAsset(files fs.FS, name string) (fs.FileInfo, bool) {
	if files == nil || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") {
		return nil, false
	}
	info, err := fs.Stat(files, name)
	return info, err == nil && info.Mode().IsRegular()
}

func openPluginWebroot(plugins *core.PluginCollection, name string) *os.Root {
	if !plugins.Has(name) {
		return nil
	}
	p, err := plugins.Get(name)
	if err != nil || p.Path() == "" {
		return nil
	}
	root, err := os.OpenRoot(filepath.Join(p.Path(), "webroot"))
	if err != nil {
		return nil
	}
	return root
}

func pluginHasAsset(plugins *core.PluginCollection, plugin, file string) bool {
	root := openPluginWebroot(plugins, plugin)
	if root == nil {
		return false
	}
	defer func() { _ = root.Close() }()
	_, ok := regularAsset(root.FS(), file)
	return ok
}

// pluginAssetRoot recognizes both standalone and vendor-qualified plugin directories.
func pluginAssetRoot(plugins *core.PluginCollection, name string) (*os.Root, string) {
	if !fs.ValidPath(name) {
		return nil, ""
	}
	var plugin string
	for range 2 {
		head, rest, ok := strings.Cut(name, "/")
		if !ok {
			return nil, ""
		}
		plugin += utility.Camelize(head, "_")
		if plugins.Has(plugin) {
			return openPluginWebroot(plugins, plugin), rest
		}
		name = rest
		plugin += "/"
	}
	return nil, ""
}
