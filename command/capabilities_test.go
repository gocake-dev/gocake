package command_test

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

const (
	capabilityModule = "github.com/gocake-dev/gocake"
	// maxCapabilityChars bounds every rendered reference, headings and
	// imports included: about 800 tokens.
	maxCapabilityChars = 3200
)

var capabilityTopicNames = []string{"scaffold", "orm", "auth", "migrations", "client", "jobs", "errors"}

// capabilityFile mirrors the embedded topic files.
type capabilityFile struct {
	Topic      string   `json:"topic"`
	Summary    string   `json:"summary"`
	Imports    []string `json:"imports"`
	Signatures []struct {
		Package string   `json:"package"`
		Decls   []string `json:"decls"`
	} `json:"signatures"`
	Example string   `json:"example"`
	Notes   []string `json:"notes"`
}

func readCapabilityFile(t *testing.T, topic string) capabilityFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("capabilities", topic+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f capabilityFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s.json: %v", topic, err)
	}
	return f
}

func runCapabilities(t *testing.T, argv ...string) (int, string, string) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	cmd := command.NewCapabilitiesCommand()
	cmd.SetName("cake capabilities show")
	code, err := console.RunCommand(context.Background(), cmd, argv, console.NewConsoleIo(out, errOut, nil))
	if err != nil {
		t.Fatalf("capabilities show %v: %v", argv, err)
	}
	return code, out.Output(), errOut.Output()
}

// livePackage is the declarations of a framework package, parsed from the
// source tree.
type livePackage struct {
	funcs  map[string]*ast.FuncDecl // "Name" or "Recv.Name"
	types  map[string]*ast.TypeSpec
	values map[string]token.Token // CONST or VAR

	// What the type check of the package reads, and its result once a
	// listed constant or variable asks for its type.
	importPath string
	fset       *token.FileSet
	files      []*ast.File
	checked    *types.Package
	checkErr   error
}

// valueType is the type of the package's constant or variable name, as
// the compiler has it: declared, inferred from the initializer, or
// repeated from the constant above. Types of other packages are printed
// with the package's name ("controller.Controller").
func (p *livePackage) valueType(name string) (string, error) {
	if p.checked == nil && p.checkErr == nil {
		conf := types.Config{Importer: importer.ForCompiler(p.fset, "source", nil)}
		p.checked, p.checkErr = conf.Check(p.importPath, p.fset, p.files, nil)
	}
	if p.checkErr != nil {
		return "", fmt.Errorf("the package does not type-check: %w", p.checkErr)
	}
	obj := p.checked.Scope().Lookup(name)
	if obj == nil {
		return "", fmt.Errorf("the package declares no %s", name)
	}
	return types.TypeString(obj.Type(), func(other *types.Package) string {
		if other == p.checked {
			return ""
		}
		return other.Name()
	}), nil
}

var livePackages = map[string]*livePackage{}

func loadLivePackage(t *testing.T, importPath string) *livePackage {
	t.Helper()
	if p, ok := livePackages[importPath]; ok {
		return p
	}
	rel, ok := strings.CutPrefix(importPath, capabilityModule+"/")
	if !ok {
		t.Fatalf("%s is not a package of %s", importPath, capabilityModule)
	}
	dir := filepath.Join("..", filepath.FromSlash(rel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("package %s: %v", importPath, err)
	}
	fset := token.NewFileSet()
	p := &livePackage{
		funcs: map[string]*ast.FuncDecl{}, types: map[string]*ast.TypeSpec{}, values: map[string]token.Token{},
		importPath: importPath, fset: fset,
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		// The type check reads the files this platform builds.
		if match, err := build.Default.MatchFile(dir, name); err == nil && match {
			p.files = append(p.files, file)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				p.funcs[funcKey(d)] = d
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						p.types[s.Name.Name] = s
					case *ast.ValueSpec:
						for _, n := range s.Names {
							p.values[n.Name] = d.Tok
						}
					}
				}
			}
		}
	}
	if len(p.funcs) == 0 {
		t.Fatalf("package %s has no Go declarations in %s", importPath, dir)
	}
	livePackages[importPath] = p
	return p
}

