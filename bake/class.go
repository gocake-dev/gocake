package bake

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

// ClassKind is a kind of class that ClassCommand bakes from a name alone,
// one of Bake's SimpleBakeCommand subclasses (CommandCommand,
// MiddlewareCommand, ComponentCommand, HelperCommand, BehaviorCommand).
type ClassKind struct {
	// Name is the kind as the command line says it ("command").
	Name string
	// Suffix ends the type's name and, underscored, the file's
	// ("Command": StockCheckCommand in stock_check_command.go).
	Suffix string
	// Dir is the directory the files go to by default, relative to the
	// application's root; its last element is the package name.
	Dir string
	// Description is the command's description in the help listing.
	Description string
}

// The kinds of class that ClassCommand bakes, with gocake's directories
// for CakePHP's src/Command, src/Middleware, src/Controller/Component,
// src/View/Helper and src/Model/Behavior.
var (
	CommandKind    = ClassKind{Name: "command", Suffix: "Command", Dir: "command", Description: "Create a console command."}
	MiddlewareKind = ClassKind{Name: "middleware", Suffix: "Middleware", Dir: "middleware", Description: "Create a middleware."}
	ComponentKind  = ClassKind{Name: "component", Suffix: "Component", Dir: "controller/component", Description: "Create a controller component."}
	HelperKind     = ClassKind{Name: "helper", Suffix: "Helper", Dir: "view/helper", Description: "Create a view helper."}
	BehaviorKind   = ClassKind{Name: "behavior", Suffix: "Behavior", Dir: "model", Description: "Create a model behavior."}
	FormKind       = ClassKind{Name: "form", Suffix: "Form", Dir: "form", Description: "Create a modelless form."}
	MailerKind     = ClassKind{Name: "mailer", Suffix: "Mailer", Dir: "mailer", Description: "Create a mailer."}
	CellKind       = ClassKind{Name: "cell", Suffix: "Cell", Dir: "view/cell", Description: "Create a view cell."}
	EnumKind       = ClassKind{Name: "enum", Suffix: "Enum", Dir: "model/enum", Description: "Create a database enum type."}
	FixtureKind    = ClassKind{Name: "fixture", Suffix: "Fixture", Dir: "fixture", Description: "Create a test fixture."}
)

var classTemplates = template.Must(template.ParseFS(templateFS, "templates/class/*.tmpl"))

var className = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)

// ClassName returns the type name a baked class gets for name, without
// the kind's suffix: name camelized as Bake does ("stock_check" and
// "StockCheck" are "StockCheck"). A name that does not make a Go
// identifier, such as a plugin's "Plugin.Name", is an ErrBake error.
func ClassName(name string) (string, error) {
	n := utility.Camelize(name, "_")
	if !className.MatchString(n) {
		return "", fmt.Errorf("%w: %q is not a name bake can make a type of: use letters, digits and underscores, starting with a letter", ErrBake, name)
	}
	return n, nil
}

// File returns the name of the file of the class name
// ("stock_check_command.go").
func (k ClassKind) File(name string) string {
	return utility.Underscore(name) + "_" + strings.ToLower(k.Suffix) + ".go"
}

// Source returns the formatted Go source of the class name, of kind k,
// in the package pkg. name is a ClassName.
func (k ClassKind) Source(name, pkg string) ([]byte, error) {
	if !className.MatchString(name) {
		return nil, fmt.Errorf("%w: %q is not a class name", ErrBake, name)
	}
	if err := checkPackage(pkg); err != nil {
		return nil, err
	}
	data := map[string]any{
		"Package": pkg,
		"Name":    name,
		// CommandCommand's command_name, the name the command is added
		// under: "StockCheck" is `cake stock_check`.
		"CommandName": utility.Underscore(name),
		// The template function a helper is reached by, as a template
		// refers to a helper by its name with a lower-case first letter.
		"HelperName": utility.Variable(name),
	}
	return renderWith(classTemplates, k.Name+".go.tmpl", data)
}

// ClassCommand is `cake bake <kind> <Name>`, Bake's SimpleBakeCommand: it
// writes the skeleton of a class of its kind, named after the argument,
// to <--path>/<name>_<kind>.go.
type ClassCommand struct {
	console.BaseCommand
	kind ClassKind
}

// NewClassCommand returns the command that bakes classes of kind; an
// application adds one per kind:
//
//	commands.Add("bake command", bake.NewClassCommand(bake.CommandKind))
func NewClassCommand(kind ClassKind) *ClassCommand { return &ClassCommand{kind: kind} }

// Description describes the command in the help listing.
func (c *ClassCommand) Description() string { return c.kind.Description }

// BuildOptionParser defines the name argument and the options.
func (c *ClassCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(fmt.Sprintf("Bake a %s class file.", c.kind.Name)).
		AddArgument(console.ArgumentConfig{Name: "name", Help: fmt.Sprintf("Name of the %s to bake.", c.kind.Name)}).
		AddOptions(
			console.OptionConfig{Name: "path", Default: c.kind.Dir, Help: "The directory to write the file to."},
			console.OptionConfig{Name: "package", Help: "The Go package of the file; the last element of --path by default."},
			console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force overwriting existing files without prompting."},
			noTestOption,
		)
}

// Execute bakes the class. Without a name it is an error, as in Bake.
func (c *ClassCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	arg, _ := args.Argument("name")
	if arg == "" {
		return console.CodeError, io.Abort("You must provide a name to bake a "+c.kind.Name, console.CodeError)
	}
	name, err := ClassName(arg)
	if err != nil {
		return console.CodeError, err
	}
	dir, _ := args.Option("path")
	pkg, _ := args.Option("package")
	if pkg == "" {
		pkg = path.Base(filepath.ToSlash(filepath.Clean(dir)))
	}
	src, err := c.kind.Source(name, pkg)
	if err != nil {
		return console.CodeError, err
	}
	force, _ := args.BooleanOption("force")
	if _, err := createFile(io, filepath.Join(dir, c.kind.File(name)), string(src), force); err != nil {
		return console.CodeError, err
	}
	// BakeCommand::deleteEmptyFile: the directory is no longer empty.
	if err := deleteGitkeep(io, dir); err != nil {
		return console.CodeError, err
	}
	t, _ := LookupTestType(c.kind.Name)
	if err := bakeTestUnless(args, io, TestCase{Type: t, Class: name + c.kind.Suffix, Package: pkg, Dir: dir}, force); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}
