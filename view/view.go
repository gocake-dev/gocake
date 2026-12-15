package view

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/utility"
)

// Ext is the file extension of templates and layouts. Templates are Go
// html/template files, so output is HTML-escaped by context.
const Ext = ".html"

// ErrMissingTemplate is wrapped by the error for a template or layout file
// that does not exist.
var ErrMissingTemplate = errors.New("missing template")

// ErrNoTemplates is returned by a render that needs a template file when
// the view was built without templates (Builder.Build with a nil set).
var ErrNoTemplates = errors.New("view: no templates configured")

// MissingTemplateError is a template (or a layout or an element, when
// Layout or Element is true) that could not be found, CakePHP's
// MissingTemplateException, MissingLayoutException and
// MissingElementException. It is a programming error, so it answers 500.
type MissingTemplateError struct {
	File    string
	Layout  bool
	Element bool
	Paths   []string
}

func (e *MissingTemplateError) Error() string {
	kind := "template"
	switch {
	case e.Layout:
		kind = "layout"
	case e.Element:
		kind = "element"
	}
	return fmt.Sprintf("%s file `%s` could not be found", kind, e.File)
}

// Unwrap makes the error match ErrMissingTemplate.
func (e *MissingTemplateError) Unwrap() error { return ErrMissingTemplate }

// Templates loads and caches the templates of an application from a file
// system rooted at its templates/ directory. Each file is parsed once and
// kept; in debug mode it is parsed again on every render so that edits
// show at once. A Templates is safe for concurrent use.
type Templates struct {
	fsys       fs.FS
	extraFS    []fs.FS
	pluginFS   map[string]fs.FS
	plugins    *core.PluginCollection
	cells      map[string]CellFactory
	slots      map[string][]slotEntry
	slotSeq    uint64
	debug      bool
	mu         sync.RWMutex
	cache      map[string]*template.Template
	generation uint64
	helpers    map[string]HelperFactory
	funcs      template.FuncMap
	// set is the chosen template set, compiled (UseTemplateSet); nil is
	// the default set.
	set *compiledSet
}

// HelperFactory makes a helper for one view. The helper is made the first
// time a render calls its template function, and kept for the rest of
// the view's render.
type HelperFactory func(v *View) any

// NewTemplates returns the templates of fsys, re-read on each render when
// debug is true.
func NewTemplates(fsys fs.FS, debug bool) *Templates {
	return &Templates{
		fsys:     fsys,
		pluginFS: map[string]fs.FS{},
		cells:    map[string]CellFactory{},
		debug:    debug,
		cache:    map[string]*template.Template{},
		helpers:  map[string]HelperFactory{},
		funcs:    template.FuncMap{},
	}
}

