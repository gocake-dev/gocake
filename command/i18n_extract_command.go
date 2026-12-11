package command

import (
	"context"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

// I18nExtractCommand scans Go source files and templates for i18n translation
// calls (i18n.T/Tn/Td/Tdn/Tx/Txn/Tdx/Tdxn, *Context variants, CakePHP's
// __/__n/__d/__dn/__x/__xn/__dx/__dxn, and EnumCase/Label definitions) and
// writes gettext .pot template files (`cake i18n extract`), porting CakePHP's
// I18nExtractCommand.
type I18nExtractCommand struct {
	Command
	opts I18nOptions
}

// NewI18nExtractCommand creates an I18nExtractCommand configured with opts.
func NewI18nExtractCommand(opts I18nOptions) *I18nExtractCommand {
	return &I18nExtractCommand{opts: opts}
}

// Description describes the command in the help listing.
func (c *I18nExtractCommand) Description() string {
	return "Extract i18n POT files from application source files."
}

// BuildOptionParser defines the extraction options.
func (c *I18nExtractCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		c.Description()+"\n\nSource files are parsed and string literal format strings "+
			"provided to the <info>i18n.T</info> / <info>__</info> family of functions are extracted.",
	).AddOptions(
		console.OptionConfig{Name: "app", Help: "Directory where your application is located."},
		console.OptionConfig{Name: "paths", Help: "Comma separated list of paths that are searched for source files."},
		console.OptionConfig{
			Name:    "merge",
			Help:    "Merge all domain strings into a single default.pot file.",
			Default: "no",
			Choices: []string{"yes", "no"},
		},
		console.OptionConfig{Name: "output", Help: "Full path to output directory."},
		console.OptionConfig{Name: "files", Help: "Comma separated list of files to parse."},
		console.OptionConfig{
			Name:    "exclude-plugins",
			Boolean: true,
			Default: "1",
			Help:    "Ignores all files in plugins if this command is run inside from the same app directory.",
		},
		console.OptionConfig{
			Name:  "plugin",
			Short: "p",
			Help:  "Extracts tokens only from the plugin specified and puts the result in the plugin's `locales` directory.",
		},
		console.OptionConfig{
			Name: "exclude",
			Help: "Comma separated list of directories to exclude. Any path containing a path segment with the provided values will be skipped. E.g. test,vendors",
		},
		console.OptionConfig{Name: "overwrite", Boolean: true, Help: "Always overwrite existing .pot files."},
		console.OptionConfig{
			Name:    "extract-core",
			Help:    "Extract messages from the gocake core libraries.",
			Choices: []string{"yes", "no"},
		},
		console.OptionConfig{Name: "no-location", Boolean: true, Help: "Do not write file locations for each extracted message."},
		console.OptionConfig{Name: "marker-error", Boolean: true, Help: "Display marker errors."},
	)
}

type extractSpec struct {
	skipArgs int
	fields   []string
}

var goExtractSpecs = map[string]extractSpec{
	"T":           {0, []string{"singular"}},
	"TContext":    {1, []string{"singular"}},
	"Tn":          {0, []string{"singular", "plural"}},
	"TnContext":   {1, []string{"singular", "plural"}},
	"Td":          {0, []string{"domain", "singular"}},
	"TdContext":   {1, []string{"domain", "singular"}},
	"Tdn":         {0, []string{"domain", "singular", "plural"}},
	"TdnContext":  {1, []string{"domain", "singular", "plural"}},
	"Tx":          {0, []string{"context", "singular"}},
	"TxContext":   {1, []string{"context", "singular"}},
	"Txn":         {0, []string{"context", "singular", "plural"}},
	"TxnContext":  {1, []string{"context", "singular", "plural"}},
	"Tdx":         {0, []string{"domain", "context", "singular"}},
	"TdxContext":  {1, []string{"domain", "context", "singular"}},
	"Tdxn":        {0, []string{"domain", "context", "singular", "plural"}},
	"TdxnContext": {1, []string{"domain", "context", "singular", "plural"}},
	"__":          {0, []string{"singular"}},
	"__n":         {0, []string{"singular", "plural"}},
	"__d":         {0, []string{"domain", "singular"}},
	"__dn":        {0, []string{"domain", "singular", "plural"}},
	"__x":         {0, []string{"context", "singular"}},
	"__xn":        {0, []string{"context", "singular", "plural"}},
	"__dx":        {0, []string{"domain", "context", "singular"}},
	"__dxn":       {0, []string{"domain", "context", "singular", "plural"}},
}

