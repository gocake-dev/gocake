package bake

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

// TestType is a kind of class `bake test` writes a test for, one of
// TestCommand's $classTypes that gocake has.
type TestType struct {
	// Name is the type as the command line says it ("table").
	Name string
	// Suffix ends the class's name ("Table": ArticlesTable); an entity
	// has none.
	Suffix string
	// Dir is the directory of the classes by default.
	Dir string
}

// TestTypes are the types `bake test` knows, in TestCommand's order.
// Bake's generic "class" needs PHP's autoloader (specs/bake-generators.md).
var TestTypes = []TestType{
	{Name: "entity", Dir: "model"},
	{Name: "table", Suffix: "Table", Dir: "model"},
	{Name: "controller", Suffix: "Controller", Dir: "controller"},
	{Name: "component", Suffix: ComponentKind.Suffix, Dir: ComponentKind.Dir},
	{Name: "behavior", Suffix: BehaviorKind.Suffix, Dir: BehaviorKind.Dir},
	{Name: "helper", Suffix: HelperKind.Suffix, Dir: HelperKind.Dir},
	{Name: "command", Suffix: CommandKind.Suffix, Dir: CommandKind.Dir},
	{Name: "middleware", Suffix: MiddlewareKind.Suffix, Dir: MiddlewareKind.Dir},
	{Name: "form", Suffix: FormKind.Suffix, Dir: FormKind.Dir},
	{Name: "mailer", Suffix: MailerKind.Suffix, Dir: MailerKind.Dir},
	{Name: "cell", Suffix: CellKind.Suffix, Dir: CellKind.Dir},
	{Name: "enum", Suffix: EnumKind.Suffix, Dir: EnumKind.Dir},
	{Name: "fixture", Suffix: FixtureKind.Suffix, Dir: FixtureKind.Dir},
}

// LookupTestType returns the type named name, in any case or as
// underscored words ("Table", "table"), TestCommand::normalize.
func LookupTestType(name string) (TestType, bool) {
	n := strings.ToLower(utility.Camelize(utility.Underscore(name), "_"))
	for _, t := range TestTypes {
		if t.Name == n {
			return t, true
		}
	}
	return TestType{}, false
}

// ClassName returns the name of the class name of type t: name camelized
// with t's suffix added when it lacks it ("articles" and "ArticlesTable"
// are "ArticlesTable"), TestCommand::getRealClassName.
func (t TestType) ClassName(name string) (string, error) {
	n, err := ClassName(name)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(n, t.Suffix) {
		n += t.Suffix
	}
	return n, nil
}

// File returns the name of the test file of class, "<name>_<type>_test.go"
// ("articles_table_test.go"), next to the class's own file.
func (t TestType) File(class string) string {
	return utility.Underscore(strings.TrimSuffix(class, t.Suffix)) + "_" + t.Name + "_test.go"
}

// Import paths the skeletons use.
const (
	gocakePath     = "github.com/gocake-dev/gocake/"
	cakehttpPath   = gocakePath + "cakehttp"
	consolePath    = gocakePath + "console"
	controllerPath = gocakePath + "controller"
	ormPath        = gocakePath + "orm"
	viewPath       = gocakePath + "view"
)

// TestCase is the test skeleton of one class: Bake's test_case template,
// with the constructor call of generateConstructor. Bake marks one test
// per method incomplete; a Go skeleton passes instead: it makes the class
// as an application does and checks the result can be used for what its
// type is for, and its doc comment lists the methods still to test.
type TestCase struct {
	Type    TestType
	Class   string
	Package string
	// Dir is the class's package directory, read with go/parser for the
	// class's constructor, fields and methods.
	Dir string
}

var testTemplate = template.Must(template.ParseFS(templateFS, "templates/test/*.tmpl"))

// classInfo is what bake reads about a class from its package.
type classInfo struct {
	spec    *ast.TypeSpec
	file    *ast.File // the file that declares the class
	ctor    *ast.FuncDecl
	ctorIn  *ast.File
	methods []string
	types   map[string]*ast.TypeSpec // the package's types
	funcs   map[string]*ast.FuncDecl // the package's functions
}

