package view

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

// Template file type constants matching CakePHP's View::TYPE_*.
const (
	TypeTemplate = "template"
	TypeElement  = "element"
	TypeLayout   = "layout"
	// PluginTemplateFolder is the folder under templates/ used to override
	// plugin templates, View::PLUGIN_TEMPLATE_FOLDER.
	PluginTemplateFolder = "plugin"
)

// ErrInvalidTemplatePath is returned for directory traversal or invalid
// template names.
var ErrInvalidTemplatePath = errors.New("invalid template path")

// ErrExtendLogic is returned when View.Extend encounters self-extension,
// an extend loop, or a missing parent element.
var ErrExtendLogic = errors.New("template extend error")

// CacheOptions configures View.Cache and cached elements.
type CacheOptions struct {
	Key    string
	Config string
}

// ElementOptions configures View.ElementWithOptions.
type ElementOptions struct {
	// Cache is nil/false for no caching, true for auto-keyed caching, or
	// CacheOptions / map[string]string for custom key/config.
	Cache any
	// Callbacks fires View.beforeRender and View.afterRender for the element.
	Callbacks bool
	// Plugin controls plugin resolution: nil (default) uses pluginSplit with
	// fallback to View.Plugin(); false forces app elements instead of the
	// view's plugin.
	Plugin *bool
	// IgnoreMissing returns "" instead of MissingTemplateError when the
	// element file does not exist.
	IgnoreMissing bool
}

// namedFS pairs an fs.FS with a descriptive label (used for path reporting
// in error messages and View.Paths).
type namedFS struct {
	label      string
	fsys       fs.FS
	generation uint64
}

// AddPaths appends additional application template file systems searched after
// the primary fsys (matching CakePHP's multiple App.paths.templates).
func (s *Templates) AddPaths(fsys ...fs.FS) *Templates {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range fsys {
		if f != nil {
			s.extraFS = append(s.extraFS, f)
		}
	}
	s.generation++
	clear(s.cache)
	return s
}

// AddPluginTemplates registers a template file system for a plugin or theme
// plugin name (e.g. "TestPlugin", "TestTheme", "Vendor/Plugin").
func (s *Templates) AddPluginTemplates(name string, fsys fs.FS) *Templates {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pluginFS == nil {
		s.pluginFS = map[string]fs.FS{}
	}
	s.pluginFS[name] = fsys
	s.generation++
	clear(s.cache)
	return s
}

// RemovePluginTemplates removes a plugin template file system registered with
// AddPluginTemplates.
func (s *Templates) RemovePluginTemplates(name string) *Templates {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pluginFS, name)
	s.generation++
	clear(s.cache)
	return s
}

// SetPlugins configures the PluginCollection used to look up plugin and theme
// template paths on disk (defaults to core.AppPlugins()).
func (s *Templates) SetPlugins(plugins *core.PluginCollection) *Templates {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plugins = plugins
	s.generation++
	clear(s.cache)
	return s
}

// RegisterCell registers a cell factory on this Templates instance.
func (s *Templates) RegisterCell(name string, factory CellFactory) *Templates {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cells == nil {
		s.cells = map[string]CellFactory{}
	}
	s.cells[name] = factory
	return s
}

func (s *Templates) lookupCell(name string) (CellFactory, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f, ok := s.cells[name]
	return f, ok
}

func (s *Templates) pluginCollection() *core.PluginCollection {
	if s != nil {
		s.mu.RLock()
		p := s.plugins
		s.mu.RUnlock()
		if p != nil {
			return p
		}
	}
	return core.AppPlugins()
}

func (s *Templates) hasPlugin(name string) bool {
	if name == "" {
		return false
	}
	if s != nil {
		s.mu.RLock()
		_, ok := s.pluginFS[name]
		s.mu.RUnlock()
		if ok {
			return true
		}
	}
	return s.pluginCollection().Has(name)
}