// typeString prints a type; a function type without its parameter names,
// so that a field's listed signature may leave them out.
func typeString(e ast.Expr) string {
	if ft, ok := e.(*ast.FuncType); ok {
		types := func(fl *ast.FieldList) []string {
			var out []string
			for _, p := range flatten(fl) {
				out = append(out, p.typ)
			}
			return out
		}
		s := "func(" + strings.Join(types(ft.Params), ", ") + ")"
		if res := types(ft.Results); len(res) > 0 {
			s += " (" + strings.Join(res, ", ") + ")"
		}
		return s
	}
	return types.ExprString(e)
}

type param struct{ name, typ string }

// flatten gives a field list one entry per name ("a, b int" is two).
func flatten(fl *ast.FieldList) []param {
	if fl == nil {
		return nil
	}
	var out []param
	for _, f := range fl.List {
		typ := typeString(f.Type)
		if len(f.Names) == 0 {
			out = append(out, param{typ: typ})
		}
		for _, n := range f.Names {
			out = append(out, param{name: n.Name, typ: typ})
		}
	}
	return out
}

func recvType(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return ""
	}
	return typeString(d.Recv.List[0].Type)
}

// funcKey names a function, a method by its receiver's base type.
func funcKey(d *ast.FuncDecl) string {
	recv := recvType(d)
	if recv == "" {
		return d.Name.Name
	}
	recv = strings.TrimPrefix(recv, "*")
	recv, _, _ = strings.Cut(recv, "[")
	return recv + "." + d.Name.Name
}

// sameParams compares a listed parameter list with the live one: the same
// types in the same order, and the same names wherever the listing names.
func sameParams(listed, live []param) error {
	if len(listed) != len(live) {
		return fmt.Errorf("has %d, the source %d", len(listed), len(live))
	}
	for i := range listed {
		if listed[i].typ != live[i].typ {
			return fmt.Errorf("#%d is %s, the source has %s", i+1, listed[i].typ, live[i].typ)
		}
		if listed[i].name != "" && listed[i].name != live[i].name {
			return fmt.Errorf("#%d is named %s, the source names it %s", i+1, listed[i].name, live[i].name)
		}
	}
	return nil
}

