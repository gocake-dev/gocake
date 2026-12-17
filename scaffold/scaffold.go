// Package scaffold brings back CakePHP 2's dynamic scaffolding
// (Controller/Scaffold.php and View/ScaffoldView.php), which CakePHP 3
// removed: a controller that embeds a *Scaffold gets index, view, add,
// edit and delete pages at request time, built from its table's schema,
// with no action methods and no templates in the application.
//
//	type CategoriesController struct {
//		controller.BaseController
//		*scaffold.Scaffold[model.Category]
//	}
//
//	factory.Register("Categories", func() controller.Controller {
//		return &CategoriesController{Scaffold: scaffold.New(tables.Categories.Table)}
//	})
//
// An action method the controller defines wins over the scaffold's. The
// pages are templates that ship embedded in this package
// (Scaffolds/index, form and view); an application overrides them per
// controller with <Controller>/scaffold.<page>.html, or for every
// controller with Scaffolds/<page>.html.
package scaffold

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

//go:embed templates
var embedded embed.FS

// Templates are the scaffold's own page templates: Scaffolds/index.html,
// Scaffolds/form.html (add and edit) and Scaffolds/view.html. The
// package adds them to the view's core templates when it is imported.
var Templates fs.FS = mustSub(embedded, "templates")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func init() { view.AddCoreTemplates(Templates) }

// ErrNilScaffold is returned when a controller embeds a nil *Scaffold:
// its constructor forgot scaffold.New.
var ErrNilScaffold = errors.New("scaffold: the controller's *Scaffold is nil; set it with scaffold.New")

// formExcluded are the fields the form leaves out besides the primary
// key, as Scaffolds/form.ctp passes them to FormHelper::inputs.
var formExcluded = []string{"created", "modified", "updated"}

// Scaffold serves the scaffolded actions of the controller that embeds
// it, from the table of entities E. It implements controller.Scaffolder.
// A Scaffold keeps no request state, so one may serve many requests.
type Scaffold[E any] struct {
	table *orm.Table[E]
	// primaryKey is the table's one primary key column: a scaffold's URLs
	// address a record by one key, as CakePHP 2's did.
	primaryKey string
	// Paginate are the settings of the index's page, the controller's
	// $paginate that CakePHP 2's scaffold index paginated with: a default
	// Order, a Limit. The zero value is the paginator's defaults.
	Paginate paging.Settings
	// Prefixes are the routing prefixes of the controllers of associated
	// tables, by controller name ("Suppliers": "Admin"; "" for none), for
	// the links to their pages. A controller that is not listed is looked
	// for under the current request's prefix, then under none. Links to
	// a controller no route reaches are left out.
	Prefixes map[string]string
	// IndexFields, ViewFields, FormFields, AddFields and EditFields optionally
	// choose the columns shown on index, view and add/edit pages (in the given
	// order). AddFields and EditFields override FormFields for their respective
	// actions when non-empty. When empty, all visible table columns are shown
	// except ExcludeFields (and the primary key / timestamps on forms).
	// BeforeScaffold still runs afterwards and may override scaffoldFields per
	// request.
	IndexFields   []string
	ViewFields    []string
	FormFields    []string
	AddFields     []string
	EditFields    []string
	ExcludeFields []string
	// FieldOptions supplies extra FormHelper.Control options per column
	// name on add/edit forms, for example:
	//
	//	FieldOptions: map[string][]any{
	//		"stage": {"options", []view.Option{{Value: "lead", Text: "Lead"}}},
	//	}
	FieldOptions map[string][]any
	// RelatedFields optionally chooses which columns each Related table on
	// the view page shows, keyed by association alias ("Deals") or target
	// controller name ("deals"). When not set for an association, the
	// redundant parent FK and framework timestamp columns (created,
	// modified, updated) are omitted by default.
	RelatedFields map[string][]string
	// FieldFormatters optionally overrides how a column's value is formatted
	// for display in index, view, and related tables.
	FieldFormatters map[string]func(any) string
	// ScopeQuery optionally restricts or modifies the ORM query on index
	// (for example, applying authorization.Service.ApplyScope or tenant
	// filtering). Returning a non-nil error aborts the action with that error.
	ScopeQuery func(ctx context.Context, c controller.Controller, q *orm.Query[E]) (*orm.Query[E], error)
	// Authorize optionally checks permission before completing an action
	// ("index", "view", "add", "edit", "delete"). For "view", "edit", and
	// "delete", entity is the loaded record; for "add", entity is the new
	// entity (checked on GET before rendering and on POST before saving);
	// for "index", entity is nil. Returning a non-nil error (such as
	// authorization.ForbiddenError) aborts the action before rendering or
	// mutating the database.
	Authorize func(ctx context.Context, c controller.Controller, action string, entity *E) error
	// BeforeMarshal optionally mutates the request data map on add and edit
	// POST/PUT/PATCH before NewEntity/PatchEntity and validation run. Use it
	// to inject server-owned fields (such as organization_id, requester_id, or
	// default status) even when those fields are omitted from FormFields/AddFields.
	BeforeMarshal func(ctx context.Context, ctrl controller.Controller, action string, data map[string]any) error
	// AfterSave optionally runs after a successful Table.Save on add and edit
	// with the saved *E (including its generated primary key), before any
	// redirect or JSON response is written.
	AfterSave func(ctx context.Context, ctrl controller.Controller, action string, entity *E) error
	// AssociationOptions optionally supplies scoped select options for a
	// BelongsTo or BelongsToMany association (keyed by association alias, e.g.
	// "Assignees", "Tags"). Returning a non-nil slice both scopes the form
	// dropdown AND validates submitted foreign keys / _ids against that slice
	// so cross-tenant IDs cannot be submitted. Returning (nil, nil) falls back
	// to the target table's unscoped FindList.
	AssociationOptions func(ctx context.Context, ctrl controller.Controller, assoc string) ([]view.Option, error)
	// Filters declares optional query-string filters rendered as a Bootstrap
	// filter bar on the index page and applied as validated WHERE clauses on
	// both HTML and JSON index requests.
	Filters []Filter
	// CustomFields optionally declares custom field definitions managed in
	// CustomFieldsColumn (default "custom_fields"). When empty, Scaffold
	// automatically discovers definitions from any *orm.CustomFieldsBehavior
	// attached to the table.
	CustomFields []orm.CustomFieldDef
	// CustomFieldsFunc optionally resolves custom field definitions per
	// request (for example, per-tenant definitions).
	CustomFieldsFunc func(ctx context.Context, ctrl controller.Controller) ([]orm.CustomFieldDef, error)
	// CustomFieldsColumn overrides the JSON column name when CustomFields or
	// CustomFieldsFunc is used without an orm.CustomFieldsBehavior (default
	// "custom_fields").
	CustomFieldsColumn string
	// ExportCSV enables opt-in RFC 4180 CSV export on GET /<controller>?format=csv
	// (or Accept: text/csv), honoring Authorize("index"), ScopeQuery, Filters,
	// deterministic ordering, IndexFields, and FieldFormatters.
	ExportCSV bool
	// ExportCSVMaxRows caps the number of rows exported in a single CSV
	// response (defaults to DefaultExportCSVMaxRows = 10000).
	ExportCSVMaxRows int
	// ExportCSVAllowFormulas disables leading formula-character neutralization
	// ('=', '+', '-', '@', '\t', '\r') when true. By default (false), formula
	// triggers are prefixed with a single quote.
	ExportCSVAllowFormulas bool
	// JSON forces JSON REST API responses for all requests regardless of the
	// Accept header or route extension. When false, Scaffold still serves JSON
	// automatically when the request prefers application/json or uses the .json
	// extension.
	JSON bool
}

// New returns the scaffold of table. A nil table, or one whose primary
// key has several columns, is a programming error and panics.
func New[E any](table *orm.Table[E]) *Scaffold[E] {
	if table == nil {
		panic("scaffold: New with a nil table")
	}
	key := table.PrimaryKey()
	if len(key) != 1 {
		panic(fmt.Sprintf("scaffold: the table %s has the composite primary key %q; a scaffold addresses a record by one key column", table.Alias(), key))
	}
	return &Scaffold[E]{table: table, primaryKey: key[0]}
}

// NewAPI returns a JSON REST API scaffold of table (New(table) with JSON: true).
func NewAPI[E any](table *orm.Table[E]) *Scaffold[E] {
	s := New(table)
	s.JSON = true
	return s
}

