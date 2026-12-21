package controller

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// Factory finds the controller for a request and invokes its action,
// CakePHP's ControllerFactory. Go cannot load a class by name, so the
// application registers a constructor for each controller under the name
// CakePHP would derive the class from: "Articles", "Admin/Articles" for a
// prefix, "Blog.Articles" for a plugin. A Factory is a cakehttp.Handler,
// the end of the middleware queue.
type Factory struct {
	controllers map[string]func() Controller
	aliases     map[string][]string
	components  map[string]ComponentFactory
	templates   *view.Templates
}

// NewFactory returns a factory with no controllers.
func NewFactory() *Factory {
	return &Factory{controllers: map[string]func() Controller{}}
}

// registeredName matches "[Plugin.][Prefix/...]Name": each part starts with
// an upper-case letter.
var registeredName = regexp.MustCompile(`^(?:[A-Z][A-Za-z0-9_]*(?:/[A-Z][A-Za-z0-9_]*)?\.)?(?:[A-Z][A-Za-z0-9_]*/)*[A-Z][A-Za-z0-9_]*$`)

// Register adds a controller constructor under name. Registering is part
// of the application's start-up, so an invalid or duplicate name, or a nil
// constructor, panics.
func (f *Factory) Register(name string, newController func() Controller) *Factory {
	if !registeredName.MatchString(name) {
		panic(fmt.Sprintf("controller: invalid controller name %q", name))
	}
	if newController == nil {
		panic(fmt.Sprintf("controller: nil constructor for %q", name))
	}
	if _, dup := f.controllers[name]; dup {
		panic(fmt.Sprintf("controller: controller %q registered twice", name))
	}
	f.controllers[name] = newController
	return f
}

// RegisterAliases attaches static resource aliases (such as a distinct entity
// or table name) to a registered controller so `cake inspect --resource` can
// resolve those names without constructing unrelated controllers.
func (f *Factory) RegisterAliases(name string, aliases ...string) *Factory {
	if f == nil {
		return f
	}
	if _, ok := f.controllers[name]; !ok {
		panic(fmt.Sprintf("controller: cannot register aliases for unknown controller %q", name))
	}
	if f.aliases == nil {
		f.aliases = map[string][]string{}
	}
	for _, raw := range aliases {
		alias := strings.TrimSpace(raw)
		if alias == "" {
			continue
		}
		if !slices.Contains(f.aliases[name], alias) {
			f.aliases[name] = append(f.aliases[name], alias)
		}
	}
	return f
}

// Aliases returns a copy of the static resource aliases registered for name.
func (f *Factory) Aliases(name string) []string {
	if f == nil || len(f.aliases) == 0 {
		return nil
	}
	return slices.Clone(f.aliases[name])
}

// RegisterComponent registers a component factory that is made available on
// every controller created by this Factory.
func (f *Factory) RegisterComponent(name string, factory ComponentFactory) *Factory {
	if f.components == nil {
		f.components = map[string]ComponentFactory{}
	}
	f.components[name] = factory
	return f
}

// ScaffoldFilterMetadata describes one declarative filter configured on a scaffold.
type ScaffoldFilterMetadata struct {
	Field string `json:"field"`
	Param string `json:"param"`
	Mode  string `json:"mode"`
}

// ScaffoldTypeMetadata is the JSON shape of a field's value, as
// encoding/json serializes its Go type.
type ScaffoldTypeMetadata struct {
	// Type is "string", "boolean", "integer", "number", "array", "entity"
	// (a nested entity, named by Entity) or "unknown" (a type whose JSON
	// cannot be told statically, such as a custom marshaler or a map).
	Type string `json:"type"`
	// Format refines a string: "date-time" for a time, "byte" for base64
	// encoded bytes.
	Format string `json:"format,omitempty"`
	// Nullable reports that the value may be JSON null.
	Nullable bool `json:"nullable,omitempty"`
	// Items is the shape of an array's elements.
	Items *ScaffoldTypeMetadata `json:"items,omitempty"`
	// Entity identifies the type of a nested entity: the EntityKey of the
	// scaffold's own entity or the Key of one of its
	// ScaffoldMetadata.Entities.
	Entity string `json:"entity,omitempty"`
}

