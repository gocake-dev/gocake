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
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/view"
)

// WriteActions is the set of mutating scaffold actions a Scaffold serves.
// The zero value serves none: a scaffold is read-only until its Writes names
// the actions it allows.
type WriteActions uint8

// The write actions a Scaffold may be allowed to serve.
const (
	// AllowAdd serves "add" (and its alias "create").
	AllowAdd WriteActions = 1 << iota
	// AllowEdit serves "edit" (and its alias "update").
	AllowEdit
	// AllowDelete serves "delete".
	AllowDelete
	// AllowAllWrites serves add, edit and delete.
	AllowAllWrites = AllowAdd | AllowEdit | AllowDelete
)

// ErrNilScope is returned when ScopeQuery or ScopeMember returns a nil query
// without an error. The scaffold never falls back to an unscoped query.
var ErrNilScope = errors.New("scaffold: ScopeQuery or ScopeMember returned a nil query without an error")

// ErrNilScaffold is returned when a controller embeds a nil *Scaffold:
// its constructor forgot scaffold.New.
var ErrNilScaffold = errors.New("scaffold: the controller's *Scaffold is nil; set it with scaffold.New")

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
	// Writes names the mutating actions the scaffold serves. The zero value
	// is read-only: add, edit and delete (and their aliases) answer 403. An
	// enabled write action additionally needs Authorize or AllowPublicWrites,
	// and add and edit need an explicit field allowlist (AddFields or
	// EditFields, falling back to FormFields).
	Writes WriteActions
	// AllowPublicWrites serves the enabled write actions without an Authorize
	// callback. It never bypasses an installed Authorize: when Authorize is
	// set it runs for every action regardless of this flag.
	AllowPublicWrites bool
	// ReadAssociations names, by case-sensitive alias ("Suppliers"), the
	// associations the read pages may load and show: the index's belongsTo
	// display values, the view page's contained and related records, the
	// association navigation links, CSV display values and the records an
	// edit preloads. Empty exposes none. Listing an alias permits ordinary
	// ORM containment, so list only relationships that are safe to show to
	// every caller the scaffold serves. It is independent of
	// AssociationOptions, which governs the choices a form offers.
	ReadAssociations []string
	// IndexFields and ViewFields optionally choose the columns shown on the
	// index and view pages (in the given order); when empty, all visible
	// table columns are shown except ExcludeFields. FormFields, AddFields and
	// EditFields are the explicit allowlist of writable fields of the add and
	// edit actions: AddFields and EditFields override FormFields for their
	// respective actions when non-empty, and an action without a list is
	// denied with 403. A belongsToMany property ("tags") is writable only
	// when the list names it. BeforeScaffold still runs afterwards and may
	// narrow scaffoldFields per request; on add and edit it cannot add a
	// field the allowlist does not name.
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
	// ScopeQuery optionally restricts or modifies the ORM query of the index
	// and, unless ScopeMember is set, of every member lookup (view, edit,
	// delete and LoadAuthorized), for example applying
	// authorization.Service.ApplyScope or tenant filtering. A record outside
	// the scope is a 404, exactly as a missing one. Returning a non-nil error
	// aborts the action with that error; returning a nil query without an
	// error is ErrNilScope.
	ScopeQuery func(ctx context.Context, c controller.Controller, q *orm.Query[E]) (*orm.Query[E], error)
	// ScopeMember optionally replaces ScopeQuery for member lookups (view,
	// edit, delete and LoadAuthorized), for applications whose member
	// permissions differ by action. It receives the action being served and
	// must apply every restriction the lookup needs, tenant filtering
	// included: ScopeQuery is not applied in addition. Returning a nil query
	// without an error is ErrNilScope.
	ScopeMember func(ctx context.Context, ctrl controller.Controller, action string, q *orm.Query[E]) (*orm.Query[E], error)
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
	// AssociationOptions supplies the choices of a BelongsTo or BelongsToMany
	// association (keyed by association alias, e.g. "Assignees", "Tags"). The
	// returned options are exactly the choices the form offers, and submitted
	// foreign keys and _ids must be among them (422 otherwise). Returning no
	// options, as (nil, nil) or an empty slice, offers none and rejects every
	// submitted ID; there is no fallback to the target table's unscoped list.
	// An add or edit whose field allowlist names an association's foreign key
	// or belongsToMany property is denied with 403 when AssociationOptions is
	// nil. Association values that BeforeMarshal injects are validated
	// against the same options whenever the callback is set.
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
	// DeleteNoContent answers a successful JSON delete with 204 No Content
	// and an empty body instead of 200 {"deleted":true}. The HTML delete,
	// and the 404 and 409 answers, are the same either way.
	DeleteNoContent bool
	// StrictJSON makes JSON add and edit requests say what they refuse
	// instead of dropping it. The request must be JSON (415 otherwise) and
	// its body one JSON object (400 for a malformed or empty body, a scalar,
	// an array or trailing data). Every property must be a writable field of
	// the action: a property the resource does not have is a 422
	// "unknownField" error, one it has but the request may not set (the
	// primary key, a hidden or excluded field, a field outside the
	// allowlist, a field the entity's Accessible closes, a nested record) a
	// 422 "notWritable" error, association data of the wrong shape a 422
	// "invalidAssociation" error, and an object or array for a scalar field
	// (a boolean, a number, a string, a time) a 422 "invalidType" error.
	// Nothing is saved when a property is refused, and the errors never
	// repeat a submitted value. The 422 is written only after Authorize has
	// allowed the action: a caller it denies gets its 401 or 403 and learns
	// nothing about the resource's fields. Explicit false, 0 and "" are
	// values like any other, and a field a PATCH leaves out keeps its value.
	// HTML forms are not affected.
	StrictJSON bool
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

var _ controller.Scaffolder = (*Scaffold[struct{}])(nil)
