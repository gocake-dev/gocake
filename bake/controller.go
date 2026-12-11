package bake

import (
	"errors"
	"fmt"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/utility"
)

var controllerActions = []string{"index", "view", "add", "edit", "delete"}

// ControllerActions returns the actions bake controller writes by default,
// ControllerCommand's index, view, add, edit and delete, in that order.
func ControllerActions() []string { return slices.Clone(controllerActions) }

// Controller is what `bake controller` generates a controller from,
// ControllerCommand::bake's template data.
type Controller struct {
	// Name is the controller's name, plural and CamelCased ("Products").
	Name string
	// Prefix is the routing prefix ("Admin", "Admin/Reports"); "" for
	// none. Redirects go to the index under it.
	Prefix string
	// Actions are the actions to write, a subset of ControllerActions.
	Actions []string
	// Model is the table the controller manages, as bake model sees it;
	// nil writes a controller without a table, which has no actions.
	Model *Model
	// ModelImport is the import path of the package that holds the
	// model's table and entity ("example.com/app/model").
	ModelImport string
	// ModelPkg is that package's name, its package clause; "" is the
	// import path's last element. The controller imports the package
	// under this name when the two differ.
	ModelPkg string
}

// File returns the name of the controller's file,
// "<name>_controller.go" ("stock_movements_controller.go").
func (c *Controller) File() string { return utility.Underscore(c.Name) + "_controller.go" }

// IndexURL is where the controller's actions redirect to, the dashed
// route of its index under the prefix ("/admin/suppliers"):
// ['action' => 'index'] in CakePHP, written out because gocake has no
// reverse routing from arrays yet.
func (c *Controller) IndexURL() string { return indexURL(c.Prefix, c.Name) }

// indexURL is the dashed route of the index of the controller name under
// prefix ("Admin", "StockMovements" → "/admin/stock-movements").
func indexURL(prefix, name string) string {
	var parts []string
	if prefix != "" {
		for p := range strings.SplitSeq(prefix, "/") {
			parts = append(parts, utility.Dasherize(p))
		}
	}
	return "/" + strings.Join(append(parts, utility.Dasherize(name)), "/")
}