// ScaffoldFieldMetadata describes one field of a scaffolded entity.
type ScaffoldFieldMetadata struct {
	// Name is the Go field name.
	Name string `json:"name"`
	// Column is the key request data sets the field with: its column, virtual
	// field or association property. Empty for a field the ORM ignores.
	Column string `json:"column,omitempty"`
	// JSON is the field's key in the entity's JSON; empty when it is left out.
	JSON string `json:"json,omitempty"`
	// GoType is the field's Go type.
	GoType string `json:"goType"`
	// Kind is "column", "virtual", "association", "unmapped" or "embedded"
	// (an embedded struct the JSON nests as one object).
	Kind string `json:"kind"`
	// Nullable reports that the serialized value may be null.
	Nullable bool `json:"nullable,omitempty"`
	// InputNullable reports that a write request may send null for the
	// field. A pointer takes null even when omitempty keeps it out of the
	// responses.
	InputNullable bool `json:"inputNullable,omitempty"`
	// OmitEmpty reports that the key is left out of the JSON when the value
	// is empty (the omitempty or omitzero option).
	OmitEmpty bool `json:"omitEmpty,omitempty"`
	// Writable reports that the request of an add or edit the scaffold
	// serves may set the field.
	Writable bool `json:"writable,omitempty"`
	// Shape is the JSON shape of the value.
	Shape ScaffoldTypeMetadata `json:"shape"`
}

// ScaffoldEntityMetadata describes an entity type that a scaffolded entity's
// JSON can nest.
type ScaffoldEntityMetadata struct {
	// Name is the type's name, capitalized.
	Name string `json:"name"`
	// GoType is the entity's Go type as it is displayed ("model.Item"). Two
	// packages may each have a type of that name.
	GoType string `json:"goType"`
	// Key identifies the type: its package path and name, type arguments
	// included. It is what a ScaffoldTypeMetadata.Entity refers to.
	Key string `json:"key"`
	// CustomJSON reports that the type marshals itself, so that Fields do
	// not describe its JSON.
	CustomJSON bool                    `json:"customJSON,omitempty"`
	Fields     []ScaffoldFieldMetadata `json:"fields,omitempty"`
}

// ScaffoldAssociationMetadata describes one association of a scaffolded table.
type ScaffoldAssociationMetadata struct {
	Alias string `json:"alias"`
	// Type is "belongsTo", "hasOne", "hasMany" or "belongsToMany".
	Type       string `json:"type"`
	Property   string `json:"property"`
	ForeignKey string `json:"foreignKey,omitempty"`
	// Target is the associated table's alias, Entity its entity's Go type
	// as it is displayed and EntityKey the key that identifies the type.
	Target    string `json:"target,omitempty"`
	Entity    string `json:"entity,omitempty"`
	EntityKey string `json:"entityKey,omitempty"`
	// Readable reports that the read pages may load the association
	// (ReadAssociations); Writable that the request of an add or edit the
	// scaffold serves may set it.
	Readable bool `json:"readable,omitempty"`
	Writable bool `json:"writable,omitempty"`
	// FlatIDsKey is the flat request key a writable belongsToMany also
	// takes its list of IDs under ("tag_ids" for the property "tags").
	FlatIDsKey string `json:"flatIDsKey,omitempty"`
}