type extractedEntry struct {
	domain     string
	msgid      string
	msgctxt    string
	plural     string
	hasPlural  bool
	references []fileRef
}

type fileRef struct {
	file string
	line int
}

type extractState struct {
	root             string
	appPath          string
	corePath         string
	paths            []string
	files            []string
	exclude          []string
	output           string
	merge            bool
	extractCore      bool
	markerError      bool
	countMarkerError int
	noLocation       bool
	overwrite        bool
	verbose          bool

	// ordered domains and entries per domain
	domains     []string
	entriesByID map[string]*extractedEntry
	domainOrder map[string][]string
}

func newExtractState(opts I18nOptions) *extractState {
	root := opts.root()
	appPath := opts.AppPath
	if appPath == "" {
		appPath = root
	}
	return &extractState{
		root:        root,
		appPath:     appPath,
		corePath:    opts.CorePath,
		entriesByID: map[string]*extractedEntry{},
		domainOrder: map[string][]string{},
	}
}

func (s *extractState) addTranslation(domain, msgid, msgctxt, plural string, hasPlural bool, file string, line int) {
	if domain == "" {
		domain = "default"
	}
	key := domain + "\x00" + msgctxt + "\x00" + msgid
	entry, exists := s.entriesByID[key]
	if !exists {
		entry = &extractedEntry{
			domain:  domain,
			msgid:   msgid,
			msgctxt: msgctxt,
		}
		s.entriesByID[key] = entry
		if _, ok := s.domainOrder[domain]; !ok {
			s.domains = append(s.domains, domain)
		}
		s.domainOrder[domain] = append(s.domainOrder[domain], key)
	}
	if hasPlural {
		entry.hasPlural = true
		entry.plural = plural
	}
	if file != "" {
		ref := fileRef{file: file, line: line}
		if !slices.Contains(entry.references, ref) {
			entry.references = append(entry.references, ref)
		}
	}
}

// Execute runs the extraction workflow.
func (c *I18nExtractCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	s := newExtractState(c.opts)
	if appOpt, _ := args.Option("app"); appOpt != "" {
		s.appPath = appOpt
	}
	if excl, _ := args.Option("exclude"); excl != "" {
		s.exclude = splitCSV(excl)
	}
	if filesOpt, _ := args.Option("files"); filesOpt != "" {
		s.files = splitCSV(filesOpt)
	}
	if pathsOpt, _ := args.Option("paths"); pathsOpt != "" {
		s.paths = splitCSV(pathsOpt)
	}

	var pluginName string
	if pluginOpt, _ := args.Option("plugin"); pluginOpt != "" {
		pluginName = camelizePluginName(pluginOpt)
		if len(s.paths) == 0 {
			p, err := c.opts.plugins().Get(pluginName)
			if err != nil {
				io.Error(err.Error())
				return console.CodeError, nil
			}
			for _, candidate := range []string{p.ClassPath(), p.TemplatePath(), p.Path()} {
				if candidate != "" {
					if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
						if !slices.Contains(s.paths, candidate) {
							s.paths = append(s.paths, candidate)
						}
					}
				}
			}
		}
	} else if len(s.paths) == 0 && len(s.files) == 0 {
		if err := c.promptPaths(s, io); err != nil {
			return console.CodeError, err
		}
	}

	if args.HasOption("extract-core") {
		opt, _ := args.Option("extract-core")
		s.extractCore = asciiLower(opt) != "no"
	} else {
		resp, err := io.AskChoice("Would you like to extract the messages from the gocake core?", []string{"y", "n"}, "n")
		if err != nil {
			return console.CodeError, err
		}
		s.extractCore = asciiLower(resp) == "y"
	}

	if excludePlugins, _ := args.BooleanOption("exclude-plugins"); excludePlugins && s.isExtractingApp() {
		s.exclude = append(s.exclude, configPaths(c.opts.config(), "App.paths.plugins")...)
	}

	if s.extractCore && s.corePath != "" {
		s.paths = append(s.paths, s.corePath)
	}

	if args.HasOption("output") {
		s.output, _ = args.Option("output")
	} else if pluginName != "" {
		p, err := c.opts.plugins().Get(pluginName)
		if err != nil {
			io.Error(err.Error())
			return console.CodeError, nil
		}
		s.output = filepath.Join(p.Path(), "resources", "locales")
	} else {
		if err := c.promptOutput(s, io); err != nil {
			return console.CodeError, err
		}
		if s.output == "" {
			return console.CodeError, nil
		}
	}

	if args.HasOption("merge") {
		opt, _ := args.Option("merge")
		s.merge = asciiLower(opt) != "no"
	} else {
		io.Out()
		resp, err := io.AskChoice("Would you like to merge all domain strings into the default.pot file?", []string{"y", "n"}, "n")
		if err != nil {
			return console.CodeError, err
		}
		s.merge = asciiLower(resp) == "y"
	}

	s.markerError, _ = args.BooleanOption("marker-error")
	s.noLocation, _ = args.BooleanOption("no-location")
	s.overwrite, _ = args.BooleanOption("overwrite")
	s.verbose, _ = args.BooleanOption("verbose")

	if len(s.files) == 0 {
		s.searchFiles()
	}

	s.output = strings.TrimRight(s.output, string(os.PathSeparator)) + string(os.PathSeparator)
	if !isPathUsable(s.output) {
		io.Error(fmt.Sprintf("The output directory `%s` was not found or writable.", s.output))
		return console.CodeError, nil
	}

	if err := c.runExtract(s, io); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}

