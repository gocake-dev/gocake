package mailer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"maps"
	"os"
	"path"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

// ViewBuilder extends *view.Builder with helper declarations and deep cloning
// for email rendering (CakePHP's ViewBuilder as used by Mailer\Renderer).
type ViewBuilder struct {
	*view.Builder
	helpers map[string]map[string]any
}

// NewViewBuilder creates a ViewBuilder initialized with CakePHP's email defaults
// (layout "default", helper "Html").
func NewViewBuilder() *ViewBuilder {
	vb := &ViewBuilder{
		Builder: view.NewBuilder().SetLayout("default"),
		helpers: map[string]map[string]any{"Html": {}},
	}
	return vb
}

// SetHelpers replaces the configured helper map. Accepts []string or
// map[string]map[string]any (or map[string]any).
func (vb *ViewBuilder) SetHelpers(helpers any) *ViewBuilder {
	out := map[string]map[string]any{}
	switch h := helpers.(type) {
	case []string:
		for _, name := range h {
			out[name] = map[string]any{}
		}
	case map[string]map[string]any:
		for k, v := range h {
			if v == nil {
				out[k] = map[string]any{}
			} else {
				out[k] = maps.Clone(v)
			}
		}
	case map[string]any:
		for k, v := range h {
			if m, ok := v.(map[string]any); ok {
				out[k] = maps.Clone(m)
			} else {
				out[k] = map[string]any{}
			}
		}
	}
	vb.helpers = out
	return vb
}

// GetHelpers returns a copy of the configured helper map.
func (vb *ViewBuilder) GetHelpers() map[string]map[string]any {
	out := make(map[string]map[string]any, len(vb.helpers))
	for k, v := range vb.helpers {
		out[k] = maps.Clone(v)
	}
	return out
}

// SetTemplate sets the template name and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) SetTemplate(name string) *ViewBuilder {
	vb.Builder.SetTemplate(name)
	return vb
}

// SetLayout sets the layout name and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) SetLayout(name string) *ViewBuilder {
	vb.Builder.SetLayout(name)
	return vb
}

// SetTheme sets the theme name and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) SetTheme(name string) *ViewBuilder {
	vb.Builder.SetTheme(name)
	return vb
}

// SetPlugin sets the plugin name and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) SetPlugin(name string) *ViewBuilder {
	vb.Builder.SetPlugin(name)
	return vb
}

// SetVar sets a view variable and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) SetVar(name string, value any) *ViewBuilder {
	vb.Builder.SetVar(name, value)
	return vb
}

// SetVars merges or replaces view variables and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) SetVars(data map[string]any, merge ...bool) *ViewBuilder {
	doMerge := true
	if len(merge) > 0 {
		doMerge = merge[0]
	}
	vb.Builder.SetVars(data, doMerge)
	return vb
}

// DisableAutoLayout disables layout wrapping and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) DisableAutoLayout() *ViewBuilder {
	vb.Builder.DisableAutoLayout()
	return vb
}

// EnableAutoLayout enables or disables layout wrapping and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) EnableAutoLayout(enable bool) *ViewBuilder {
	vb.Builder.EnableAutoLayout(enable)
	return vb
}

// SetClass sets the view class and returns *ViewBuilder for chaining.
func (vb *ViewBuilder) SetClass(class view.Class) *ViewBuilder {
	vb.Builder.SetClass(class)
	return vb
}

// Clone returns a deep copy of the ViewBuilder.
func (vb *ViewBuilder) Clone() *ViewBuilder {
	nb := view.NewBuilder().
		SetTemplate(vb.Template()).
		SetTemplatePath(vb.TemplatePath()).
		SetLayout(vb.Layout()).
		SetLayoutPath(vb.LayoutPath()).
		SetPlugin(vb.Plugin()).
		SetTheme(vb.Theme()).
		SetName(vb.Name()).
		SetClass(vb.Class()).
		EnableAutoLayout(vb.IsAutoLayoutEnabled())
	if vars := vb.Vars(); len(vars) > 0 {
		nb.SetVars(vars, false)
	}
	return &ViewBuilder{
		Builder: nb,
		helpers: vb.GetHelpers(),
	}
}