// ScaffoldMetadata returns static inspection metadata describing s without
// querying the database. It returns false when s is nil.
func (s *Scaffold[E]) ScaffoldMetadata() (controller.ScaffoldMetadata, bool) {
	if s == nil {
		return controller.ScaffoldMetadata{}, false
	}
	meta := controller.ScaffoldMetadata{
		PrimaryKey:            s.primaryKey,
		JSON:                  s.JSON,
		Actions:               []string{"add", "delete", "edit", "index", "view"},
		IndexFields:           slices.Clone(s.IndexFields),
		ViewFields:            slices.Clone(s.ViewFields),
		FormFields:            slices.Clone(s.FormFields),
		AddFields:             slices.Clone(s.AddFields),
		EditFields:            slices.Clone(s.EditFields),
		ExcludeFields:         slices.Clone(s.ExcludeFields),
		HasScopeQuery:         s.ScopeQuery != nil,
		HasAuthorize:          s.Authorize != nil,
		HasBeforeMarshal:      s.BeforeMarshal != nil,
		HasAfterSave:          s.AfterSave != nil,
		HasAssociationOptions: s.AssociationOptions != nil,
	}
	if s.table != nil {
		meta.TableAlias = s.table.Alias()
		meta.TableName = s.table.TableName()
	}
	if len(s.Prefixes) > 0 {
		meta.Prefixes = maps.Clone(s.Prefixes)
	}
	if len(s.Filters) > 0 {
		meta.Filters = make([]controller.ScaffoldFilterMetadata, 0, len(s.Filters))
		for _, f := range s.Filters {
			param := f.Param
			if param == "" {
				param = f.Field
			}
			mode := f.Mode
			if mode == "" {
				mode = FilterExact
			}
			meta.Filters = append(meta.Filters, controller.ScaffoldFilterMetadata{
				Field: f.Field,
				Param: param,
				Mode:  mode,
			})
		}
		slices.SortFunc(meta.Filters, func(a, b controller.ScaffoldFilterMetadata) int {
			return strings.Compare(a.Field, b.Field)
		})
	}
	return meta, true
}

// OptionsFromList converts []orm.ListEntry (from Query.List or Table.FindList)
// into a non-nil []view.Option for AssociationOptions or Filter.Options.
func OptionsFromList(entries []orm.ListEntry) []view.Option {
	out := make([]view.Option, len(entries))
	for i, e := range entries {
		out[i] = view.Option{Value: display(e.Key), Text: display(e.Value)}
	}
	return out
}

// Filter modes for declarative index filters.
const (
	// FilterExact matches column = value (default when Filter.Mode is empty).
	FilterExact = "exact"
	// FilterSearch matches column LIKE '%value%'.
	FilterSearch = "search"
)

// Filter declares one query-string filter on the scaffold index action.
type Filter struct {
	// Field is the table column to filter on (must be a visible table column).
	Field string
	// Param is the query parameter name; defaults to Field when empty.
	Param string
	// Label is the filter control label / placeholder; defaults to humanized Field/Param.
	Label string
	// Mode is FilterExact ("exact", default) or FilterSearch ("search").
	Mode string
	// Options restricts FilterExact to an allowlist of values and renders a
	// <select> dropdown in the index filter bar.
	Options []view.Option
	// OptionsFunc optionally computes Options per request (for example,
	// tenant-scoped options).
	OptionsFunc func(ctx context.Context, ctrl controller.Controller) ([]view.Option, error)
}

// FilterControl is one prepared filter control exposed to Scaffolds/index.html
// in the scaffoldFilters view variable.
type FilterControl struct {
	Field   string
	Param   string
	Label   string
	Mode    string
	Value   string
	Options []view.Option
}

type jsonPaging struct {
	Page       int  `json:"page"`
	PerPage    int  `json:"per_page"`
	Count      int  `json:"count"`
	TotalCount int  `json:"total_count"`
	PageCount  int  `json:"page_count"`
	HasPrev    bool `json:"has_prev"`
	HasNext    bool `json:"has_next"`
}

var _ controller.Scaffolder = (*Scaffold[struct{}])(nil)

// Field is one column of a record as a scaffold page shows it.
type Field struct {
	// Name is the column ("supplier_id"), Label its humanized name
	// ("Supplier Id"), Value its value as text ("" for NULL). A belongsTo
	// foreign key is labelled with the association ("Supplier") and its
	// Value is the related record's display field, linked by URL to that
	// record's scaffold view.
	Name, Label, Value string
	URL                string
}

// Record is one entity as the scaffold pages show it: the entity
// itself, its primary key as text, its fields in the table's column
// order, and the URLs of its view, edit and delete actions.
type Record struct {
	Entity                      any
	Key                         string
	Fields                      []Field
	ViewURL, EditURL, DeleteURL string
}

// Input is one control of the scaffold form: the column, the input type
// its column type asks for ("" lets the FormHelper guess from the name),
// schema-derived HTML5 constraints (Required, MaxLength), and any extra
// FormHelper.Control options from Scaffold.FieldOptions.
type Input struct {
	Field, Type string
	// Required emits the HTML5 required attribute for NOT NULL non-boolean
	// columns unless overridden in Options.
	Required bool
	// MaxLength emits HTML5 maxlength for bounded string/char columns
	// unless overridden in Options.
	MaxLength int
	// Options are extra name/value options passed to FormHelper.Control.
	Options []any
	// step is set for decimal and float columns.
	step bool
	// formattedValue carries a scale-formatted decimal value for GET forms.
	formattedValue string
}

// Control writes the input with the form helper, FormHelper::control
// with the type, any step for numbers that are not integers, HTML5
// constraints, and any per-field Options:
//
//	{{range .scaffoldInputs}}{{.Control (form)}}{{end}}
func (in Input) Control(form *view.FormHelper) (template.HTML, error) {
	var opts []any
	hasType, hasOptions := hasInputOpt(in.Options, "type"), hasInputOpt(in.Options, "options")
	hasStep := hasInputOpt(in.Options, "step")
	if !hasType && !hasOptions && in.Type != "" {
		opts = append(opts, "type", in.Type)
	}
	if !hasType && !hasOptions && !hasStep && in.Type == "number" && in.step {
		opts = append(opts, "step", "any")
	}
	if in.formattedValue != "" && !hasOptions && !hasInputOpt(in.Options, "value") {
		opts = append(opts, "value", in.formattedValue)
	}
	if in.Required && !hasInputOpt(in.Options, "required") {
		opts = append(opts, "required", true)
	}
	if in.MaxLength > 0 && !hasOptions && !hasInputOpt(in.Options, "maxlength") {
		effType := in.Type
		if t, ok := inputOptString(in.Options, "type"); ok {
			effType = t
		}
		if allowsMaxLength(effType) {
			opts = append(opts, "maxlength", strconv.Itoa(in.MaxLength))
		}
	}
	opts = append(opts, in.Options...)
	return form.Control(in.Field, opts...)
}

func hasInputOpt(opts []any, name string) bool {
	for i := 0; i+1 < len(opts); i += 2 {
		if k, ok := opts[i].(string); ok && k == name {
			return true
		}
	}
	return false
}

func inputOptString(opts []any, name string) (string, bool) {
	for i := 0; i+1 < len(opts); i += 2 {
		if k, ok := opts[i].(string); ok && k == name {
			s, ok := opts[i+1].(string)
			return s, ok
		}
	}
	return "", false
}

func allowsMaxLength(kind string) bool {
	switch kind {
	case "", "text", "search", "email", "url", "tel", "password", "textarea":
		return true
	default:
		return false
	}
}

// AssociationInfo is one association of the scaffolded table as the
// pages see it, an entry of Scaffold::_associations.
type AssociationInfo struct {
	// Alias is the association's name ("Suppliers"), Property the entity
	// field holding its records ("supplier").
	Alias, Property string
	// PrimaryKey and DisplayField are the target table's.
	PrimaryKey, DisplayField string
	// ForeignKey is the association's foreign key column (see
	// orm.Association.ForeignKey; a scaffold refuses a composite one).
	ForeignKey string
	// Controller is the target's controller, the target table's alias
	// pluralized and underscored ("stock_movements"), whatever the
	// association is called. URL and AddURL are the paths of its
	// index and add actions ("/stock-movements", "/stock-movements/add"),
	// reverse routed (see Scaffold.Prefixes); both are "" when no route
	// reaches the controller.
	Controller, URL, AddURL string
	// Plugin is the plugin of the target table, from its registry alias
	// ("TestPlugin.Comments") underscored ("test_plugin"), as CakePHP 2's
	// pluginSplit of the association's className; "" for an application
	// table. URL and AddURL route to that plugin's controller.
	Plugin string
	// With is the junction table's alias, for belongsToMany only.
	With string
}

// Related is the "Related ..." section of the view page for a hasOne,
// hasMany or belongsToMany association: the target's columns and the
// records of the viewed entity, with links to their scaffold pages.
type Related struct {
	AssociationInfo
	// Type is "hasOne", "hasMany" or "hasAndBelongsToMany".
	Type string
	// Title is the humanized controller ("Stock Movements"), Singular
	// the humanized singular alias ("Stock Movement").
	Title, Singular string
	// Labels are the humanized column names, the table's head.
	Labels  []string
	Records []Record
}

// cake2Types are CakePHP 2's names of the association kinds, the keys of
// the associations view variable, in the order Scaffold lists them.
var cake2Types = []struct {
	kind orm.AssociationType
	name string
}{
	{orm.ManyToOne, "belongsTo"},
	{orm.OneToOne, "hasOne"},
	{orm.OneToMany, "hasMany"},
	{orm.ManyToMany, "hasAndBelongsToMany"},
}

// association is an association with what this request knows of it.
type association struct {
	orm.Association
	info AssociationInfo
	kind string
	link linker
}

// linker reverse routes the actions of one controller with URLFor: u
// holds the controller and its prefix. The zero linker, for a controller
// no route reaches, links nowhere.
type linker struct {
	req *cakehttp.ServerRequest
	u   routing.URLArray
}

