package console

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/gocake-dev/gocake/core"
)

// version is the gocake version the help header shows; a variable so that
// tests can choose it.
var version = core.Version

// Grouper is a command that names its group in the verbose help listing
// (CakePHP's static getGroup). Without it a command is listed under "gocake"
// when it belongs to the framework and under "app" otherwise.
type Grouper interface {
	Group() string
}

// CommandCollectionAware is a command that receives the runner's command
// collection before it runs, as HelpCommand does (CakePHP's
// CommandCollectionAwareInterface).
type CommandCollectionAware interface {
	SetCommandCollection(commands *CommandCollection)
}

// HelpCommand lists the commands of the collection it is given: compact by
// default, grouped with descriptions with --verbose, as XML with --xml, and
// only the commands under a prefix when one is given (`cake help cache`).
// The runner adds it as "help" and runs it for `cake`, `cake --help` and an
// incomplete command (`cake cache`). It ports CakePHP's HelpCommand; it is
// hidden from its own listing.
type HelpCommand struct {
	BaseCommand
	commands   *CommandCollection
	headerLine *string
}

// SetCommandCollection sets the commands to list.
func (c *HelpCommand) SetCommandCollection(commands *CommandCollection) { c.commands = commands }

// SetHeaderLine replaces the header line, the gocake version by default. An
// empty line leaves the header out.
func (c *HelpCommand) SetHeaderLine(line string) { c.headerLine = &line }

// Hidden keeps the help command out of the listing.
func (c *HelpCommand) Hidden() bool { return true }

// BuildOptionParser defines the prefix argument and the --xml option.
func (c *HelpCommand) BuildOptionParser(parser *OptionParser) *OptionParser {
	return parser.SetDescription("Get the list of available commands for this application.").
		AddArgument(ArgumentConfig{
			Name: "command",
			Help: `Filter commands by prefix (e.g., "cache" to show only cache commands).`,
		}).
		AddOption(OptionConfig{Name: "xml", Help: "Get the listing as XML.", Boolean: true})
}

// helpEntry is a command in the listing, under one of its names.
type helpEntry struct {
	name    string
	command Command
}

// Execute prints the listing.
func (c *HelpCommand) Execute(_ context.Context, args *Arguments, io *ConsoleIo) (int, error) {
	var entries []helpEntry
	if c.commands != nil {
		for name, cmd := range c.commands.All() {
			entries = append(entries, helpEntry{name, cmd})
		}
	}
	slices.SortFunc(entries, func(a, b helpEntry) int { return strings.Compare(a.name, b.name) })

	filter, err := args.Argument("command")
	if err != nil {
		return CodeError, err
	}
	// PHP's `if ($filter)`: "0" is false too.
	if filter != "" && filter != "0" {
		entries = slices.DeleteFunc(entries, func(e helpEntry) bool {
			return e.name != filter && !strings.HasPrefix(e.name, filter+" ")
		})
	}

	if asXML, _ := args.BooleanOption("xml"); asXML {
		return c.asXML(io, entries)
	}
	c.asText(io, entries, io.Level() >= Verbose)
	return CodeSuccess, nil
}

// commandGroup is the names one command is registered under. CakePHP groups
// the names of a class; a Go application registers a command under several
// names by adding the same value, so the value is the key.
type commandGroup struct {
	command Command
	names   []string
}

// helpItem is a line of the listing.
type helpItem struct {
	name        string
	description string
}

func compareItems(a, b helpItem) int {
	if c := strings.Compare(a.name, b.name); c != 0 {
		return c
	}
	return strings.Compare(a.description, b.description)
}

func isHidden(cmd Command) bool {
	h, ok := cmd.(HiddenCommand)
	return ok && h.Hidden()
}