// ScaffoldMetadata describes a scaffolded controller's declarative configuration
// without hitting the database.
type ScaffoldMetadata struct {
	TableAlias            string                   `json:"tableAlias,omitempty"`
	TableName             string                   `json:"tableName,omitempty"`
	PrimaryKey            string                   `json:"primaryKey,omitempty"`
	JSON                  bool                     `json:"json"`
	Actions               []string                 `json:"actions,omitempty"`
	Filters               []ScaffoldFilterMetadata `json:"filters,omitempty"`
	IndexFields           []string                 `json:"indexFields,omitempty"`
	ViewFields            []string                 `json:"viewFields,omitempty"`
	FormFields            []string                 `json:"formFields,omitempty"`
	AddFields             []string                 `json:"addFields,omitempty"`
	EditFields            []string                 `json:"editFields,omitempty"`
	ExcludeFields         []string                 `json:"excludeFields,omitempty"`
	Prefixes              map[string]string        `json:"prefixes,omitempty"`
	HasScopeQuery         bool                     `json:"hasScopeQuery,omitempty"`
	HasScopeMember        bool                     `json:"hasScopeMember,omitempty"`
	HasAuthorize          bool                     `json:"hasAuthorize,omitempty"`
	HasBeforeMarshal      bool                     `json:"hasBeforeMarshal,omitempty"`
	HasAfterSave          bool                     `json:"hasAfterSave,omitempty"`
	HasAssociationOptions bool                     `json:"hasAssociationOptions,omitempty"`

	// EntityName is the singular name of the scaffolded entity ("Item" for
	// the table Items), EntityType its Go type as it is displayed
	// ("model.Item") and EntityKey the key that identifies the type: its
	// package path and name, type arguments included.
	EntityName string `json:"entityName,omitempty"`
	EntityType string `json:"entityType,omitempty"`
	EntityKey  string `json:"entityKey,omitempty"`
	// EntityCustomJSON reports that the entity marshals itself, so that
	// Fields do not describe its JSON.
	EntityCustomJSON bool `json:"entityCustomJSON,omitempty"`
	// Fields are the entity's fields in declaration order; Entities the
	// other entity types its JSON can nest, by key.
	Fields   []ScaffoldFieldMetadata  `json:"fields,omitempty"`
	Entities []ScaffoldEntityMetadata `json:"entities,omitempty"`
	// Associations are the table's associations, by alias.
	Associations []ScaffoldAssociationMetadata `json:"associations,omitempty"`
	// EffectiveAddFields and EffectiveEditFields are the request keys an add
	// and an edit accept: the configured allowlist without the primary key,
	// timestamps, hidden and excluded fields and the fields the entity's
	// Accessible closes. They are empty for an action the scaffold does not
	// serve (see WritableActions).
	EffectiveAddFields  []string `json:"effectiveAddFields,omitempty"`
	EffectiveEditFields []string `json:"effectiveEditFields,omitempty"`
	// Writes are the write actions the scaffold's Writes names;
	// WritableActions those it really serves: named by Writes, with
	// Authorize or AllowPublicWrites, and for add and edit with at least one
	// effective field and the AssociationOptions every association the
	// fields write requires.
	Writes          []string `json:"writes,omitempty"`
	WritableActions []string `json:"writableActions,omitempty"`
	// MissingAssociationOptions are the aliases of the associations the
	// field allowlist of an otherwise enabled add or edit writes while the
	// scaffold has no AssociationOptions: the action answers 403.
	MissingAssociationOptions []string `json:"missingAssociationOptions,omitempty"`
	AllowPublicWrites         bool     `json:"allowPublicWrites,omitempty"`
	ReadAssociations          []string `json:"readAssociations,omitempty"`
	DeleteNoContent           bool     `json:"deleteNoContent,omitempty"`
	StrictJSON                bool     `json:"strictJSON,omitempty"`
	// HasDynamicFields reports that the fields served may differ from the
	// static description: custom fields are configured, or the controller
	// has a BeforeScaffold hook.
	HasDynamicFields bool `json:"hasDynamicFields,omitempty"`
	// OverriddenActions are the scaffold actions (and aliases) the
	// controller declares a method for, which the scaffold therefore does
	// not serve. Factory.Inspect fills it in.
	OverriddenActions []string `json:"overriddenActions,omitempty"`
}

// scaffoldActionNames are the action names a Scaffolder serves, aliases
// included.
var scaffoldActionNames = []string{"index", "list", "view", "add", "create", "edit", "update", "delete"}

// ScaffoldDescriber is optionally implemented by scaffolded controllers to
// expose declarative metadata for CLI inspection without hitting the database.
type ScaffoldDescriber interface {
	ScaffoldMetadata() (ScaffoldMetadata, bool)
}

