package i18n

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

// ChainMessagesLoader runs a sequence of PackageLoaders and returns the first
// non-nil Package (port of Cake\I18n\ChainMessagesLoader).
type ChainMessagesLoader struct {
	loaders []PackageLoader
}

// NewChainMessagesLoader constructs a ChainMessagesLoader from loaders.
func NewChainMessagesLoader(loaders ...PackageLoader) *ChainMessagesLoader {
	return &ChainMessagesLoader{loaders: loaders}
}

// Load executes each loader in order and returns the first non-nil Package,
// or an empty Package if all loaders return nil.
func (c *ChainMessagesLoader) Load(ctx context.Context) (*Package, error) {
	for i, loader := range c.loaders {
		if loader == nil {
			return nil, fmt.Errorf("%w: loader `%d` in the chain is nil", ErrInvalidResource, i)
		}
		pkg, err := loader(ctx)
		if err != nil {
			return nil, err
		}
		if pkg != nil {
			return pkg, nil
		}
	}
	return NewPackage(DefaultFormatterName, "", nil), nil
}

// MessagesFileLoader searches application and plugin locale directories for a
// domain translation file (.po or .mo) and parses it via gotext (port of
// Cake\I18n\MessagesFileLoader).
type MessagesFileLoader struct {
	name      string
	locale    string
	extension string
	plugin    string
	plugins   *core.PluginCollection
	config    *core.Configure
	parsers   map[string]FileParser
}

// NewMessagesFileLoader creates a MessagesFileLoader for domain name, locale,
// and file extension (defaults to "po" when empty).
func NewMessagesFileLoader(name, locale, extension string) *MessagesFileLoader {
	return NewMessagesFileLoaderWithEnv(name, locale, extension, core.AppConfig(), core.AppPlugins())
}

// NewMessagesFileLoaderWithEnv creates a MessagesFileLoader bound to explicit
// Configure and PluginCollection instances (useful in isolated tests).
func NewMessagesFileLoaderWithEnv(name, locale, extension string, cfg *core.Configure, plugins *core.PluginCollection) *MessagesFileLoader {
	if extension == "" {
		extension = "po"
	}
	if cfg == nil {
		cfg = core.AppConfig()
	}
	if plugins == nil {
		plugins = core.AppPlugins()
	}
	l := &MessagesFileLoader{
		name:      name,
		locale:    locale,
		extension: extension,
		plugins:   plugins,
		config:    cfg,
		parsers: map[string]FileParser{
			"po": PoFileParser{},
			"mo": MoFileParser{},
		},
	}

	// Mirror CakePHP's plugin extraction:
	//   $pluginName = Inflector::camelize(str_replace('/', '/ ', $name))
	pluginName := camelizePluginName(name)
	if idx := strings.IndexByte(name, '.'); idx > 0 {
		// Split on first dot of the camelized plugin name.
		if p, dom, ok := strings.Cut(pluginName, "."); ok {
			l.plugin = p
			l.name = dom
		}
	} else if plugins.Has(pluginName) {
		l.plugin = pluginName
	}

	return l
}

// camelizePluginName converts "company/test_plugin_three" -> "Company/TestPluginThree"
// and "company/test_plugin_three.custom" -> "Company/TestPluginThree.custom".
func camelizePluginName(name string) string {
	beforeDot, afterDot, hasDot := strings.Cut(name, ".")
	segments := strings.Split(beforeDot, "/")
	for i, seg := range segments {
		segments[i] = utility.Camelize(seg, "_")
	}
	out := strings.Join(segments, "/")
	if hasDot {
		out += "." + afterDot
	}
	return out
}

// Load locates and parses the first matching translation file, returning nil
// (without error) when no file is found.
func (l *MessagesFileLoader) Load(ctx context.Context) (*Package, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	folders := l.TranslationsFolders()
	file := l.translationFile(folders, l.name, l.extension)
	if file == "" {
		return nil, nil
	}
	parser, ok := l.parsers[strings.ToLower(l.extension)]
	if !ok {
		return nil, fmt.Errorf("%w: could not find parser for extension `%s`", ErrNotFound, l.extension)
	}
	messages, err := parser.Parse(ctx, file)
	if err != nil {
		return nil, err
	}
	pkg := NewPackage(DefaultFormatterName, "", messages)
	return pkg, nil
}

// TranslationsFolders returns the ordered list of directories searched for
// translation files. App locale paths always precede plugin locale paths, and
// base language folders precede language_REGION folders (with LC_MESSAGES
// fallback at each level), matching CakePHP's MessagesFileLoader::translationsFolders.
func (l *MessagesFileLoader) TranslationsFolders() []string {
	lang, region := parseLocaleParts(l.locale)
	var subdirs []string
	if lang != "" {
		subdirs = append(subdirs, lang, filepath.Join(lang, "LC_MESSAGES"))
	}
	if lang != "" && region != "" {
		combined := lang + "_" + region
		subdirs = append(subdirs, combined, filepath.Join(combined, "LC_MESSAGES"))
	}
	if len(subdirs) == 0 && l.locale != "" {
		subdirs = append(subdirs, l.locale, filepath.Join(l.locale, "LC_MESSAGES"))
	}

	var localePaths []string
	if l.plugins != nil {
		if paths, err := l.plugins.AppPath("locales", ""); err == nil && len(paths) > 0 {
			localePaths = append(localePaths, paths...)
		}
	}
	if len(localePaths) == 0 && l.config != nil {
		localePaths = append(localePaths, readConfiguredPaths(l.config, "App.paths.locales")...)
	}
	if l.plugin != "" && l.plugins != nil && l.plugins.Has(l.plugin) {
		if pPaths, err := l.plugins.AppPath("locales", l.plugin); err == nil && len(pPaths) > 0 {
			localePaths = append(localePaths, pPaths[0])
		}
	}

	out := make([]string, 0, len(localePaths)*len(subdirs))
	for _, base := range localePaths {
		for _, sub := range subdirs {
			out = append(out, filepath.Join(base, sub)+string(filepath.Separator))
		}
	}
	return out
}

func (l *MessagesFileLoader) translationFile(folders []string, name, ext string) string {
	fileName := strings.ReplaceAll(name, "/", "_") + "." + ext
	for _, folder := range folders {
		candidate := filepath.Join(folder, fileName)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func readConfiguredPaths(cfg *core.Configure, key string) []string {
	v := cfg.Read(key)
	switch x := v.(type) {
	case string:
		if x != "" {
			return []string{x}
		}
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