// groupByCommand collects the visible commands' names by command, in the
// order the commands first appear.
func groupByCommand(entries []helpEntry) []*commandGroup {
	var groups []*commandGroup
	byKey := map[any]*commandGroup{}
	for _, e := range entries {
		if isHidden(e.command) {
			continue
		}
		var key any = e.command
		if !reflect.TypeOf(e.command).Comparable() {
			key = typeName(e.command)
		}
		g, ok := byKey[key]
		if !ok {
			g = &commandGroup{command: e.command}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.names = append(g.names, e.name)
	}
	return groups
}

// item is the line for a group: its shortest name, without a plugin prefix
// ("test_plugin.sample" lists as "sample"), and its description.
func (g *commandGroup) item() helpItem {
	name := g.names[0]
	for _, n := range g.names[1:] {
		if len(n) < len(name) {
			name = n
		}
	}
	if _, after, found := strings.Cut(name, "."); found {
		name = after
	}
	return helpItem{name: name, description: description(g.command)}
}

func description(cmd Command) string {
	if d, ok := cmd.(Describer); ok {
		return d.Description()
	}
	return ""
}

// typeName is the command's type as package path and name
// ("github.com/gocake-dev/gocake/console.HelpCommand"), CakePHP's class.
func typeName(cmd Command) string {
	t := reflect.TypeOf(cmd)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Name() == "" {
		return t.String()
	}
	return t.PkgPath() + "." + t.Name()
}

func (c *HelpCommand) asText(io *ConsoleIo, entries []helpEntry, verbose bool) {
	groups := groupByCommand(entries)
	items := make([]helpItem, 0, len(groups))
	for _, g := range groups {
		items = append(items, g.item())
	}
	slices.SortFunc(items, compareItems)

	if header := c.header(); header != "" {
		io.Print(Normal, 2, header)
	}
	if verbose {
		outputPaths(io)
		outputGrouped(io, groups)
	} else {
		outputCompact(io, items)
		io.Out("")
	}

	root := c.RootName()
	io.Out(fmt.Sprintf("To run a command, type <info>`%s command_name [args|options]`</info>", root))
	io.Out(fmt.Sprintf("To get help on a specific command, type <info>`%s command_name --help`</info>", root))
	if !verbose {
		io.Print(Normal, 2, fmt.Sprintf("To see full descriptions and plugin grouping, use <info>`%s --help -v`</info>", root))
	} else {
		io.Print(Normal, 2, "")
	}
}

// header is the header line: the one set, or the gocake version, or nothing
// when the version is unknown.
func (c *HelpCommand) header() string {
	if c.headerLine != nil {
		return *c.headerLine
	}
	v := version()
	if v == core.UnknownVersion {
		return ""
	}
	return "<info>gocake:</info> " + v
}

// frameworkPackage reports whether a package path belongs to the framework:
// in gocake's module, outside the example applications that live there too,
// and not an external test package.
func frameworkPackage(pkg string) bool {
	rest, ok := strings.CutPrefix(pkg, core.ModulePath+"/")
	return ok && rest != "examples" && !strings.HasPrefix(rest, "examples/") && !strings.HasSuffix(rest, "_test")
}

func groupName(g *commandGroup) string {
	if gr, ok := g.command.(Grouper); ok {
		return gr.Group()
	}
	for _, name := range g.names {
		if plugin, _, found := strings.Cut(name, "."); found && plugin != "" {
			return plugin
		}
	}
	pkg := typeName(g.command)
	if i := strings.LastIndexByte(pkg, '.'); i >= 0 {
		pkg = pkg[:i]
	}
	if frameworkPackage(pkg) {
		return "gocake"
	}
	return "app"
}

// outputGrouped lists the commands by group, "app" first, with their
// descriptions.
func outputGrouped(io *ConsoleIo, groups []*commandGroup) {
	grouped := map[string][]helpItem{}
	for _, g := range groups {
		name := groupName(g)
		grouped[name] = append(grouped[name], g.item())
	}
	names := sortedKeys(grouped)
	if i := slices.Index(names, "app"); i > 0 {
		names = append([]string{"app"}, slices.Delete(names, i, i+1)...)
	}

	io.Print(Normal, 2, "<info>Available Commands:</info>")
	for _, group := range names {
		io.Out("<info>" + group + "</info>:")
		items := grouped[group]
		slices.SortFunc(items, compareItems)
		for _, item := range items {
			io.Out(" - <comment>" + item.name + "</comment>")
			if item.description != "" {
				// CakePHP's str_pad(" └", 13, "─") pads to 13 bytes: three
				// three-byte "─" after the four bytes of " └".
				io.Info(" └─── " + item.description)
			}
		}
		io.Out("")
	}
}

// outputPaths prints the application's root, the working directory the
// application runs in (CakePHP prints its app, root and core paths).
func outputPaths(io *ConsoleIo) {
	root, err := os.Getwd()
	if err != nil {
		return
	}
	io.Print(Normal, 2, "<info>Current Paths:</info>")
	io.Out("* root: " + strings.TrimRight(root, string(os.PathSeparator)) + string(os.PathSeparator))
	io.Out("")
}

// compactGroup is the commands under one first word.
type compactGroup struct {
	prefix string
	items  []compactItem
}

type compactItem struct {
	subcommand  string
	hasSub      bool
	description string
}

// outputCompact lists single-word commands under "Available Commands:" and
// the others under their first word, with the first line of each
// description beside the name.
func outputCompact(io *ConsoleIo, items []helpItem) {
	maxWidth := terminalWidth()

	var groups []*compactGroup
	byPrefix := map[string]*compactGroup{}
	maxNameLength := 0
	for _, item := range items {
		prefix, sub, hasSub := strings.Cut(item.name, " ")
		g, ok := byPrefix[prefix]
		if !ok {
			g = &compactGroup{prefix: prefix}
			byPrefix[prefix] = g
			groups = append(groups, g)
		}
		g.items = append(g.items, compactItem{subcommand: sub, hasSub: hasSub, description: item.description})
		maxNameLength = max(maxNameLength, len(item.name))
	}
	nameColumnWidth := max(maxNameLength+5, 17)

	var singles, multiples []*compactGroup
	for _, g := range groups {
		if len(g.items) == 1 && !g.items[0].hasSub {
			singles = append(singles, g)
		} else {
			multiples = append(multiples, g)
		}
	}

	line := func(name, desc string) {
		prefix := "  <comment>" + name + "</comment>" + strings.Repeat(" ", max(nameColumnWidth-2-len(name), 0))
		if desc == "" {
			io.Out(prefix)
			return
		}
		outputWrappedLine(io, prefix, firstToken(desc), maxWidth)
	}

	first := true
	if len(singles) > 0 {
		io.Out("<info>Available Commands:</info>")
		for _, g := range singles {
			line(g.prefix, g.items[0].description)
		}
		first = false
	}
	for _, g := range multiples {
		if !first {
			io.Out("")
		}
		io.Out("<info>" + g.prefix + ":</info>")
		for _, item := range g.items {
			name := g.prefix
			if item.hasSub {
				name += " " + item.subcommand
			}
			line(name, item.description)
		}
		first = false
	}
}

// firstToken is PHP's strtok(s, "\n"): the first non-empty line.
func firstToken(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line != "" {
			return line
		}
	}
	return ""
}