// Info describes a registered controller, its declared action methods, and
// optional scaffold metadata.
type Info struct {
	Name     string            `json:"name"`
	Plugin   string            `json:"plugin,omitempty"`
	Prefix   string            `json:"prefix,omitempty"`
	Type     string            `json:"type"`
	Actions  []string          `json:"actions,omitempty"`
	Scaffold *ScaffoldMetadata `json:"scaffold,omitempty"`
}

// FactoryProvider is an optional interface implemented by applications that
// expose their controller Factory for inspection.
type FactoryProvider interface {
	ControllerFactory() *Factory
}

// Names returns the sorted names of all controllers registered on f.
func (f *Factory) Names() []string {
	if f == nil || len(f.controllers) == 0 {
		return nil
	}
	names := make([]string, 0, len(f.controllers))
	for name := range f.controllers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Inspect constructs each registered controller once and returns deterministic,
// sorted metadata describing its actions and any embedded scaffold config.
func (f *Factory) Inspect() []Info {
	names := f.Names()
	if len(names) == 0 {
		return nil
	}
	out := make([]Info, 0, len(names))
	for _, name := range names {
		if info, ok := f.InspectOne(name); ok {
			out = append(out, info)
		}
	}
	return out
}

// InspectOne constructs the controller registered under exactly name and
// returns the metadata Inspect reports for it. No other controller is
// constructed. It returns false when no controller is registered as name.
func (f *Factory) InspectOne(name string) (Info, bool) {
	if f == nil {
		return Info{}, false
	}
	ctor, ok := f.controllers[name]
	if !ok {
		return Info{}, false
	}
	plugin, rest, found := strings.Cut(name, ".")
	if !found {
		plugin = ""
		rest = name
	}
	prefix := ""
	if idx := strings.LastIndex(rest, "/"); idx >= 0 {
		prefix = rest[:idx]
	}
	info := Info{
		Name:   name,
		Plugin: plugin,
		Prefix: prefix,
	}
	if ctor == nil {
		return info, true
	}
	ctrl := ctor()
	if ctrl == nil {
		return info, true
	}
	info.Type = fmt.Sprintf("%T", ctrl)
	info.Actions = ActionNames(ctrl)
	sd, ok := ctrl.(ScaffoldDescriber)
	if !ok {
		return info, true
	}
	meta, hasMeta := sd.ScaffoldMetadata()
	if !hasMeta {
		return info, true
	}
	for _, action := range info.Actions {
		if slices.Contains(scaffoldActionNames, action) {
			meta.OverriddenActions = append(meta.OverriddenActions, action)
		}
	}
	if _, dynamic := ctrl.(interface {
		BeforeScaffold(ctx context.Context, action string) (bool, error)
	}); dynamic {
		meta.HasDynamicFields = true
	}
	info.Scaffold = &meta
	return info, true
}

// ActionNames returns the sorted list of routable action names declared on c.
func ActionNames(c Controller) []string {
	if c == nil {
		return nil
	}
	rv := reflect.ValueOf(c)
	rt := rv.Type()
	var actions []string
	for i := range rt.NumMethod() {
		m := rt.Method(i)
		if !m.IsExported() || m.Name == "" || m.Name[0] < 'A' || m.Name[0] > 'Z' {
			continue
		}
		action := strings.ToLower(m.Name[:1]) + m.Name[1:]
		if isFrameworkMethod(action) {
			continue
		}
		if isActionSignature(rv.Method(i).Type()) {
			actions = append(actions, action)
		}
	}
	slices.Sort(actions)
	return actions
}

func isFrameworkMethod(name string) bool {
	for _, fw := range frameworkMethods() {
		if strings.EqualFold(fw, name) {
			return true
		}
	}
	return false
}

// SetTemplates sets the templates the controllers render.
func (f *Factory) SetTemplates(t *view.Templates) *Factory {
	f.templates = t
	return f
}

// ControllerName returns the registered name the routing parameters lead
// to, ControllerFactory::getControllerClass, or false for a controller
// name that cannot be a class name: empty, containing `\`, `/` or `.`, or
// not starting with an upper-case letter.
func ControllerName(p *routing.Params) (string, bool) {
	c := p.Controller
	if c == "" || strings.ContainsAny(c, `\/.`) || c[0] < 'A' || c[0] > 'Z' {
		return "", false
	}
	name := c
	if p.Prefix != "" {
		name = p.Prefix + "/" + name
	}
	if p.Plugin != "" {
		name = p.Plugin + "." + name
	}
	return name, true
}

// Create makes the controller for the request's routing parameters and
// gives it the request and a new response.
func (f *Factory) Create(req *cakehttp.ServerRequest) (Controller, error) {
	p, ok := routing.RequestParams(req)
	if !ok {
		p = &routing.Params{}
	}
	name, ok := ControllerName(p)
	var newController func() Controller
	if ok {
		newController = f.controllers[name]
	}
	if newController == nil {
		return nil, &MissingControllerError{
			Controller: p.Controller, Plugin: p.Plugin, Prefix: p.Prefix, Ext: p.Named["_ext"],
		}
	}
	c := newController()
	b := c.baseController()
	b.self = c
	b.name = p.Controller
	b.plugin = p.Plugin
	b.request = req
	b.response = cakehttp.NewResponse()
	b.templates = f.templates
	b.initDefaultModelClass()
	if len(f.components) > 0 {
		reg := b.Components()
		for cname, factory := range f.components {
			reg.Register(cname, factory)
		}
	}
	if init, ok := c.(Initializer); ok {
		if err := init.Initialize(); err != nil {
			return nil, err
		}
	}
	b.ensureSubscribed()
	return c, nil
}

// Handle creates the controller, calls the action with the passed
// arguments, and returns the controller's response.
func (f *Factory) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	c, err := f.Create(req)
	if err != nil {
		return nil, err
	}
	return Invoke(req.Context(), c)
}