// readClass reads class from the package in dir.
func readClass(dir, class string) (*classInfo, error) {
	files, err := parseDir(dir, true)
	if err != nil {
		return nil, err
	}
	info := &classInfo{types: map[string]*ast.TypeSpec{}, funcs: map[string]*ast.FuncDecl{}}
	for _, f := range files {
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.GenDecl:
				for _, s := range d.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok {
						info.types[ts.Name.Name] = ts
						if ts.Name.Name == class {
							info.spec, info.file = ts, f.File
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil {
					info.funcs[d.Name.Name] = d
					if d.Name.Name == "New"+class {
						info.ctor, info.ctorIn = d, f.File
					}
					continue
				}
				if receiverName(d) == class && d.Name.IsExported() {
					info.methods = append(info.methods, d.Name.Name)
				}
			}
		}
	}
	if info.spec == nil {
		return nil, fmt.Errorf("%w: the package in %s declares no type %s", ErrBake, dir, class)
	}
	return info, nil
}

// receiverName returns the type name of a method's receiver.
func receiverName(fn *ast.FuncDecl) string {
	t := fn.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if ix, ok := t.(*ast.IndexExpr); ok {
		t = ix.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// hasMethod reports whether the class declares the method name.
func (c *classInfo) hasMethod(name string) bool { return slices.Contains(c.methods, name) }

// imports returns the import paths of f by the name the file uses.
func imports(f *ast.File) map[string]string {
	m := map[string]string{}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		m[name] = p
	}
	return m
}

// testBody collects the lines and imports of a skeleton.
type testBody struct {
	lines   []string
	imports map[string]string // import path to the name the file uses
	// ctrl and view say that the lines declare ctrl, the controller a
	// component is made for, and v, the view a helper is made for.
	ctrl, view bool
	// tested are the methods whose result the lines check.
	tested []string
}

// use imports p under name and returns name.
func (b *testBody) use(p, name string) string {
	b.imports[p] = name
	return name
}

// pkg imports a package under its last path element and returns that.
func (b *testBody) pkg(p string) string { return b.use(p, path.Base(p)) }

func (b *testBody) add(lines ...string) { b.lines = append(b.lines, lines...) }

// Source returns the formatted Go source of the test.
func (tc TestCase) Source() ([]byte, error) {
	if err := checkPackage(tc.Package); err != nil {
		return nil, err
	}
	info, err := readClass(tc.Dir, tc.Class)
	if err != nil {
		return nil, err
	}
	b := &testBody{imports: map[string]string{}}
	b.pkg("testing")
	subject := utility.Variable(tc.Class)
	if subject == "t" || subject == "" {
		subject = "subject"
	}
	isPointer, err := tc.construct(b, info, subject)
	if err != nil {
		return nil, err
	}
	tc.check(b, info, subject, isPointer)
	doc := fmt.Sprintf("Test%s makes %s %s as an application does and checks that it can be used as %s %s.",
		tc.Class, article(tc.Class), tc.Class, article(tc.Type.Name), tc.Type.Name)
	untested := slices.DeleteFunc(slices.Clone(info.methods), func(m string) bool { return slices.Contains(b.tested, m) })
	if len(untested) > 0 {
		doc += "\n\nMethods of " + tc.Class + " still to test: " + joinAnd(untested) + "."
	}
	var std, other []string
	for _, p := range sortedKeys(b.imports) {
		line := strconv.Quote(p)
		if b.imports[p] != path.Base(p) {
			line = b.imports[p] + " " + line
		}
		if strings.Contains(strings.SplitN(p, "/", 2)[0], ".") {
			other = append(other, line)
		} else {
			std = append(std, line)
		}
	}
	data := map[string]any{
		"Package":    tc.Package,
		"Class":      tc.Class,
		"Doc":        docComment(doc),
		"StdImports": std,
		"Imports":    other,
		"Body":       b.lines,
	}
	return renderWith(testTemplate, "test_case.go.tmpl", data)
}

// docComment writes paragraphs separated by blank lines as a wrapped doc
// comment.
func docComment(text string) string {
	paras := strings.Split(text, "\n\n")
	for i, p := range paras {
		paras[i] = comment(p)
	}
	return strings.Join(paras, "\n//\n")
}

// article returns "a" or "an" for word.
func article(word string) string {
	if word != "" && strings.ContainsRune("AEIOUaeiou", rune(word[0])) {
		return "an"
	}
	return "a"
}

// construct writes the lines that make the subject, generateConstructor:
// the class's New<Class> called with what each parameter needs, or a
// pointer to the zero value of a struct without one (an entity). It
// reports whether the subject is a pointer.
func (tc TestCase) construct(b *testBody, info *classInfo, subject string) (bool, error) {
	if info.ctor == nil {
		if tc.Type.Name == "enum" {
			b.add(fmt.Sprintf("var %s %s", subject, tc.Class))
			return false, nil
		}
		if _, ok := info.spec.Type.(*ast.StructType); !ok {
			return false, fmt.Errorf("%w: %s has no constructor New%s", ErrBake, tc.Class, tc.Class)
		}
		b.add(fmt.Sprintf("%s := &%s{}", subject, tc.Class))
		return true, nil
	}
	ctor := "New" + tc.Class
	results := info.ctor.Type.Results
	var isPointer, withErr bool
	switch {
	case results != nil && len(results.List) == 2 && len(results.List[0].Names) <= 1 && isIdent(results.List[1].Type, "error"):
		withErr = true
		fallthrough
	case results != nil && len(results.List) == 1 && len(results.List[0].Names) <= 1:
		r := results.List[0].Type
		if star, ok := r.(*ast.StarExpr); ok {
			r, isPointer = star.X, true
		}
		if !isIdent(r, tc.Class) {
			return false, fmt.Errorf("%w: %s returns a %s, not a %s", ErrBake, ctor, typeString(results.List[0].Type), tc.Class)
		}
	default:
		return false, fmt.Errorf("%w: %s does not return a %s", ErrBake, ctor, tc.Class)
	}
	var args []string
	fileImports := imports(info.ctorIn)
	for _, field := range info.ctor.Type.Params.List {
		arg, err := tc.argument(b, info, fileImports, field.Type)
		if err != nil {
			return false, err
		}
		for range max(len(field.Names), 1) {
			args = append(args, arg)
		}
	}
	call := ctor + "(" + strings.Join(args, ", ") + ")"
	if withErr {
		b.add(subject+", err := "+call, "if err != nil {", fmt.Sprintf("t.Fatalf(%q, err)", ctor+": %v"), "}")
	} else {
		b.add(subject + " := " + call)
	}
	if isPointer {
		b.add("if "+subject+" == nil {", fmt.Sprintf("t.Fatal(%q)", ctor+" returned nil"), "}")
	}
	return isPointer, nil
}

// isIdent reports whether e is the identifier name.
func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// argument returns the expression a skeleton passes for a constructor
// parameter of type e: the zero configuration for a struct of the
// package, a controller or a view for a component or a helper (declared
// as ctrl and v), a new table for a table, the test's context. Any other
// type is an error: bake cannot know what a valid value is.
func (tc TestCase) argument(b *testBody, info *classInfo, fileImports map[string]string, e ast.Expr) (string, error) {
	cannot := fmt.Errorf("%w: New%s takes a %s, which bake test cannot make; write the test by hand", ErrBake, tc.Class, typeString(e))
	star, isPointer := e.(*ast.StarExpr)
	if isPointer {
		e = star.X
	}
	switch e := e.(type) {
	case *ast.Ident:
		ts, ok := info.types[e.Name]
		if !ok {
			return "", cannot
		}
		if isPointer {
			if fn, ok := info.funcs["New"+e.Name]; ok && fn.Type.Params.NumFields() == 0 && returnsPointerTo(fn, e.Name) {
				return "New" + e.Name + "()", nil
			}
			return "", cannot
		}
		if _, ok := ts.Type.(*ast.StructType); ok {
			return e.Name + "{}", nil
		}
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		if !ok {
			return "", cannot
		}
		p, ok := fileImports[x.Name]
		if !ok {
			return "", cannot
		}
		switch {
		case p == "context" && e.Sel.Name == "Context" && !isPointer:
			return "t.Context()", nil
		case p == controllerPath && e.Sel.Name == "BaseController" && isPointer:
			b.add("ctrl := &" + b.pkg(controllerPath) + ".BaseController{}")
			b.ctrl = true
			return "ctrl", nil
		case p == viewPath && e.Sel.Name == "View" && isPointer:
			v := b.pkg(viewPath)
			b.add(fmt.Sprintf("v := %s.NewBuilder().Build(%s.NewTemplates(%s.MapFS{}, false), nil)", v, v, b.pkg("testing/fstest")))
			b.view = true
			return "v", nil
		case isPointer && strings.HasSuffix(e.Sel.Name, "Table") && p != ormPath:
			// A table of another package, as a controller takes one:
			// bake model gives every table a New<Name>Table().
			return b.use(p, x.Name) + ".New" + e.Sel.Name + "()", nil
		}
	}
	return "", cannot
}

// check writes the lines that use the subject as its type is used.
func (tc TestCase) check(b *testBody, info *classInfo, subject string, isPointer bool) {
	switch tc.Type.Name {
	case "table":
		if embedsORMTable(info) {
			alias := strings.TrimSuffix(tc.Class, "Table")
			b.add(fmt.Sprintf("if got := %s.Alias(); got != %q {", subject, alias),
				fmt.Sprintf("t.Errorf(%q, got)", "Alias() = %q, want "+strconv.Quote(alias)), "}")
		}
	case "entity":
		if columns := entityColumns(info); len(columns) > 0 && isPointer {
			b.add("for _, column := range "+quoteList(columns)+" {",
				fmt.Sprintf("if _, ok := %s.ColumnValue(%s, column); !ok {", b.pkg(ormPath), subject),
				`t.Errorf("the ORM does not read the column %s", column)`, "}", "}")
		}
	case "command":
		if info.hasMethod("Execute") && isPointer {
			c, ct := b.pkg(consolePath), b.pkg(consolePath+"/consoletest")
			b.add(fmt.Sprintf("out, errOut := %s.NewStubOutput(), %s.NewStubOutput()", ct, ct),
				fmt.Sprintf("code, err := %s.RunCommand(t.Context(), %s, nil, %s.NewConsoleIo(out, errOut, nil))", c, subject, c),
				fmt.Sprintf("if err != nil || code != %s.CodeSuccess {", c),
				`t.Errorf("without arguments: exit %d, %v\n%s", code, err, errOut.Output())`, "}")
		}
	case "middleware":
		if info.hasMethod("Process") {
			h := b.pkg(cakehttpPath)
			b.add(fmt.Sprintf("req := %s.NewServerRequest(%s.NewRequest(%s.MethodGet, \"/\", nil))", h, b.pkg("net/http/httptest"), b.pkg("net/http")),
				fmt.Sprintf("res, err := %s.Process(req, %s.HandlerFunc(func(*%s.ServerRequest) (*%s.Response, error) {", subject, h, h, h),
				fmt.Sprintf("return %s.NewResponse(), nil", h), "}))",
				"if err != nil || res == nil {", `t.Errorf("Process: %v, %v", res, err)`, "}")
		}
	case "component":
		if info.hasMethod("Controller") && b.ctrl {
			b.add("if "+subject+".Controller() != ctrl {", `t.Error("the component does not belong to its controller")`, "}")
			b.tested = append(b.tested, "Controller")
		}
	case "helper":
		if info.hasMethod("View") && b.view {
			b.add("if "+subject+".View() != v {", `t.Error("the helper does not belong to its view")`, "}")
			b.tested = append(b.tested, "View")
		}
	case "enum":
		if info.hasMethod("EnumCases") {
			b.add("_ = " + subject + ".EnumCases()")
			b.tested = append(b.tested, "EnumCases")
		}
	case "behavior":
		if info.hasMethod("BeforeSave") && isPointer {
			name := strings.TrimSuffix(tc.Class, "Behavior")
			o := b.pkg(ormPath)
			b.add("type entity struct {", "ID int `orm:\"id\"`", "}",
				fmt.Sprintf("table := %s.NewTable[entity](%s.TableConfig{Alias: \"Things\", Table: \"things\", PrimaryKey: []string{\"id\"}})", o, o),
				fmt.Sprintf("table.AddBehavior(%q, %s)", name, subject),
				fmt.Sprintf("if !table.HasBehavior(%q) {", name),
				`t.Error("the behavior is not attached to the table")`, "}")
		}
	}
}

// embedsORMTable reports whether the class embeds *orm.Table[E], as a
// baked table does, and so has Alias.
func embedsORMTable(info *classInfo) bool {
	st, ok := info.spec.Type.(*ast.StructType)
	if !ok {
		return false
	}
	fileImports := imports(info.file)
	for _, f := range st.Fields.List {
		if len(f.Names) > 0 {
			continue
		}
		star, ok := f.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		ix, ok := star.X.(*ast.IndexExpr)
		if !ok {
			continue
		}
		sel, ok := ix.X.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Table" {
			continue
		}
		if x, ok := sel.X.(*ast.Ident); ok && fileImports[x.Name] == ormPath {
			return true
		}
	}
	return false
}

