package view

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/utility"
)

// CellTemplateFolder is the folder under templates/ holding cell templates,
// CakePHP's Cell::TEMPLATE_FOLDER.
const CellTemplateFolder = "cell"

// ErrMissingCell is wrapped by MissingCellError when a cell is not registered.
var ErrMissingCell = errors.New("missing cell")

// MissingCellError reports a cell that could not be found, CakePHP's
// MissingCellException.
type MissingCellError struct {
	ClassName string
}

func (e *MissingCellError) Error() string {
	return fmt.Sprintf("Cell class `%s` could not be found.", e.ClassName)
}

func (e *MissingCellError) Unwrap() error { return ErrMissingCell }

// ErrMissingCellTemplate is wrapped by MissingCellTemplateError when a cell's
// template file cannot be found.
var ErrMissingCellTemplate = errors.New("missing cell template")

// MissingCellTemplateError reports a missing cell template, wrapping the
// underlying MissingTemplateError, CakePHP's MissingCellTemplateException.
type MissingCellTemplateError struct {
	Name  string
	File  string
	Paths []string
	Cause error
}

func (e *MissingCellTemplateError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Cell template file `%s` could not be found.", e.File)
	if len(e.Paths) > 0 {
		b.WriteString(" The following paths were searched: ")
		b.WriteString(strings.Join(e.Paths, ", "))
	}
	return b.String()
}

func (e *MissingCellTemplateError) Unwrap() error {
	if e.Cause != nil {
		return errors.Join(ErrMissingCellTemplate, e.Cause)
	}
	return ErrMissingCellTemplate
}

// ErrMissingCellAction is returned when a cell does not implement the requested
// action method.
var ErrMissingCellAction = errors.New("cell does not have action method")

// CellCacheConfig configures cell output caching.
type CellCacheConfig struct {
	Key    string
	Config string
}

// CellActionFunc is a cell action handler for functional or registered cells.
type CellActionFunc func(ctx context.Context, c *Cell, args []any, named map[string]any) error

// CellInterface is implemented by user-defined Cell structs embedding *Cell.
type CellInterface interface {
	cellBase() *Cell
}

// CellInitializer is optionally implemented by a Cell struct to run logic
// during construction after options and plugin are set (Cell::initialize).
type CellInitializer interface {
	Initialize()
}

// Cell is the base struct for CakePHP-style view cells (mini-controllers that
// render self-contained template fragments). Embed *Cell in your cell struct,
// define exported action methods (or register Actions), and register the cell
// via Templates.RegisterCell or RegisterCell.
type Cell struct {
	ViewVars
	event.Dispatcher

	name             string
	action           string
	args             []any
	namedArgs        map[string]any
	plugin           string
	validCellOptions []string
	options          map[string]any
	cacheEnabled     bool
	cacheConfig      CellCacheConfig
	actions          map[string]CellActionFunc
	self             any
	lastView         *View
}

func (c *Cell) cellBase() *Cell { return c }

// NewCell initializes a base Cell.
func NewCell(name string) *Cell {
	return &Cell{
		name:    name,
		options: map[string]any{},
		actions: map[string]CellActionFunc{},
	}
}

// Name returns the cell's logical name (e.g. "Articles" or "Admin/Menu").
func (c *Cell) Name() string { return c.name }

// Action returns the cell's action name.
func (c *Cell) Action() string { return c.action }

// Args returns the positional arguments passed to the cell action.
func (c *Cell) Args() []any { return c.args }

// NamedArgs returns the named arguments passed to the cell action.
func (c *Cell) NamedArgs() map[string]any { return c.namedArgs }

// Plugin returns the cell's plugin name ("" if none).
func (c *Cell) Plugin() string { return c.plugin }

// Option returns a validated cell option passed at creation time.
func (c *Cell) Option(key string) (any, bool) {
	v, ok := c.options[key]
	return v, ok
}

// SetValidOptions declares which option keys are accepted in cell options
// (Cell::$_validCellOptions).
func (c *Cell) SetValidOptions(keys ...string) *Cell {
	c.validCellOptions = append([]string{}, keys...)
	return c
}