// BeforeFilterer is a controller with a BeforeFilter method, which Invoke
// calls before every action: CakePHP's Controller::beforeFilter, run by
// the Controller.initialize event of startupProcess. Returning an error
// ends the request with that error; redirecting (Redirect) ends it with
// the redirect. Either way the action is not called.
type BeforeFilterer interface {
	Controller
	BeforeFilter(ctx context.Context) error
}

// Scaffolder serves the actions a controller does not define, CakePHP 2's
// Controller::$scaffold: when the request names an action the
// controller lacks, Invoke calls ScaffoldAction with the controller, its
// BaseController, the action and the passed arguments instead of
// failing, as invokeAction
// handed a MissingActionException to Scaffold. ScaffoldAction answers
// false for an action it does not serve either, and Invoke then returns
// the *MissingActionError. A scaffolded controller embeds the
// scaffold.Scaffold that implements this; an action the controller
// defines always wins. The controller itself is passed so that the
// scaffold can call the hooks it implements (scaffold.BeforeScaffolder
// and the others), which are never actions.
type Scaffolder interface {
	ScaffoldAction(ctx context.Context, c Controller, base *BaseController, action string, pass []string) (bool, error)
}

// Invoke runs controller-level middleware, then the controller's startup
// process (Controller.initialize and Controller.startup), calls the action
// named by the request with the passed arguments (or hands an action the
// controller lacks to its Scaffolder), auto-renders if enabled, runs the
// shutdown process (Controller.shutdown), and returns the controller's
// response.
func Invoke(ctx context.Context, c Controller) (*cakehttp.Response, error) {
	b := c.baseController()
	if b.self == nil {
		b.self = c
	}
	b.ensureSubscribed()

	if middlewares := b.Middlewares(); len(middlewares) > 0 {
		q := cakehttp.NewMiddlewareQueue(middlewares...)
		return q.RunContext(ctx, b.request, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			b.SetRequest(req)
			return invokeCore(ctx, c)
		}))
	}
	return invokeCore(ctx, c)
}