// checkDecl verifies one listed declaration against the live package.
func checkDecl(pkg *livePackage, decl string) error {
	if kind, rest, ok := strings.Cut(decl, " "); ok && (kind == "const" || kind == "var") {
		want := map[string]token.Token{"const": token.CONST, "var": token.VAR}[kind]
		names := strings.Split(rest, ", ")
		// The last name may be followed by the type, which is then the type
		// of every name, declared or inferred.
		var listedType string
		names[len(names)-1], listedType, _ = strings.Cut(names[len(names)-1], " ")
		for _, name := range names {
			if got, ok := pkg.values[name]; !ok || got != want {
				return fmt.Errorf("the package declares no %s %s", kind, name)
			}
			if listedType == "" {
				continue
			}
			got, err := pkg.valueType(name)
			if err != nil {
				return err
			}
			if got != listedType {
				return fmt.Errorf("%s %s is %s, the source has %s", kind, name, listedType, got)
			}
		}
		return nil
	}

	file, err := parser.ParseFile(token.NewFileSet(), "decl.go", "package p\n"+decl, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("does not parse as a Go declaration: %w", err)
	}
	if len(file.Decls) != 1 {
		return fmt.Errorf("want one declaration, got %d", len(file.Decls))
	}
	switch d := file.Decls[0].(type) {
	case *ast.FuncDecl:
		live, ok := pkg.funcs[funcKey(d)]
		if !ok {
			return fmt.Errorf("the package declares no %s", funcKey(d))
		}
		if got, want := recvType(d), recvType(live); got != want {
			return fmt.Errorf("receiver is %s, the source has %s", got, want)
		}
		if d.Recv != nil {
			if err := sameParams(flatten(d.Recv), flatten(live.Recv)); err != nil {
				return fmt.Errorf("receiver %w", err)
			}
		}
		if err := sameParams(flatten(d.Type.TypeParams), flatten(live.Type.TypeParams)); err != nil {
			return fmt.Errorf("type parameter %w", err)
		}
		if err := sameParams(flatten(d.Type.Params), flatten(live.Type.Params)); err != nil {
			return fmt.Errorf("parameter %w", err)
		}
		if err := sameParams(flatten(d.Type.Results), flatten(live.Type.Results)); err != nil {
			return fmt.Errorf("result %w", err)
		}
		return nil
	case *ast.GenDecl:
		if d.Tok != token.TYPE || len(d.Specs) != 1 {
			return fmt.Errorf("unsupported declaration")
		}
		spec := d.Specs[0].(*ast.TypeSpec)
		live, ok := pkg.types[spec.Name.Name]
		if !ok {
			return fmt.Errorf("the package declares no type %s", spec.Name.Name)
		}
		if err := sameParams(flatten(spec.TypeParams), flatten(live.TypeParams)); err != nil {
			return fmt.Errorf("type parameter %w", err)
		}
		st, ok := spec.Type.(*ast.StructType)
		liveStruct, liveOK := live.Type.(*ast.StructType)
		if !ok || !liveOK {
			return fmt.Errorf("only struct types are listed, and %s must be one in the source", spec.Name.Name)
		}
		// A listing shows the fields that matter: each must exist with the
		// listed type. An embedded field is known by its type.
		liveFields := map[string]string{}
		for _, f := range flatten(liveStruct.Fields) {
			liveFields[cmpOr(f.name, f.typ)] = f.typ
		}
		for _, f := range flatten(st.Fields) {
			name := cmpOr(f.name, f.typ)
			got, ok := liveFields[name]
			if !ok {
				return fmt.Errorf("%s has no field %s", spec.Name.Name, name)
			}
			if got != f.typ {
				return fmt.Errorf("%s.%s is %s, the source has %s", spec.Name.Name, name, f.typ, got)
			}
		}
		return nil
	}
	return fmt.Errorf("unsupported declaration")
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Every declaration a topic lists exists in the source tree with the same
// receiver, type parameters, parameters and results.
func TestCapabilitySignaturesMatchSource(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("capabilities", "*.json"))
	if err != nil || len(files) != len(capabilityTopicNames) {
		t.Fatalf("want %d topic files, got %v (err %v)", len(capabilityTopicNames), files, err)
	}
	for _, topic := range capabilityTopicNames {
		f := readCapabilityFile(t, topic)
		if f.Topic != topic || f.Summary == "" || len(f.Imports) == 0 || len(f.Signatures) == 0 || f.Example == "" || len(f.Notes) == 0 {
			t.Errorf("%s: incomplete topic", topic)
		}
		for _, imp := range f.Imports {
			loadLivePackage(t, imp)
		}
		n := 0
		for _, group := range f.Signatures {
			if !slices.Contains(f.Imports, group.Package) {
				t.Errorf("%s: declarations of %s, which the imports do not list", topic, group.Package)
			}
			pkg := loadLivePackage(t, group.Package)
			for _, decl := range group.Decls {
				n++
				if err := checkDecl(pkg, decl); err != nil {
					t.Errorf("%s: %s\n\t%s: %v", topic, group.Package, decl, err)
				}
			}
		}
		if n < 6 {
			t.Errorf("%s lists only %d declarations", topic, n)
		}
	}
}