// pluginTemplateFS returns the fs.FS and label for a plugin (or theme) name.
func (s *Templates) pluginTemplateFS(name string) (fs.FS, string, bool) {
	if name == "" {
		return nil, "", false
	}
	if s != nil {
		s.mu.RLock()
		if f, ok := s.pluginFS[name]; ok {
			s.mu.RUnlock()
			return f, "plugins/" + name + "/templates/", true
		}
		camel := utility.Camelize(name, "_")
		if camel != name {
			if f, ok := s.pluginFS[camel]; ok {
				s.mu.RUnlock()
				return f, "plugins/" + camel + "/templates/", true
			}
		}
		s.mu.RUnlock()
	}
	col := s.pluginCollection()
	for _, candidate := range []string{name, utility.Camelize(name, "_")} {
		if candidate == "" || !col.Has(candidate) {
			continue
		}
		p, err := col.Get(candidate)
		if err != nil {
			continue
		}
		tp := p.TemplatePath()
		if tp != "" {
			if info, statErr := os.Stat(tp); statErr == nil && info.IsDir() {
				return os.DirFS(tp), filepath.ToSlash(tp) + "/", true
			}
		}
	}
	return nil, "", false
}

// searchRoots builds the ordered list of template roots for theme and plugin,
// matching CakePHP's View::_paths($plugin):
//  1. Theme plugin override: <theme>/plugin/<plugin>/
//  2. Theme root: <theme>/
//  3. App plugin overrides: <appPath>/plugin/<plugin>/
//  4. Plugin root: <plugin>/
//  5. App template roots (s.fsys, s.extraFS...)
//  6. Template set files
//  7. Core templates
func (s *Templates) searchRoots(theme, plugin string) []namedFS {
	var appRoots []namedFS
	var generation uint64
	var set *compiledSet
	if s != nil {
		s.mu.RLock()
		generation, set = s.generation, s.set
		if s.fsys != nil {
			appRoots = append(appRoots, namedFS{label: "templates/", fsys: s.fsys})
		}
		for i, ef := range s.extraFS {
			appRoots = append(appRoots, namedFS{label: fmt.Sprintf("templates[%d]/", i+1), fsys: ef})
		}
		s.mu.RUnlock()
	}

	var themeRoots []namedFS
	if theme != "" {
		if tfs, tlabel, ok := s.pluginTemplateFS(theme); ok {
			if plugin != "" {
				subPath := PluginTemplateFolder + "/" + plugin
				if sub, err := fs.Sub(tfs, subPath); err == nil {
					themeRoots = append(themeRoots, namedFS{label: tlabel + subPath + "/", fsys: sub})
				}
			}
			themeRoots = append(themeRoots, namedFS{label: tlabel, fsys: tfs})
		}
	}

	var pluginRoots []namedFS
	if plugin != "" {
		subPath := PluginTemplateFolder + "/" + plugin
		for _, ar := range appRoots {
			if sub, err := fs.Sub(ar.fsys, subPath); err == nil {
				pluginRoots = append(pluginRoots, namedFS{label: ar.label + subPath + "/", fsys: sub})
			}
		}
		if pfs, plabel, ok := s.pluginTemplateFS(plugin); ok {
			pluginRoots = append(pluginRoots, namedFS{label: plabel, fsys: pfs})
		}
	}

	var roots []namedFS
	roots = append(roots, themeRoots...)
	roots = append(roots, pluginRoots...)
	roots = append(roots, appRoots...)
	if s != nil {
		if set == nil {
			set = defaultSet()
		}
		if files := set.files; files != nil {
			roots = append(roots, namedFS{label: "templateset/", fsys: files})
		}
	}
	coreMu.RLock()
	for i, cf := range coreTemplates {
		roots = append(roots, namedFS{label: fmt.Sprintf("core[%d]/", i), fsys: cf})
	}
	coreMu.RUnlock()
	for i := range roots {
		roots[i].generation = generation
	}
	return roots
}