// SetAction registers an action function by name on this cell.
func (c *Cell) SetAction(name string, fn CellActionFunc) *Cell {
	if c.actions == nil {
		c.actions = map[string]CellActionFunc{}
	}
	c.actions[name] = fn
	return c
}

// SetCache enables or disables cell caching. Pass true for default caching,
// false to disable, or CellCacheConfig / map[string]string for custom key/config.
func (c *Cell) SetCache(cfg any) *Cell {
	switch x := cfg.(type) {
	case bool:
		c.cacheEnabled = x
		c.cacheConfig = CellCacheConfig{}
	case CellCacheConfig:
		c.cacheEnabled = true
		c.cacheConfig = x
	case map[string]string:
		c.cacheEnabled = true
		c.cacheConfig = CellCacheConfig{Key: x["key"], Config: x["config"]}
	case map[string]any:
		c.cacheEnabled = true
		cc := CellCacheConfig{}
		if k, ok := x["key"].(string); ok {
			cc.Key = k
		}
		if cn, ok := x["config"].(string); ok {
			cc.Config = cn
		}
		c.cacheConfig = cc
	}
	return c
}

// ViewBuilder returns the cell's ViewBuilder, propagating the cell's plugin
// when first initialized (matching Cell::viewBuilder).
func (c *Cell) ViewBuilder() *Builder {
	if c.builder == nil {
		c.builder = NewBuilder()
		if c.plugin != "" {
			c.builder.SetPlugin(c.plugin)
		}
	}
	return c.builder
}

// DebugInfo returns the cell's debug summary (Cell::__debugInfo).
func (c *Cell) DebugInfo() map[string]any {
	var args any = c.args
	if len(c.namedArgs) > 0 && len(c.args) == 0 {
		args = c.namedArgs
	}
	if args == nil {
		args = []any{}
	}
	return map[string]any{
		"action":      c.action,
		"args":        args,
		"request":     c.Request,
		"response":    c.Response,
		"viewBuilder": c.ViewBuilder(),
	}
}

func (c *Cell) buildCacheConfig(action, tmpl string) (key, config string) {
	if tmpl == "" {
		tmpl = "default"
	}
	namePart := strings.ReplaceAll(utility.Underscore(strings.ReplaceAll(c.name, "/", "_")), "\\", "_")
	if c.plugin != "" {
		namePart = utility.Underscore(strings.ReplaceAll(c.plugin, "/", "_")) + "_" + namePart
	}
	key = "cell_" + namePart + "_" + action + "_" + tmpl
	config = "default"
	if c.cacheConfig.Key != "" {
		key = c.cacheConfig.Key
	}
	if c.cacheConfig.Config != "" {
		config = c.cacheConfig.Config
	}
	return key, config
}

// Render executes the cell's action and renders its template, CakePHP's
// Cell::render. An optional template name overrides the builder's template.
func (c *Cell) Render(ctx context.Context, tmpl ...string) (string, error) {
	customTemplate := ""
	if len(tmpl) > 0 {
		customTemplate = tmpl[0]
	}

	doRender := func() (string, error) {
		var eventArgs any = c.args
		if len(c.namedArgs) > 0 && len(c.args) == 0 {
			eventArgs = c.namedArgs
		}
		target := c.self
		if target == nil {
			target = c
		}
		if _, err := c.DispatchEvent(ctx, "Cell.beforeAction", map[string]any{
			"cell":   target,
			"action": c.action,
			"args":   eventArgs,
		}, target); err != nil {
			return "", err
		}
		if err := c.invokeAction(ctx); err != nil {
			return "", err
		}
		if _, err := c.DispatchEvent(ctx, "Cell.afterAction", map[string]any{
			"cell":   target,
			"action": c.action,
			"args":   eventArgs,
		}, target); err != nil {
			return "", err
		}

		b := c.ViewBuilder()
		if customTemplate != "" {
			b.SetTemplate(customTemplate)
		}
		if b.TemplatePath() == "" {
			b.SetTemplatePath(CellTemplateFolder + "/" + c.name)
		}
		tplName := b.Template()

		// Support relative alternate templates inside cell (e.g. "../../element/translate")
		// when they stay inside the templates root, matching CakePHP's
		// testPluginCellAlternateTemplate.
		if strings.HasPrefix(tplName, "../") || strings.Contains(tplName, "/../") {
			joined := path.Clean(path.Join(b.TemplatePath(), tplName))
			if !strings.HasPrefix(joined, "..") && joined != "." {
				tplName = "/" + strings.TrimPrefix(joined, "/")
			}
		}

		v, err := c.CreateView()
		if err != nil {
			return "", err
		}
		c.lastView = v
		out, err := v.RenderWith(ctx, tplName, false)
		if err != nil {
			var mt *MissingTemplateError
			if errors.As(err, &mt) {
				return "", &MissingCellTemplateError{
					Name:  c.name,
					File:  mt.File,
					Paths: mt.Paths,
					Cause: mt,
				}
			}
			return "", err
		}
		return out, nil
	}

	if c.cacheEnabled {
		key, cfg := c.buildCacheConfig(c.action, customTemplate)
		val, err := cache.Remember(ctx, key, func(_ context.Context) (any, error) {
			return doRender()
		}, cfg)
		if err != nil {
			return "", err
		}
		s, _ := val.(string)
		return s, nil
	}

	return doRender()
}