// url is the path of the action with the passed arguments, Router::url
// with array('controller' => ..., 'action' => ..., ...); "" when no route
// matches.
func (l linker) url(action string, pass ...string) string {
	out, _ := l.urlE(action, pass...)
	return out
}

// urlE preserves routing errors when preparing records. A zero linker
// deliberately omits links to controllers without routes.
func (l linker) urlE(action string, pass ...string) (string, error) {
	if l.req == nil {
		return "", nil
	}
	u := l.u
	u.Action, u.Pass = action, pass
	return routing.URLFor(l.req, u)
}

// selfLinker links to the scaffolded controller itself, under the current
// prefix as array('action' => ...) does. No route to its index is an
// error, as CakePHP's MissingRouteException.
func selfLinker(c *controller.BaseController) (linker, string, error) {
	l := linker{req: c.Request(), u: routing.URLArray{Controller: c.Name()}}
	u := l.u
	u.Action = "index"
	index, err := routing.URLFor(l.req, u)
	return l, index, err
}

// targetLinker links to the controller named name, of plugin ("" for
// the application), of an associated table: under its prefix in Scaffold.Prefixes, otherwise under the current
// prefix (CakePHP 2's Router::url persists it) or, when no route is
// there, under none. The first whose index a route reaches is taken.
func (s *Scaffold[E]) targetLinker(req *cakehttp.ServerRequest, plugin, name string) linker {
	var candidates []routing.URLArray
	if prefix, ok := s.Prefixes[name]; ok {
		candidates = append(candidates, routing.URLArray{Plugin: plugin, Controller: name, Prefix: prefix, NoPrefix: prefix == ""})
	} else {
		candidates = append(candidates, routing.URLArray{Plugin: plugin, Controller: name}, routing.URLArray{Plugin: plugin, Controller: name, NoPrefix: true})
	}
	for _, u := range candidates {
		if l := (linker{req: req, u: u}); l.url("index") != "" {
			return l
		}
	}
	return linker{}
}

// BeforeScaffolder is a scaffolded controller with a BeforeScaffold
// hook, CakePHP 2's Controller::beforeScaffold. The scaffold calls it
// after setting the page's variables and before serving action ("index",
// "view", "add", "edit" or "delete", whatever name the request used):
// false denies the action, which then goes to ScaffoldError. The hook may
// change the view variables, scaffoldFields above all, to choose the
// columns the pages show. Without the hook every action is allowed.
type BeforeScaffolder interface {
	BeforeScaffold(ctx context.Context, action string) (bool, error)
}

// AfterScaffoldSaver is a scaffolded controller with an AfterScaffoldSave
// hook, Controller::afterScaffoldSave, called after add or edit saved the
// entity. True (the default without the hook) flashes the success message
// and redirects to the index; false calls AfterScaffoldSaveError instead.
type AfterScaffoldSaver interface {
	AfterScaffoldSave(ctx context.Context, action string) (bool, error)
}

// AfterScaffoldSaveErrorer is a scaffolded controller with an
// AfterScaffoldSaveError hook, Controller::afterScaffoldSaveError, called
// when AfterScaffoldSave returned false. Its error ends the request; when
// it neither rendered nor redirected, the controller's own template for
// the action is rendered, or without one the scaffold's form with the
// saved entity, as CakePHP 2's dispatcher rendered the ScaffoldView.
type AfterScaffoldSaveErrorer interface {
	AfterScaffoldSaveError(ctx context.Context, action string) error
}

// ScaffoldErrorer is a scaffolded controller with a ScaffoldError hook,
// Controller::scaffoldError, called when BeforeScaffold denied action.
// False (the default without the hook) renders the scaffold's error page
// (<Controller>/scaffold.error, Scaffolds/error or
// Errors/scaffold_error); true means the controller handled it: when it
// neither rendered nor redirected, the controller's own template for the
// action is rendered, or without one the scaffold's page (an empty form
// for add and edit).
type ScaffoldErrorer interface {
	ScaffoldError(ctx context.Context, action string) (bool, error)
}

// request is what one scaffolded request knows: Scaffold's constructor
// state in CakePHP 2.
type request struct {
	ctrl   controller.Controller
	c      *controller.BaseController
	action string
	// requested is the action's name as the request gave it ("update").
	requested string
	pass      []string
	columns   []schema.Column
	// fields are the columns the pages show, those named by the
	// scaffoldFields variable after BeforeScaffold, in its order, without
	// the entity's hidden fields.
	fields         []schema.Column
	fieldNames     []string
	hidden         []string
	baseURL        string
	self           linker
	modelKey       string
	modelName      string
	assocs         []association
	json           bool
	assocOpts      map[string][]view.Option
	customCol      string
	customDefs     []orm.CustomFieldDef
	customBehavior *orm.CustomFieldsBehavior
}

// ScaffoldAction serves action for the controller c with the passed
// arguments, Scaffold::_scaffold: index (or list), view, add (or
// create), edit (or update) and delete. Any other action is not served
// (false), and the controller's MissingActionError stands. The view
// variables are CakePHP 2's (modelClass, primaryKey, singularVar,
// pluralVar, singularHumanName, pluralHumanName, scaffoldFields,
// title_for_layout) plus the entity or paginated entities under
// singularVar or pluralVar and the prepared scaffoldRecord(s),
// scaffoldInputs, scaffoldURL and scaffoldAction. The hooks ctrl
// implements (BeforeScaffolder, AfterScaffoldSaver,
// AfterScaffoldSaveErrorer, ScaffoldErrorer) are called as CakePHP 2's
// Scaffold calls the controller's.
func (s *Scaffold[E]) ScaffoldAction(ctx context.Context, ctrl controller.Controller, c *controller.BaseController, action string, pass []string) (bool, error) {
	if s == nil {
		return false, ErrNilScaffold
	}
	requested := action
	var serve func(context.Context, *request) error
	switch action {
	case "index", "list":
		action, serve = "index", s.index
	case "view":
		serve = s.view
	case "add", "create":
		action, serve = "add", s.add
	case "edit", "update":
		action, serve = "edit", s.edit
	case "delete":
		serve = s.delete
	default:
		return false, nil
	}
	r, err := s.newRequest(ctx, c, requested, action, pass)
	if err != nil {
		return true, err
	}
	r.ctrl = ctrl
	if r.customCol, r.customDefs, r.customBehavior, err = s.resolveCustomFields(ctx, r); err != nil {
		return true, err
	}
	allowed := true
	if h, ok := ctrl.(BeforeScaffolder); ok {
		if allowed, err = h.BeforeScaffold(ctx, action); err != nil {
			return true, err
		}
	}
	if err := r.chooseFields(); err != nil {
		return true, err
	}
	if !allowed {
		return true, s.scaffoldError(ctx, r)
	}
	return true, serve(ctx, r)
}

// chooseFields validates and snapshots scaffoldFields, keeping columns in
// its order: all of them unless BeforeScaffold chose others. Names that
// are not columns, and the entity's hidden fields, are left out.
func (r *request) chooseFields() error {
	names, ok := r.c.ViewBuilder().Var("scaffoldFields").([]string)
	if !ok {
		return fmt.Errorf("scaffold: scaffoldFields must be []string, not %T", r.c.ViewBuilder().Var("scaffoldFields"))
	}
	r.fieldNames = slices.Clone(names)
	var out []schema.Column
	for _, name := range names {
		for _, col := range r.columns {
			if col.Name == name && !slices.Contains(r.hidden, name) {
				out = append(out, col)
				break
			}
		}
	}
	r.fields = out
	return nil
}

// scaffoldError is the denied action: the controller's ScaffoldError,
// and unless it handled the action, the scaffold's error page
// (Scaffold::_scaffoldError).
func (s *Scaffold[E]) scaffoldError(ctx context.Context, r *request) error {
	handled := false
	if h, ok := r.ctrl.(ScaffoldErrorer); ok {
		var err error
		if handled, err = h.ScaffoldError(ctx, r.action); err != nil {
			return err
		}
	}
	if !handled {
		return s.render(ctx, r, "error")
	}
	return s.autoRender(ctx, r, nil)
}

// autoRender renders the page when a hook that took over the request
// neither rendered nor redirected, as CakePHP 2's dispatcher rendered a
// controller whose autoRender was still on with the ScaffoldView: the
// controller's own template for the action when it has one (or the one
// the hook chose), otherwise the scaffold's page, the form (of entity,
// or an empty one) for add and edit.
func (s *Scaffold[E]) autoRender(ctx context.Context, r *request, entity *E) error {
	if !r.c.IsAutoRenderEnabled() {
		return nil
	}
	if r.ownTemplate() {
		return r.c.Render(ctx, "")
	}
	switch r.action {
	case "add", "edit":
		if entity == nil {
			entity = new(E)
		}
		return s.form(ctx, r, entity)
	}
	return s.render(ctx, r, r.action)
}