// Renderer renders text and HTML email bodies through gocake's view layer
// (CakePHP's Cake\Mailer\Renderer).
type Renderer struct {
	viewBuilder     *ViewBuilder
	appFS           fs.FS
	themeFS         map[string]fs.FS
	pluginFS        map[string]fs.FS
	helperFactories map[string]view.HelperFactory
	debug           bool
}

// NewRenderer creates a Renderer initialized to CakePHP's defaults.
func NewRenderer() *Renderer {
	r := &Renderer{
		themeFS:         map[string]fs.FS{},
		pluginFS:        map[string]fs.FS{},
		helperFactories: map[string]view.HelperFactory{},
	}
	r.Reset()
	return r
}

// ViewBuilder returns the renderer's ViewBuilder, creating it if needed.
func (r *Renderer) ViewBuilder() *ViewBuilder {
	if r.viewBuilder == nil {
		r.viewBuilder = NewViewBuilder()
	}
	return r.viewBuilder
}

// SetTemplateFS sets the application's template filesystem rooted at templates/.
func (r *Renderer) SetTemplateFS(fsys fs.FS) *Renderer {
	r.appFS = fsys
	return r
}

// SetThemeFS registers a theme's template filesystem rooted at its templates/ directory.
func (r *Renderer) SetThemeFS(name string, fsys fs.FS) *Renderer {
	if r.themeFS == nil {
		r.themeFS = map[string]fs.FS{}
	}
	r.themeFS[name] = fsys
	return r
}

// SetPluginFS registers a plugin's template filesystem rooted at its templates/ directory.
func (r *Renderer) SetPluginFS(name string, fsys fs.FS) *Renderer {
	if r.pluginFS == nil {
		r.pluginFS = map[string]fs.FS{}
	}
	r.pluginFS[name] = fsys
	return r
}

// SetDebug enables or disables template reload on every render.
func (r *Renderer) SetDebug(debug bool) *Renderer {
	r.debug = debug
	return r
}

// AddHelper registers a template helper factory by function name (lowercase, e.g. "html", "time").
func (r *Renderer) AddHelper(name string, factory view.HelperFactory) *Renderer {
	if r.helperFactories == nil {
		r.helperFactories = map[string]view.HelperFactory{}
	}
	r.helperFactories[name] = factory
	return r
}

// Set sets one or more view variables on the renderer's ViewBuilder.
func (r *Renderer) Set(key string, value any) *Renderer {
	r.ViewBuilder().SetVar(key, value)
	return r
}

// SetVars merges view variables into the renderer's ViewBuilder.
func (r *Renderer) SetVars(vars map[string]any) *Renderer {
	r.ViewBuilder().SetVars(vars, true)
	return r
}

// Reset resets the renderer's ViewBuilder to defaults (layout "default", helper "Html")
// while keeping registered template filesystems and custom helper factories.
func (r *Renderer) Reset() *Renderer {
	r.viewBuilder = NewViewBuilder()
	return r
}

// Clone returns a copy of Renderer with a cloned ViewBuilder.
func (r *Renderer) Clone() *Renderer {
	cp := &Renderer{
		viewBuilder:     r.ViewBuilder().Clone(),
		appFS:           r.appFS,
		themeFS:         maps.Clone(r.themeFS),
		pluginFS:        maps.Clone(r.pluginFS),
		helperFactories: maps.Clone(r.helperFactories),
		debug:           r.debug,
	}
	return cp
}