// Funcs registers pure template functions available to every template
// rendered by s alongside AddHelper (for lightweight formatting or value
// helpers that do not need per-view state). Call before the first render.
// A name that is not a valid template identifier, shadows a built-in
// template or view function, or collides with an added helper panics.
func (s *Templates) Funcs(funcs template.FuncMap) *Templates {
	for name, fn := range funcs {
		if !helperName.MatchString(name) {
			panic(fmt.Sprintf("view: template func name %q is not a template identifier", name))
		}
		if _, ok := placeholderFuncs[name]; ok {
			panic(fmt.Sprintf("view: template func name %q is a built-in function", name))
		}
		if _, ok := builtinTemplateFuncs[name]; ok {
			panic(fmt.Sprintf("view: template func name %q is a built-in function", name))
		}
		if fn == nil {
			panic(fmt.Sprintf("view: template func %q is nil", name))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.funcs == nil {
		s.funcs = template.FuncMap{}
	}
	for name := range funcs {
		if _, ok := s.helpers[name]; ok {
			panic(fmt.Sprintf("view: template func %q collides with helper", name))
		}
	}
	maps.Copy(s.funcs, funcs)
	s.generation++
	clear(s.cache)
	return s
}

// AddHelper makes a helper the framework does not build in (a plugin's,
// or the application's own) available to every template as the function
// name, View::addHelper as an AppView calls it in initialize:
//
//	templates.AddHelper("identity", func(v *view.View) any {
//		return authentication.NewIdentityHelper(v, authentication.IdentityHelperConfig{})
//	})
//
// lets a layout write {{if (identity).IsLoggedIn}}. Add helpers before the
// first render. A name already taken, by a built-in function or another
// helper, or one that is not a template identifier, is a programming
// error and panics.
func (s *Templates) AddHelper(name string, factory HelperFactory) *Templates {
	if !helperName.MatchString(name) {
		panic(fmt.Sprintf("view: helper name %q is not a template identifier", name))
	}
	if _, ok := placeholderFuncs[name]; ok {
		panic(fmt.Sprintf("view: helper name %q is a built-in function", name))
	}
	if _, ok := builtinTemplateFuncs[name]; ok {
		panic(fmt.Sprintf("view: helper name %q is a built-in function", name))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.helpers[name]; ok {
		panic(fmt.Sprintf("view: helper %q added twice", name))
	}
	if _, ok := s.funcs[name]; ok {
		panic(fmt.Sprintf("view: helper %q collides with template func", name))
	}
	s.helpers[name] = factory
	s.generation++
	clear(s.cache)
	return s
}

// helperName is a name a template can call.
var helperName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// builtinTemplateFuncs are text/template's predefined functions, which a
// helper may not shadow.
var builtinTemplateFuncs = map[string]struct{}{
	"and": {}, "call": {}, "html": {}, "index": {}, "slice": {}, "js": {}, "len": {}, "not": {},
	"or": {}, "print": {}, "printf": {}, "println": {}, "urlquery": {}, "eq": {}, "ge": {},
	"gt": {}, "le": {}, "lt": {}, "ne": {}, "break": {}, "continue": {},
}

// parseFuncs are the functions a template is parsed with: the built-in
// placeholders, one per added helper, and any custom Funcs.
func (s *Templates) parseFuncs() template.FuncMap {
	s.mu.RLock()
	defer s.mu.RUnlock()
	funcs := maps.Clone(placeholderFuncs)
	for name := range s.helpers {
		funcs[name] = func() any { return nil }
	}
	maps.Copy(funcs, s.funcs)
	return funcs
}

// customFuncs returns a copy of the registered template functions.
func (s *Templates) customFuncs() template.FuncMap {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.funcs)
}

// helperFactories returns the added helpers.
func (s *Templates) helperFactories() map[string]HelperFactory {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.helpers)
}

// placeholderFuncs declare the functions a template may call; each render
// binds them to its View.
var placeholderFuncs = template.FuncMap{
	"fetch":       func(string, ...string) template.HTML { return "" },
	"assign":      func(string, any) string { return "" },
	"append":      func(string, ...any) (string, error) { return "", nil },
	"prepend":     func(string, any) (string, error) { return "", nil },
	"reset":       func(string) string { return "" },
	"startBlock":  func(string) (string, error) { return "", nil },
	"endBlock":    func() string { return "" },
	"extend":      func(string) (string, error) { return "", nil },
	"cell":        func(string, ...any) (template.HTML, error) { return "", nil },
	"slot":        func(string, ...any) (template.HTML, error) { return "", nil },
	"hasSlot":     func(string) bool { return false },
	"form":        func() *FormHelper { return nil },
	"flash":       func() *FlashHelper { return nil },
	"paginator":   func() *PaginatorHelper { return nil },
	"url":         func() *UrlHelper { return nil },
	"htmlHelper":  func() *HtmlHelper { return nil },
	"breadcrumbs": func() *BreadcrumbsHelper { return nil },
	"number":      func() *NumberHelper { return nil },
	"text":        func() *TextHelper { return nil },
	"time":        func() *TimeHelper { return nil },
	"element":     func(string, ...any) (template.HTML, error) { return "", nil },
	"request":     func() *cakehttp.ServerRequest { return nil },
	"asset":       func(string) (string, error) { return "", nil },
}

var (
	coreMu        sync.RWMutex
	coreTemplates []fs.FS
)

// AddCoreTemplates adds templates that every Templates falls back to
// for a file its own file system does not have, as CakePHP looks in its
// core View directory after the application's templates. A framework
// package that ships templates (the scaffold's Scaffolds/ files) adds
// them, embedded, in an init function; file systems added earlier are
// searched first. An application's file of the same name always wins.
func AddCoreTemplates(fsys fs.FS) {
	if fsys == nil {
		panic("view: AddCoreTemplates with a nil file system")
	}
	coreMu.Lock()
	defer coreMu.Unlock()
	coreTemplates = append(coreTemplates, fsys)
}

// HasTemplate reports whether the template file name (a path such as
// "Categories/scaffold.view", without the extension) exists in the
// application's templates, the template set's files or the core
// templates, as ScaffoldView's _getViewFileName probes its candidates. A name that is not a valid
// path inside the templates does not exist.
func (s *Templates) HasTemplate(name string) bool {
	return s.HasTemplateFor("", "", name)
}

// View renders a template, and then its layout around it, CakePHP's View.
// Make one with Builder.Build; a View renders once.
type View struct {
	// InstanceConfig holds the builder's options, CakePHP's View config:
	// view classes read their settings from it (GetConfig).
	*core.InstanceConfig
	event.Dispatcher

	class               Class
	className           string
	contentType         string
	subDir              string
	templates           *Templates
	vars                map[string]any
	template            string
	templatePath        string
	layout              string
	layoutPath          string
	plugin              string
	theme               string
	name                string
	autoLayout          bool
	blocks              *ViewBlock
	request             *cakehttp.ServerRequest
	response            *cakehttp.Response
	elementCache        string
	configMergeStrategy string
	form                *FormHelper
	flash               *FlashHelper
	paginator           *PaginatorHelper
	urlHelper           *UrlHelper
	htmlHelper          *HtmlHelper
	breadcrumbsHelper   *BreadcrumbsHelper
	numberHelper        *NumberHelper
	textHelper          *TextHelper
	timeHelper          *TimeHelper
	// helpers holds the added helpers made so far (Templates.AddHelper).
	helpers           map[string]any
	helperRegistry    *HelperRegistry
	configuredHelpers map[string]map[string]any
	// ctx is the context of the render in progress, for the elements that
	// helpers render from inside it.
	ctx context.Context //nolint:containedctx // set for the duration of Render only
	// elementDepth counts the elements being rendered inside each other.
	elementDepth int
	// Template extension state (View::extend).
	currentFile string
	currentType string
	parents     map[string]parentTemplate
	extendStack []string
	stack       []string
}

// MaxElementDepth is how deep elements may render inside each other. Each
// element is a separate template execution, so html/template's own nesting
// limit does not see the chain, and a Go stack overflow is fatal: an element
// that renders itself (a comment tree with a cycle, a typo) fails with
// ErrElementDepth at this depth instead.
const MaxElementDepth = 100

// ErrElementDepth is the error of an element rendered more than
// MaxElementDepth elements deep.
var ErrElementDepth = errors.New("elements nested too deeply")

// Request returns the request the view renders for, nil when there is
// none.
func (v *View) Request() *cakehttp.ServerRequest { return v.request }

// SetRequest sets the request and updates the view's plugin from the request's
// "plugin" route parameter when present, View::setRequest.
func (v *View) SetRequest(req *cakehttp.ServerRequest) *View {
	v.request = req
	if req != nil {
		if raw, ok := req.Attribute("params"); ok {
			switch p := raw.(type) {
			case interface{ Get(string) (string, bool) }:
				if pl, found := p.Get("plugin"); found {
					v.plugin = pl
				}
			case map[string]any:
				if pl, found := p["plugin"].(string); found {
					v.plugin = pl
				}
			}
		}
	}
	return v
}

// Response returns the view's response object, View::getResponse.
func (v *View) Response() *cakehttp.Response {
	if v.response == nil {
		v.response = cakehttp.NewResponse()
	}
	return v.response
}

// SetResponse sets the view's response object, View::setResponse.
func (v *View) SetResponse(resp *cakehttp.Response) *View {
	v.response = resp
	return v
}

// Template returns the template name, View::getTemplate.
func (v *View) Template() string { return v.template }

// SetTemplate sets the template name, View::setTemplate.
func (v *View) SetTemplate(name string) *View {
	v.template = name
	return v
}

// TemplatePath returns the template directory, View::getTemplatePath.
func (v *View) TemplatePath() string { return v.templatePath }

// SetTemplatePath sets the template directory, View::setTemplatePath.
func (v *View) SetTemplatePath(p string) *View {
	v.templatePath = p
	return v
}

// Layout returns the layout name, View::getLayout.
func (v *View) Layout() string { return v.layout }

// SetLayout sets the layout name, View::setLayout.
func (v *View) SetLayout(name string) *View {
	v.layout = name
	return v
}

// LayoutPath returns the layout subdirectory, View::getLayoutPath.
func (v *View) LayoutPath() string { return v.layoutPath }

// SetLayoutPath sets the layout subdirectory, View::setLayoutPath.
func (v *View) SetLayoutPath(p string) *View {
	v.layoutPath = p
	return v
}

// Theme returns the view's theme, View::getTheme.
func (v *View) Theme() string { return v.theme }

// SetTheme sets the view's theme, View::setTheme.
func (v *View) SetTheme(theme string) *View {
	v.theme = theme
	return v
}

// Plugin returns the view's plugin, View::getPlugin.
func (v *View) Plugin() string { return v.plugin }

// SetPlugin sets the view's plugin, View::setPlugin.
func (v *View) SetPlugin(plugin string) *View {
	v.plugin = plugin
	return v
}

// SubDir returns the view's sub-directory, View::getSubDir.
func (v *View) SubDir() string { return v.subDir }

// SetSubDir sets the view's sub-directory, View::setSubDir.
func (v *View) SetSubDir(subDir string) *View {
	v.subDir = subDir
	return v
}

// Name returns the view's controller name, View::getName.
func (v *View) Name() string { return v.name }

// IsAutoLayoutEnabled reports whether auto-layout is on, View::isAutoLayoutEnabled.
func (v *View) IsAutoLayoutEnabled() bool { return v.autoLayout }

// EnableAutoLayout enables or disables automatic layout wrapping, View::enableAutoLayout.
func (v *View) EnableAutoLayout(enable bool) *View {
	v.autoLayout = enable
	return v
}

// DisableAutoLayout turns off automatic layout wrapping, View::disableAutoLayout.
func (v *View) DisableAutoLayout() *View {
	v.autoLayout = false
	return v
}

// SetElementCache sets the cache configuration used by cached elements,
// View::setElementCache.
func (v *View) SetElementCache(cfg string) *View {
	v.elementCache = cfg
	return v
}

// ElementCache returns the cache configuration used by cached elements.
func (v *View) ElementCache() string { return v.elementCache }

// CurrentType returns the type of template currently being rendered
// (TypeTemplate, TypeElement, or TypeLayout), View::getCurrentType.
func (v *View) CurrentType() string { return v.currentType }

// ViewBlock returns the view's underlying ViewBlock instance.
func (v *View) ViewBlock() *ViewBlock {
	if v.blocks == nil {
		v.blocks = NewViewBlock()
	}
	return v.blocks
}

// Blocks returns the names of all defined blocks, View::blocks.
func (v *View) Blocks() []string { return v.ViewBlock().Keys() }

// Start begins capturing output into block name, View::start.
func (v *View) Start(name string) error { return v.ViewBlock().Start(name, BlockOverride) }

// End closes the currently capturing block, View::end.
func (v *View) End() *View {
	v.ViewBlock().End()
	return v
}

// Append appends value to block name, or starts capturing in append mode when
// value is nil, View::append.
func (v *View) Append(name string, value ...any) error {
	if len(value) == 0 {
		return v.ViewBlock().Concat(name, nil, BlockAppend)
	}
	return v.ViewBlock().Concat(name, value[0], BlockAppend)
}

// Prepend prepends value to block name, View::prepend.
func (v *View) Prepend(name string, value any) error {
	return v.ViewBlock().Concat(name, value, BlockPrepend)
}

// Assign overwrites block name with value, View::assign.
func (v *View) Assign(name string, value any) error {
	return v.ViewBlock().Set(name, value)
}

// Reset clears block name to "", View::reset.
func (v *View) Reset(name string) *View {
	v.ViewBlock().SetRaw(name, "")
	return v
}

// Fetch returns block name's content or defaultVal if absent, View::fetch.
func (v *View) Fetch(name string, defaultVal ...string) string {
	return v.ViewBlock().Get(name, defaultVal...)
}

// Exists reports whether block name is defined, View::exists.
func (v *View) Exists(name string) bool { return v.ViewBlock().Exists(name) }

// renderContext is the context of the render in progress, or
// context.Background outside one.
func (v *View) renderContext() context.Context {
	if v.ctx == nil {
		return context.Background()
	}
	return v.ctx
}

// Form returns the view's FormHelper.
func (v *View) Form() *FormHelper { return v.form }

// Flash returns the view's FlashHelper.
func (v *View) Flash() *FlashHelper { return v.flash }

// Paginator returns the view's PaginatorHelper, made on first use.
func (v *View) Paginator() *PaginatorHelper {
	if v.paginator == nil {
		v.paginator = newPaginatorHelper(v)
	}
	return v.paginator
}

// Url returns the view's UrlHelper, made on first use.
func (v *View) Url() *UrlHelper {
	if v.urlHelper == nil {
		v.urlHelper = NewUrlHelper(v)
	}
	return v.urlHelper
}

// Html returns the view's HtmlHelper, made on first use.
func (v *View) Html() *HtmlHelper {
	if v.htmlHelper == nil {
		v.htmlHelper = NewHtmlHelper(v)
	}
	return v.htmlHelper
}

// Breadcrumbs returns the view's BreadcrumbsHelper, made on first use.
func (v *View) Breadcrumbs() *BreadcrumbsHelper {
	if v.breadcrumbsHelper == nil {
		v.breadcrumbsHelper = NewBreadcrumbsHelper(v)
	}
	return v.breadcrumbsHelper
}

// Number returns the view's NumberHelper, made on first use.
func (v *View) Number() *NumberHelper {
	if v.numberHelper == nil {
		v.numberHelper = NewNumberHelper(v)
	}
	return v.numberHelper
}

// Text returns the view's TextHelper, made on first use.
func (v *View) Text() *TextHelper {
	if v.textHelper == nil {
		v.textHelper = NewTextHelper(v)
	}
	return v.textHelper
}

// Time returns the view's TimeHelper, made on first use.
func (v *View) Time() *TimeHelper {
	if v.timeHelper == nil {
		v.timeHelper = NewTimeHelper(v)
	}
	return v.timeHelper
}

// Helpers returns the view's HelperRegistry, View::helpers.
func (v *View) Helpers() *HelperRegistry {
	if v.helperRegistry == nil {
		v.helperRegistry = NewHelperRegistry(v)
	}
	return v.helperRegistry
}

// AddHelper adds a helper configuration to the view (before LoadHelpers),
// View::addHelper.
func (v *View) AddHelper(helper string, config ...map[string]any) *View {
	if v.configuredHelpers == nil {
		v.configuredHelpers = map[string]map[string]any{}
	}
	cfg := map[string]any{}
	if len(config) > 0 && config[0] != nil {
		maps.Copy(cfg, config[0])
	}
	plugin, name := splitPluginName(helper)
	if plugin != "" {
		cfg["className"] = helper
	}
	v.configuredHelpers[name] = cfg
	return v
}

// LoadHelper loads a helper via the HelperRegistry, View::loadHelper.
func (v *View) LoadHelper(name string, config ...map[string]any) (any, error) {
	return v.Helpers().Load(name, config...)
}

// LoadHelpers loads all helpers configured via Builder or AddHelper,
// View::loadHelpers.
func (v *View) LoadHelpers() error {
	for _, name := range slices.Sorted(maps.Keys(v.configuredHelpers)) {
		if _, err := v.LoadHelper(name, v.configuredHelpers[name]); err != nil {
			return err
		}
	}
	return nil
}

// Helper returns the view's helper added as name (Templates.AddHelper or
// HelperRegistry), making it on first use, or nil when no helper has that name.
func (v *View) Helper(name string) any {
	if h, ok := v.helpers[name]; ok {
		return h
	}
	if v.helperRegistry != nil {
		if h := v.helperRegistry.Get(name); h != nil {
			return h
		}
	}
	if v.templates != nil {
		if factory, ok := v.templates.helperFactories()[name]; ok {
			if v.helpers == nil {
				v.helpers = map[string]any{}
			}
			h := factory(v)
			v.helpers[name] = h
			return h
		}
	}
	if h, err := v.Helpers().LazyGet(name); err == nil {
		return h
	}
	return nil
}

// Cell creates a cell instance attached to this view (inheriting theme,
// helpers, view class, request, response, and event manager), CellTrait::cell.
func (v *View) Cell(spec string, data any, opts CellOptions) (CellInterface, error) {
	return CreateCell(v.templates, v.request, v.response, v.EventManager(), nil, v, spec, data, opts)
}

func (v *View) funcs(ctx context.Context) template.FuncMap {
	funcs := v.builtinFuncs(ctx)
	if v.templates != nil {
		for name := range v.templates.helperFactories() {
			n := name
			funcs[n] = func() any { return v.Helper(n) }
		}
		maps.Copy(funcs, v.templates.customFuncs())
	}
	return funcs
}

func (v *View) builtinFuncs(ctx context.Context) template.FuncMap {
	return template.FuncMap{
		"fetch": func(name string, fallback ...string) template.HTML {
			if v.blocks != nil && v.blocks.Exists(name) {
				if c := v.blocks.Get(name); c != "" {
					return template.HTML(c) //nolint:gosec // blocks hold rendered, escaped HTML
				}
			}
			return template.HTML(html.EscapeString(strings.Join(fallback, ""))) //nolint:gosec // escaped just now
		},
		// assign stores a block; plain text is escaped, template.HTML is
		// kept as it is.
		"assign": func(name string, content any) string {
			v.ViewBlock().SetEscaped(name, content)
			return ""
		},
		"append": func(name string, args ...any) (string, error) {
			if len(args) == 0 {
				return "", v.ViewBlock().Start(name, BlockAppend)
			}
			return "", v.ViewBlock().Concat(name, args[0], BlockAppend)
		},
		"prepend": func(name string, content any) (string, error) {
			return "", v.ViewBlock().Concat(name, content, BlockPrepend)
		},
		"reset": func(name string) string {
			v.Reset(name)
			return ""
		},
		"startBlock": func(name string) (string, error) {
			return "", v.ViewBlock().Start(name, BlockOverride)
		},
		"endBlock": func() string {
			v.ViewBlock().End()
			return ""
		},
		"extend": func(name string) (string, error) {
			return "", v.Extend(name)
		},
		"cell": func(spec string, args ...any) (template.HTML, error) {
			return renderCellHTML(ctx, v, spec, args...)
		},
		"slot": func(name string, args ...any) (template.HTML, error) {
			return v.Slot(ctx, name, args...)
		},
		"hasSlot": func(name string) bool {
			return v.HasSlot(name)
		},
		// form returns the view's FormHelper.
		"form": func() *FormHelper { return v.form },
		// flash returns the view's FlashHelper.
		"flash": func() *FlashHelper { return v.flash },
		// paginator returns the view's PaginatorHelper.
		"paginator":   v.Paginator,
		"url":         v.Url,
		"htmlHelper":  v.Html,
		"breadcrumbs": v.Breadcrumbs,
		"number":      v.Number,
		"text":        v.Text,
		"time":        v.Time,
		// request returns the request the view renders, View::getRequest
		// ($this->request in a PHP template): {{(request).Path}}.
		"request": v.Request,
		// asset returns the versioned URL path of a built-in framework asset
		// ("bootstrap", "bootstrap.css", "bootstrap.js", "confirm", "confirm.js"),
		// prefixed with the request's mount base path when present.
		"asset": func(name string) (string, error) {
			u, err := AssetURL(name)
			if err != nil {
				return "", err
			}
			if v.request != nil {
				if raw, ok := v.request.Attribute("base"); ok {
					if base, ok := raw.(string); ok && base != "" {
						return strings.TrimRight(base, "/") + u, nil
					}
				}
			}
			return u, nil
		},
		// element renders an element with the view variables and the
		// name/value pairs given.
		"element": func(name string, pairs ...any) (template.HTML, error) {
			if len(pairs)%2 != 0 {
				return "", fmt.Errorf("element %q: odd number of name/value arguments", name)
			}
			data := make(map[string]any, len(pairs)/2)
			for i := 0; i < len(pairs); i += 2 {
				key, ok := pairs[i].(string)
				if !ok {
					return "", fmt.Errorf("element %q: argument %d is not a name", name, i+1)
				}
				data[key] = pairs[i+1]
			}
			return v.Element(ctx, name, data)
		},
	}
}

// Render renders the view by its class (HTMLView unless the builder set
// another), View::render.
func (v *View) Render(ctx context.Context) (string, error) {
	return v.class.Render(ctx, v)
}

// RenderWith renders a specific template and layout override (pass layout as
// string to override, false to disable layout, or nil to keep current),
// restoring the view's layout and autoLayout afterwards, View::render($t, $l).
func (v *View) RenderWith(ctx context.Context, tmpl string, layout any) (string, error) {
	prevTemplate := v.template
	prevLayout := v.layout
	prevAutoLayout := v.autoLayout
	if tmpl != "" {
		v.template = tmpl
	}
	switch l := layout.(type) {
	case bool:
		if !l {
			v.autoLayout = false
		}
	case string:
		v.layout = l
	}
	defer func() {
		v.template = prevTemplate
		v.layout = prevLayout
		v.autoLayout = prevAutoLayout
	}()
	return v.class.Render(ctx, v)
}

// Class returns the view's class.
func (v *View) Class() Class { return v.class }

// ContentType returns the MIME type of what the view renders: its class's
// type, or another one the render chose (JSONP is
// application/javascript). "" means the view does not decide, and the
// response keeps its type. Read it after Render.
func (v *View) ContentType() string { return v.contentType }

// SetContentType sets the MIME type of the output, for a view class that
// decides it while rendering.
func (v *View) SetContentType(contentType string) { v.contentType = contentType }

// Var returns the view variable name and whether it is set.
func (v *View) Var(name string) (any, bool) {
	value, ok := v.vars[name]
	return value, ok
}

// Get returns the view variable name, or optional defaultVal when unset,
// View::get.
func (v *View) Get(name string, defaultVal ...any) any {
	if val, ok := v.vars[name]; ok {
		return val
	}
	if len(defaultVal) > 0 {
		return defaultVal[0]
	}
	return nil
}

// Set sets a view variable, View::set (chainable).
func (v *View) Set(name string, value any) *View {
	if v.vars == nil {
		v.vars = map[string]any{}
	}
	v.vars[name] = value
	return v
}

// SetMap merges data into the view variables, View::set($array).
func (v *View) SetMap(data map[string]any) *View {
	if v.vars == nil {
		v.vars = map[string]any{}
	}
	maps.Copy(v.vars, data)
	return v
}

// SetCombined pairs keys with vals and merges into view variables.
func (v *View) SetCombined(keys []string, vals []any) (*View, error) {
	if len(keys) != len(vals) {
		return v, fmt.Errorf("invalid data provided for combine: keys (%d) and values (%d) require same count", len(keys), len(vals))
	}
	if v.vars == nil {
		v.vars = map[string]any{}
	}
	for i, k := range keys {
		v.vars[k] = vals[i]
	}
	return v, nil
}

// VarNames returns the names of the view variables, sorted.
func (v *View) VarNames() []string { return slices.Sorted(maps.Keys(v.vars)) }

// RenderTemplate renders the template into the "content" block and, with
// the automatic layout on, the layout around it, what View::render does for
// the HTML view. The layout's "title" block defaults to the humanized
// template path.
func (v *View) RenderTemplate(ctx context.Context) (string, error) {
	if v.templates == nil {
		return "", ErrNoTemplates
	}
	v.ctx = ctx
	defer func() { v.ctx = nil }()

	file, roots, err := v.resolveTemplateFile(v.template)
	if err != nil {
		return "", err
	}
	loc, found := v.templates.locateFile(roots, file)
	if !found {
		return "", &MissingTemplateError{File: file, Paths: rootLabels(roots)}
	}

	v.currentType = TypeTemplate
	if _, err := v.DispatchEvent(ctx, "View.beforeRender", map[string]any{"file": loc}, v); err != nil {
		return "", err
	}

	out, err := v.renderResolved(ctx, roots, file, false, v.vars)
	if err != nil {
		return "", err
	}
	v.ViewBlock().SetRaw("content", out)

	if _, err := v.DispatchEvent(ctx, "View.afterRender", map[string]any{"file": loc}, v); err != nil {
		return "", err
	}

	if !v.autoLayout {
		return v.ViewBlock().Get("content"), nil
	}
	return v.RenderLayout(ctx, "", v.layout)
}

// RenderLayout wraps content (or the existing "content" block when content is
// "") in layout (or v.layout when empty), View::renderLayout.
func (v *View) RenderLayout(ctx context.Context, content, layout string) (string, error) { //nolint:contextcheck // template execution calls helper methods whose signatures do not take context.Context
	if v.templates == nil {
		return "", ErrNoTemplates
	}
	prevCtx := v.ctx
	v.ctx = ctx
	defer func() { v.ctx = prevCtx }()

	layoutFile, roots, err := v.resolveLayoutFile(layout)
	if err != nil {
		return "", err
	}
	loc, _ := v.templates.locateFile(roots, layoutFile)
	if content != "" {
		v.ViewBlock().SetRaw("content", content)
	}
	if _, err := v.DispatchEvent(ctx, "View.beforeLayout", map[string]any{"file": loc}, v); err != nil {
		return "", err
	}
	if v.ViewBlock().Get("title") == "" {
		v.ViewBlock().SetRaw("title", html.EscapeString(utility.Humanize(strings.ReplaceAll(v.templatePath, "/", "_"), "_")))
	}
	v.currentType = TypeLayout
	rendered, err := v.renderResolved(ctx, roots, layoutFile, true, v.vars)
	if err != nil {
		return "", err
	}
	v.ViewBlock().SetRaw("content", rendered)
	if _, err := v.DispatchEvent(ctx, "View.afterLayout", map[string]any{"file": loc}, v); err != nil {
		return "", err
	}
	return v.ViewBlock().Get("content"), nil
}

// Element renders the element name, the file element/<name>.html below
// templates/ (including theme, plugin, and prefix resolution), with the view
// variables and data (which wins), View::element.
func (v *View) Element(ctx context.Context, name string, data map[string]any) (template.HTML, error) {
	return v.ElementWithOptions(ctx, name, data, ElementOptions{})
}

// renderResolved executes a resolved template file, dispatches
// beforeRenderFile/afterRenderFile events, handles View.Extend parent chains,
// and enforces that no capture blocks are left open across files.
func (v *View) renderResolved(ctx context.Context, roots []namedFS, file string, layout bool, vars map[string]any) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	t, loc, err := v.templates.loadFromRoots(roots, file, layout)
	if err != nil {
		return "", err
	}
	prevCurrent := v.currentFile
	v.currentFile = loc
	defer func() { v.currentFile = prevCurrent }()

	initialBlocks := v.ViewBlock().ActiveCount()

	if _, err := v.DispatchEvent(ctx, "View.beforeRenderFile", map[string]any{"file": loc}, v); err != nil {
		return "", err
	}

	bw := &blockWriter{blocks: v.ViewBlock(), baseDepth: initialBlocks}
	if err := t.Funcs(v.funcs(ctx)).Execute(bw, vars); err != nil {
		v.ViewBlock().DiscardTo(initialBlocks)
		return "", fmt.Errorf("rendering %w", err)
	}
	content := bw.out.String()

	afterEv, err := v.DispatchEvent(ctx, "View.afterRenderFile", map[string]any{"file": loc, "content": content}, v)
	if err != nil {
		return "", err
	}
	if afterEv != nil && afterEv.Result() != nil {
		if s, ok := afterEv.Result().(string); ok {
			content = s
		}
	}

	if parent, ok := v.parents[loc]; ok {
		delete(v.parents, loc)
		v.extendStack = append(v.extendStack, loc)
		v.stack = append(v.stack, v.ViewBlock().Get("content"))
		v.ViewBlock().SetRaw("content", content)
		parentOut, err := v.renderResolved(ctx, parent.roots, parent.file, layout, v.vars)
		v.extendStack = v.extendStack[:len(v.extendStack)-1]
		prevContent := v.stack[len(v.stack)-1]
		v.stack = v.stack[:len(v.stack)-1]
		v.ViewBlock().SetRaw("content", prevContent)
		if err != nil {
			return "", err
		}
		content = parentOut
	}

	if v.ViewBlock().ActiveCount() != initialBlocks {
		active := v.ViewBlock().Active()
		v.ViewBlock().DiscardTo(initialBlocks)
		return "", fmt.Errorf("%w: the `%s` block was left open. Blocks are not allowed to cross files", ErrUnclosedBlock, active)
	}

	return content, nil
}