func camelizePluginName(name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = utility.Camelize(part, "_")
	}
	return strings.Join(parts, "/")
}

func splitCSV(s string) []string {
	raw := strings.Split(s, ",")
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func (s *extractState) isExtractingApp() bool {
	if len(s.paths) != 1 {
		return false
	}
	return filepath.Clean(s.paths[0]) == filepath.Clean(s.appPath)
}

func (c *I18nExtractCommand) promptPaths(s *extractState, io *console.ConsoleIo) error {
	defaults := []string{s.appPath}
	defaults = append(defaults, configPaths(c.opts.config(), "App.paths.templates")...)
	defaults = append(defaults, "D")
	idx := 0

	for {
		cur := s.paths
		if len(cur) == 0 {
			cur = []string{"None"}
		}
		msg := fmt.Sprintf("Current paths: %s\nWhat is the path you would like to extract?\n[Q]uit [D]one", strings.Join(cur, ", "))
		def := "D"
		if idx < len(defaults) {
			def = defaults[idx]
		}
		resp, err := io.Ask(msg, def)
		if err != nil {
			return err
		}
		upper := strings.ToUpper(resp)
		if upper == "Q" {
			io.Error("Extract Aborted")
			return c.Abort(console.CodeError)
		}
		if upper == "D" && len(s.paths) > 0 {
			io.Out()
			return nil
		}
		if upper == "D" {
			io.Warning("No directories selected. Please choose a directory.")
		} else if info, statErr := os.Stat(resp); statErr == nil && info.IsDir() {
			s.paths = append(s.paths, resp)
			idx++
		} else {
			io.Error("The directory path you supplied was not found. Please try again.")
		}
		io.Out()
	}
}

func (c *I18nExtractCommand) promptOutput(s *extractState, io *console.ConsoleIo) error {
	localePaths := configPaths(c.opts.config(), "App.paths.locales")
	if len(localePaths) == 0 {
		localePaths = []string{filepath.Join(s.root, "resources", "locales") + string(os.PathSeparator)}
	}
	for {
		resp, err := io.Ask("What is the path you would like to output?\n[Q]uit", localePaths[0])
		if err != nil {
			return err
		}
		if strings.ToUpper(resp) == "Q" {
			io.Error("Extract Aborted")
			return nil
		}
		if isPathUsable(resp) {
			s.output = resp
			return nil
		}
		io.Err("")
		io.Error("The directory path you supplied was not found. Please try again.")
		io.Err("")
	}
}

func isPathUsable(path string) bool {
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		if err := os.MkdirAll(path, 0o777); err != nil { //nolint:gosec // output dir follows umask
			return false
		}
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (s *extractState) searchFiles() {
	seen := map[string]bool{}
	for _, p := range s.paths {
		realPath, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		absPath, err := filepath.Abs(realPath)
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(absPath, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(path))
			if ext != ".go" && ext != ".html" && ext != ".tmpl" {
				return nil
			}
			// Skip Go test files when extracting core libraries.
			if s.corePath != "" && strings.HasSuffix(path, "_test.go") {
				if coreReal, err := filepath.EvalSymlinks(s.corePath); err == nil && strings.HasPrefix(path, coreReal) {
					return nil
				}
			}
			if !seen[path] {
				seen[path] = true
				s.files = append(s.files, path)
			}
			return nil
		})
	}
	slices.Sort(s.files)

	if len(s.exclude) > 0 {
		s.files = slices.DeleteFunc(s.files, func(file string) bool {
			for _, ex := range s.exclude {
				if ex == "" {
					continue
				}
				needle := ex
				if !strings.HasPrefix(needle, string(os.PathSeparator)) {
					needle = string(os.PathSeparator) + needle
				}
				if strings.Contains(file, needle) {
					return true
				}
				if exReal, err := filepath.EvalSymlinks(ex); err == nil && strings.Contains(file, exReal) {
					return true
				}
			}
			return false
		})
	}
}