// The verifier itself refuses a declaration that drifted.
func TestCapabilityVerifierDetectsDrift(t *testing.T) {
	pkg := loadLivePackage(t, capabilityModule+"/orm")
	scaffoldPkg := loadLivePackage(t, capabilityModule+"/scaffold")
	clientPkg := loadLivePackage(t, capabilityModule+"/cakehttp/client")
	for _, c := range []struct {
		pkg  *livePackage
		decl string
	}{
		{pkg, "func WriteZero(columns ...int) SaveOption"},
		{pkg, "func WriteZero(names ...string) SaveOption"},
		{pkg, "func WriteZero(columns ...string) error"},
		{pkg, "func WriteZeroes(columns ...string) SaveOption"},
		{pkg, "func (t *Table[E]) Save(ctx context.Context, e *E) (bool, error)"},
		{pkg, "func (t Table[E]) Find() *Query[E]"},
		{pkg, "func (q *Query[E]) Find() *Table[E]"},
		{pkg, "func NewTable[E comparable](config TableConfig) *Table[E]"},
		{pkg, "var WriteZero SaveOption"},
		{scaffoldPkg, "type Scaffold[E any] struct {\n\tWrites bool\n}"},
		{scaffoldPkg, "type Scaffold[E any] struct {\n\tNoSuchField bool\n}"},
		{scaffoldPkg, "type Scaffold[E any] struct {\n\tAuthorize func(context.Context, controller.Controller, *E) error\n}"},
		{scaffoldPkg, "const AllowAdd, AllowEverything WriteActions"},
		// A constant or variable of another type than the listed one: the
		// declared type, the one a constant repeats, and the inferred ones.
		{scaffoldPkg, "const AllowAdd WriteActions2"},
		{scaffoldPkg, "const AllowAdd, AllowEdit int"},
		{scaffoldPkg, "const AllowAdd, AllowEdit, AllowDelete, AllowAllWrites bool"},
		{scaffoldPkg, "const AllowAllWrites int"},
		{scaffoldPkg, "var ErrNilScope string"},
		{scaffoldPkg, "var ErrNilScope *error"},
		{clientPkg, "var ErrEgressBlocked string"},
		{clientPkg, "const ErrEgressBlocked error"},
	} {
		if err := checkDecl(c.pkg, c.decl); err == nil {
			t.Errorf("drifted declaration accepted: %s", c.decl)
		}
	}
	for _, c := range []struct {
		pkg  *livePackage
		decl string
	}{
		{pkg, "func WriteZero(columns ...string) SaveOption"},
		{scaffoldPkg, "const AllowAdd, AllowEdit, AllowDelete, AllowAllWrites WriteActions"},
		{scaffoldPkg, "const AllowAdd, AllowEdit"},
		{scaffoldPkg, "var ErrNilScope error"},
		{clientPkg, "var ErrEgressBlocked error"},
	} {
		if err := checkDecl(c.pkg, c.decl); err != nil {
			t.Errorf("live declaration refused: %s: %v", c.decl, err)
		}
	}
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// Every example is quoted from the compiled samples.
func TestCapabilityExamplesAreCompiled(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "docs", "samples", "capabilities", "capabilities.go"))
	if err != nil {
		t.Fatal(err)
	}
	// A linter directive is no part of the example.
	var lines []string
	for line := range strings.SplitSeq(string(raw), "\n") {
		line, _, _ = strings.Cut(line, " //nolint:")
		lines = append(lines, line)
	}
	source := squash(strings.Join(lines, "\n"))
	for _, topic := range capabilityTopicNames {
		for _, block := range strings.Split(readCapabilityFile(t, topic).Example, "\n\n") {
			if !strings.Contains(source, squash(block)) {
				t.Errorf("%s: example is not an excerpt of docs/samples/capabilities/capabilities.go:\n%s", topic, block)
			}
		}
	}
}

