package console

import (
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// canonicalXML reduces an XML document to its elements, sorted attributes
// and non-blank text, so that two documents compare as PHPUnit's
// assertXmlStringEqualsXmlString compares them: indentation, the
// declaration, attribute order and <a/> versus <a></a> do not matter.
func canonicalXML(t *testing.T, doc string) string {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(doc))
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return b.String()
		}
		if err != nil {
			t.Fatalf("invalid XML %q: %v", doc, err)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			attrs := slices.Clone(tok.Attr)
			slices.SortFunc(attrs, func(a, b xml.Attr) int { return strings.Compare(a.Name.Local, b.Name.Local) })
			b.WriteString("<" + tok.Name.Local)
			for _, a := range attrs {
				b.WriteString(" " + a.Name.Local + "=" + `"` + a.Value + `"`)
			}
			b.WriteString(">")
		case xml.EndElement:
			b.WriteString("</" + tok.Name.Local + ">")
		case xml.CharData:
			if s := strings.TrimSpace(string(tok)); s != "" {
				b.WriteString(s)
			}
		}
	}
}

func wantXML(t *testing.T, got, want string) {
	t.Helper()
	if !strings.HasPrefix(got, xmlDeclaration) {
		t.Errorf("XML does not start with %q: %q", xmlDeclaration, got)
	}
	if g, w := canonicalXML(t, got), canonicalXML(t, want); g != w {
		t.Errorf("XML differs\n got: %s\nwant: %s", g, w)
	}
}

func wantHelp(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("help text\n%s\nwant\n%s", got, want)
	}
}

// Ports: Console/HelpFormatterTest::testWidthFormatting
//
// Help is wrapped to the terminal width, with option and argument
// descriptions kept in their column.
func TestHelpWidthFormatting(t *testing.T) {
	p := NewOptionParser("test", false).
		SetDescription("This is fifteen This is fifteen This is fifteen").
		AddOption(OptionConfig{Name: "four", Help: "this is help text this is help text"}).
		AddArgument(ArgumentConfig{Name: "four", Help: "this is help text this is help text"})
	wantHelp(t, NewHelpFormatter(p).Text(30), `This is fifteen This is
fifteen This is fifteen

<info>Usage:</info>
cake test [--four] [-h] [<four>]

<info>Options:</info>

--four      this is help text
            this is help text
--help, -h  Display this help.

<info>Arguments:</info>

four  this is help text this
      is help text
      <comment>(optional)</comment>
`)
}

// Ports: Console/HelpFormatterTest::testHelpWithChoices
//
// Choices replace the name in the usage line and are listed in the help.
func TestHelpWithChoices(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option.", Choices: []string{"one", "two"}}).
		AddArgument(ArgumentConfig{Name: "type", Help: "Resource type.", Choices: []string{"aco", "aro"}, Required: true}).
		AddArgument(ArgumentConfig{Name: "other_longer", Help: "Another argument."})
	wantHelp(t, NewHelpFormatter(p).Text(0), `<info>Usage:</info>
cake mycommand [-h] [--test one|two] <aco|aro> [<other_longer>]

<info>Options:</info>

--help, -h  Display this help.
--test      A test option. <comment>(choices: one|two)</comment>

<info>Arguments:</info>

type          Resource type. <comment>(choices: aco|aro)</comment>
other_longer  Another argument. <comment>(optional)</comment>
`)
}

// Ports: Console/HelpFormatterTest::testHelpDescriptionAndEpilog
//
// The description comes first and the epilog last.
func TestHelpDescriptionAndEpilog(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		SetDescription("Description text").
		SetEpilog("epilog text").
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddArgument(ArgumentConfig{Name: "model", Help: "The model to make.", Required: true})
	wantHelp(t, NewHelpFormatter(p).Text(0), `Description text

<info>Usage:</info>
cake mycommand [-h] [--test] <model>

<info>Options:</info>

--help, -h  Display this help.
--test      A test option.

<info>Arguments:</info>

model  The model to make.

epilog text
`)
}