// Render renders content for each type in types ("text", "html").
// When no template is set on ViewBuilder, content is returned verbatim for each type.
func (r *Renderer) Render(ctx context.Context, content string, types []string) (map[string]string, error) {
	rendered := make(map[string]string, len(types))
	vb := r.ViewBuilder()
	tmpl := vb.Template()
	if tmpl == "" {
		for _, typ := range types {
			rendered[typ] = content
		}
		return rendered, nil
	}

	templatePlugin, templateName := core.PluginSplit(tmpl, false, "")
	layoutPlugin, layoutName := core.PluginSplit(vb.Layout(), false, "")

	effectivePlugin := vb.Plugin()
	if templatePlugin != "" {
		effectivePlugin = templatePlugin
	} else if layoutPlugin != "" {
		effectivePlugin = layoutPlugin
	}

	theme := vb.Theme()
	overlay := &emailTemplateFS{
		appFS:          r.appFS,
		themeFS:        r.themeFS[theme],
		templatePlugin: templatePlugin,
		layoutPlugin:   layoutPlugin,
		fallbackPlugin: effectivePlugin,
		pluginFS:       r.pluginFS,
	}

	templates := view.NewTemplates(overlay, r.debug)
	for name, factory := range r.helperFactories {
		if name == "htmlHelper" || name == "time" {
			continue
		}
		templates.AddHelper(name, factory)
	}

	for _, typ := range types {
		folder := path.Join(TemplateFolder, typ)
		if typ == MessageText && vb.Class() == nil {
			out, err := r.renderTextEmail(ctx, overlay, folder, templateName, layoutName, vb.IsAutoLayoutEnabled(), theme, vb.Vars(), content)
			if err != nil {
				return nil, err
			}
			rendered[typ] = out
			continue
		}
		b := view.NewBuilder().
			SetTemplate(templateName).
			SetTemplatePath(folder).
			SetLayout(layoutName).
			SetLayoutPath(folder).
			SetPlugin(effectivePlugin).
			SetTheme(theme).
			SetClass(vb.Class()).
			EnableAutoLayout(vb.IsAutoLayoutEnabled())
		if vars := vb.Vars(); len(vars) > 0 {
			b.SetVars(vars, false)
		}
		if !b.HasVar("content") {
			b.SetVar("content", content)
		}

		v := b.Build(templates, nil)
		v.Url().SetAssetBuilder(emailAssetBuilder{})
		out, err := v.Render(ctx)
		if err != nil {
			return nil, err
		}
		rendered[typ] = out
	}

	return rendered, nil
}

func (r *Renderer) renderTextEmail(
	ctx context.Context,
	fsys fs.FS,
	folder, tmplName, layoutName string,
	autoLayout bool,
	theme string,
	baseVars map[string]any,
	content string,
) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	vars := maps.Clone(baseVars)
	if vars == nil {
		vars = map[string]any{}
	}
	if _, ok := vars["content"]; !ok {
		vars["content"] = content
	}
	blocks := map[string]string{}
	htmlHelper := &EmailHTMLHelper{theme: theme}
	timeHelper := &EmailTimeHelper{}

	funcs := texttemplate.FuncMap{
		"fetch": func(name string, fallback ...string) string {
			if c := blocks[name]; c != "" {
				return c
			}
			return strings.Join(fallback, "")
		},
		"assign": func(name string, val any) string {
			blocks[name] = fmt.Sprint(val)
			return ""
		},
		"htmlHelper": func() *EmailHTMLHelper { return htmlHelper },
		"time":       func() *EmailTimeHelper { return timeHelper },
	}
	for name, factory := range r.helperFactories {
		if name == "htmlHelper" || name == "time" {
			continue
		}
		f := factory
		funcs[name] = func() any { return f(nil) }
	}

	execFile := func(file string, isLayout bool) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		src, err := fs.ReadFile(fsys, file)
		if errors.Is(err, fs.ErrNotExist) {
			return "", &view.MissingTemplateError{File: file, Layout: isLayout}
		}
		if err != nil {
			return "", err
		}
		t, err := texttemplate.New(file).Funcs(funcs).Parse(string(src))
		if err != nil {
			return "", err
		}
		var buf bytes.Buffer
		if err := t.Execute(&buf, vars); err != nil {
			return "", err
		}
		return buf.String(), nil
	}

	tmplFile := resolveEmailFile(folder, tmplName)
	out, err := execFile(tmplFile, false)
	if err != nil {
		return "", err
	}
	if !autoLayout {
		return out, nil
	}
	blocks["content"] = out
	if layoutName == "" {
		layoutName = "default"
	}
	layoutFile := path.Join("layout", folder, layoutName+view.Ext)
	return execFile(layoutFile, true)
}