func (c *I18nExtractCommand) runExtract(s *extractState, io *console.ConsoleIo) error {
	io.Out()
	io.Out()
	io.Out("Extracting...")
	io.Hr(0, 0)
	io.Out("Paths:")
	for _, p := range s.paths {
		io.Out("   " + p)
	}
	io.Out("Output Directory: " + s.output)
	io.Hr(0, 0)

	c.extractTokens(s, io)
	files := buildPotFiles(s)
	if err := writePotFiles(s, files, io); err != nil {
		return err
	}

	io.Out()
	if s.countMarkerError > 0 {
		io.Error(fmt.Sprintf("%d marker error(s) detected.", s.countMarkerError))
		io.Err(" => Use the --marker-error option to display errors.")
	}
	io.Out("Done.")
	return nil
}

func (c *I18nExtractCommand) extractTokens(s *extractState, io *console.ConsoleIo) {
	progress := console.NewProgressHelper(io)
	if len(s.files) > 0 {
		progress.Init(console.ProgressOptions{Total: len(s.files)})
	}

	rootReal, _ := filepath.EvalSymlinks(s.root)
	if rootReal == "" {
		rootReal = s.root
	}
	coreReal := ""
	if s.corePath != "" {
		coreReal, _ = filepath.EvalSymlinks(s.corePath)
	}

	for _, file := range s.files {
		if s.verbose {
			io.Verbose(fmt.Sprintf("Processing %s...", file))
		}
		relFile := relativeLocation(file, rootReal)
		inCore := coreReal != "" && strings.HasPrefix(file, coreReal)

		if strings.HasSuffix(strings.ToLower(file), ".go") {
			c.extractGoFile(s, io, file, relFile, inCore)
		} else {
			c.extractTemplateFile(s, io, file, relFile, inCore)
		}

		if !s.verbose && len(s.files) > 0 {
			progress.Increment(1).Draw()
		}
	}
}

func relativeLocation(file, root string) string {
	cleanRoot := strings.TrimRight(root, string(os.PathSeparator))
	if cleanRoot != "" && strings.HasPrefix(file, cleanRoot) {
		rest := strings.TrimPrefix(file, cleanRoot)
		return "." + filepath.ToSlash(rest)
	}
	return filepath.ToSlash(file)
}