// ownTemplate reports whether the controller has a template of its own
// for the request: one a hook chose, or <TemplatePath>/<action> under the
// action's requested name.
func (r *request) ownTemplate() bool {
	b := r.c.ViewBuilder()
	if b.Template() != "" {
		return true
	}
	templates := r.c.Templates()
	if templates == nil {
		return false
	}
	path := b.TemplatePath()
	if path == "" {
		path = r.c.TemplatePath()
	}
	return templates.HasTemplateFor(b.Theme(), b.Plugin(), path+"/"+r.requested)
}

// newRequest reads the table's columns and sets the view variables that
// Scaffold::__construct sets for every action; the title names the
// action as requested ("Update"), the rest the action served ("edit").
func (s *Scaffold[E]) newRequest(ctx context.Context, c *controller.BaseController, requested, action string, pass []string) (*request, error) {
	columns, err := s.table.Columns(ctx)
	if err != nil {
		return nil, err
	}
	modelClass := utility.Singularize(s.table.Alias())
	isJSON := s.JSON || c.WantsJSON()
	self, base, err := selfLinker(c)
	if err != nil {
		if !isJSON {
			return nil, err
		}
		self, base = linker{}, ""
	}
	r := &request{
		c: c, action: action, requested: requested, pass: pass, columns: columns,
		hidden:  s.table.HiddenFields(),
		baseURL: base, self: self,
		modelKey:  utility.Humanize(utility.Underscore(modelClass), "_"),
		modelName: utility.Humanize(modelClass, "_"),
		json:      isJSON,
	}
	if r.assocs, err = s.associations(ctx, c); err != nil {
		return nil, err
	}
	byType := map[string][]AssociationInfo{}
	for _, a := range r.assocs {
		byType[a.kind] = append(byType[a.kind], a.info)
	}
	displayField, err := oneDisplayField(ctx, s.table)
	if err != nil {
		return nil, err
	}
	fields := s.defaultFields(action, columns, r.hidden, r.assocs)
	// CakePHP 2's viewPath was the controller's name, without the routing
	// prefix that gocake's template path starts with ("Admin/Suppliers").
	templatePath := c.TemplatePath()
	pluralTitle := utility.Humanize(utility.Underscore(templatePath[strings.LastIndex(templatePath, "/")+1:]), "_")
	singularHuman := utility.Humanize(utility.Underscore(modelClass), "_")
	pluralHuman := utility.Humanize(utility.Underscore(c.Name()), "_")
	pageTitle := scaffoldPageTitle(requested, action, singularHuman, pluralTitle)
	for name, value := range map[string]any{
		"modelClass":             modelClass,
		"primaryKey":             s.primaryKey,
		"displayField":           displayField,
		"associations":           byType,
		"scaffoldAssociated":     associatedLinks(c, r.assocs),
		"singularVar":            utility.Variable(modelClass),
		"pluralVar":              utility.Variable(c.Name()),
		"singularHumanName":      singularHuman,
		"pluralHumanName":        pluralHuman,
		"scaffoldFields":         fields,
		"title_for_layout":       pageTitle,
		"scaffoldURL":            r.baseURL,
		"scaffoldAddURL":         r.self.url("add"),
		"scaffoldAction":         action,
		"scaffoldSlotScope":      utility.Underscore(c.Name()),
		"scaffoldTableSlotScope": s.table.TableName(),
	} {
		c.Set(name, value)
	}
	return r, nil
}

// defaultFields returns the column names offered for action before
// BeforeScaffold runs: action-specific fields when configured (AddFields /
// EditFields fall back to FormFields), otherwise all visible columns minus
// ExcludeFields (and any SoftDeleteBehavior column, plus belongsToMany
// properties on add/edit).
func (s *Scaffold[E]) defaultFields(action string, columns []schema.Column, hidden []string, assocs []association) []string {
	var chosen []string
	switch action {
	case "index":
		chosen = s.IndexFields
	case "view":
		chosen = s.ViewFields
	case "add":
		if len(s.AddFields) > 0 {
			chosen = s.AddFields
		} else {
			chosen = s.FormFields
		}
	case "edit":
		if len(s.EditFields) > 0 {
			chosen = s.EditFields
		} else {
			chosen = s.FormFields
		}
	}
	if len(chosen) > 0 {
		out := make([]string, 0, len(chosen))
		for _, name := range chosen {
			if !slices.Contains(hidden, name) && !slices.Contains(s.ExcludeFields, name) && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
		return out
	}
	sdField := s.softDeleteField()
	var fields []string
	for _, col := range visible(columns, hidden) {
		if sdField != "" && col.Name == sdField {
			continue
		}
		if !slices.Contains(s.ExcludeFields, col.Name) {
			fields = append(fields, col.Name)
		}
	}
	if action == "add" || action == "edit" {
		for _, a := range assocs {
			if a.Type() == orm.ManyToMany && !slices.Contains(s.ExcludeFields, a.Property()) && !slices.Contains(fields, a.Property()) {
				fields = append(fields, a.Property())
			}
		}
	}
	return fields
}

func (s *Scaffold[E]) softDeleteField() string {
	if s == nil || s.table == nil {
		return ""
	}
	for _, name := range s.table.Behaviors().Loaded() {
		b, ok := s.table.Behaviors().Get(name)
		if !ok {
			continue
		}
		if sdb, ok := b.(*orm.SoftDeleteBehavior); ok {
			return sdb.FieldName()
		}
	}
	return ""
}

// scaffoldPageTitle builds a clean page title for a scaffold action:
// "Companies" for index, "View Company" for view, and "<Action> Company"
// for add, edit, delete or alias actions ("Update Scaffold Mock").
func scaffoldPageTitle(requested, action, singularHuman, pluralTitle string) string {
	switch action {
	case "index":
		return pluralTitle
	case "view":
		return "View " + singularHuman
	default:
		return utility.Humanize(requested, "_") + " " + singularHuman
	}
}

// oneDisplayField returns table's primary display column for scaffold labels.
// When a table declares multiple display columns (e.g. first_name, last_name),
// the first column is used as the primary display column so both HTML and
// headless JSON scaffolds work cleanly without failing at runtime.
func oneDisplayField(ctx context.Context, table interface {
	Alias() string
	DisplayField(context.Context) ([]string, error)
}) (string, error) {
	fields, err := table.DisplayField(ctx)
	if err != nil {
		return "", err
	}
	if len(fields) == 0 {
		return "", fmt.Errorf("scaffold: the display field of %s is empty", table.Alias())
	}
	return fields[0], nil
}

// associations is Scaffold::_associations: the table's associations with
// their targets' keys, display fields and scaffold URLs.
func (s *Scaffold[E]) associations(ctx context.Context, c *controller.BaseController) ([]association, error) {
	var out []association
	for _, a := range s.table.Associations().All() {
		target := a.TargetTable()
		if len(a.ForeignKey()) != 1 || len(target.PrimaryKey()) != 1 {
			return nil, fmt.Errorf("scaffold: the association %s of %s has a composite key, which a scaffold cannot link", a.Name(), s.table.Alias())
		}
		display, err := oneDisplayField(ctx, target)
		if err != nil {
			return nil, err
		}
		// The controller is named after the target table, not the alias
		// (Scaffold::_associations pluginSplit($assocData['className'])):
		// an "Authors" belongsTo on the users table links to Users.
		name := utility.Camelize(utility.Pluralize(utility.Underscore(target.Alias())), "_")
		plugin := ""
		if r, ok := target.(interface{ RegistryAlias() string }); ok {
			if p, _, found := strings.Cut(r.RegistryAlias(), "."); found {
				plugin = p
			}
		}
		link := s.targetLinker(c.Request(), plugin, name)
		info := AssociationInfo{
			Alias: a.Name(), Property: a.Property(),
			PrimaryKey: target.PrimaryKey()[0], DisplayField: display, ForeignKey: a.ForeignKey()[0],
			Controller: utility.Underscore(name), Plugin: utility.Underscore(plugin),
			URL: link.url("index"), AddURL: link.url("add"),
		}
		if j, ok := a.(interface{ JunctionAlias() string }); ok {
			info.With = j.JunctionAlias()
		}
		kind := ""
		for _, t := range cake2Types {
			if t.kind == a.Type() {
				kind = t.name
			}
		}
		out = append(out, association{Association: a, info: info, kind: kind, link: link})
	}
	return out, nil
}

// AssociatedLink is a pair of links the pages offer for each table the
// scaffolded one is associated with: its list and its add form.
type AssociatedLink struct {
	ListTitle, ListURL, NewTitle, NewURL string
}

// associatedLinks are the "List <Controller>" and "New <Alias>" links of
// the actions menu, one pair per target controller other than c's own
// that a route reaches. When parentKey is non-empty (on view pages),
// hasOne and hasMany New links carry ?<fk>=<parentKey>.
func associatedLinks(c *controller.BaseController, assocs []association) []AssociatedLink {
	return associatedLinksFor(c, assocs, "")
}

func associatedLinksFor(c *controller.BaseController, assocs []association, parentKey string) []AssociatedLink {
	var out []AssociatedLink
	done := map[string]bool{utility.Underscore(c.Name()): true}
	for _, a := range assocs {
		if done[a.info.Controller] || a.info.URL == "" {
			continue
		}
		done[a.info.Controller] = true
		addURL := a.info.AddURL
		if parentKey != "" && addURL != "" && (a.Type() == orm.OneToOne || a.Type() == orm.OneToMany) {
			addURL = appendQueryParam(addURL, a.info.ForeignKey, parentKey)
		}
		out = append(out, AssociatedLink{
			ListTitle: "List " + utility.Humanize(a.info.Controller, "_"), ListURL: a.info.URL,
			NewTitle: "New " + utility.Humanize(utility.Underscore(utility.Singularize(a.info.Alias)), "_"), NewURL: addURL,
		})
	}
	return out
}

// index is Scaffold::_scaffoldIndex: a page of the entities, sortable by
// the columns the page shows unless Paginate names its SortableFields.
func (s *Scaffold[E]) index(ctx context.Context, r *request) error {
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "index", nil); err != nil {
			return err
		}
	}
	q := s.table.Find().Contain(r.names(orm.ManyToOne)...)
	if s.ScopeQuery != nil {
		var err error
		if q, err = s.ScopeQuery(ctx, r.ctrl, q); err != nil {
			return err
		}
	}
	q, filters, hasActiveFilters, err := s.applyFilters(ctx, r, q)
	if err != nil {
		return err
	}
	if s.wantsCSV(r.c.Request()) {
		return s.exportCSV(ctx, r, q)
	}
	result, err := controller.Paginate(ctx, r.c, q, r.sortableSettings(s.Paginate, s.table.Alias()))
	if err != nil {
		return err
	}
	if r.json {
		p := result.PagingParams()
		return s.renderJSON(r, http.StatusOK, map[string]any{
			utility.Variable(r.c.Name()): result,
			"paging": jsonPaging{
				Page:       p.CurrentPage,
				PerPage:    p.PerPage,
				Count:      p.Count,
				TotalCount: p.TotalCount,
				PageCount:  p.PageCount,
				HasPrev:    p.HasPrevPage,
				HasNext:    p.HasNextPage,
			},
		})
	}
	items := result.Items()
	records := make([]Record, len(items))
	for i := range items {
		records[i], err = s.record(r, &items[i])
		if err != nil {
			return err
		}
	}
	r.c.Set(utility.Variable(r.c.Name()), result)
	r.c.Set("scaffoldRecords", records)
	if s.ExportCSV {
		r.c.Set("scaffoldCSVURL", csvExportURL(r.baseURL, r.c.Request().Query()))
	}
	if len(filters) > 0 {
		r.c.Set("scaffoldFilters", filters)
		r.c.Set("scaffoldHasActiveFilters", hasActiveFilters)
	}
	return s.render(ctx, r, "index")
}

