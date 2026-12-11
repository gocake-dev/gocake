package console

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// Help formats accepted by OptionParser.Help.
const (
	HelpText = "text"
	HelpXML  = "xml"
)

// DefaultHelpWidth is the width help text is wrapped to.
const DefaultHelpWidth = 72

// xmlDeclaration is the declaration PHP's SimpleXMLElement::asXML writes.
const xmlDeclaration = `<?xml version="1.0"?>` + "\n"

// HelpFormatter formats an OptionParser's definitions as help text for the
// terminal or as XML for other tools (CakePHP's HelpFormatter).
type HelpFormatter struct {
	parser     *OptionParser
	alias      string
	maxArgs    int
	maxOptions int
}

// NewHelpFormatter makes a formatter for parser. Usage lines start with the
// alias "cake".
func NewHelpFormatter(parser *OptionParser) *HelpFormatter {
	return &HelpFormatter{parser: parser, alias: "cake", maxArgs: 6, maxOptions: 6}
}

// SetAlias sets the program name shown at the start of the usage line.
func (f *HelpFormatter) SetAlias(alias string) { f.alias = alias }

// Text is the help as text with console style tags, wrapped to width
// characters (0 means DefaultHelpWidth): description, usage, options,
// arguments and epilog.
func (f *HelpFormatter) Text(width int) string {
	if width == 0 {
		width = DefaultHelpWidth
	}
	p := f.parser
	var out []string
	if d := p.Description(); d != "" {
		out = append(out, utility.Wrap(d, utility.WrapOptions{Width: width}), "")
	}
	out = append(out, "<info>Usage:</info>", f.usage(), "")

	if options := p.Options(); len(options) > 0 {
		maxLen := 0
		for _, o := range options {
			maxLen = max(maxLen, len(o.Name()))
		}
		maxLen += 8
		out = append(out, "<info>Options:</info>", "")
		for _, o := range options {
			out = append(out, utility.WrapBlock(o.Help(maxLen), utility.WrapOptions{
				Width: width, Indent: strings.Repeat(" ", maxLen), IndentAt: 1,
			}))
		}
		out = append(out, "")
	}

	if args := p.Arguments(); len(args) > 0 {
		maxLen := 0
		for _, a := range args {
			maxLen = max(maxLen, len(a.Name()))
		}
		maxLen += 2
		out = append(out, "<info>Arguments:</info>", "")
		for _, a := range args {
			out = append(out, utility.WrapBlock(a.Help(maxLen), utility.WrapOptions{
				Width: width, Indent: strings.Repeat(" ", maxLen), IndentAt: 1,
			}))
		}
		out = append(out, "")
	}

	if e := p.Epilog(); e != "" {
		out = append(out, utility.Wrap(e, utility.WrapOptions{Width: width}), "")
	}
	return strings.Join(out, "\n")
}

// usage is "<alias> <command> [options] [arguments]", with short options
// preferred, and "[options]" or "[arguments]" in place of more than six.
func (f *HelpFormatter) usage() string {
	usage := []string{f.alias + " " + f.parser.Command()}
	var options []string
	for _, o := range f.parser.Options() {
		options = append(options, o.Usage())
	}
	if len(options) > f.maxOptions {
		options = []string{"[options]"}
	}
	var args []string
	for _, a := range f.parser.Arguments() {
		args = append(args, a.Usage())
	}
	if len(args) > f.maxArgs {
		args = []string{"[arguments]"}
	}
	usage = append(usage, options...)
	return strings.Join(append(usage, args...), " ")
}

// ShellXML is the help as an XML document, rooted at <shell>.
type ShellXML struct {
	XMLName     xml.Name      `xml:"shell"`
	Command     string        `xml:"command"`
	Description string        `xml:"description"`
	Options     []OptionXML   `xml:"options>option"`
	Arguments   []ArgumentXML `xml:"arguments>argument"`
	Epilog      string        `xml:"epilog"`
}