// Source returns the formatted Go source of the controller's file in the
// Go package pkg: ControllerCommand::bakeController with the Controller
// template and its action elements.
func (c *Controller) Source(pkg string) ([]byte, error) {
	if err := errors.Join(checkName(c.Name), checkPrefix(c.Prefix), checkPackage(pkg)); err != nil {
		return nil, err
	}
	for _, a := range c.Actions {
		if !slices.Contains(controllerActions, a) {
			return nil, fmt.Errorf("%w: bake has no template for the action %q; it writes %s", ErrBake, a, strings.Join(controllerActions, ", "))
		}
	}
	m := c.Model
	if m == nil {
		// ControllerCommand with --no-actions and no table: Bake's
		// template leaves out the table property (no defaultModel).
		if len(c.Actions) > 0 {
			return nil, fmt.Errorf("%w: the %s actions need the controller's table", ErrBake, joinAnd(c.Actions))
		}
		return renderController(map[string]any{
			"Package": pkg,
			"Name":    c.Name,
			"Doc":     comment(fmt.Sprintf("%sController has no table and no actions yet.", c.Name)),
		})
	}
	modelPkg := c.ModelPkg
	if modelPkg == "" {
		modelPkg = path.Base(c.ModelImport)
	}
	if err := checkModelPackage(modelPkg); err != nil {
		return nil, err
	}
	modelAlias := ""
	if modelPkg != path.Base(c.ModelImport) {
		modelAlias = modelPkg
	}
	if modelPkg == pkg {
		return nil, fmt.Errorf("%w: the controller's package and the model's are both named %q", ErrBake, pkg)
	}
	field := m.Alias
	if _, clash := reflect.TypeFor[*controller.BaseController]().MethodByName(field); clash {
		field += "Table"
	}
	pluralName, singularName := viewVars(c.Name, modelPkg)
	human := strings.ToLower(utility.Humanize(utility.Underscore(utility.Singularize(c.Name)), "_"))

	var keyType string
	for _, col := range m.Columns {
		if col.Name == m.PrimaryKey {
			keyType = "string"
			if strings.TrimPrefix(col.GoType, "*") == "int" || strings.TrimPrefix(col.GoType, "*") == "int64" {
				// Action arguments are coerced to int (ControllerFactory
				// coerces int, float, bool and string).
				keyType = "int"
			}
		}
	}
	belongsTo := m.aliases(BelongsTo)
	belongsToMany := m.aliases(BelongsToMany)
	var btmProps, btmAliases []string
	for _, a := range m.Associations {
		if a.Kind == BelongsToMany {
			btmProps = append(btmProps, a.Property)
			btmAliases = append(btmAliases, a.Alias)
		}
	}
	var hasMany []string
	for _, a := range m.Associations {
		if a.Kind == HasMany && !m.isJunction(a) {
			hasMany = append(hasMany, a.Alias)
		}
	}
	all := slices.Concat(belongsTo, belongsToMany, m.aliases(HasOne), hasMany)

	lists := m.formLists(singularName)
	needsLists := len(lists) > 0 && (slices.Contains(c.Actions, "add") || slices.Contains(c.Actions, "edit"))
	needsORM := len(btmProps) > 0 && (slices.Contains(c.Actions, "add") || slices.Contains(c.Actions, "edit"))
	var patchAccess string
	if needsORM {
		parts := make([]string, len(btmProps))
		for i, p := range btmProps {
			parts[i] = fmt.Sprintf("%q: true", p)
		}
		var optCalls []string
		optCalls = append(optCalls, "orm.AccessibleFields(map[string]bool{"+strings.Join(parts, ", ")+"})")
		for _, alias := range btmAliases {
			optCalls = append(optCalls, fmt.Sprintf("orm.AssociatedWith(%q, orm.OnlyIDs())", alias))
		}
		patchAccess = ", " + strings.Join(optCalls, ", ")
	}

	data := map[string]any{
		"Package":      pkg,
		"ModelImport":  c.ModelImport,
		"ModelPkg":     modelPkg,
		"ModelAlias":   modelAlias,
		"Name":         c.Name,
		"Field":        field,
		"TableType":    m.Alias + "Table",
		"Entity":       m.Entity,
		"PrimaryKey":   m.PrimaryKey,
		"KeyType":      keyType,
		"Plural":       pluralName,
		"Singular":     singularName,
		"IndexURL":     c.IndexURL(),
		"Lists":        lists,
		"NeedsLists":   needsLists,
		"NeedsORM":     needsORM,
		"PatchAccess":  patchAccess,
		"IndexContain": quoteArgs(belongsTo),
		"ViewContain":  quoteArgs(all),
		"EditContain":  quoteArgs(belongsToMany),
		"Saved":        fmt.Sprintf("The %s has been saved.", human),
		"NotSaved":     fmt.Sprintf("The %s could not be saved. Please, try again.", human),
		"Deleted":      fmt.Sprintf("The %s has been deleted.", human),
		"NotDeleted":   fmt.Sprintf("The %s could not be deleted. Please, try again.", human),
	}
	for _, a := range controllerActions {
		data[utility.Camelize(a, "_")] = slices.Contains(c.Actions, a)
	}
	var listNames []string
	for _, l := range lists {
		listNames = append(listNames, l.Association)
	}
	doc := fmt.Sprintf("%sController manages the rows of the %s table", c.Name, m.Table)
	if len(c.Actions) > 0 {
		doc += ": " + joinAnd(c.Actions) + " actions"
	}
	data["Doc"] = comment(doc + ".")
	data["IndexDoc"] = comment(fmt.Sprintf("Index lists the %s a page at a time%s; the page, sort and direction query parameters choose the page and the order.",
		strings.ToLower(utility.Humanize(utility.Underscore(c.Name), "_")), strings.Replace(with(belongsTo), "its", "their", 1)))
	data["ViewDoc"] = comment(fmt.Sprintf("View shows the %s whose key is id%s, or answers 404.", human, with(all)))
	if needsLists {
		data["ListsDoc"] = comment(fmt.Sprintf("setLists sets the options of the form's selects: the rows of %s, as their keys and display fields.", joinAnd(listNames)))
	}
	return renderController(data)
}

// controllerImports are the packages a baked controller and the
// controllers.go wiring import under their own names.
var controllerImports = []string{"context", "controller", "paging"}

// checkModelPackage refuses a model package name that is not a Go package
// name, or that is named like one of controllerImports: the controller
// would import two packages under one name and not compile.
func checkModelPackage(pkg string) error {
	if err := checkPackage(pkg); err != nil {
		return err
	}
	if slices.Contains(controllerImports, pkg) {
		return fmt.Errorf("%w: the model package is named %q, like a package baked controllers import (%s); give it another package name", ErrBake, pkg, strings.Join(controllerImports, ", "))
	}
	return nil
}