// sortableSettings are the index's paging settings: where they name no
// SortableFields (for the table's alias, or at all), only the shown
// fields are sort keys. A hidden column (a password hash, a token) is
// never one: sorting by it would let the order of the rows tell how the
// secrets compare.
func (r *request) sortableSettings(settings paging.Settings, alias string) paging.Settings {
	names := make([]string, len(r.fields))
	for i, col := range r.fields {
		names[i] = col.Name
	}
	if byAlias, ok := settings.ByAlias[alias]; ok {
		if byAlias.SortableFields == nil {
			byAlias.SortableFields = paging.SortableFieldsOf(names...)
		}
		settings.ByAlias = maps.Clone(settings.ByAlias)
		settings.ByAlias[alias] = byAlias
	}
	if settings.SortableFields == nil {
		settings.SortableFields = paging.SortableFieldsOf(names...)
	}
	return settings
}

// view is Scaffold::_scaffoldView: one entity, or 404.
func (s *Scaffold[E]) view(ctx context.Context, r *request) error {
	entity, err := s.find(ctx, r, r.modelKey, r.names()...)
	if err != nil {
		if r.json && isNotFoundError(err) {
			return s.renderJSON(r, http.StatusNotFound, map[string]any{"error": err.Error()})
		}
		return err
	}
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "view", entity); err != nil {
			return err
		}
	}
	if r.json {
		return s.renderJSON(r, http.StatusOK, map[string]any{
			utility.Variable(utility.Singularize(s.table.Alias())): entity,
		})
	}
	if err := s.setEntity(r, entity); err != nil {
		return err
	}
	parentVal, _ := orm.ColumnValue(entity, s.primaryKey)
	if parentKey := display(parentVal); parentKey != "" {
		r.c.Set("scaffoldAssociated", associatedLinksFor(r.c, r.assocs, parentKey))
	}
	related, err := s.related(ctx, r, entity)
	if err != nil {
		return err
	}
	r.c.Set("scaffoldRelated", related)
	return s.render(ctx, r, "view")
}

// names returns the names of the request's associations of the given
// kinds, all of them when none is given.
func (r *request) names(kinds ...orm.AssociationType) []string {
	var out []string
	for _, a := range r.assocs {
		if len(kinds) == 0 || slices.Contains(kinds, a.Type()) {
			out = append(out, a.Name())
		}
	}
	return out
}

// related prepares the "Related ..." sections of the view page, in
// view.ctp's order: hasOne, then hasMany and belongsToMany. For hasOne
// and hasMany, the redundant parent foreign key column is omitted and
// the "New <Child>" link carries ?<fk>=<parent_id> so the add form can
// pre-select the parent.
func (s *Scaffold[E]) related(ctx context.Context, r *request, entity *E) ([]Related, error) {
	parentVal, _ := orm.ColumnValue(entity, s.primaryKey)
	parentKey := display(parentVal)
	var out []Related
	for _, kind := range []orm.AssociationType{orm.OneToOne, orm.OneToMany, orm.ManyToMany} {
		for _, a := range r.assocs {
			if a.Type() != kind {
				continue
			}
			columns, err := a.TargetTable().Columns(ctx)
			if err != nil {
				return nil, err
			}
			columns = visible(columns, a.TargetTable().HiddenFields())
			info := a.info
			if chosen := s.relatedFieldList(a.Name(), info.Controller); len(chosen) > 0 {
				var filtered []schema.Column
				for _, name := range chosen {
					for _, col := range columns {
						if col.Name == name {
							filtered = append(filtered, col)
							break
						}
					}
				}
				columns = filtered
			} else if kind == orm.OneToOne || kind == orm.OneToMany {
				columns = slices.DeleteFunc(slices.Clone(columns), func(col schema.Column) bool {
					return col.Name == info.ForeignKey || slices.Contains(formExcluded, col.Name)
				})
			}
			if (kind == orm.OneToOne || kind == orm.OneToMany) && info.AddURL != "" && parentKey != "" {
				info.AddURL = appendQueryParam(info.AddURL, info.ForeignKey, parentKey)
			}
			rel := Related{
				AssociationInfo: info, Type: a.kind,
				Title:    utility.Humanize(info.Controller, "_"),
				Singular: utility.Humanize(utility.Underscore(utility.Singularize(a.Name())), "_"),
			}
			for _, col := range columns {
				rel.Labels = append(rel.Labels, utility.Humanize(col.Name, "_"))
			}
			for _, target := range a.Associated(entity) {
				rec, err := record(columns, info.PrimaryKey, a.link, target, nil, nil)
				if err != nil {
					return nil, err
				}
				rel.Records = append(rel.Records, rec)
			}
			out = append(out, rel)
		}
	}
	return out, nil
}

func (s *Scaffold[E]) relatedFieldList(alias, controllerName string) []string {
	if len(s.RelatedFields) == 0 {
		return nil
	}
	if fields, ok := s.RelatedFields[alias]; ok {
		return fields
	}
	if fields, ok := s.RelatedFields[controllerName]; ok {
		return fields
	}
	return nil
}