func (c *Cell) invokeAction(ctx context.Context) error {
	if fn, ok := c.actions[c.action]; ok {
		return fn(ctx, c, c.args, c.namedArgs)
	}
	if c.self != nil {
		if invoked, err := invokeStructCellMethod(c.self, c.action, c.args); invoked {
			return err
		}
	}
	className := c.name + "Cell"
	if c.self != nil {
		className = reflect.TypeOf(c.self).String()
	}
	return fmt.Errorf("%w: Class `%s` does not have a `%s` method", ErrMissingCellAction, className, c.action)
}

func invokeStructCellMethod(target any, action string, args []any) (bool, error) {
	rv := reflect.ValueOf(target)
	// Match exact or capitalized Go method name (e.g. "teaserList" -> "TeaserList").
	methodName := action
	if len(methodName) > 0 {
		methodName = strings.ToUpper(methodName[:1]) + methodName[1:]
	}
	m := rv.MethodByName(methodName)
	if !m.IsValid() {
		m = rv.MethodByName(action)
	}
	if !m.IsValid() {
		return false, nil
	}
	mt := m.Type()
	in := make([]reflect.Value, mt.NumIn())
	for i := range mt.NumIn() {
		pt := mt.In(i)
		if i < len(args) && args[i] != nil {
			av := reflect.ValueOf(args[i])
			if av.Type().AssignableTo(pt) {
				in[i] = av
				continue
			}
			if av.Type().ConvertibleTo(pt) {
				in[i] = av.Convert(pt)
				continue
			}
		}
		in[i] = reflect.Zero(pt)
	}
	res := m.Call(in)
	if len(res) > 0 && !res[len(res)-1].IsNil() {
		if err, ok := res[len(res)-1].Interface().(error); ok {
			return true, err
		}
	}
	return true, nil
}

// String renders the cell (mirroring Cell::__toString). On error it invokes
// warningFn (if configured) or returns "".
func (c *Cell) String() string {
	out, err := c.Render(context.Background())
	if err != nil {
		if fn := cellWarningHandler(); fn != nil {
			fn(fmt.Sprintf("Could not render cell - %s", err.Error()))
		}
		return ""
	}
	return out
}

var (
	cellWarningMu sync.RWMutex
	cellWarningFn func(string)
)

// SetCellWarningHandler sets a hook invoked when Cell.String() catches a
// render error (Go equivalent of PHP's trigger_error(E_USER_WARNING)).
func SetCellWarningHandler(fn func(string)) {
	cellWarningMu.Lock()
	defer cellWarningMu.Unlock()
	cellWarningFn = fn
}

func cellWarningHandler() func(string) {
	cellWarningMu.RLock()
	defer cellWarningMu.RUnlock()
	return cellWarningFn
}

// CellFactory constructs a Cell instance (either *Cell or a struct embedding *Cell).
type CellFactory func() CellInterface

// CellOptions holds optional configuration passed when creating a cell.
type CellOptions map[string]any

var (
	cellRegistryMu sync.RWMutex
	cellRegistry   = map[string]CellFactory{}
)

