package scaffold

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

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

	// readAssocs are the associations listed in ReadAssociations, the only
	// ones the read pages load, show or link to.
	readAssocs []association
	// writeAllow is the configured field allowlist of add and edit, which
	// BeforeScaffold may narrow but not widen; nil for the other actions.
	writeAllow []string
	// canEdit and canDelete say whether the write policy serves the action,
	// for the records' links.
	canEdit, canDelete bool
	// body is the JSON object of a strict write (see Scaffold.StrictJSON),
	// which formData reads instead of the request's parsed body; nil
	// otherwise.
	body map[string]any
}

// ScaffoldAction serves action for the controller c with the passed
// arguments, Scaffold::_scaffold: index (or list), view, add (or
// create), edit (or update) and delete. Any other action is not served
// (false), and the controller's MissingActionError stands. A write action
// the scaffold's policy does not enable (see Writes) is denied with 403
// before anything else runs, under every alias and HTTP method. The view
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
	if err := s.checkWritePolicy(action); err != nil {
		return true, err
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
// are not columns, and the entity's hidden fields, are left out. On add
// and edit, names outside the configured write allowlist are dropped:
// BeforeScaffold narrows the writable fields, it never widens them.
func (r *request) chooseFields() error {
	names, ok := r.c.ViewBuilder().Var("scaffoldFields").([]string)
	if !ok {
		return fmt.Errorf("scaffold: scaffoldFields must be []string, not %T", r.c.ViewBuilder().Var("scaffoldFields"))
	}
	names = slices.Clone(names)
	if r.action == "add" || r.action == "edit" {
		names = slices.DeleteFunc(names, func(name string) bool {
			return !slices.Contains(r.writeAllow, name)
		})
		r.c.Set("scaffoldFields", slices.Clone(names))
	}
	r.fieldNames = names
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
		if s.readable(a.Name()) {
			r.readAssocs = append(r.readAssocs, a)
			byType[a.kind] = append(byType[a.kind], a.info)
		}
	}
	r.writeAllow = s.writeAllowlist(action)
	canAdd := s.canWrite("add")
	r.canEdit, r.canDelete = s.canWrite("edit"), s.canWrite("delete")
	addURL := ""
	if canAdd {
		addURL = r.self.url("add")
	}
	displayField, err := oneDisplayField(ctx, s.table)
	if err != nil {
		return nil, err
	}
	fields := s.defaultFields(action, columns, r.hidden)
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
		"scaffoldAssociated":     associatedLinks(c, r.readAssocs),
		"singularVar":            utility.Variable(modelClass),
		"pluralVar":              utility.Variable(c.Name()),
		"singularHumanName":      singularHuman,
		"pluralHumanName":        pluralHuman,
		"scaffoldFields":         fields,
		"title_for_layout":       pageTitle,
		"scaffoldURL":            r.baseURL,
		"scaffoldAddURL":         addURL,
		"scaffoldCanAdd":         canAdd,
		"scaffoldCanEdit":        r.canEdit,
		"scaffoldCanDelete":      r.canDelete,
		"scaffoldAction":         action,
		"scaffoldSlotScope":      utility.Underscore(c.Name()),
		"scaffoldTableSlotScope": s.table.TableName(),
	} {
		c.Set(name, value)
	}
	return r, nil
}