func appendQueryParam(rawURL, key, value string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

// add is Scaffold::_scaffoldSave for add: an empty form (pre-selecting
// belongsTo foreign keys passed as query parameters, e.g. ?company_id=1),
// and on POST a new entity from the request data, saved.
func (s *Scaffold[E]) add(ctx context.Context, r *request) error {
	entity := new(E)
	if r.c.Request().IsMethod("post", "put", "patch") {
		data := s.formData(r)
		beforeKeys := maps.Clone(data)
		if s.BeforeMarshal != nil {
			if err := s.BeforeMarshal(ctx, r.ctrl, "add", data); err != nil {
				return err
			}
		}
		scopeErrs, err := s.validateScopedAssociations(ctx, r, data)
		if err != nil {
			return err
		}
		if entity, err = s.table.NewEntity(ctx, data, s.marshalOptions(r, beforeKeys, data)...); err != nil {
			return err
		}
		manualCFErrs, err := s.validateCustomFieldsIfManual(ctx, r, entity, true)
		if err != nil {
			return err
		}
		applyValidationErrors(entity, scopeErrs)
		applyValidationErrors(entity, manualCFErrs)
		if s.Authorize != nil {
			if err := s.Authorize(ctx, r.ctrl, "add", entity); err != nil {
				return err
			}
		}
		if done, err := s.save(ctx, r, entity, "saved", mergeValidationErrors(scopeErrs, manualCFErrs)); done || err != nil {
			return err
		}
	} else {
		if r.json {
			return r.c.Request().AllowMethod("post")
		}
		s.applyColumnDefaults(ctx, r, entity)
		s.prefillForeignKeys(ctx, r, entity)
		if s.Authorize != nil {
			if err := s.Authorize(ctx, r.ctrl, "add", entity); err != nil {
				return err
			}
		}
	}
	return s.form(ctx, r, entity)
}

// applyColumnDefaults pre-populates literal schema DEFAULT values onto a
// newly created entity for GET /<resource>/add, skipping the primary key,
// timestamps, hidden fields, and SQL function expressions.
func (s *Scaffold[E]) applyColumnDefaults(ctx context.Context, r *request, entity *E) {
	data := map[string]any{}
	var fields []string
	for _, col := range r.columns {
		if col.Name == s.primaryKey || slices.Contains(formExcluded, col.Name) || slices.Contains(r.hidden, col.Name) {
			continue
		}
		if col.Default == nil {
			continue
		}
		if str, ok := col.Default.(string); ok {
			upper := strings.ToUpper(strings.TrimSpace(str))
			if strings.Contains(str, "(") || upper == "CURRENT_TIMESTAMP" || upper == "CURRENT_DATE" || upper == "CURRENT_TIME" {
				continue
			}
		}
		data[col.Name] = col.Default
		fields = append(fields, col.Name)
	}
	if len(data) == 0 {
		return
	}
	_ = s.table.PatchEntity(ctx, entity, data, orm.SkipValidation(), orm.Fields(fields...))
}

// marshalOptions explicitly opens belongsToMany properties (restricted to
// {"_ids": ...}) as well as any server-owned fields injected or overwritten by
// BeforeMarshal, so entities whose Accessible() omits them still marshal
// cleanly.
func (s *Scaffold[E]) marshalOptions(r *request, beforeKeys, data map[string]any) []orm.MarshalOption {
	access := map[string]bool{}
	var opts []orm.MarshalOption
	addedM2M := map[string]bool{}
	for _, a := range r.assocs {
		if a.Type() == orm.ManyToMany && slices.Contains(r.fieldNames, a.Property()) {
			access[a.Property()] = true
			opts = append(opts, orm.AssociatedWith(a.Name(), orm.OnlyIDs()))
			addedM2M[a.Property()] = true
		}
	}
	if s.BeforeMarshal != nil {
		for k, v := range data {
			prev, existed := beforeKeys[k]
			if !existed || !sameScalarOrRef(prev, v) {
				access[k] = true
				for _, a := range r.assocs {
					if a.Type() == orm.ManyToMany && a.Property() == k && !addedM2M[k] {
						opts = append(opts, orm.AssociatedWith(a.Name(), orm.OnlyIDs()))
						addedM2M[k] = true
					}
				}
			}
		}
	}
	if len(r.customDefs) > 0 && r.customCol != "" {
		if _, hasCF := data[r.customCol]; hasCF {
			access[r.customCol] = true
		}
	}
	if len(access) == 0 {
		return nil
	}
	return append([]orm.MarshalOption{orm.AccessibleFields(access)}, opts...)
}

func sameScalarOrRef(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		return ok && x == y
	case int:
		y, ok := b.(int)
		return ok && x == y
	case int64:
		y, ok := b.(int64)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	default:
		return false
	}
}

// prefillForeignKeys sets belongsTo foreign key fields on entity from
// matching query parameters (e.g. GET /contacts/add?company_id=1). When
// AssociationOptions scopes the association, only values present in the scoped
// options are prefilled.
func (s *Scaffold[E]) prefillForeignKeys(ctx context.Context, r *request, entity *E) {
	data := map[string]any{}
	var fields []string
	for _, a := range r.assocs {
		if a.Type() != orm.ManyToOne {
			continue
		}
		fk := a.info.ForeignKey
		if v := r.c.Request().Query().Get(fk); v != "" {
			if opts, scoped, err := s.associationOptions(ctx, r, a.Name()); err == nil && scoped && !optionContains(opts, v) {
				continue
			}
			data[fk] = v
			fields = append(fields, fk)
		}
	}
	if len(data) == 0 {
		return
	}
	_ = s.table.PatchEntity(ctx, entity, data, orm.SkipValidation(), orm.Fields(fields...))
}

// edit is Scaffold::_scaffoldSave for edit: the entity's form, or 404;
// on POST, PUT or PATCH the request data patched into it, saved.
func (s *Scaffold[E]) edit(ctx context.Context, r *request) error {
	entity, err := s.find(ctx, r, r.modelKey, r.names(orm.ManyToMany)...)
	if err != nil {
		if r.json && isNotFoundError(err) {
			return s.renderJSON(r, http.StatusNotFound, map[string]any{"error": err.Error()})
		}
		return err
	}
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "edit", entity); err != nil {
			return err
		}
	}
	if r.c.Request().IsMethod("post", "put", "patch") {
		data := s.formData(r)
		beforeKeys := maps.Clone(data)
		if s.BeforeMarshal != nil {
			if err := s.BeforeMarshal(ctx, r.ctrl, "edit", data); err != nil {
				return err
			}
		}
		scopeErrs, err := s.validateScopedAssociations(ctx, r, data)
		if err != nil {
			return err
		}
		if err := s.table.PatchEntity(ctx, entity, data, s.marshalOptions(r, beforeKeys, data)...); err != nil {
			return err
		}
		manualCFErrs, err := s.validateCustomFieldsIfManual(ctx, r, entity, false)
		if err != nil {
			return err
		}
		applyValidationErrors(entity, scopeErrs)
		applyValidationErrors(entity, manualCFErrs)
		if done, err := s.save(ctx, r, entity, "updated", mergeValidationErrors(scopeErrs, manualCFErrs)); done || err != nil {
			return err
		}
	} else if r.json {
		return r.c.Request().AllowMethod("put", "patch", "post")
	}
	return s.form(ctx, r, entity)
}

// formData is the request data the form can send: the values of the
// form's own controls (inputs), and nothing else. An entity without an
// Accessible map accepts every field (CakePHP's ['*' => true]), the
// marshaller saves nested association data with a key as an update of
// that row, and Table.Save turns a new entity whose key exists into an
// update; so a posted id would make an add overwrite another row, a
// posted supplier[id] change another table, and a field the form left
// out (BeforeScaffold, a hidden password) would still be written. A
// belongsToMany control ("tags._ids") passes only the _ids of its
// property (or, in JSON/form payloads without nested property._ids, a
// flat "<singular>_ids" slice of scalar IDs when no column has that name).
func (s *Scaffold[E]) formData(r *request) map[string]any {
	body := r.c.Request().ParsedBody()
	data := map[string]any{}
	for _, in := range s.inputs(r, nil) {
		property, ids := strings.CutSuffix(in.Field, "._ids")
		v, ok := body[property]
		if !ok {
			if ids {
				alt := utility.Singularize(property) + "_ids"
				if alt != property && !hasColumnNamed(r.columns, alt) {
					if rawIDs, hasAlt := body[alt]; hasAlt && isScalarOrScalarSlice(rawIDs) {
						data[property] = map[string]any{"_ids": rawIDs}
					}
				}
			}
			continue
		}
		if ids {
			nested, isMap := v.(map[string]any)
			if v, ok = nested["_ids"]; !isMap || !ok {
				continue
			}
			v = map[string]any{"_ids": v}
		}
		data[property] = v
	}
	if len(r.customDefs) > 0 && r.customCol != "" {
		if rawCF, ok := body[r.customCol]; ok {
			data[r.customCol] = rawCF
		}
	}
	return data
}

// save saves entity: on success it runs AfterSave, then in JSON mode writes
// 201/200 with the entity, or in HTML mode asks AfterScaffoldSave, flashes
// "The <Model> has been <done>" and redirects to the index (true), or hands
// over to AfterScaffoldSaveError (true); on failure in JSON mode it writes
// 422 {"errors": ...} (true), or in HTML mode flashes "Please correct errors
// below." and the form is shown again (false).
func (s *Scaffold[E]) save(ctx context.Context, r *request, entity *E, done string, scopeErrs validation.Errors) (bool, error) {
	saved := false
	var err error
	if len(scopeErrs) == 0 {
		saved, err = s.table.Save(ctx, entity)
		if err != nil {
			return false, err
		}
	}
	if saved {
		if s.AfterSave != nil {
			if err := s.AfterSave(ctx, r.ctrl, r.action, entity); err != nil {
				return true, err
			}
		}
		if r.json {
			status := http.StatusOK
			if r.action == "add" {
				status = http.StatusCreated
			}
			return true, s.renderJSON(r, status, map[string]any{
				utility.Variable(utility.Singularize(s.table.Alias())): entity,
			})
		}
		proceed := true
		if h, ok := r.ctrl.(AfterScaffoldSaver); ok {
			if proceed, err = h.AfterScaffoldSave(ctx, r.action); err != nil {
				return true, err
			}
		}
		if !proceed {
			if h, ok := r.ctrl.(AfterScaffoldSaveErrorer); ok {
				if err := h.AfterScaffoldSaveError(ctx, r.action); err != nil {
					return true, err
				}
			}
			return true, s.autoRender(ctx, r, entity)
		}
		r.c.Flash().Success(fmt.Sprintf("The %s has been %s", r.modelKey, done))
		return true, r.c.Redirect(r.baseURL)
	}
	if r.json {
		errs := validation.Errors{}
		if h, ok := any(entity).(orm.ErrorHolder); ok {
			errs = h.Errors()
		} else if len(scopeErrs) > 0 {
			errs = scopeErrs
		}
		return true, s.renderJSON(r, http.StatusUnprocessableEntity, map[string]any{"errors": errs})
	}
	r.c.Flash().Error("Please correct errors below.")
	return false, nil
}