var markup = regexp.MustCompile(`</?[a-z]+>`)

// maxDescription is the longest description shown, in bytes.
const maxDescription = 200

// outputWrappedLine prints prefix and description, wrapping the description
// in a column beside the prefix within maxWidth. With ten columns or fewer
// left, only the prefix is printed. Lengths are in bytes, as in CakePHP, but
// a cut never splits a UTF-8 character.
func outputWrappedLine(io *ConsoleIo, prefix, description string, maxWidth int) {
	prefixLength := len(markup.ReplaceAllString(prefix, ""))
	available := maxWidth - prefixLength
	if available <= 10 {
		io.Out(prefix)
		return
	}
	if len(description) > maxDescription {
		description = description[:runeStart(description, maxDescription-3)] + "..."
	}
	if len(description) <= available {
		io.Out(prefix + description)
		return
	}

	indent := strings.Repeat(" ", prefixLength)
	remaining := description
	linePrefix := prefix
	for remaining != "" {
		if len(remaining) <= available {
			io.Out(linePrefix + remaining)
			break
		}
		breakPoint := strings.LastIndexByte(remaining[:available], ' ')
		if breakPoint < 0 || float64(breakPoint) < float64(available)/2 {
			breakPoint = available
		}
		breakPoint = runeStart(remaining, breakPoint)
		if breakPoint == 0 {
			_, breakPoint = utf8.DecodeRuneInString(remaining)
		}
		io.Out(linePrefix + remaining[:breakPoint])
		remaining = strings.TrimLeft(remaining[breakPoint:], " \t\n\r\x00\x0B")
		linePrefix = indent
	}
}

// runeStart moves i back to the start of the UTF-8 character it falls in.
func runeStart(s string, i int) int {
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

// terminalWidth is the width of the terminal: $COLUMNS, else the size of the
// terminal on standard output or standard error, else 120.
func terminalWidth() int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("COLUMNS"))); err == nil && n > 0 {
		return n
	}
	for _, f := range []*os.File{os.Stdout, os.Stderr} {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			return w
		}
	}
	return 120
}

// shellsXML is the XML listing (CakePHP's SimpleXMLElement).
type shellsXML struct {
	XMLName xml.Name   `xml:"shells"`
	Shells  []shellXML `xml:"shell"`
}

type shellXML struct {
	Name     string `xml:"name,attr"`
	CallAs   string `xml:"call_as,attr"`
	Provider string `xml:"provider,attr"`
	Help     string `xml:"help,attr"`
}

func (c *HelpCommand) asXML(io *ConsoleIo, entries []helpEntry) (int, error) {
	doc := shellsXML{Shells: []shellXML{}}
	for _, e := range entries {
		if isHidden(e.command) {
			continue
		}
		doc.Shells = append(doc.Shells, shellXML{
			Name: e.name, CallAs: e.name, Provider: typeName(e.command), Help: e.name + " -h",
		})
	}
	data, err := xml.Marshal(doc)
	if err != nil {
		return CodeError, fmt.Errorf("console: help as XML: %w", err)
	}
	io.SetOutputAs(Raw)
	io.Out(xmlDeclaration + string(data) + "\n")
	return CodeSuccess, nil
}