func TestCapabilitiesShowTopics(t *testing.T) {
	for _, topic := range capabilityTopicNames {
		f := readCapabilityFile(t, topic)
		code, out, errOut := runCapabilities(t, topic)
		if code != console.CodeSuccess || errOut != "" {
			t.Fatalf("capabilities show %s = %d, stderr %q", topic, code, errOut)
		}
		if len(out) > maxCapabilityChars {
			t.Errorf("capabilities show %s is %d chars, over %d", topic, len(out), maxCapabilityChars)
		}
		for _, imp := range f.Imports {
			if !strings.Contains(out, fmt.Sprintf("import %q", imp)) {
				t.Errorf("%s: text misses import %s", topic, imp)
			}
		}
		for _, group := range f.Signatures {
			for _, decl := range group.Decls {
				if !strings.Contains(out, decl) {
					t.Errorf("%s: text misses %s", topic, decl)
				}
			}
		}
		if !strings.Contains(out, f.Example) || !strings.Contains(out, f.Notes[len(f.Notes)-1]) {
			t.Errorf("%s: text misses the example or the notes", topic)
		}

		code, raw, errOut := runCapabilities(t, topic, "--json")
		if code != console.CodeSuccess || errOut != "" {
			t.Fatalf("capabilities show %s --json = %d, stderr %q", topic, code, errOut)
		}
		var got command.Capability
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%s: invalid JSON: %v", topic, err)
		}
		if got.SchemaVersion != 1 || got.GoCakeVersion == "" || got.Topic != topic || !slices.Equal(got.Imports, f.Imports) ||
			got.Example != f.Example || !slices.Equal(got.Notes, f.Notes) || len(got.Signatures) == 0 {
			t.Errorf("%s: unexpected JSON: %+v", topic, got)
		}
	}
}

func TestCapabilitiesShowHighlights(t *testing.T) {
	for topic, wants := range map[string][]string{
		"scaffold":   {"scaffold.NewAPI", "Writes", "AllowAllWrites", "FormFields", "DeleteNoContent", "StrictJSON", "ScopeQuery", "ScopeMember", "BeforeMarshal", "AssociationOptions", "ReadAssociations", "authorization.BindScaffold", "ScopedFind", "LoadAuthorized", "routing.Resources", "paging.Settings", "MaxLimit", "Filters []Filter", "FilterSearch"},
		"orm":        {"*Table[E]", "Find()", "Where(", "Get(", "FirstOrFail", "All(", "NewEntity", "PatchEntity", "Save(", "SaveOrFail", `orm.WriteZero("done")`, "snapshot", "SetDirty", "OnBuildRules", "IsUnique(", "orm.TimestampBehavior", "TimestampsAt", "SetValidator"},
		"auth":       {"authentication.NewJWTFlow", "JWTFlowConfig", "ServiceProvider", "Login(", "Refresh(", "Logout(", "IdentityEntity", "RequireIdentity", "RequireAuthController", "EnsureTokenSchema", "authorization.NewRolePermissionPolicy", "token_version", "TokenMigrationVersion", "?token="},
		"migrations": {"NewSource", "BaseMigration", "Table(", "AddColumn", "AddTimestamps", "AddIndex(", `"unique": true`, "Create(ctx)", "cake migrations migrate"},
		"client":     {`import "github.com/gocake-dev/gocake/cakehttp/client"`, "DefaultEgressPolicy", "AllowedSchemes", "AllowedPorts", "AllowedCIDRs", "ValidateURL", "NewSafeHTTPClient", "WithTimeout", "ErrEgressBlocked"},
		"jobs":       {"EnsureSchema", "NewRegistry", "Register[P any]", "NewQueue", "Enqueue(", "EnqueueTx", "RunAllPending", "RunEmbedded", "MigrationSource"},
		"errors":     {"RespondJSON(", "RespondJSONError", "cakehttp.BindJSON[CreateItem]", "WithDisallowUnknownFields", "NewFailedError", "NewFieldError", "422", "NewValidator()", "validation.Rule", "RuleFunc", "RequirePresence", "NotBlank", "InList"},
	} {
		_, out, _ := runCapabilities(t, topic)
		for _, want := range wants {
			if !strings.Contains(out, want) {
				t.Errorf("capabilities show %s misses %q", topic, want)
			}
		}
	}
}