// entityColumns returns the columns the struct's fields name in their orm
// tags, in order; association properties (a *T or []T of an entity of the
// package) are not columns.
func entityColumns(info *classInfo) []string {
	st, ok := info.spec.Type.(*ast.StructType)
	if !ok {
		return nil
	}
	var columns []string
	for _, f := range st.Fields.List {
		if f.Tag == nil || len(f.Names) == 0 {
			continue
		}
		tag, err := strconv.Unquote(f.Tag.Value)
		if err != nil {
			continue
		}
		if isAssociation(info, f.Type) {
			continue
		}
		col, ok := reflect.StructTag(tag).Lookup("orm")
		col, _, _ = strings.Cut(col, ",")
		if ok && col != "" && col != "-" {
			columns = append(columns, col)
		}
	}
	return columns
}

// isAssociation reports whether a field of type e holds associated
// entities: T, *T or []T of a struct type declared in the package.
func isAssociation(info *classInfo, e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
			continue
		case *ast.ArrayType:
			e = x.Elt
			continue
		case *ast.Ident:
			ts, ok := info.types[x.Name]
			if !ok {
				return false
			}
			_, isStruct := ts.Type.(*ast.StructType)
			return isStruct
		}
		return false
	}
}

// TestClasses returns the classes of type t that the package in dir
// declares, sorted, TestCommand::_getClassOptions: the struct types named
// with t's suffix, or for entities the structs with orm-tagged fields.
func TestClasses(t TestType, dir string) ([]string, error) {
	files, err := parseDir(dir, false)
	if err != nil {
		return nil, err
	}
	var classes []string
	for _, f := range files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, s := range g.Specs {
				ts, ok := s.(*ast.TypeSpec)
				if !ok || !ts.Name.IsExported() || ts.TypeParams != nil {
					continue
				}
				if _, isStruct := ts.Type.(*ast.StructType); !isStruct {
					continue
				}
				name := ts.Name.Name
				if t.Suffix != "" && strings.HasSuffix(name, t.Suffix) && name != t.Suffix {
					classes = append(classes, name)
				}
				if t.Suffix == "" && len(entityColumns(&classInfo{spec: ts})) > 0 {
					classes = append(classes, name)
				}
			}
		}
	}
	slices.Sort(classes)
	return classes, nil
}