// HasTemplateFor reports whether template name (without Ext) exists when
// searching with the given theme and plugin.
func (s *Templates) HasTemplateFor(theme, plugin, name string) bool {
	file := name + Ext
	if !fs.ValidPath(file) || slices.Contains(strings.Split(name, "/"), "..") {
		return false
	}
	for _, root := range s.searchRoots(theme, plugin) {
		if info, err := fs.Stat(root.fsys, file); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// resolveFile finds file across roots and returns its source bytes, cache key,
// resolved display path, and any error.
func (s *Templates) resolveFile(roots []namedFS, file string) ([]byte, string, string, error) {
	if !fs.ValidPath(file) {
		return nil, "", "", fmt.Errorf("%w: %q", ErrInvalidTemplatePath, file)
	}
	for _, root := range roots {
		src, err := fs.ReadFile(root.fsys, file)
		if err == nil {
			full := root.label + file
			return src, full, full, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, "", "", fmt.Errorf("reading %s: %w", file, err)
		}
	}
	return nil, "", "", fs.ErrNotExist
}

// locateFile checks whether file exists in roots and returns its resolved
// label+file path without reading its contents.
func (s *Templates) locateFile(roots []namedFS, file string) (string, bool) {
	if !fs.ValidPath(file) {
		return "", false
	}
	for _, root := range roots {
		if info, err := fs.Stat(root.fsys, file); err == nil && !info.IsDir() {
			return root.label + file, true
		}
	}
	return "", false
}

func rootLabels(roots []namedFS) []string {
	out := make([]string, len(roots))
	for i, r := range roots {
		out[i] = r.label
	}
	return out
}

// loadFromRoots loads and caches a template resolved from roots.
func (s *Templates) loadFromRoots(roots []namedFS, file string, layout bool) (*template.Template, string, error) {
	loc, found := s.locateFile(roots, file)
	if !found {
		return nil, "", &MissingTemplateError{File: file, Layout: layout, Paths: rootLabels(roots)}
	}
	if !s.debug {
		s.mu.RLock()
		t, ok := s.cache[loc]
		ok = ok && roots[0].generation == s.generation
		s.mu.RUnlock()
		if ok {
			cloned, err := t.Clone()
			return cloned, loc, err
		}
	}
	src, cacheKey, fullPath, err := s.resolveFile(roots, file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", &MissingTemplateError{File: file, Layout: layout, Paths: rootLabels(roots)}
	}
	if err != nil {
		return nil, "", err
	}
	t, err := template.New(file).Funcs(s.parseFuncs()).Parse(string(src))
	if err != nil {
		return nil, "", fmt.Errorf("parsing %w", err)
	}
	if !s.debug {
		s.mu.Lock()
		// A configuration change may have cleared the cache during I/O or parsing.
		if roots[0].generation == s.generation {
			s.cache[cacheKey] = t
		}
		s.mu.Unlock()
	}
	cloned, err := t.Clone()
	return cloned, fullPath, err
}

// PluginSplit splits a "Plugin.name" reference into (plugin, name), matching
// View::pluginSplit. If the prefix before "." is a loaded plugin it is used;
// otherwise when fallback is true and v.plugin is set, v.plugin is returned
// with name unchanged.
func (v *View) PluginSplit(name string, fallback ...bool) (string, string) {
	useFallback := true
	if len(fallback) > 0 {
		useFallback = fallback[0]
	}
	var plugin string
	if first, second, ok := strings.Cut(name, "."); ok && first != "" {
		if v.templates != nil && v.templates.hasPlugin(first) {
			plugin = first
			name = second
		} else if v.templates == nil && core.AppPlugins().Has(first) {
			plugin = first
			name = second
		}
	}
	if v.plugin != "" && plugin == "" && useFallback {
		plugin = v.plugin
	}
	return plugin, name
}

// Paths returns the ordered template search path labels for plugin ("" for
// non-plugin), matching View::_paths.
func (v *View) Paths(plugin ...string) []string {
	p := ""
	if len(plugin) > 0 {
		p = plugin[0]
	}
	return rootLabels(v.templates.searchRoots(v.theme, p))
}

// requestPrefix extracts the "prefix" routing parameter from v.request.
func (v *View) requestPrefix() string {
	if v.request == nil {
		return ""
	}
	raw, ok := v.request.Attribute("params")
	if !ok || raw == nil {
		return ""
	}
	switch p := raw.(type) {
	case interface{ Get(string) (string, bool) }:
		if val, found := p.Get("prefix"); found {
			return val
		}
	case map[string]any:
		if val, found := p["prefix"].(string); found {
			return val
		}
	case map[string]string:
		return p["prefix"]
	}
	return ""
}

// subPaths returns prefixed sub-paths cascading from most specific to basePath,
// matching View::_getSubPaths.
func (v *View) subPaths(basePath string) []string {
	paths := []string{basePath}
	prefix := v.requestPrefix()
	if prefix == "" {
		return paths
	}
	parts := strings.Split(prefix, "/")
	acc := ""
	for _, part := range parts {
		if part == "" {
			continue
		}
		acc += utility.Camelize(part, "_") + "/"
		paths = append([]string{acc + basePath}, paths...)
	}
	return paths
}

// resolveTemplateFile resolves a template name (or v.template when empty)
// into its relative file path and search roots, matching
// View::_getTemplateFileName.
func (v *View) resolveTemplateFile(name string) (file string, roots []namedFS, err error) {
	if name == "" {
		name = v.template
	}
	if name == "" {
		return "", nil, &MissingTemplateError{}
	}
	plugin, rest := v.PluginSplit(name, true)
	if slices.Contains(strings.Split(rest, "/"), "..") {
		return "", nil, fmt.Errorf("%w: cannot use %q as a template, it is not within any view template path", ErrInvalidTemplatePath, name)
	}
	tp := strings.TrimRight(v.templatePath, "/")
	sd := strings.TrimRight(v.subDir, "/")
	if sd != "" && tp != sd && strings.HasSuffix(tp, "/"+sd) {
		sd = ""
	}
	switch {
	case !strings.Contains(rest, "/") && !strings.HasPrefix(rest, "."):
		file = path.Join(tp, sd, utility.Underscore(rest))
	case strings.HasPrefix(rest, "/"):
		// Leading slash is relative to templates/ root (ignoring templatePath/subDir).
		file = strings.Trim(rest, "/")
	default:
		if plugin == "" || v.templatePath != v.name {
			file = path.Join(tp, sd, rest)
		} else {
			file = path.Join(sd, rest)
		}
	}
	file += Ext
	if !fs.ValidPath(file) {
		return "", nil, fmt.Errorf("%w: invalid template name %q", ErrInvalidTemplatePath, name)
	}
	roots = v.templates.searchRoots(v.theme, plugin)
	return file, roots, nil
}

// GetTemplateFileName resolves the template file path for name (or v.template),
// returning MissingTemplateError if not found, View::_getTemplateFileName.
func (v *View) GetTemplateFileName(name ...string) (string, error) {
	n := ""
	if len(name) > 0 {
		n = name[0]
	}
	file, roots, err := v.resolveTemplateFile(n)
	if err != nil {
		return "", err
	}
	loc, found := v.templates.locateFile(roots, file)
	if !found {
		return "", &MissingTemplateError{File: file, Paths: rootLabels(roots)}
	}
	return loc, nil
}

// resolveLayoutFile locates a layout file across prefixed layout subpaths and
// theme/plugin/app roots, matching View::_getLayoutFileName.
func (v *View) resolveLayoutFile(name string) (file string, roots []namedFS, err error) {
	if name == "" {
		if v.layout == "" {
			return "", nil, errors.New("view: $layout must be a non-empty string; to disable layout rendering use DisableAutoLayout() instead")
		}
		name = v.layout
	}
	plugin, rest := v.PluginSplit(name, true)
	if slices.Contains(strings.Split(v.layoutPath+"/"+rest, "/"), "..") {
		return "", nil, fmt.Errorf("%w: invalid layout name %q", ErrInvalidTemplatePath, name)
	}
	baseSub := TypeLayout
	if lp := strings.Trim(v.layoutPath, "/"); lp != "" {
		baseSub = path.Join(TypeLayout, lp)
	}
	roots = v.templates.searchRoots(v.theme, plugin)
	var searched []string
	for _, sub := range v.subPaths(baseSub) {
		candidate := path.Join(sub, rest+Ext)
		if !fs.ValidPath(candidate) {
			return "", nil, fmt.Errorf("%w: invalid layout name %q", ErrInvalidTemplatePath, name)
		}
		if _, found := v.templates.locateFile(roots, candidate); found {
			return candidate, roots, nil
		}
		for _, r := range roots {
			searched = append(searched, r.label+sub+"/")
		}
	}
	return "", nil, &MissingTemplateError{File: rest + Ext, Layout: true, Paths: searched}
}

// GetLayoutFileName resolves the layout file path for name (or v.layout),
// View::_getLayoutFileName.
func (v *View) GetLayoutFileName(name ...string) (string, error) {
	n := ""
	if len(name) > 0 {
		n = name[0]
	}
	file, roots, err := v.resolveLayoutFile(n)
	if err != nil {
		return "", err
	}
	loc, _ := v.templates.locateFile(roots, file)
	return loc, nil
}

// resolveElementFile locates an element file across prefixed element subpaths
// and theme/plugin/app roots, matching View::_getElementFileName.
func (v *View) resolveElementFile(name string, pluginCheck bool) (file string, roots []namedFS, searched []string, err error) {
	if name == "" {
		return "", nil, nil, &MissingTemplateError{File: TypeElement + "/" + Ext, Element: true}
	}
	plugin, rest := v.PluginSplit(name, pluginCheck)
	if slices.Contains(strings.Split(rest, "/"), "..") {
		return "", nil, nil, fmt.Errorf("%w: cannot use %q as an element, it is not within any view template path", ErrInvalidTemplatePath, name)
	}
	roots = v.templates.searchRoots(v.theme, plugin)
	for _, sub := range v.subPaths(TypeElement) {
		candidate := path.Join(sub, rest+Ext)
		if !fs.ValidPath(candidate) {
			return "", nil, nil, fmt.Errorf("%w: cannot use %q as an element, it is not within any view template path", ErrInvalidTemplatePath, name)
		}
		if _, found := v.templates.locateFile(roots, candidate); found {
			return candidate, roots, nil, nil
		}
		for _, r := range roots {
			searched = append(searched, r.label+sub+"/")
		}
	}
	return "", roots, searched, nil
}

// GetElementFileName resolves the element file path for name, returning "" if
// not found (View::_getElementFileName).
func (v *View) GetElementFileName(name string, pluginCheck ...bool) (string, error) {
	pc := true
	if len(pluginCheck) > 0 {
		pc = pluginCheck[0]
	}
	file, roots, _, err := v.resolveElementFile(name, pc)
	if err != nil || file == "" {
		return "", err
	}
	loc, _ := v.templates.locateFile(roots, file)
	return loc, nil
}

// ElementExists reports whether the element name exists along the view's
// search cascade, View::elementExists.
func (v *View) ElementExists(name string) bool {
	if v.templates == nil {
		return false
	}
	file, _, _, err := v.resolveElementFile(name, true)
	return err == nil && file != ""
}

// Cache caches the output of block under opts.Key in cache config opts.Config
// (defaults to v.elementCache), CakePHP's View::cache.
func (v *View) Cache(ctx context.Context, block func() (string, error), opts CacheOptions) (string, error) {
	if opts.Key == "" {
		return "", errors.New("cannot cache content with an empty key")
	}
	cfg := opts.Config
	if cfg == "" {
		cfg = v.elementCache
		if cfg == "" {
			cfg = "default"
		}
	}
	if cached, found, err := cache.Read(ctx, opts.Key, cfg); err == nil && found {
		if s, ok := cached.(string); ok && s != "" {
			return s, nil
		}
	}
	baseDepth := v.blocks.ActiveCount()
	result, err := block()
	if err != nil {
		v.blocks.DiscardTo(baseDepth)
		return "", err
	}
	if err := cache.Write(ctx, opts.Key, result, cfg); err != nil {
		return "", err
	}
	return result, nil
}

func (v *View) elementCacheConfig(name string, data map[string]any, rawCache any) CacheOptions {
	cfgName := v.elementCache
	if cfgName == "" {
		cfgName = "default"
	}
	var opts CacheOptions
	switch c := rawCache.(type) {
	case CacheOptions:
		opts = c
	case map[string]string:
		opts = CacheOptions{Key: c["key"], Config: c["config"]}
	case map[string]any:
		if k, ok := c["key"].(string); ok {
			opts.Key = k
		}
		if cn, ok := c["config"].(string); ok {
			opts.Config = cn
		}
	}
	if opts.Key != "" && opts.Config != "" {
		opts.Key = "element_" + opts.Key
		return opts
	}
	if opts.Config == "" {
		opts.Config = cfgName
	}
	if opts.Key == "" {
		plugin, rest := v.PluginSplit(name, true)
		var parts []string
		if plugin != "" {
			parts = append(parts, strings.ReplaceAll(utility.Underscore(plugin), "/", "_"))
		} else {
			parts = append(parts, "")
		}
		elemKey := strings.NewReplacer("\\", "_", "/", "_").Replace(rest)
		parts = append(parts, elemKey)
		parts = append(parts, slices.Sorted(maps.Keys(data))...)
		opts.Key = strings.Join(parts, "_")
	}
	opts.Key = "element_" + opts.Key
	return opts
}

// ElementWithOptions renders an element with full CakePHP options (cache,
// callbacks, plugin: false, ignoreMissing), View::element.
func (v *View) ElementWithOptions(ctx context.Context, name string, data map[string]any, opts ElementOptions) (template.HTML, error) {
	if v.templates == nil {
		return "", ErrNoTemplates
	}
	pluginCheck := opts.Plugin == nil || *opts.Plugin
	file, roots, searched, err := v.resolveElementFile(name, pluginCheck)
	if err != nil {
		return "", err
	}
	if file == "" {
		if opts.IgnoreMissing {
			return "", nil
		}
		return "", &MissingTemplateError{File: TypeElement + "/" + name + Ext, Element: true, Paths: searched}
	}

	renderElem := func() (string, error) {
		if v.elementDepth >= MaxElementDepth {
			return "", fmt.Errorf("rendering element %q: %w (limit %d)", name, ErrElementDepth, MaxElementDepth)
		}
		v.elementDepth++
		defer func() { v.elementDepth-- }()

		prevCurrent := v.currentFile
		prevType := v.currentType
		v.currentType = TypeElement
		defer func() {
			v.currentType = prevType
			v.currentFile = prevCurrent
		}()

		loc, _ := v.templates.locateFile(roots, file)
		if opts.Callbacks {
			if _, err := v.DispatchEvent(ctx, "View.beforeRender", map[string]any{"file": loc}, v); err != nil {
				return "", err
			}
		}
		vars := maps.Clone(v.vars)
		if vars == nil {
			vars = map[string]any{}
		}
		maps.Copy(vars, data)
		out, err := v.renderResolved(ctx, roots, file, false, vars)
		if err != nil {
			return "", err
		}
		if opts.Callbacks {
			if _, err := v.DispatchEvent(ctx, "View.afterRender", map[string]any{"file": loc, "content": out}, v); err != nil {
				return "", err
			}
		}
		return out, nil
	}

	if opts.Cache != nil && opts.Cache != false {
		cacheOpts := v.elementCacheConfig(name, data, opts.Cache)
		out, err := v.Cache(ctx, renderElem, cacheOpts)
		return template.HTML(out), err //nolint:gosec // element output escaped by html/template
	}

	out, err := renderElem()
	return template.HTML(out), err //nolint:gosec // element output escaped by html/template
}

// Extend marks the currently rendering template, element, or layout as
// extending parent name, View::extend. When the current file finishes
// rendering, its output is placed in the "content" block and parent is
// rendered.
func (v *View) Extend(name string) error {
	typ := v.currentType
	if strings.HasPrefix(name, "/") {
		typ = TypeTemplate
	}
	var parentFile string
	var parentRoots []namedFS
	var err error
	switch typ {
	case TypeElement:
		var searched []string
		parentFile, parentRoots, searched, err = v.resolveElementFile(name, true)
		if err != nil {
			return err
		}
		if parentFile == "" {
			defaultPath := TypeElement + "/" + name + Ext
			if len(searched) > 0 {
				defaultPath = searched[0] + name + Ext
			}
			return fmt.Errorf("%w: you cannot extend an element which does not exist (%s)", ErrExtendLogic, defaultPath)
		}
	case TypeLayout:
		parentFile, parentRoots, err = v.resolveLayoutFile(name)
		if err != nil {
			return err
		}
	default:
		parentFile, parentRoots, err = v.resolveTemplateFile(name)
		if err != nil {
			return err
		}
		if _, found := v.templates.locateFile(parentRoots, parentFile); !found {
			return &MissingTemplateError{File: parentFile, Paths: rootLabels(parentRoots)}
		}
	}
	parentLoc, _ := v.templates.locateFile(parentRoots, parentFile)
	if parentLoc == v.currentFile {
		return fmt.Errorf("%w: you cannot have templates extend themselves", ErrExtendLogic)
	}
	if slices.Contains(v.extendStack, parentLoc) {
		return fmt.Errorf("%w: you cannot have templates extend in a loop", ErrExtendLogic)
	}
	if v.parents != nil {
		// Detect direct or indirect cycles.
		for cursor := parentLoc; cursor != ""; {
			if cursor == v.currentFile {
				return fmt.Errorf("%w: you cannot have templates extend in a loop", ErrExtendLogic)
			}
			next, ok := v.parents[cursor]
			if !ok {
				break
			}
			cursor = next.loc
		}
	} else {
		v.parents = map[string]parentTemplate{}
	}
	v.parents[v.currentFile] = parentTemplate{file: parentFile, roots: parentRoots, loc: parentLoc}
	return nil
}

type parentTemplate struct {
	file  string
	roots []namedFS
	loc   string
}

// Keep unused cakehttp import referenced if needed.
var _ *cakehttp.ServerRequest