func TestCapabilitiesIndexAllAndUnknown(t *testing.T) {
	code, index, errOut := runCapabilities(t)
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("capabilities show = %d, stderr %q", code, errOut)
	}
	lines := strings.Split(index, "\n")
	if len(lines) != 1+len(capabilityTopicNames) {
		t.Fatalf("the index has %d lines, want a heading and one per topic:\n%s", len(lines), index)
	}
	for i, topic := range capabilityTopicNames {
		if !strings.HasPrefix(lines[i+1], topic+" ") || !strings.Contains(lines[i+1], readCapabilityFile(t, topic).Summary) {
			t.Errorf("index line %d = %q, want topic %s and its description", i+1, lines[i+1], topic)
		}
	}

	code, all, errOut := runCapabilities(t, "all")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("capabilities show all = %d, stderr %q", code, errOut)
	}
	if len(all) > maxCapabilityChars {
		t.Errorf("capabilities show all is %d chars, over %d", len(all), maxCapabilityChars)
	}
	if _, names, _ := strings.Cut(all, "\n"); strings.ContainsAny(names, "()") || strings.Contains(names, "func") {
		t.Errorf("the index of all names declarations, without their signatures:\n%s", all)
	}
	for _, want := range []string{
		"scaffold.NewAPI", "scaffold.Scaffold{Writes AllowPublicWrites FormFields AddFields EditFields ReadAssociations DeleteNoContent StrictJSON Paginate Filters ScopeQuery ScopeMember Authorize BeforeMarshal AfterSave AssociationOptions}", "scaffold.Scaffold.ScopedFind", "scaffold.AllowAllWrites",
		"authorization.BindScaffold", "orm.WriteZero", "orm.Table.SaveOrFail", "orm.Query.FirstOrFail",
		"authentication.NewJWTFlow", "authentication.RequireAuthController", "authorization.NewRolePermissionPolicy",
		"migrations.Table.AddTimestamps", "client.NewSafeHTTPClient", "client.ErrEgressBlocked", "client.EgressPolicy{AllowedHosts AllowedSchemes",
		"jobs.Queue.EnqueueTx", "jobs.RunAllPending", "controller.BaseController.RespondJSONError", "cakehttp.BindJSON", "validation.NewFieldError",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("capabilities show all misses %q:\n%s", want, all)
		}
	}

	for _, argv := range [][]string{{"--json"}, {"all", "--json"}} {
		code, raw, _ := runCapabilities(t, argv...)
		var got command.CapabilityIndex
		if err := json.Unmarshal([]byte(raw), &got); err != nil || code != console.CodeSuccess {
			t.Fatalf("capabilities show %v: code %d, %v", argv, code, err)
		}
		if got.SchemaVersion != 1 || got.GoCakeVersion == "" || len(got.Topics) != len(capabilityTopicNames) {
			t.Fatalf("capabilities show %v: unexpected JSON %+v", argv, got)
		}
		for i, topic := range got.Topics {
			if topic.Topic != capabilityTopicNames[i] || topic.Summary == "" || (len(argv) == 2) != (len(topic.Index) > 0) {
				t.Errorf("capabilities show %v: unexpected topic %+v", argv, topic)
			}
		}
	}

	for _, argv := range [][]string{{"nope"}, {"nope", "--json"}, {"Scaffold"}} {
		code, out, errOut := runCapabilities(t, argv...)
		if code != console.CodeError || out != "" {
			t.Errorf("capabilities show %v = %d, stdout %q; want an error and no output", argv, code, out)
		}
		for _, topic := range append(slices.Clone(capabilityTopicNames), "all") {
			if !strings.Contains(errOut, topic) {
				t.Errorf("capabilities show %v: stderr %q does not name topic %s", argv, errOut, topic)
			}
		}
	}
}

// The command is registered, and runs, without an application.
func TestCapabilitiesRegisteredWithoutApplication(t *testing.T) {
	commands := command.AddDefaultCommands(console.NewCommandCollection(), nil, nil, nil)
	cmd, err := commands.Get("capabilities show")
	if err != nil {
		t.Fatal(err)
	}
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	code, err := console.RunCommand(context.Background(), cmd, []string{"orm"}, console.NewConsoleIo(out, errOut, nil))
	if err != nil || code != console.CodeSuccess || !strings.Contains(out.Output(), "func WriteZero(columns ...string) SaveOption") {
		t.Fatalf("capabilities show orm = %d, %v, stderr %q", code, err, errOut.Output())
	}
}