// Ports: Console/HelpFormatterTest::testHelpWithOptions
//
// Defaults are shown, short options are preferred in the usage line, and a
// long help line wraps under its description column.
func TestHelpWithOptions(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddOption(OptionConfig{Name: "number", Help: "The number", Default: "2"}).
		AddOption(OptionConfig{Name: "connection", Short: "c", Help: "The connection to use.", Default: "default"})
	wantHelp(t, NewHelpFormatter(p).Text(0), `<info>Usage:</info>
cake mycommand [-c default] [-h] [--number 2] [--test]

<info>Options:</info>

--connection, -c  The connection to use. <comment>(default:
                  default)</comment>
--help, -h        Display this help.
--number          The number <comment>(default: 2)</comment>
--test            A test option.
`)
}

// Ports: Console/HelpFormatterTest::testHelpWithOptionsAndArguments
//
// Required arguments are bare in the usage line, optional ones bracketed.
func TestHelpWithOptionsAndArguments(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddArgument(ArgumentConfig{Name: "model", Help: "The model to make.", Required: true}).
		AddArgument(ArgumentConfig{Name: "other_longer", Help: "Another argument."})
	wantHelp(t, NewHelpFormatter(p).Text(0), `<info>Usage:</info>
cake mycommand [-h] [--test] <model> [<other_longer>]

<info>Options:</info>

--help, -h  Display this help.
--test      A test option.

<info>Arguments:</info>

model         The model to make.
other_longer  Another argument. <comment>(optional)</comment>
`)
}

// Ports: Console/HelpFormatterTest::testHelpWithLotsOfOptions, Console/HelpFormatterTest::testHelpWithLotsOfArguments
//
// More than six options or arguments collapse to a placeholder, so the usage
// line stays readable.
func TestHelpUsageCollapses(t *testing.T) {
	p := NewOptionParser("mycommand", false)
	for _, name := range []string{"test", "test2", "test3", "test4", "test5", "test6", "test7"} {
		p.AddOption(OptionConfig{Name: name, Help: "A test option."})
	}
	p.AddArgument(ArgumentConfig{Name: "model", Help: "The model to make.", Required: true}).
		AddArgument(ArgumentConfig{Name: "other_longer", Help: "Another argument."})
	if got := NewHelpFormatter(p).Text(0); !strings.Contains(got, "cake mycommand [options] <model> [<other_longer>]") {
		t.Errorf("usage with seven options:\n%s", got)
	}

	p = NewOptionParser("mycommand", false).
		AddArgument(ArgumentConfig{Name: "test", Help: "A test option.", Required: true}).
		AddArgument(ArgumentConfig{Name: "test2", Help: "A test option.", Required: true})
	for _, name := range []string{"test3", "test4", "test5", "test6", "test7", "model", "other_longer"} {
		p.AddArgument(ArgumentConfig{Name: name, Help: "A test option."})
	}
	if got := NewHelpFormatter(p).Text(0); !strings.Contains(got, "cake mycommand [-h] [arguments]") {
		t.Errorf("usage with nine arguments:\n%s", got)
	}
}

// Ports: Console/HelpFormatterTest::testWithHelpAlias
//
// The program name at the start of the usage line can be changed.
func TestHelpWithAlias(t *testing.T) {
	f := NewHelpFormatter(NewOptionParser("mycommand", false))
	f.SetAlias("foo")
	if got := f.Text(0); !strings.Contains(got, "foo mycommand [-h]") {
		t.Errorf("usage with alias foo:\n%s", got)
	}
}