// TestCommand is `cake bake test <type> <name>`, Bake's TestCommand: it
// writes the test skeleton of a class next to the class.
type TestCommand struct {
	console.BaseCommand
}

// NewTestCommand returns the command.
func NewTestCommand() *TestCommand { return &TestCommand{} }

// Description describes the command in the help listing.
func (c *TestCommand) Description() string { return "Create a test case skeleton for a class." }

// BuildOptionParser defines the type and name arguments and the options.
func (c *TestCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription("Bake test case skeletons for classes.").
		AddArgument(console.ArgumentConfig{Name: "type", Help: "Type of class to bake, can be any of the following: " + testTypeNames() + "."}).
		AddArgument(console.ArgumentConfig{Name: "name", Help: "An existing class to bake tests for."}).
		AddOptions(
			console.OptionConfig{Name: "path", Help: "The directory of the class; the type's directory by default (model, controller, controller/<prefix> with --prefix, ...)."},
			console.OptionConfig{Name: "package", Help: "The Go package of the class; the last element of --path by default."},
			console.OptionConfig{Name: "prefix", Help: "Use when baking tests for prefixed controllers."},
			console.OptionConfig{Name: "all", Boolean: true, Help: "Bake all classes of the given type"},
			console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force overwriting existing files without prompting."},
		)
}