// form is Scaffold::_scaffoldForm: the add and edit pages share the
// form template, with a control for every selected column but the primary
// key and timestamps. A belongsTo key is a select of the related records,
// and a selected belongsToMany property is a multiple select ("tags._ids").
// Their options come from AssociationOptions when scoped, otherwise the
// targets' FindList, set as the view variables FormHelper.Control reads
// ("suppliers" for supplier_id, "tags" for tags._ids).
func (s *Scaffold[E]) form(ctx context.Context, r *request, entity *E) error {
	for _, a := range r.assocs {
		switch a.Type() {
		case orm.ManyToOne:
			if !slices.Contains(r.fieldNames, a.info.ForeignKey) {
				continue
			}
			varName := utility.Variable(utility.Pluralize(strings.TrimSuffix(a.info.ForeignKey, "_id")))
			if opts, scoped, err := s.associationOptions(ctx, r, a.Name()); err != nil {
				return err
			} else if scoped {
				r.c.Set(varName, opts)
				continue
			}
			list, err := a.TargetTable().FindList(ctx)
			if err != nil {
				return err
			}
			r.c.Set(varName, list)
		case orm.ManyToMany:
			if !slices.Contains(r.fieldNames, a.Property()) {
				continue
			}
			varName := utility.Variable(a.Property())
			if opts, scoped, err := s.associationOptions(ctx, r, a.Name()); err != nil {
				return err
			} else if scoped {
				r.c.Set(varName, opts)
				continue
			}
			list, err := a.TargetTable().FindList(ctx)
			if err != nil {
				return err
			}
			r.c.Set(varName, list)
		}
	}
	if err := s.setEntity(r, entity); err != nil {
		return err
	}
	r.c.Set("scaffoldInputs", s.inputs(r, entity))
	if len(r.customDefs) > 0 {
		r.c.Set("scaffoldCustomInputs", s.customInputs(r, entity))
	}
	r.c.Set("scaffoldEntity", entity)
	return s.render(ctx, r, "form")
}

// inputs are the form's controls: one for each shown column but the
// primary key and the timestamps, a belongsTo key left to the
// FormHelper's select, then one "<property>._ids" per belongsToMany.
func (s *Scaffold[E]) inputs(r *request, entity *E) []Input {
	keys := map[string]bool{}
	for _, a := range r.assocs {
		if a.Type() == orm.ManyToOne {
			keys[a.info.ForeignKey] = true
		}
	}
	formatScale := entity != nil && r.c != nil && r.c.Request() != nil && r.c.Request().Method() == "GET"
	var inputs []Input
	sdField := s.softDeleteField()
	explicitFormFields := len(s.FormFields) > 0 || (r.action == "add" && len(s.AddFields) > 0) || (r.action == "edit" && len(s.EditFields) > 0)
	for _, col := range r.fields {
		if col.Name == s.primaryKey || slices.Contains(formExcluded, col.Name) {
			continue
		}
		if sdField != "" && !explicitFormFields && col.Name == sdField {
			continue
		}
		if len(r.customDefs) > 0 && col.Name == r.customCol {
			continue
		}
		required := col.Null != nil && !*col.Null && col.Type != schema.TypeBoolean
		maxLength := 0
		if slices.Contains([]string{schema.TypeChar, schema.TypeString}, col.Type) && col.Length != nil && *col.Length > 0 {
			maxLength = *col.Length
		}
		var formattedValue string
		if formatScale && col.Type == schema.TypeDecimal && col.Precision != nil && *col.Precision > 0 {
			if raw, ok := orm.ColumnValue(entity, col.Name); ok && raw != nil {
				if formatted, ok := formatDecimalScale(raw, *col.Precision); ok && formatted != "" {
					formattedValue = formatted
				}
			}
		}
		in := Input{
			Field: col.Name, Type: inputType(col),
			Required: required, MaxLength: maxLength,
			step:           col.Type == schema.TypeFloat || col.Type == schema.TypeDecimal,
			formattedValue: formattedValue,
		}
		if keys[col.Name] {
			in = Input{Field: col.Name, Required: required}
		}
		if opts, ok := s.FieldOptions[col.Name]; ok && len(opts) > 0 {
			in.Options = slices.Clone(opts)
		}
		inputs = append(inputs, in)
	}
	for _, a := range r.assocs {
		if a.Type() == orm.ManyToMany && slices.Contains(r.fieldNames, a.Property()) {
			inputs = append(inputs, Input{Field: a.Property() + "._ids"})
		}
	}
	return inputs
}

// visible are columns without the hidden ones.
func visible(columns []schema.Column, hidden []string) []schema.Column {
	var out []schema.Column
	for _, col := range columns {
		if !slices.Contains(hidden, col.Name) {
			out = append(out, col)
		}
	}
	return out
}

// delete is Scaffold::_scaffoldDelete: POST only in HTML mode (DELETE or POST
// in JSON mode), 404 for a missing entity, then a flash message and the index
// (or JSON {"deleted": true} / 409 on conflict). Failed application delete
// rules surface their error messages in the flash (or 409 JSON); database
// foreign key violations flash a conflict message (or return 409 JSON) instead
// of 500.
func (s *Scaffold[E]) delete(ctx context.Context, r *request) error {
	if r.json {
		if err := r.c.Request().AllowMethod("delete", "post"); err != nil {
			return err
		}
	} else {
		if err := r.c.Request().AllowMethod("post"); err != nil {
			return err
		}
	}
	entity, err := s.find(ctx, r, r.modelName)
	if err != nil {
		if r.json && isNotFoundError(err) {
			return s.renderJSON(r, http.StatusNotFound, map[string]any{"error": err.Error()})
		}
		return err
	}
	if s.Authorize != nil {
		if err := s.Authorize(ctx, r.ctrl, "delete", entity); err != nil {
			return err
		}
	}
	id := r.pass[0]
	deleted, err := s.table.Delete(ctx, entity)
	if err != nil {
		if database.IsForeignKeyViolation(err) {
			msg := fmt.Sprintf("The %s with id: %s cannot be deleted because other records depend on it.", r.modelName, id)
			if r.json {
				return s.renderJSON(r, http.StatusConflict, map[string]any{"error": msg})
			}
			r.c.Flash().Error(msg)
			return r.c.Redirect(r.baseURL)
		}
		return err
	}
	if deleted {
		if r.json {
			return s.renderJSON(r, http.StatusOK, map[string]any{"deleted": true})
		}
		r.c.Flash().Success(fmt.Sprintf("The %s with id: %s has been deleted.", r.modelName, id))
	} else if msg := entityErrorMessages(entity); msg != "" {
		if r.json {
			payload := map[string]any{"error": msg}
			if h, ok := any(entity).(orm.ErrorHolder); ok && h.HasErrors() {
				payload["errors"] = h.Errors()
			}
			return s.renderJSON(r, http.StatusConflict, payload)
		}
		r.c.Flash().Error(msg)
	} else {
		msg := fmt.Sprintf("There was an error deleting the %s with id: %s", r.modelName, id)
		if r.json {
			return s.renderJSON(r, http.StatusConflict, map[string]any{"error": msg})
		}
		r.c.Flash().Error(msg)
	}
	return r.c.Redirect(r.baseURL)
}

// entityErrorMessages joins all non-empty error messages on entity (in
// field-name order, deduplicated), or returns "" when there are none.
func entityErrorMessages(entity any) string {
	holder, ok := entity.(orm.ErrorHolder)
	if !ok {
		return ""
	}
	errs := holder.Errors()
	if len(errs) == 0 {
		return ""
	}
	var msgs []string
	for _, field := range slices.Sorted(maps.Keys(errs)) {
		for _, fe := range errs[field] {
			if fe.Message != "" && !slices.Contains(msgs, fe.Message) {
				msgs = append(msgs, fe.Message)
			}
		}
	}
	return strings.Join(msgs, " ")
}

// find loads the entity whose key is the first passed argument, with the
// contained associations: a 404
// "Invalid <name>" when there is no argument, when it does not fit the
// key column's type, or when no row has it.
func (s *Scaffold[E]) find(ctx context.Context, r *request, name string, contain ...string) (*E, error) {
	notFound := cakehttp.NewNotFoundError("Invalid " + name)
	if len(r.pass) == 0 {
		return nil, notFound
	}
	key, ok := s.key(r, r.pass[0])
	if !ok {
		return nil, notFound
	}
	entity, err := s.table.Find().Where(map[string]any{s.table.AliasField(s.primaryKey): key}).
		Contain(contain...).FirstOrFail(ctx)
	if _, missing := errors.AsType[*datasource.RecordNotFoundError](err); missing {
		return nil, notFound
	}
	// PostgreSQL rejects text that cannot be cast to a native key type
	// (for example UUID) before a missing row can be reported.
	if state, ok := errors.AsType[interface {
		error
		SQLState() string
	}](err); ok && state.SQLState() == "22P02" {
		return nil, notFound
	}
	return entity, err
}