func resolveEmailFile(folder, name string) string {
	switch {
	case strings.HasPrefix(name, "/"):
		return strings.Trim(name, "/") + view.Ext
	case strings.Contains(name, "/"):
		return path.Join(folder, name) + view.Ext
	default:
		return path.Join(folder, utility.Underscore(name)) + view.Ext
	}
}

// emailTemplateFS resolves template and layout files across theme, app, and
// plugin filesystems according to CakePHP's lookup precedence.
type emailTemplateFS struct {
	appFS          fs.FS
	themeFS        fs.FS
	templatePlugin string
	layoutPlugin   string
	fallbackPlugin string
	pluginFS       map[string]fs.FS
}

func (e *emailTemplateFS) Open(name string) (fs.File, error) {
	isLayout := strings.HasPrefix(name, "layout/")
	var candidates []struct {
		fsys fs.FS
		path string
	}

	if isLayout {
		if e.themeFS != nil && e.layoutPlugin != "" {
			candidates = append(candidates, struct {
				fsys fs.FS
				path string
			}{e.themeFS, path.Join("plugin", e.layoutPlugin, name)})
		}
		if e.themeFS != nil {
			candidates = append(candidates, struct {
				fsys fs.FS
				path string
			}{e.themeFS, name})
		}
		if e.layoutPlugin != "" {
			if pfs := e.pluginFS[e.layoutPlugin]; pfs != nil {
				candidates = append(candidates, struct {
					fsys fs.FS
					path string
				}{pfs, name})
			}
		} else {
			if e.appFS != nil {
				candidates = append(candidates, struct {
					fsys fs.FS
					path string
				}{e.appFS, name})
			}
			if e.fallbackPlugin != "" {
				if pfs := e.pluginFS[e.fallbackPlugin]; pfs != nil {
					candidates = append(candidates, struct {
						fsys fs.FS
						path string
					}{pfs, name})
				}
			}
		}
	} else {
		if e.themeFS != nil && e.templatePlugin != "" {
			candidates = append(candidates, struct {
				fsys fs.FS
				path string
			}{e.themeFS, path.Join("plugin", e.templatePlugin, name)})
		}
		if e.themeFS != nil {
			candidates = append(candidates, struct {
				fsys fs.FS
				path string
			}{e.themeFS, name})
		}
		if e.templatePlugin != "" {
			if pfs := e.pluginFS[e.templatePlugin]; pfs != nil {
				candidates = append(candidates, struct {
					fsys fs.FS
					path string
				}{pfs, name})
			}
		} else {
			if e.appFS != nil {
				candidates = append(candidates, struct {
					fsys fs.FS
					path string
				}{e.appFS, name})
			}
			if e.fallbackPlugin != "" {
				if pfs := e.pluginFS[e.fallbackPlugin]; pfs != nil {
					candidates = append(candidates, struct {
						fsys fs.FS
						path string
					}{pfs, name})
				}
			}
		}
	}

	for _, c := range candidates {
		if c.fsys == nil {
			continue
		}
		f, err := c.fsys.Open(c.path)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// emailAssetBuilder delegates to routing.Asset and supplies a default fullBase
// from SERVER_NAME/SERVER_PORT (defaulting to http://localhost) when rendering
// emails outside an HTTP request and Router::fullBaseUrl() is unset.
type emailAssetBuilder struct {
	routing.Asset
}

func (a emailAssetBuilder) withDefaultFullBase(o routing.AssetURLOptions) routing.AssetURLOptions {
	if o.Full && o.FullBase == "" && routing.FullBaseURL() == "" {
		server := os.Getenv("SERVER_NAME")
		if server == "" {
			server = "localhost"
		}
		if port := os.Getenv("SERVER_PORT"); port != "" && port != "80" {
			server += ":" + port
		}
		o.FullBase = "http://" + server
	}
	return o
}

func (a emailAssetBuilder) ImageURL(p string, o routing.AssetURLOptions) string {
	return a.Asset.ImageURL(p, a.withDefaultFullBase(o))
}

func (a emailAssetBuilder) CSSURL(p string, o routing.AssetURLOptions) string {
	return a.Asset.CSSURL(p, a.withDefaultFullBase(o))
}

func (a emailAssetBuilder) ScriptURL(p string, o routing.AssetURLOptions) string {
	return a.Asset.ScriptURL(p, a.withDefaultFullBase(o))
}

func (a emailAssetBuilder) URL(p string, o routing.AssetURLOptions) string {
	return a.Asset.URL(p, a.withDefaultFullBase(o))
}

// EmailHTMLHelper provides CakePHP HtmlHelper::image formatting inside email templates.
type EmailHTMLHelper struct {
	theme string
}

// Image renders an <img> tag for an asset path, honoring theme prefixes and
// fullBase (using SERVER_NAME / SERVER_PORT, defaulting to http://localhost).
func (h *EmailHTMLHelper) Image(imgPath string, opts ...any) (template.HTML, error) {
	if len(opts)%2 != 0 {
		return "", fmt.Errorf("html.Image: odd number of option arguments")
	}
	fullBase := false
	var attrs [][2]string
	for i := 0; i < len(opts); i += 2 {
		k, ok := opts[i].(string)
		if !ok {
			return "", fmt.Errorf("html.Image: option key %d must be string", i)
		}
		if k == "fullBase" {
			if b, ok := opts[i+1].(bool); ok {
				fullBase = b
			}
			continue
		}
		attrs = append(attrs, [2]string{k, fmt.Sprint(opts[i+1])})
	}

	src := imgPath
	if !strings.HasPrefix(src, "/") && !strings.Contains(src, "://") {
		src = "/img/" + src
		if h.theme != "" {
			src = "/" + utility.Underscore(h.theme) + src
		}
	}
	if fullBase && !strings.Contains(src, "://") {
		server := os.Getenv("SERVER_NAME")
		if server == "" {
			server = "localhost"
		}
		if port := os.Getenv("SERVER_PORT"); port != "" && port != "80" {
			server += ":" + port
		}
		src = "http://" + server + src
	}

	var sb strings.Builder
	sb.WriteString(`<img src="`)
	sb.WriteString(html.EscapeString(src))
	sb.WriteString(`"`)
	for _, kv := range attrs {
		sb.WriteString(" ")
		sb.WriteString(html.EscapeString(kv[0]))
		sb.WriteString(`="`)
		sb.WriteString(html.EscapeString(kv[1]))
		sb.WriteString(`"`)
	}
	sb.WriteString(">")
	//nolint:gosec // attributes and src are HTML-escaped above
	return template.HTML(sb.String()), nil
}

// EmailTimeHelper provides CakePHP TimeHelper::toAtom formatting inside email templates.
type EmailTimeHelper struct{}

// ToAtom formats a Unix timestamp (int, int64) or time.Time in RFC 3339 / ATOM format.
func (EmailTimeHelper) ToAtom(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.Format(time.RFC3339)
	case int64:
		return time.Unix(t, 0).Format(time.RFC3339)
	case int:
		return time.Unix(int64(t), 0).Format(time.RFC3339)
	default:
		return fmt.Sprint(v)
	}
}