func (c *I18nExtractCommand) extractGoFile(s *extractState, io *console.ConsoleIo, file, relFile string, inCore bool) {
	src, err := os.ReadFile(file) // #nosec G304 -- scans source files in configured paths
	if err != nil {
		return
	}
	fset := token.NewFileSet()
	astFile, err := parser.ParseFile(fset, file, src, parser.ParseComments)
	if err != nil {
		return
	}

	// Build a line -> comment text map for // i18n:context / // i18n:domain annotations.
	lineComments := map[int]string{}
	for _, cg := range astFile.Comments {
		for _, cm := range cg.List {
			pos := fset.Position(cm.Pos())
			lineComments[pos.Line] += " " + cm.Text
		}
	}

	ast.Inspect(astFile, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			fnName := callFuncName(node.Fun)
			spec, ok := goExtractSpecs[fnName]
			if !ok {
				return true
			}
			line := fset.Position(node.Pos()).Line
			vals := map[string]string{}
			valid := true
			for i, field := range spec.fields {
				argIdx := spec.skipArgs + i
				if argIdx >= len(node.Args) {
					valid = false
					break
				}
				str, ok := evalStringExpr(node.Args[argIdx])
				if !ok {
					valid = false
					break
				}
				vals[field] = str
			}
			if !valid {
				s.recordMarkerError(io, file, line, fnName, inCore)
				return true
			}
			domain := vals["domain"]
			if domain == "" {
				domain = "default"
			}
			plural, hasPlural := vals["plural"]
			s.addTranslation(domain, vals["singular"], vals["context"], plural, hasPlural, relFile, line)

		case *ast.CompositeLit:
			c.extractLabelCompositeLit(s, fset, node, relFile, lineComments)
		}
		return true
	})
}

func callFuncName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	default:
		return ""
	}
}

func evalStringExpr(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			unquoted, err := strconv.Unquote(e.Value)
			if err != nil {
				return "", false
			}
			return unquoted, true
		}
		if e.Kind == token.INT {
			return e.Value, true
		}
		return "", false
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, ok1 := evalStringExpr(e.X)
		right, ok2 := evalStringExpr(e.Y)
		if !ok1 || !ok2 {
			return "", false
		}
		return left + right, true
	case *ast.ParenExpr:
		return evalStringExpr(e.X)
	default:
		return "", false
	}
}

func (c *I18nExtractCommand) extractLabelCompositeLit(s *extractState, fset *token.FileSet, lit *ast.CompositeLit, relFile string, lineComments map[int]string) {
	typeName := compositeTypeName(lit.Type)
	if typeName != "EnumCase" && typeName != "Label" {
		// Also check slice of EnumCase: []database.EnumCase[T]{{...}, {...}}
		if arr, ok := lit.Type.(*ast.ArrayType); ok {
			if compositeTypeName(arr.Elt) == "EnumCase" {
				for _, elt := range lit.Elts {
					if inner, ok := elt.(*ast.CompositeLit); ok {
						extractSingleLabelLit(s, fset, inner, relFile, lineComments)
					}
				}
			}
		}
		return
	}
	extractSingleLabelLit(s, fset, lit, relFile, lineComments)
}

func extractSingleLabelLit(s *extractState, fset *token.FileSet, lit *ast.CompositeLit, relFile string, lineComments map[int]string) {
	var label, domain, msgctxt string
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		ident, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		val, ok := evalStringExpr(kv.Value)
		if !ok {
			continue
		}
		switch ident.Name {
		case "Label":
			label = val
		case "Domain":
			domain = val
		case "Context":
			msgctxt = val
		}
	}
	if label == "" {
		return
	}
	line := fset.Position(lit.Pos()).Line
	if comment := lineComments[line]; comment != "" {
		if msgctxt == "" {
			if m := commentContextRe.FindStringSubmatch(comment); m != nil {
				msgctxt = m[1]
			}
		}
		if domain == "" {
			if m := commentDomainRe.FindStringSubmatch(comment); m != nil {
				domain = m[1]
			}
		}
	}
	s.addTranslation(domain, label, msgctxt, "", false, relFile, 0)
}

var (
	commentContextRe = regexp.MustCompile(`i18n:context=([^\s]+)`)
	commentDomainRe  = regexp.MustCompile(`i18n:domain=([^\s]+)`)
	tmplCallRe       = regexp.MustCompile(`\{\{-?\s*(__dxn|__dx|__dn|__xn|__d|__n|__x|__)\s+([^}]+?)\s*-?\}\}`)
)

func compositeTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.IndexExpr:
		return compositeTypeName(t.X)
	case *ast.IndexListExpr:
		return compositeTypeName(t.X)
	default:
		return ""
	}
}

func (c *I18nExtractCommand) extractTemplateFile(s *extractState, io *console.ConsoleIo, file, relFile string, inCore bool) {
	src, err := os.ReadFile(file) // #nosec G304 -- scans template files in configured paths
	if err != nil {
		return
	}
	lines := strings.Split(string(src), "\n")
	for idx, lineText := range lines {
		lineNum := idx + 1
		matches := tmplCallRe.FindAllStringSubmatch(lineText, -1)
		for _, m := range matches {
			fnName := m[1]
			spec, ok := goExtractSpecs[fnName]
			if !ok {
				continue
			}
			lits := scanTemplateLiterals(m[2])
			if len(lits) < len(spec.fields) {
				s.recordMarkerError(io, file, lineNum, fnName, inCore)
				continue
			}
			vals := map[string]string{}
			for i, field := range spec.fields {
				vals[field] = lits[i]
			}
			domain := vals["domain"]
			if domain == "" {
				domain = "default"
			}
			plural, hasPlural := vals["plural"]
			s.addTranslation(domain, vals["singular"], vals["context"], plural, hasPlural, relFile, lineNum)
		}
	}
}

func scanTemplateLiterals(argStr string) []string {
	var out []string
	i := 0
	for i < len(argStr) {
		for i < len(argStr) && (argStr[i] == ' ' || argStr[i] == '\t') {
			i++
		}
		if i >= len(argStr) || argStr[i] != '"' {
			break
		}
		start := i
		i++
		for i < len(argStr) {
			if argStr[i] == '\\' && i+1 < len(argStr) {
				i += 2
				continue
			}
			if argStr[i] == '"' {
				i++
				break
			}
			i++
		}
		if s, err := strconv.Unquote(argStr[start:i]); err == nil {
			out = append(out, s)
		} else {
			break
		}
	}
	return out
}

func (s *extractState) recordMarkerError(io *console.ConsoleIo, file string, line int, marker string, inCore bool) {
	if !inCore {
		s.countMarkerError++
	}
	if !s.markerError {
		return
	}
	io.Error(fmt.Sprintf("Invalid marker content in %s:%d\n* %s(", file, line, marker))
}

type potFile struct {
	domain    string
	sentences []string
	headers   map[string]string
}

func buildPotFiles(s *extractState) []*potFile {
	byDomain := map[string]*potFile{}
	var order []string

	store := func(domain, header, sentence string) {
		pf, ok := byDomain[domain]
		if !ok {
			pf = &potFile{domain: domain, headers: map[string]string{}}
			byDomain[domain] = pf
			order = append(order, domain)
		}
		if _, exists := pf.headers[sentence]; !exists {
			pf.sentences = append(pf.sentences, sentence)
			pf.headers[sentence] = header
		} else {
			pf.headers[sentence] += header
		}
	}

	for _, domain := range s.domains {
		for _, key := range s.domainOrder[domain] {
			entry := s.entriesByID[key]
			header := ""
			if !s.noLocation && len(entry.references) > 0 {
				occs := make([]string, 0, len(entry.references))
				for _, ref := range entry.references {
					occs = append(occs, fmt.Sprintf("%s:%d", ref.file, ref.line))
				}
				header = "#: " + strings.Join(occs, "\n#: ") + "\n"
			}
			var sb strings.Builder
			if entry.msgctxt != "" {
				sb.WriteString(`msgctxt "` + escapePotString(entry.msgctxt) + "\"\n")
			}
			sb.WriteString(`msgid "` + escapePotString(entry.msgid) + "\"\n")
			if entry.hasPlural {
				sb.WriteString(`msgid_plural "` + escapePotString(entry.plural) + "\"\n")
				sb.WriteString("msgstr[0] \"\"\n")
				sb.WriteString("msgstr[1] \"\"\n\n")
			} else {
				sb.WriteString("msgstr \"\"\n\n")
			}

			targetDomain := domain
			if domain != "default" && s.merge {
				targetDomain = "default"
			}
			store(targetDomain, header, sb.String())
		}
	}

	out := make([]*potFile, 0, len(order))
	for _, d := range order {
		out = append(out, byDomain[d])
	}
	return out
}