// key converts a passed argument to the primary key column's type: an
// integer column takes decimal integers only.
func (s *Scaffold[E]) key(r *request, arg string) (any, bool) {
	for _, col := range r.columns {
		if col.Name != s.primaryKey {
			continue
		}
		switch col.Type {
		case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInteger, schema.TypeTinyInteger:
			n, err := strconv.ParseInt(arg, 10, 64)
			return n, err == nil
		}
		return arg, arg != ""
	}
	return arg, arg != ""
}

// setEntity sets the entity under singularVar and as scaffoldRecord.
func (s *Scaffold[E]) setEntity(r *request, entity *E) error {
	rec, err := s.record(r, entity)
	if err != nil {
		return err
	}
	if r.action == "view" && len(r.customDefs) > 0 {
		expandCustomFieldsOnView(&rec, r.customCol, r.customDefs, entity)
	}
	r.c.Set(utility.Variable(utility.Singularize(s.table.Alias())), entity)
	r.c.Set("scaffoldRecord", rec)
	return nil
}

// record prepares entity for the pages, with its belongsTo keys shown
// as the related records.
func (s *Scaffold[E]) record(r *request, entity *E) (Record, error) {
	return recordWithOptions(r.fields, s.primaryKey, r.self, entity, r.assocs, s.FieldFormatters, true)
}

func (s *Scaffold[E]) recordForExport(r *request, entity *E) (Record, error) {
	return recordWithOptions(r.fields, s.primaryKey, r.self, entity, r.assocs, s.FieldFormatters, false)
}

// record prepares entity, a record of a table with the given columns and
// primary key whose pages link reaches. A column that is the foreign key
// of one of the belongsTo assocs shows the associated entity's display
// field, linked to its view, as view.ctp does.
func record(columns []schema.Column, primaryKey string, link linker, entity any, assocs []association, formatters map[string]func(any) string) (Record, error) {
	return recordWithOptions(columns, primaryKey, link, entity, assocs, formatters, true)
}

func recordWithOptions(columns []schema.Column, primaryKey string, link linker, entity any, assocs []association, formatters map[string]func(any) string, includeLinks bool) (Record, error) {
	key, err := recordValue(entity, primaryKey)
	if err != nil {
		return Record{}, err
	}
	rec := Record{Entity: entity, Key: display(key), Fields: make([]Field, len(columns))}
	for i, col := range columns {
		v, err := recordValue(entity, col.Name)
		if err != nil {
			return Record{}, err
		}
		val := displayColumn(v, col)
		if fn := formatters[col.Name]; fn != nil {
			val = fn(v)
		}
		rec.Fields[i] = Field{Name: col.Name, Label: utility.Humanize(col.Name, "_"), Value: val}
		for _, a := range assocs {
			if a.Type() != orm.ManyToOne || a.info.ForeignKey != col.Name {
				continue
			}
			rec.Fields[i].Label = utility.Humanize(utility.Underscore(a.Property()), "_")
			if targets := a.Associated(entity); len(targets) == 1 {
				name, err := recordValue(targets[0], a.info.DisplayField)
				if err != nil {
					return Record{}, err
				}
				rec.Fields[i].Value = display(name)
				if includeLinks {
					id, err := recordValue(targets[0], a.info.PrimaryKey)
					if err != nil {
						return Record{}, err
					}
					rec.Fields[i].URL, err = a.link.urlE("view", display(id))
					if err != nil {
						return Record{}, err
					}
				}
			}
			break
		}
	}
	if includeLinks {
		for _, dest := range []struct {
			action string
			url    *string
		}{{"view", &rec.ViewURL}, {"edit", &rec.EditURL}, {"delete", &rec.DeleteURL}} {
			if *dest.url, err = link.urlE(dest.action, rec.Key); err != nil {
				return Record{}, err
			}
		}
	}
	return rec, nil
}

// recordValue distinguishes a missing entity property from a SQL NULL.
func recordValue(entity any, column string) (any, error) {
	value, ok := orm.ColumnValue(entity, column)
	if !ok {
		return nil, fmt.Errorf("scaffold: cannot read column %q from %T", column, entity)
	}
	return value, nil
}

// display writes a column value as the pages show it: NULL as "", a time
// as "2006-01-02 15:04:05", a database.Date as "2006-01-02".
func display(v any) string {
	return displayColumn(v, schema.Column{})
}

// displayColumn formats v for display according to its schema column
// metadata: date columns as "2006-01-02", time columns as "15:04:05",
// other times as "2006-01-02 15:04:05", and decimal columns with declared
// precision padded to their scale (e.g. DECIMAL(12, 2) "4800" -> "4800.00").
func displayColumn(v any, col schema.Column) string {
	if col.Type == schema.TypeDecimal && col.Precision != nil && *col.Precision > 0 {
		if formatted, ok := formatDecimalScale(v, *col.Precision); ok {
			return formatted
		}
	}
	switch v := v.(type) {
	case nil:
		return ""
	case time.Time:
		return formatDisplayTime(v, col.Type)
	case *time.Time:
		if v == nil {
			return ""
		}
		return formatDisplayTime(*v, col.Type)
	case database.Date:
		if v.IsZero() {
			return ""
		}
		return v.String()
	case *database.Date:
		if v == nil || v.IsZero() {
			return ""
		}
		return v.String()
	case database.TimeOfDay:
		return v.String()
	case *database.TimeOfDay:
		if v == nil {
			return ""
		}
		return v.String()
	case json.RawMessage:
		return string(v)
	case *json.RawMessage:
		if v == nil {
			return ""
		}
		return string(*v)
	case []byte:
		return string(v)
	default:
		return fmt.Sprint(v)
	}
}

// formatDecimalScale pads a decimal string/number to at least scale
// fractional digits without float precision loss.
func formatDecimalScale(v any, scale int) (string, bool) {
	var raw string
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		raw = strings.TrimSpace(x)
	case *string:
		if x == nil {
			return "", true
		}
		raw = strings.TrimSpace(*x)
	case []byte:
		raw = strings.TrimSpace(string(x))
	case float64:
		return strconv.FormatFloat(x, 'f', scale, 64), true
	case float32:
		return strconv.FormatFloat(float64(x), 'f', scale, 32), true
	case int:
		raw = strconv.Itoa(x)
	case int64:
		raw = strconv.FormatInt(x, 10)
	default:
		return "", false
	}
	if raw == "" {
		return "", true
	}
	sign := ""
	body := raw
	if body[0] == '+' || body[0] == '-' {
		sign, body = body[:1], body[1:]
	}
	intPart, fracPart, hasDot := strings.Cut(body, ".")
	if intPart == "" && !hasDot {
		return "", false
	}
	for _, r := range intPart {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	for _, r := range fracPart {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	if intPart == "" {
		intPart = "0"
	}
	if len(fracPart) < scale {
		fracPart += strings.Repeat("0", scale-len(fracPart))
	}
	return sign + intPart + "." + fracPart, true
}

func formatDisplayTime(t time.Time, colType string) string {
	if t.IsZero() {
		return ""
	}
	switch colType {
	case schema.TypeDate:
		return t.Format(time.DateOnly)
	case schema.TypeTime:
		return t.Format(time.TimeOnly)
	}
	return t.Format(time.DateTime)
}

// inputType chooses the form control for a column's type, as
// FormHelper's _inputType reads the schema: numbers, booleans, dates and
// long text get their own controls; anything else is left to the name-based guess
// (email, password, ...).
func inputType(col schema.Column) string {
	switch col.Type {
	case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInteger, schema.TypeTinyInteger,
		schema.TypeFloat, schema.TypeDecimal:
		return "number"
	case schema.TypeText:
		return "textarea"
	case schema.TypeBoolean:
		return "checkbox"
	case schema.TypeDate:
		return "date"
	case schema.TypeTime:
		return "time"
	case schema.TypeDatetime, schema.TypeDatetimeFractional, schema.TypeTimestamp,
		schema.TypeTimestampFractional, schema.TypeTimestampTimezone:
		return "datetime-local"
	}
	return ""
}

// render renders the page's template with the HTML view, whatever view
// class the controller chose (CakePHP 2 switched the controller to the
// ScaffoldView): the first of <TemplatePath>/scaffold.<page> and
// Scaffolds/<page> that exists, in the application's templates or the
// core ones, as ScaffoldView::_getViewFileName; the error page falls back
// to Errors/scaffold_error.
func (s *Scaffold[E]) render(ctx context.Context, r *request, page string) error {
	templates := r.c.Templates()
	if templates == nil {
		return view.ErrNoTemplates
	}
	candidates := []string{r.c.TemplatePath() + "/scaffold." + page, "Scaffolds/" + page}
	if page == "error" {
		candidates = append(candidates, "Errors/scaffold_error")
	}
	b := r.c.ViewBuilder()
	theme, plugin := b.Theme(), b.Plugin()
	for _, name := range candidates {
		if templates.HasTemplateFor(theme, plugin, name) {
			b.SetClass(view.HTMLView)
			return r.c.Render(ctx, "/"+name)
		}
	}
	return &view.MissingTemplateError{File: candidates[0] + view.Ext}
}