// viewVars returns the names of the view variables that hold the
// controller's entities, ControllerCommand's pluralName and singularName
// made safe as Go identifiers next to an action's own (c, ctx, err, id,
// query, ...) and the model's package. The controller sets them and the
// templates read them, so both come from here.
func viewVars(name, modelPkg string) (plural, singular string) {
	taken := []string{"c", "ctx", "err", "id", "query", "a", "list", "name", "association", "saved", "deleted", modelPkg}
	plural = ident(utility.Variable(name), "Table", taken...)
	singular = utility.Variable(utility.Singularize(name))
	if singular == utility.Variable(name) {
		singular += "Entity"
	}
	return plural, ident(singular, "Entity", append(taken, plural)...)
}

// formList is the view variable holding the options of a form's select
// for an association.
type formList struct{ Var, Association string }

// formLists returns the lists of the forms' selects: belongsTo, then
// belongsToMany, each set under its alias as a variable (+List when it
// would be the entity's variable).
func (m *Model) formLists(singular string) []formList {
	var lists []formList
	for _, alias := range slices.Concat(m.aliases(BelongsTo), m.aliases(BelongsToMany)) {
		v := utility.Variable(alias)
		if v == singular {
			v += "List"
		}
		lists = append(lists, formList{Var: v, Association: alias})
	}
	return lists
}

// with returns ", with its A and B" for the contained associations.
func with(aliases []string) string {
	if len(aliases) == 0 {
		return ""
	}
	return ", with its " + joinAnd(aliases)
}

// quoteArgs writes strings as the arguments of a call: `"A", "B"`.
func quoteArgs(items []string) string {
	q := make([]string, len(items))
	for i, s := range items {
		q[i] = strconv.Quote(s)
	}
	return strings.Join(q, ", ")
}

// ident returns name, with suffix appended when it is a Go keyword, a
// predeclared name or one of taken.
func ident(name, suffix string, taken ...string) string {
	if token.IsKeyword(name) || slices.Contains(taken, name) || predeclared[name] {
		return name + suffix
	}
	return name
}

// predeclared are Go's predeclared identifiers a variable must not hide.
var predeclared = map[string]bool{
	"any": true, "append": true, "bool": true, "byte": true, "cap": true, "clear": true, "close": true,
	"complex": true, "copy": true, "delete": true, "error": true, "false": true, "float64": true,
	"int": true, "len": true, "make": true, "max": true, "min": true, "new": true, "nil": true,
	"panic": true, "print": true, "string": true, "true": true,
}

// isJunction reports whether a is a hasMany to the junction table of one
// of the model's belongsToMany associations, which Bake's
// AssociationFilter leaves out of controllers and templates.
func (m *Model) isJunction(a Association) bool {
	if a.Kind != HasMany {
		return false
	}
	for _, b := range m.Associations {
		if b.Kind == BelongsToMany && utility.Camelize(b.JoinTable, "_") == a.Target {
			return true
		}
	}
	return false
}

// aliases returns the aliases of the model's associations of one kind.
func (m *Model) aliases(kind string) []string {
	var out []string
	for _, a := range m.Associations {
		if a.Kind == kind {
			out = append(out, a.Alias)
		}
	}
	return out
}

var controllerTemplate = template.Must(template.ParseFS(templateFS, "templates/controller/*.tmpl"))

// renderController renders the controller template.
func renderController(data map[string]any) ([]byte, error) {
	return renderWith(controllerTemplate, "controller.go.tmpl", data)
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+(\S+)`)

// ImportPath returns the import path of the package in dir: the module
// of the nearest go.mod at or above dir, joined with dir's path below it.
func ImportPath(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for root := abs; ; {
		gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err == nil {
			m := moduleLine.FindSubmatch(gomod)
			if m == nil {
				return "", fmt.Errorf("%w: %s has no module line", ErrBake, filepath.Join(root, "go.mod"))
			}
			rel, err := filepath.Rel(root, abs)
			if err != nil {
				return "", err
			}
			module := strings.Trim(string(m[1]), `"`)
			if rel == "." {
				return module, nil
			}
			return module + "/" + filepath.ToSlash(rel), nil
		}
		parent := filepath.Dir(root)
		if parent == root {
			return "", fmt.Errorf("%w: no go.mod at or above %s", ErrBake, abs)
		}
		root = parent
	}
}

// PackageName returns the name of the Go package in dir, the package
// clause of its files (tests aside), which need not be the directory's
// name (`bake model --package store --path model`). A directory with no
// Go files is a package named after the directory, as bake would write
// it.
func PackageName(dir string) (string, error) {
	files, err := parseDir(dir, true)
	if err != nil {
		return "", err
	}
	if len(files) > 0 {
		return files[0].Name.Name, nil
	}
	return path.Base(filepath.ToSlash(filepath.Clean(dir))), nil
}
