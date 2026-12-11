package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"golang.org/x/mod/modfile"
)

// DefaultInstallerFile is the installer's plugin list read when a
// collection or a PluginConfig names no other: a JSON file in the working
// directory, CakePHP's vendor/cakephp-plugins.php.
const DefaultInstallerFile = "gocake-plugins.json"

// ErrModFile is wrapped by the errors of reading a go.mod file for
// PluginConfig: missing, unreadable or not valid.
var ErrModFile = errors.New("go.mod file")

// LoadInstallerConfig writes the installer's plugin list into config,
// unless config already has the setting "plugins". The list is a JSON
// file holding {"plugins": {"<Name>": "<directory>", ...}}, the plugins
// installed outside the application's plugin directories; file "" is
// DefaultInstallerFile. A missing file writes an empty list; a file that
// is not such JSON is an error wrapping ErrConfigFile.
func LoadInstallerConfig(config *Configure, file string) error {
	if config.Check("plugins") {
		return nil
	}
	if file == "" {
		file = DefaultInstallerFile
	}
	content, err := os.ReadFile(file) // #nosec G304 -- the application names its installer file
	if errors.Is(err, fs.ErrNotExist) {
		return config.writeAllIfAbsent("plugins", map[string]any{"plugins": map[string]any{}})
	}
	if err != nil {
		return fmt.Errorf("%w: cannot read plugin list `%s`: %w", ErrConfigFile, file, err)
	}
	decoded, err := decodeJSON(content)
	if err != nil {
		return fmt.Errorf("%w: error parsing plugin list `%s`: %w", ErrConfigFile, file, err)
	}
	values, ok := decoded.(map[string]any)
	if !ok {
		return fmt.Errorf("%w: plugin list `%s` is not a JSON object", ErrConfigFile, file)
	}
	if _, ok := values["plugins"].(map[string]any); !ok {
		return fmt.Errorf("%w: plugin list `%s` has no \"plugins\" object", ErrConfigFile, file)
	}
	return config.writeAllIfAbsent("plugins", values)
}

// InstalledPlugin is what PluginConfig knows of one plugin: where the
// installer put it and whether and how the application loads it.
type InstalledPlugin struct {
	Name string
	// Path is the plugin's directory from the installer's list; "" for
	// an unknown plugin.
	Path string
	// IsLoaded says the application loads the plugin.
	IsLoaded bool
	// IsUnknown says the application loads a plugin the installer's list
	// does not have.
	IsUnknown bool
	// The load options and hooks; zero unless IsLoaded and known.
	OnlyDebug bool
	OnlyCLI   bool
	Optional  bool
	Hooks     map[Hook]bool

	// Package is the module path from the go.mod in Path, set by
	// PluginConfig.WithVersions when that file can be read.
	Package string
	// Version is the version the application's go.mod requires of
	// Package; Indirect says the requirement is marked indirect.
	Version  string
	Indirect bool
}

// PluginConfig ports CakePHP's PluginConfig: the plugins the installer
// put in place, and which of them the application loads. Load is the
// application's list of plugins to load (CakePHP's config/plugins.php).
type PluginConfig struct {
	// Config holds the setting "plugins"; nil is AppConfig().
	Config *Configure
	// InstallerFile is the installer's plugin list; "" is
	// DefaultInstallerFile.
	InstallerFile string
	Load          []PluginLoad
}

func (p PluginConfig) configure() *Configure {
	if p.Config == nil {
		return AppConfig()
	}
	return p.Config
}