// testTypeNames lists the types for the help.
func testTypeNames() string {
	names := make([]string, len(TestTypes))
	for i, t := range TestTypes {
		names[i] = t.Name
	}
	return strings.Join(names, ", ")
}

// Execute bakes the test, or lists the types or the classes of a type.
func (c *TestCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	typeName, _ := args.Argument("type")
	if typeName == "" {
		io.Print(console.Normal, 2, "You must provide a class type to bake a test for. The valid types are:")
		for i, t := range TestTypes {
			io.Out(fmt.Sprintf("%d. %s", i+1, t.Name))
		}
		io.Out("", "Re-run your command as `cake bake <type> <classname>`")
		return console.CodeSuccess, nil
	}
	t, ok := LookupTestType(typeName)
	if !ok {
		return console.CodeError, fmt.Errorf("%w: invalid object type: %s; the types are %s", ErrBake, typeName, testTypeNames())
	}
	dir, _ := args.Option("path")
	if dir == "" {
		dir = filepath.FromSlash(t.Dir)
		if t.Name == "controller" {
			prefix, err := prefixOption(args)
			if err != nil {
				return console.CodeError, err
			}
			dir = filepath.Join(dir, filepath.FromSlash(strings.ToLower(prefix)))
		}
	}
	pkg, _ := args.Option("package")
	if pkg == "" {
		pkg = path.Base(filepath.ToSlash(filepath.Clean(dir)))
	}
	force, _ := args.BooleanOption("force")
	if all, _ := args.BooleanOption("all"); all {
		classes, err := TestClasses(t, dir)
		if err != nil {
			return console.CodeError, err
		}
		var failed []string
		for _, class := range classes {
			done, err := BakeTest(io, TestCase{Type: t, Class: class, Package: pkg, Dir: dir}, force)
			if done {
				io.Success("Done - " + class)
			} else {
				io.Error("Failed - " + class)
				if err != nil {
					io.Error(err.Error())
					failed = append(failed, class)
				}
			}
		}
		io.Info("Bake finished")
		if len(failed) > 0 {
			return console.CodeError, fmt.Errorf("%w: %d of %d tests could not be baked: %s", ErrBake, len(failed), len(classes), strings.Join(failed, ", "))
		}
		return console.CodeSuccess, nil
	}
	name, _ := args.Argument("name")
	if name == "" {
		classes, err := TestClasses(t, dir)
		if err != nil {
			return console.CodeError, err
		}
		io.Print(console.Normal, 2, "You must provide a class to bake a test for. Some possible options are:")
		for i, class := range classes {
			io.Out(fmt.Sprintf("%d. %s", i+1, class))
		}
		io.Out("", "Re-run your command as `cake bake "+t.Name+" <classname>`")
		return console.CodeSuccess, nil
	}
	class, err := t.ClassName(name)
	if err != nil {
		return console.CodeError, err
	}
	done, err := BakeTest(io, TestCase{Type: t, Class: class, Package: pkg, Dir: dir}, force)
	if err != nil {
		return console.CodeError, err
	}
	if done {
		io.Success("Done")
	}
	return console.CodeSuccess, nil
}