// ChoicesXML is the <choices> element of an option or argument.
type ChoicesXML struct {
	Choice []string `xml:"choice"`
}

// OptionXML is an <option> element. Boolean and Required are "1" or "0";
// Default is "true" or "false" for a boolean option.
type OptionXML struct {
	XMLName  xml.Name   `xml:"option"`
	Name     string     `xml:"name,attr"`
	Short    string     `xml:"short,attr"`
	Help     string     `xml:"help,attr"`
	Boolean  string     `xml:"boolean,attr"`
	Required string     `xml:"required,attr"`
	Default  string     `xml:"default"`
	Choices  ChoicesXML `xml:"choices"`
}

// ArgumentXML is an <argument> element. Required is "1" or "0"; Separator
// and Default are left out when empty.
type ArgumentXML struct {
	XMLName   xml.Name   `xml:"argument"`
	Name      string     `xml:"name,attr"`
	Help      string     `xml:"help,attr"`
	Required  string     `xml:"required,attr"`
	Separator string     `xml:"separator,attr,omitempty"`
	Default   string     `xml:"default,attr,omitempty"`
	Choices   ChoicesXML `xml:"choices"`
}

// XMLDocument is the help as an XML value (PHP's xml(false)).
func (f *HelpFormatter) XMLDocument() ShellXML {
	p := f.parser
	doc := ShellXML{Command: p.Command(), Description: p.Description(), Epilog: p.Epilog()}
	for _, o := range p.Options() {
		doc.Options = append(doc.Options, o.XML())
	}
	for _, a := range p.Arguments() {
		doc.Arguments = append(doc.Arguments, a.XML())
	}
	return doc
}

// XML is the help as an XML document string.
func (f *HelpFormatter) XML() string {
	return marshalXML(f.XMLDocument())
}

// marshalXML encodes v after PHP's XML declaration, with a final newline as
// asXML writes. The values are structs of strings, which always encode.
func marshalXML(v any) string {
	b, err := xml.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("console: encoding help XML: %v", err))
	}
	return xmlDeclaration + string(b) + "\n"
}

// XML is the option as an <option> element of the XML help.
func (o *InputOption) XML() OptionXML {
	short := ""
	if o.cfg.Short != "" {
		short = "-" + o.cfg.Short
	}
	def := o.cfg.Default
	if o.cfg.Boolean {
		def = strconv.FormatBool(o.boolDefault)
	}
	return OptionXML{
		Name: "--" + o.cfg.Name, Short: short, Help: o.cfg.Help,
		Boolean: phpBool(o.cfg.Boolean), Required: phpBool(o.cfg.Required),
		Default: def, Choices: ChoicesXML{Choice: o.Choices()},
	}
}

// XML is the argument as an <argument> element of the XML help.
func (a *InputArgument) XML() ArgumentXML {
	return ArgumentXML{
		Name: a.cfg.Name, Help: a.cfg.Help, Required: phpBool(a.cfg.Required),
		Separator: a.cfg.Separator, Default: a.cfg.Default,
		Choices: ChoicesXML{Choice: a.Config().Choices},
	}
}

// phpBool is PHP's (string)(int)$bool.
func phpBool(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// Help is the parser's help, in format HelpText or HelpXML, with text
// wrapped to width characters (0 means DefaultHelpWidth). Any other format
// is an error wrapping ErrConsole: the format can come from the command line
// (`--help=xml`).
func (p *OptionParser) Help(format string, width int) (string, error) {
	f := NewHelpFormatter(p)
	f.SetAlias(p.rootName)
	switch format {
	case HelpText:
		return f.Text(width), nil
	case HelpXML:
		return f.XML(), nil
	}
	return "", consoleError("invalid format. Output format can be text or xml")
}

// SetRootName sets the program name shown at the start of the help's usage
// line ("cake" by default).
func (p *OptionParser) SetRootName(name string) *OptionParser {
	p.rootName = name
	return p
}

// RootName is the program name shown in the help's usage line.
func (p *OptionParser) RootName() string { return p.rootName }