// InstalledPlugins returns every installed plugin, sorted by name, and
// after them the plugins of Load the installer's list does not have, in
// Load's order. A loaded plugin has every hook enabled that its entry
// does not switch off.
func (p PluginConfig) InstalledPlugins() ([]InstalledPlugin, error) {
	config := p.configure()
	if err := LoadInstallerConfig(config, p.InstallerFile); err != nil {
		return nil, err
	}
	load := map[string]PluginLoad{}
	for _, e := range p.Load {
		load[e.Name] = e
	}
	available, _ := config.Read("plugins").(map[string]any)
	names := make([]string, 0, len(available))
	for name := range available {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]InstalledPlugin, 0, len(names)+len(p.Load))
	for _, name := range names {
		path, _ := ToString(available[name])
		info := InstalledPlugin{Name: name, Path: path}
		if e, ok := load[name]; ok {
			info.IsLoaded = true
			info.OnlyDebug, info.OnlyCLI, info.Optional = e.OnlyDebug, e.OnlyCLI, e.Optional
			info.Hooks = make(map[Hook]bool, len(validHooks))
			for _, hook := range validHooks {
				on, set := e.Options.Hooks[hook]
				info.Hooks[hook] = !set || on
			}
		}
		out = append(out, info)
	}
	seen := map[string]bool{}
	for _, e := range p.Load {
		if _, ok := available[e.Name]; ok || seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		out = append(out, InstalledPlugin{Name: e.Name, IsUnknown: true})
	}
	return out, nil
}

// WithVersions returns InstalledPlugins with each plugin's module: Package
// from the go.mod in its directory, and Version and Indirect from the
// application's go.mod at modFile ("" is "go.mod" in the working
// directory). A go.mod that cannot be read leaves those fields empty, as
// CakePHP ignores a missing composer.json or composer.lock.
func (p PluginConfig) WithVersions(modFile string) ([]InstalledPlugin, error) {
	plugins, err := p.InstalledPlugins()
	if err != nil {
		return nil, err
	}
	if modFile == "" {
		modFile = "go.mod"
	}
	versions, verr := ModuleVersions(modFile)
	for i := range plugins {
		if plugins[i].Path == "" {
			continue
		}
		module, err := modulePath(plugins[i].Path)
		if err != nil {
			continue
		}
		plugins[i].Package = module
		if verr != nil {
			continue
		}
		if v, ok := versions.Direct[module]; ok {
			plugins[i].Version = v
		} else if v, ok := versions.Indirect[module]; ok {
			plugins[i].Version, plugins[i].Indirect = v, true
		}
	}
	return plugins, nil
}

// Versions are the module versions a go.mod requires: Direct for the
// requirements of the module's own packages, Indirect for those marked
// "// indirect". They stand for composer.lock's packages and
// packages-dev, Go having no development-only requirements.
type Versions struct {
	Direct   map[string]string
	Indirect map[string]string
}

// ModuleVersions reads the requirements of the go.mod file at path,
// CakePHP's PluginConfig::getVersions. A missing, unreadable or invalid
// file is an error wrapping ErrModFile.
func ModuleVersions(path string) (Versions, error) {
	f, err := parseModFile(path)
	if err != nil {
		return Versions{}, err
	}
	v := Versions{Direct: map[string]string{}, Indirect: map[string]string{}}
	for _, r := range f.Require {
		if r.Indirect {
			v.Indirect[r.Mod.Path] = r.Mod.Version
		} else {
			v.Direct[r.Mod.Path] = r.Mod.Version
		}
	}
	return v, nil
}

// modulePath returns the module path declared by the go.mod in dir,
// CakePHP's getPackageNameFromPath reading composer.json's name.
func modulePath(dir string) (string, error) {
	file := filepath.Join(dir, "go.mod")
	f, err := parseModFile(file)
	if err != nil {
		return "", err
	}
	if f.Module == nil || f.Module.Mod.Path == "" {
		return "", fmt.Errorf("%w: `%s` declares no module", ErrModFile, file)
	}
	return f.Module.Mod.Path, nil
}

func parseModFile(path string) (*modfile.File, error) {
	content, err := os.ReadFile(path) // #nosec G304 -- go.mod files of the application and its plugins
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: `%s` does not exist: %w", ErrModFile, path, err)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: could not read `%s`: %w", ErrModFile, path, err)
	}
	f, err := modfile.Parse(path, content, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: error parsing `%s`: %w", ErrModFile, path, err)
	}
	return f, nil
}