func invokeCore(ctx context.Context, c Controller) (*cakehttp.Response, error) {
	b := c.baseController()
	if sp, ok := c.(StartupProcessor); ok {
		resp, err := sp.StartupProcess(ctx)
		if err != nil {
			return nil, err
		}
		if resp != nil {
			return resp, nil
		}
	}

	p, ok := routing.RequestParams(b.request)
	if !ok {
		p = &routing.Params{}
	}
	action, err := GetAction(c, p.Action)
	if s, ok := c.(Scaffolder); ok && err != nil {
		handled, serr := s.ScaffoldAction(ctx, c, b, p.Action, p.Pass)
		if serr != nil {
			return nil, serr
		}
		if handled {
			return finishShutdown(ctx, c, b)
		}
	}
	if err != nil {
		return nil, err
	}
	args, err := actionArgs(b.name, p.Action, action.Type(), p.Pass)
	if err != nil {
		return nil, err
	}
	in := append([]reflect.Value{reflect.ValueOf(ctx)}, args...)
	if out := action.Call(in); !out[0].IsNil() {
		return nil, out[0].Interface().(error)
	}
	if b.IsAutoRenderEnabled() {
		if err := b.Render(ctx, ""); err != nil {
			return nil, err
		}
	}
	return finishShutdown(ctx, c, b)
}

func finishShutdown(ctx context.Context, c Controller, b *BaseController) (*cakehttp.Response, error) {
	if sp, ok := c.(ShutdownProcessor); ok {
		resp, err := sp.ShutdownProcess(ctx)
		if err != nil {
			return nil, err
		}
		if resp != nil {
			return resp, nil
		}
	}
	return b.response, nil
}

var (
	contextType = reflect.TypeFor[context.Context]()
	errorType   = reflect.TypeFor[error]()
	// frameworkMethods are the names of BaseController's methods and of
	// the lifecycle hooks (Initialize, BeforeFilter, BeforeRender,
	// BeforeRedirect, AfterFilter, StartupProcess, ShutdownProcess, and the
	// scaffold's BeforeScaffold, AfterScaffoldSave, AfterScaffoldSaveError
	// and ScaffoldError), which are never actions: in CakePHP they are all
	// methods of the base Controller.
	frameworkMethods = sync.OnceValue(func() []string {
		t := reflect.TypeFor[*BaseController]()
		names := make([]string, t.NumMethod(), t.NumMethod()+11)
		for i := range names {
			names[i] = t.Method(i).Name
		}
		return append(names,
			"Initialize",
			"BeforeFilter",
			"BeforeRender",
			"BeforeRedirect",
			"AfterFilter",
			"StartupProcess",
			"ShutdownProcess",
			"BeforeScaffold",
			"AfterScaffoldSave",
			"AfterScaffoldSaveError",
			"ScaffoldError",
		)
	})
)

// IsAction reports whether action names an action of c, Controller::isAction:
// a method of c that BaseController does not have (compared without
// regard to case, as PHP's method_exists does), named as the action with
// its first letter upper-cased (the action must start with a lower-case
// letter: the comparison is case-sensitive), and with the signature of an
// action: a context.Context, then parameters of a type a passed argument
// converts to (string, int, float64, bool, []string; the last may be
// variadic), returning an error.
func IsAction(c Controller, action string) bool {
	_, ok := actionMethod(c, action)
	return ok
}

// GetAction returns the action's method value, or a *MissingActionError.
func GetAction(c Controller, action string) (reflect.Value, error) {
	m, ok := actionMethod(c, action)
	if !ok {
		b := c.baseController()
		prefix := ""
		if b.request != nil {
			if p, ok := routing.RequestParams(b.request); ok {
				prefix = p.Prefix
			}
		}
		return reflect.Value{}, &MissingActionError{
			Controller: b.name + "Controller", Action: action, Prefix: prefix, Plugin: b.plugin,
		}
	}
	return m, nil
}

func actionMethod(c Controller, action string) (reflect.Value, bool) {
	if action == "" || action[0] < 'a' || action[0] > 'z' || isFrameworkMethod(action) {
		return reflect.Value{}, false
	}
	m := reflect.ValueOf(c).MethodByName(strings.ToUpper(action[:1]) + action[1:])
	if !m.IsValid() || !isActionSignature(m.Type()) {
		return reflect.Value{}, false
	}
	return m, true
}