// RegisterCell registers a cell factory globally under name (e.g. "Articles",
// "Admin/Menu", "TestPlugin.Dummy").
func RegisterCell(name string, factory CellFactory) {
	cellRegistryMu.Lock()
	defer cellRegistryMu.Unlock()
	cellRegistry[name] = factory
}

// UnregisterCell removes a globally registered cell factory.
func UnregisterCell(name string) {
	cellRegistryMu.Lock()
	defer cellRegistryMu.Unlock()
	delete(cellRegistry, name)
}

func lookupGlobalCell(name string) (CellFactory, bool) {
	cellRegistryMu.RLock()
	defer cellRegistryMu.RUnlock()
	f, ok := cellRegistry[name]
	return f, ok
}

// CreateCell creates and configures a cell from cellSpec ("Articles::teaserList",
// "TestPlugin.Dummy::echoThis", "Admin/Menu"), args ([]any or map[string]any),
// and options, inheriting theme, helpers, view class, request, response, and
// event manager from parent.
func CreateCell(
	templates *Templates,
	req *cakehttp.ServerRequest,
	resp *cakehttp.Response,
	events *event.Manager,
	parentBuilder *Builder,
	parentView *View,
	cellSpec string,
	data any,
	opts CellOptions,
) (CellInterface, error) {
	pluginAndCell, action := cellSpec, "display"
	if before, after, ok := strings.Cut(cellSpec, "::"); ok {
		pluginAndCell, action = before, after
	}
	plugin, cellName := splitPluginName(pluginAndCell)

	var factory CellFactory
	var ok bool
	if templates != nil {
		factory, ok = templates.lookupCell(pluginAndCell)
	}
	if !ok {
		factory, ok = lookupGlobalCell(pluginAndCell)
	}
	if !ok {
		return nil, &MissingCellError{ClassName: pluginAndCell + "Cell"}
	}

	inst := factory()
	base := inst.cellBase()
	base.self = inst
	if base.name == "" {
		base.name = cellName
	}
	base.action = action
	base.plugin = plugin
	base.Request = req
	base.Response = resp
	base.Templates = templates
	if events != nil {
		base.Events = events
		base.SetEventManager(events)
	}
	switch a := data.(type) {
	case []any:
		base.args = a
	case map[string]any:
		base.namedArgs = a
	}

	// Apply valid options + cache before Initialize().
	if base.options == nil {
		base.options = map[string]any{}
	}
	if opts != nil {
		if cacheOpt, hasCache := opts["cache"]; hasCache && cacheOpt != nil && cacheOpt != false {
			base.SetCache(cacheOpt)
		}
		for _, k := range base.validCellOptions {
			if val, exists := opts[k]; exists {
				base.options[k] = val
			}
		}
	}

	if initer, ok := inst.(CellInitializer); ok {
		initer.Initialize()
	}

	builder := base.ViewBuilder()
	builder.SetTemplate(utility.Underscore(action))
	if plugin != "" {
		builder.SetPlugin(plugin)
	}

	if parentView != nil {
		if len(parentView.configuredHelpers) > 0 {
			builder.AddHelpers(parentView.configuredHelpers)
		}
		if parentView.theme != "" {
			builder.SetTheme(parentView.theme)
		}
		if parentView.class != nil {
			builder.SetClass(parentView.class)
		}
		if parentView.className != "" {
			builder.SetClassName(parentView.className)
		}
	} else if parentBuilder != nil {
		if parentBuilder.Theme() != "" {
			builder.SetTheme(parentBuilder.Theme())
		}
		if parentBuilder.ClassName() != "" {
			builder.SetClassName(parentBuilder.ClassName())
		}
		if parentBuilder.Class() != nil {
			builder.SetClass(parentBuilder.Class())
		}
	}

	return inst, nil
}

// RenderCellHTML renders a cell into template.HTML for use inside templates.
func renderCellHTML(ctx context.Context, v *View, spec string, args ...any) (template.HTML, error) {
	inst, err := v.Cell(spec, args, nil)
	if err != nil {
		return "", err
	}
	out, err := inst.cellBase().Render(ctx)
	if err != nil {
		return "", err
	}
	return template.HTML(out), nil //nolint:gosec // rendered by html/template
}

// CellTemplateNames helper: ensures unused import check is clean if needed.
var _ = slices.Clone[[]string]
var _ = maps.Clone[map[string]any]