// Ports: Console/ConsoleOptionParserTest::testHelpWithRootName
//
// A parser's root name reaches the formatter through Help, so a binary not
// called cake shows its own name.
func TestOptionParserHelpWithRootName(t *testing.T) {
	p := NewOptionParser("sample", false).
		SetDescription("A command!").
		SetRootName("tool").
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddOption(OptionConfig{Name: "reqd", Help: "A required option.", Required: true}).
		AddArgument(ArgumentConfig{Name: "name", Help: "An argument", Default: "foo"})
	got, err := p.Help(HelpText, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantHelp(t, got, `A command!

<info>Usage:</info>
tool sample [-h] --reqd [--test] [<name>]

<info>Options:</info>

--help, -h  Display this help.
--reqd      A required option. <comment>(required)</comment>
--test      A test option.

<info>Arguments:</info>

name  An argument <comment>(optional)</comment> <comment>default:
      "foo"</comment>
`)
	if p.RootName() != "tool" {
		t.Errorf("RootName() = %q", p.RootName())
	}
}

// Help in an unknown format is a console error, because the format can come
// from the command line; xml gives the formatter's XML.
func TestOptionParserHelpFormats(t *testing.T) {
	p := NewOptionParser("mycommand", false)
	if _, err := p.Help("yaml", 0); !errors.Is(err, ErrConsole) ||
		err.Error() != "console error: invalid format. Output format can be text or xml" {
		t.Errorf("Help(yaml) error = %v", err)
	}
	got, err := p.Help(HelpXML, 0)
	if err != nil || got != NewHelpFormatter(p).XML() {
		t.Errorf("Help(xml) = %q, %v", got, err)
	}
}

// Ports: Console/HelpFormatterTest::testXmlHelpWithChoices
//
// XML help lists every option and argument with its choices, for IDEs and
// shell completion.
func TestXMLHelpWithChoices(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option.", Choices: []string{"one", "two"}}).
		AddArgument(ArgumentConfig{Name: "type", Help: "Resource type.", Choices: []string{"aco", "aro"}, Required: true}).
		AddArgument(ArgumentConfig{Name: "other_longer", Help: "Another argument.", Default: "foo"})
	wantXML(t, NewHelpFormatter(p).XML(), `<?xml version="1.0"?>
<shell>
<command>mycommand</command>
<description />
<options>
	<option name="--help" short="-h" help="Display this help." boolean="1" required="0">
		<default>false</default>
		<choices></choices>
	</option>
	<option name="--test" short="" help="A test option." boolean="0" required="0">
		<default></default>
		<choices>
			<choice>one</choice>
			<choice>two</choice>
		</choices>
	</option>
</options>
<arguments>
	<argument name="type" help="Resource type." required="1">
		<choices>
			<choice>aco</choice>
			<choice>aro</choice>
		</choices>
	</argument>
	<argument name="other_longer" help="Another argument." required="0" default="foo">
		<choices></choices>
	</argument>
</arguments>
<epilog />
</shell>`)
}

// Ports: Console/HelpFormatterTest::testXmlHelpDescriptionAndEpilog
//
// The description and epilog are elements of the XML help.
func TestXMLHelpDescriptionAndEpilog(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		SetDescription("Description text").
		SetEpilog("epilog text").
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddArgument(ArgumentConfig{Name: "model", Help: "The model to make.", Required: true})
	wantXML(t, NewHelpFormatter(p).XML(), `<?xml version="1.0"?>
<shell>
<command>mycommand</command>
<description>Description text</description>
<options>
	<option name="--help" short="-h" help="Display this help." boolean="1" required="0">
		<default>false</default>
		<choices></choices>
	</option>
	<option name="--test" short="" help="A test option." boolean="0" required="0">
		<default></default>
		<choices></choices>
	</option>
</options>
<arguments>
	<argument name="model" help="The model to make." required="1">
		<choices></choices>
	</argument>
</arguments>
<epilog>epilog text</epilog>
</shell>`)
}

// Ports: Console/HelpFormatterTest::testXmlHelpWithOptions
//
// Options appear sorted by name with their defaults; an empty arguments
// list is still an element.
func TestXMLHelpWithOptions(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddOption(OptionConfig{Name: "connection", Short: "c", Help: "The connection to use.", Default: "default"})
	wantXML(t, NewHelpFormatter(p).XML(), `<?xml version="1.0"?>
<shell>
<command>mycommand</command>
<description/>
<options>
	<option name="--connection" short="-c" help="The connection to use." boolean="0" required="0">
		<default>default</default>
		<choices></choices>
	</option>
	<option name="--help" short="-h" help="Display this help." boolean="1" required="0">
		<default>false</default>
		<choices></choices>
	</option>
	<option name="--test" short="" help="A test option." boolean="0" required="0">
		<default></default>
		<choices></choices>
	</option>
</options>
<arguments/>
<epilog/>
</shell>`)
}

// Ports: Console/HelpFormatterTest::testXmlHelpWithOptionsAndArguments
//
// Arguments are listed in position order.
func TestXMLHelpWithOptionsAndArguments(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddArgument(ArgumentConfig{Name: "model", Help: "The model to make.", Required: true}).
		AddArgument(ArgumentConfig{Name: "other_longer", Help: "Another argument."})
	wantXML(t, NewHelpFormatter(p).XML(), `<?xml version="1.0"?>
<shell>
	<command>mycommand</command>
	<description/>
	<options>
		<option name="--help" short="-h" help="Display this help." boolean="1" required="0">
			<default>false</default>
			<choices></choices>
		</option>
		<option name="--test" short="" help="A test option." boolean="0" required="0">
			<default></default>
			<choices></choices>
		</option>
	</options>
	<arguments>
		<argument name="model" help="The model to make." required="1">
			<choices></choices>
		</argument>
		<argument name="other_longer" help="Another argument." required="0">
			<choices></choices>
		</argument>
	</arguments>
	<epilog/>
</shell>`)
}

// Ports: Console/HelpFormatterTest::testXmlHelpAsObject
//
// The XML help is also available as a value, for callers that add to it or
// inspect it instead of printing it.
func TestXMLHelpAsValue(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		AddOption(OptionConfig{Name: "test", Help: "A test option."}).
		AddArgument(ArgumentConfig{Name: "model", Help: "The model to make.", Required: true}).
		AddArgument(ArgumentConfig{Name: "other_longer", Help: "Another argument."})
	doc := NewHelpFormatter(p).XMLDocument()
	if doc.Command != "mycommand" || len(doc.Options) != 2 || len(doc.Arguments) != 2 ||
		doc.Arguments[0].Name != "model" || doc.Options[1].Name != "--test" {
		t.Errorf("XMLDocument() = %+v", doc)
	}
}

// Ports: Console/ConsoleInputArgumentTest::testXml
//
// An argument's XML carries its separator and default as attributes.
func TestInputArgumentXML(t *testing.T) {
	a := mustDefine(NewInputArgument(ArgumentConfig{
		Name: "colors", Help: "flower colors", Required: true,
		Choices: []string{"red", "blue"}, Default: "red", Separator: ",",
	}))
	got := marshalXML(struct {
		XMLName xml.Name `xml:"options"`
		Args    []ArgumentXML
	}{Args: []ArgumentXML{a.XML()}})
	wantXML(t, got, `<?xml version="1.0"?>
<options><argument name="colors" help="flower colors" required="1" separator="," default="red"><choices><choice>red</choice><choice>blue</choice></choices></argument></options>
`)
}

// Ports: Console/ConsoleInputOptionTest::testXml, Console/ConsoleInputOptionTest::testXmlDefaultTrue, Console/ConsoleInputOptionTest::testXmlDefaultFalse
//
// An option's XML carries its default as an element; a boolean option's
// default is written true or false.
func TestInputOptionXML(t *testing.T) {
	cases := []struct {
		cfg  OptionConfig
		want string
	}{
		{
			OptionConfig{Name: "colors", Short: "c", Help: "flower colors", Default: "red",
				Choices: []string{"red", "blue"}, Multiple: true, Required: true},
			`<options><option name="--colors" short="-c" help="flower colors" boolean="0" required="1"><default>red</default><choices><choice>red</choice><choice>blue</choice></choices></option></options>`,
		},
		{
			OptionConfig{Name: "verbose", Boolean: true, Default: "1"},
			`<options><option name="--verbose" short="" help="" boolean="1" required="0"><default>true</default><choices/></option></options>`,
		},
		{
			OptionConfig{Name: "verbose", Boolean: true},
			`<options><option name="--verbose" short="" help="" boolean="1" required="0"><default>false</default><choices/></option></options>`,
		},
	}
	for _, c := range cases {
		o := mustDefine(NewInputOption(c.cfg))
		got := marshalXML(struct {
			XMLName xml.Name `xml:"options"`
			Options []OptionXML
		}{Options: []OptionXML{o.XML()}})
		wantXML(t, got, `<?xml version="1.0"?>`+"\n"+c.want+"\n")
	}
}

// Text in attributes and elements is escaped, so help text with quotes or
// markup cannot break the XML document.
func TestXMLHelpEscapes(t *testing.T) {
	p := NewOptionParser("mycommand", false).
		SetDescription(`<b>"bold" & more</b>`).
		AddOption(OptionConfig{Name: "q", Help: `say "hi" <now>`})
	doc := NewHelpFormatter(p).XML()
	var parsed ShellXML
	if err := xml.Unmarshal([]byte(doc), &parsed); err != nil {
		t.Fatalf("XML does not parse: %v\n%s", err, doc)
	}
	if parsed.Description != `<b>"bold" & more</b>` || parsed.Options[1].Help != `say "hi" <now>` {
		t.Errorf("round trip = %+v", parsed)
	}
}