func isActionSignature(t reflect.Type) bool {
	if t.NumIn() < 1 || t.In(0) != contextType || t.NumOut() != 1 || t.Out(0) != errorType {
		return false
	}
	for i := 1; i < t.NumIn(); i++ {
		pt := t.In(i)
		if t.IsVariadic() && i == t.NumIn()-1 {
			pt = pt.Elem()
		}
		if !convertible(pt) {
			return false
		}
	}
	return true
}

func convertible(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Int, reflect.Float64, reflect.Bool:
		return true
	case reflect.Slice:
		return t.Elem().Kind() == reflect.String
	default:
		return false
	}
}

// actionArgs converts the passed arguments to the action's parameters,
// ControllerFactory::getActionArgs. Arguments left over go to a variadic
// parameter, and are dropped otherwise; a missing one is an error.
func actionArgs(controller, action string, t reflect.Type, pass []string) ([]reflect.Value, error) {
	var args []reflect.Value
	n := t.NumIn()
	for i := 1; i < n; i++ {
		pt := t.In(i)
		if t.IsVariadic() && i == n-1 {
			for _, a := range pass {
				v, err := coerce(a, pt.Elem(), i, controller, action)
				if err != nil {
					return nil, err
				}
				args = append(args, v)
			}
			return args, nil
		}
		if len(pass) == 0 {
			return nil, &InvalidParameterError{Message: fmt.Sprintf(
				"Missing passed parameter for argument %d in action `%s::%s()`.", i, controller, action)}
		}
		v, err := coerce(pass[0], pt, i, controller, action)
		if err != nil {
			return nil, err
		}
		pass = pass[1:]
		args = append(args, v)
	}
	return args, nil
}

// coerce converts a passed argument as CakePHP's coerceStringToType does.
func coerce(arg string, t reflect.Type, pos int, controller, action string) (reflect.Value, error) {
	v := reflect.New(t).Elem()
	ok := true
	switch t.Kind() {
	case reflect.String:
		v.SetString(arg)
	case reflect.Int:
		var n int64
		n, ok = toInt(arg)
		if ok && v.OverflowInt(n) {
			ok = false
		}
		if ok {
			v.SetInt(n)
		}
	case reflect.Float64:
		var f float64
		f, ok = toFloat(arg)
		v.SetFloat(f)
	case reflect.Bool:
		switch arg {
		case "1":
			v.SetBool(true)
		case "0":
		default:
			ok = false
		}
	default: // []string
		parts := []string{}
		if arg != "" {
			parts = strings.Split(arg, ",")
		}
		v.Set(reflect.ValueOf(parts))
	}
	if !ok {
		return reflect.Value{}, &InvalidParameterError{Message: fmt.Sprintf(
			"Unable to coerce `%s` to `%s` for argument %d in action `%s::%s()`.", arg, phpTypeName(t), pos, controller, action)}
	}
	return v, nil
}

func phpTypeName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Int:
		return "int"
	case reflect.Float64:
		return "float"
	default:
		return t.String()
	}
}

// phpTrimSet is what PHP's trim() removes.
const phpTrimSet = " \t\n\r\x00\x0B"

var (
	leadingZeros = regexp.MustCompile(`^0+[^0]`)
	phpInt       = regexp.MustCompile(`^[+-]?(?:0|[1-9][0-9]*)$`)
	phpFloat     = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
)

// toInt ports Cake\Core\toInt for a string: leading zeros are dropped, then
// the value must be a decimal integer in range.
func toInt(s string) (int64, bool) {
	s = strings.Trim(s, phpTrimSet)
	if leadingZeros.MatchString(s) {
		s = strings.TrimLeft(s, "0")
	}
	if !phpInt.MatchString(s) {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n == -1<<63 {
		return 0, false
	}
	return n, true
}

// toFloat ports Cake\Core\toFloat for a string.
func toFloat(s string) (float64, bool) {
	s = strings.Trim(s, phpTrimSet)
	if leadingZeros.MatchString(s) {
		s = strings.TrimLeft(s, "0")
	}
	if !phpFloat.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