func escapePotString(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch ch {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if ch < 0x20 {
				fmt.Fprintf(&b, `\%03o`, ch)
			} else {
				b.WriteByte(ch)
			}
		}
	}
	return b.String()
}

func potHeader(domain string) string {
	projectVersion := "PROJECT VERSION"
	if domain == "cake" {
		projectVersion = "gocake " + core.Version()
	}
	var b strings.Builder
	b.WriteString("# LANGUAGE translation of gocake Application\n")
	b.WriteString("# Copyright YEAR NAME <EMAIL@ADDRESS>\n")
	b.WriteString("#\n")
	b.WriteString("#, fuzzy\n")
	b.WriteString("msgid \"\"\n")
	b.WriteString("msgstr \"\"\n")
	b.WriteString("\"Project-Id-Version: " + projectVersion + "\\n\"\n")
	b.WriteString("\"POT-Creation-Date: " + time.Now().Format("2006-01-02 15:04-0700") + "\\n\"\n")
	b.WriteString("\"PO-Revision-Date: YYYY-mm-DD HH:MM+ZZZZ\\n\"\n")
	b.WriteString("\"Last-Translator: NAME <EMAIL@ADDRESS>\\n\"\n")
	b.WriteString("\"Language-Team: LANGUAGE <EMAIL@ADDRESS>\\n\"\n")
	b.WriteString("\"MIME-Version: 1.0\\n\"\n")
	b.WriteString("\"Content-Type: text/plain; charset=utf-8\\n\"\n")
	b.WriteString("\"Content-Transfer-Encoding: 8bit\\n\"\n")
	b.WriteString("\"Plural-Forms: nplurals=INTEGER; plural=EXPRESSION;\\n\"\n\n")
	return b.String()
}

func potUnchanged(path string, headerLen int, newContent string) bool {
	oldBytes, err := os.ReadFile(path) // #nosec G304 -- compares existing POT file in output dir
	if err != nil {
		return false
	}
	if len(oldBytes) < headerLen || len(newContent) < headerLen {
		return false
	}
	return sha256.Sum256(oldBytes[headerLen:]) == sha256.Sum256([]byte(newContent[headerLen:]))
}

func writePotFiles(s *extractState, files []*potFile, io *console.ConsoleIo) error {
	io.Out()
	overwriteAll := s.overwrite
	for _, pf := range files {
		hdr := potHeader(pf.domain)
		var out strings.Builder
		out.WriteString(hdr)
		for _, sentence := range pf.sentences {
			out.WriteString(pf.headers[sentence])
			out.WriteString(sentence)
		}
		content := out.String()
		filename := strings.ReplaceAll(pf.domain, "/", "_") + ".pot"
		outPath := filepath.Join(s.output, filename)

		if potUnchanged(outPath, len(hdr), content) {
			io.Out(filename + " is unchanged. Skipping.")
			continue
		}

		resp := ""
		for !overwriteAll && pathExists(outPath) && strings.ToUpper(resp) != "Y" {
			io.Out()
			var err error
			resp, err = io.AskChoice(
				fmt.Sprintf("Error: %s already exists in this location. Overwrite? [Y]es, [N]o, [A]ll", filename),
				[]string{"y", "n", "a"},
				"y",
			)
			if err != nil {
				return err
			}
			switch strings.ToUpper(resp) {
			case "N":
				resp = ""
				for resp == "" {
					resp, err = io.Ask("What would you like to name this file?", "new_"+filename)
					if err != nil {
						return err
					}
					filename = resp
					outPath = filepath.Join(s.output, filename)
				}
			case "A":
				overwriteAll = true
			}
		}

		if err := os.WriteFile(outPath, []byte(content), 0o666); err != nil { //nolint:gosec // generated POT file follows umask
			return err
		}
	}
	return nil
}