// BakeTest writes the test of tc to its directory, TestCommand::bake, and
// reports whether it was written (false when the user keeps an existing
// file).
func BakeTest(io *console.ConsoleIo, tc TestCase, force bool) (bool, error) {
	src, err := tc.Source()
	if err != nil {
		return false, err
	}
	io.Quiet("", fmt.Sprintf("Baking test case for %s.%s ...", tc.Package, tc.Class))
	if err := deleteGitkeep(io, tc.Dir); err != nil {
		return false, err
	}
	return createFile(io, filepath.Join(tc.Dir, tc.Type.File(tc.Class)), string(src), force)
}

// bakeTestUnless bakes the test of a class a generator has just written,
// as the generators' bakeTest does, unless --no-test is given.
func bakeTestUnless(args *console.Arguments, io *console.ConsoleIo, tc TestCase, force bool) error {
	if skip, _ := args.BooleanOption("no-test"); skip {
		return nil
	}
	_, err := BakeTest(io, tc, force)
	return err
}

// noTestOption is the generators' --no-test.
var noTestOption = console.OptionConfig{Name: "no-test", Boolean: true, Help: "Do not generate a test skeleton."}

// deleteGitkeep removes the .gitkeep that kept the empty directory dir
// in git, BakeCommand::deleteEmptyFile.
func deleteGitkeep(io *console.ConsoleIo, dir string) error {
	keep := filepath.Join(dir, ".gitkeep")
	switch err := os.Remove(keep); {
	case err == nil:
		io.Out(fmt.Sprintf("<success>Deleted</success> `%s`", keep))
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("bake: %w", err)
	}
	return nil
}
