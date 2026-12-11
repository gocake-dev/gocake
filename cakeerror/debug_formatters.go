package cakeerror

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/gocake-dev/gocake/core"
)

// DebugFormat selects the output format used by Debugger.
type DebugFormat string

const (
	// FormatText formats debug output as plain indented text.
	FormatText DebugFormat = "text"
	// FormatConsole formats debug output with ANSI terminal colors.
	FormatConsole DebugFormat = "console"
	// FormatHTML formats debug output as collapsible HTML.
	FormatHTML DebugFormat = "html"
)

// TraceLocation describes the source file and line where a debug call was made.
type TraceLocation struct {
	File string
	Line int
}

// Formatter renders a Node tree into a string and wraps it with caller
// location metadata (CakePHP's Cake\Error\Debug\FormatterInterface).
type Formatter interface {
	Dump(node Node) string
	FormatWrapper(contents string, location TraceLocation) string
}

// FormatterFor returns a Formatter for the named DebugFormat, defaulting to
// TextFormatter for unrecognized values.
func FormatterFor(format DebugFormat) Formatter {
	switch format {
	case FormatConsole:
		return NewConsoleFormatter()
	case FormatHTML:
		return NewHTMLFormatter()
	default:
		return NewTextFormatter()
	}
}

// TextFormatter formats Node trees as plain text (CakePHP's TextFormatter).
type TextFormatter struct{}

// NewTextFormatter returns a TextFormatter.
func NewTextFormatter() *TextFormatter { return &TextFormatter{} }

// FormatWrapper wraps contents in a plain-text debug banner with optional
// source file and line information.
func (f *TextFormatter) FormatWrapper(contents string, location TraceLocation) string {
	lineInfo := ""
	if location.File != "" && location.Line > 0 {
		lineInfo = fmt.Sprintf("%s (line %d)", location.File, location.Line)
	}
	return fmt.Sprintf("%s\n########## DEBUG ##########\n%s\n###########################\n", lineInfo, contents)
}

// Dump renders node and its descendants as indented plain text.
func (f *TextFormatter) Dump(node Node) string {
	return f.export(node, 0)
}

func (f *TextFormatter) export(node Node, indent int) string {
	switch n := node.(type) {
	case *ScalarNode:
		return formatTextScalar(n)
	case *ArrayNode:
		return f.exportArray(n, indent+1)
	case *ClassNode:
		return f.exportObject(n, indent+1)
	case *ReferenceNode:
		return fmt.Sprintf("object(%s) id:%d {}", n.Class, n.ID)
	case *SpecialNode:
		return n.Val
	default:
		return fmt.Sprintf("(unknown node %T)", node)
	}
}

func formatTextScalar(n *ScalarNode) string {
	switch n.Type {
	case "bool":
		if b, ok := n.Val.(bool); ok && b {
			return "true"
		}
		return "false"
	case "null":
		return "null"
	case "string":
		return fmt.Sprintf("'%v'", n.Val)
	default:
		return fmt.Sprintf("(%s) %v", n.Type, n.Val)
	}
}

func (f *TextFormatter) exportArray(n *ArrayNode, indent int) string {
	if len(n.Items) == 0 {
		return "[]"
	}
	var b strings.Builder
	b.WriteString("[\n")
	pad := strings.Repeat("  ", indent)
	for i, item := range n.Items {
		b.WriteString(pad)
		b.WriteString(f.export(item.Key, indent))
		b.WriteString(" => ")
		b.WriteString(f.export(item.Val, indent))
		if i < len(n.Items)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(strings.Repeat("  ", indent-1))
	b.WriteByte(']')
	return b.String()
}

func (f *TextFormatter) exportObject(n *ClassNode, indent int) string {
	if len(n.Properties) == 0 {
		return fmt.Sprintf("object(%s) id:%d {}", n.Class, n.ID)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "object(%s) id:%d {\n", n.Class, n.ID)
	pad := strings.Repeat("  ", indent)
	for _, prop := range n.Properties {
		b.WriteString(pad)
		if prop.Visibility != "" && prop.Visibility != "public" {
			fmt.Fprintf(&b, "[%s] ", prop.Visibility)
		}
		b.WriteString(prop.Name)
		b.WriteString(" => ")
		b.WriteString(f.export(prop.Val, indent))
		b.WriteByte('\n')
	}
	b.WriteString(strings.Repeat("  ", indent-1))
	b.WriteByte('}')
	return b.String()
}

// ConsoleFormatter formats Node trees with ANSI color escape sequences
// (CakePHP's ConsoleFormatter).
type ConsoleFormatter struct{}

// NewConsoleFormatter returns a ConsoleFormatter.
func NewConsoleFormatter() *ConsoleFormatter { return &ConsoleFormatter{} }

// ConsoleEnvironmentMatches reports whether the current environment supports
// ANSI console formatting (no NO_COLOR set).
func ConsoleEnvironmentMatches() bool {
	return os.Getenv("NO_COLOR") == ""
}

var consoleStyles = map[string]string{
	"const":      "1;33",
	"string":     "0;32",
	"number":     "1;34",
	"class":      "0;36",
	"punct":      "0;90",
	"property":   "0;39",
	"visibility": "0;35",
	"special":    "0;31",
}

func (f *ConsoleFormatter) style(kind, text string) string {
	code, ok := consoleStyles[kind]
	if !ok {
		return text
	}
	return fmt.Sprintf("\033[%sm%s\033[0m", code, text)
}

// FormatWrapper wraps contents in a colorized console debug banner.
func (f *ConsoleFormatter) FormatWrapper(contents string, location TraceLocation) string {
	lineInfo := ""
	if location.File != "" && location.Line > 0 {
		lineInfo = f.style("const", fmt.Sprintf("%s (line %d)", location.File, location.Line))
	}
	return fmt.Sprintf("%s\n%s\n%s\n%s\n",
		lineInfo,
		f.style("special", "########## DEBUG ##########"),
		contents,
		f.style("special", "###########################"),
	)
}

// Dump renders node and its descendants with ANSI color codes.
func (f *ConsoleFormatter) Dump(node Node) string {
	return f.export(node, 0)
}

func (f *ConsoleFormatter) export(node Node, indent int) string {
	switch n := node.(type) {
	case *ScalarNode:
		return f.exportScalar(n)
	case *ArrayNode:
		return f.exportArray(n, indent+1)
	case *ClassNode:
		return f.exportObject(n, indent+1)
	case *ReferenceNode:
		return f.style("punct", "object(") +
			f.style("class", n.Class) +
			f.style("punct", ") id:") +
			f.style("number", fmt.Sprintf("%d", n.ID)) +
			f.style("punct", " {}")
	case *SpecialNode:
		return f.style("special", n.Val)
	default:
		return f.style("special", fmt.Sprintf("(unknown node %T)", node))
	}
}

func (f *ConsoleFormatter) exportScalar(n *ScalarNode) string {
	switch n.Type {
	case "bool":
		if b, ok := n.Val.(bool); ok && b {
			return f.style("const", "true")
		}
		return f.style("const", "false")
	case "null":
		return f.style("const", "null")
	case "string":
		return f.style("string", fmt.Sprintf("'%v'", n.Val))
	case "int", "float":
		return f.style("visibility", fmt.Sprintf("(%s)", n.Type)) + " " + f.style("number", fmt.Sprintf("%v", n.Val))
	default:
		return fmt.Sprintf("(%s) %v", n.Type, n.Val)
	}
}

func (f *ConsoleFormatter) exportArray(n *ArrayNode, indent int) string {
	if len(n.Items) == 0 {
		return f.style("punct", "[]")
	}
	var b strings.Builder
	b.WriteString(f.style("punct", "["))
	b.WriteByte('\n')
	pad := strings.Repeat("  ", indent)
	for i, item := range n.Items {
		b.WriteString(pad)
		b.WriteString(f.export(item.Key, indent))
		b.WriteString(f.style("punct", " => "))
		b.WriteString(f.export(item.Val, indent))
		if i < len(n.Items)-1 {
			b.WriteString(f.style("punct", ","))
		}
		b.WriteByte('\n')
	}
	b.WriteString(strings.Repeat("  ", indent-1))
	b.WriteString(f.style("punct", "]"))
	return b.String()
}

func (f *ConsoleFormatter) exportObject(n *ClassNode, indent int) string {
	head := f.style("punct", "object(") +
		f.style("class", n.Class) +
		f.style("punct", ") id:") +
		f.style("number", fmt.Sprintf("%d", n.ID))
	if len(n.Properties) == 0 {
		return head + f.style("punct", " {}")
	}
	var b strings.Builder
	b.WriteString(head)
	b.WriteString(f.style("punct", " {"))
	b.WriteByte('\n')
	pad := strings.Repeat("  ", indent)
	for _, prop := range n.Properties {
		b.WriteString(pad)
		if prop.Visibility != "" && prop.Visibility != "public" {
			b.WriteString(f.style("visibility", prop.Visibility))
			b.WriteByte(' ')
		}
		b.WriteString(f.style("property", prop.Name))
		b.WriteString(f.style("punct", " => "))
		b.WriteString(f.export(prop.Val, indent))
		b.WriteByte('\n')
	}
	b.WriteString(strings.Repeat("  ", indent-1))
	b.WriteString(f.style("punct", "}"))
	return b.String()
}

var (
	htmlHeaderEmitted atomic.Bool
	htmlInstanceSeq   atomic.Uint64
)

// ResetHTMLHeader resets the one-time HTML debug header flag so the next
// HTMLFormatter.Dump emits the stylesheet/header block again.
func ResetHTMLHeader() {
	htmlHeaderEmitted.Store(false)
}

const htmlDumpHeader = `<style>
.cake-debug-output { font-family: monospace; font-size: 13px; line-height: 1.4; }
.cake-debug { background: #f8f9fa; color: #212529; padding: 8px; border-radius: 4px; white-space: pre; }
.cake-debug-const { color: #b45309; font-weight: bold; }
.cake-debug-string { color: #15803d; }
.cake-debug-number { color: #1d4ed8; font-weight: bold; }
.cake-debug-class { color: #0e7490; }
.cake-debug-punct { color: #6b7280; }
.cake-debug-property { color: #111827; }
.cake-debug-visibility { color: #9333ea; }
.cake-debug-special { color: #dc2626; }
</style>`

// HTMLFormatter formats Node trees as styled HTML with collapsible structure
// (CakePHP's HtmlFormatter).
type HTMLFormatter struct {
	id string
}

// NewHTMLFormatter returns an HTMLFormatter with a unique ID prefix for
// object anchor links.
func NewHTMLFormatter() *HTMLFormatter {
	seq := htmlInstanceSeq.Add(1)
	return &HTMLFormatter{id: fmt.Sprintf("f%d", seq)}
}

// FormatWrapper wraps contents in a cake-debug-output container with optional
// source location header.
func (f *HTMLFormatter) FormatWrapper(contents string, location TraceLocation) string {
	lineInfo := ""
	if location.File != "" && location.Line > 0 {
		lineInfo = fmt.Sprintf("<span><strong>%s</strong> (line <strong>%d</strong>)</span>",
			core.H(location.File), location.Line)
	}
	return fmt.Sprintf("<div class=\"cake-debug-output cake-debug\" style=\"direction:ltr\">\n%s\n%s\n</div>", lineInfo, contents)
}

// Dump renders node and its descendants as HTML. The CSS header is emitted
// once per process (until ResetHTMLHeader is called).
func (f *HTMLFormatter) Dump(node Node) string {
	head := ""
	if htmlHeaderEmitted.CompareAndSwap(false, true) {
		head = htmlDumpHeader
	}
	return head + `<div class="cake-debug">` + f.export(node, 0) + `</div>`
}

func (f *HTMLFormatter) style(kind, text string) string {
	return fmt.Sprintf(`<span class="cake-debug-%s">%s</span>`, kind, core.H(text))
}

func (f *HTMLFormatter) export(node Node, indent int) string {
	switch n := node.(type) {
	case *ScalarNode:
		return f.exportScalar(n)
	case *ArrayNode:
		return f.exportArray(n, indent+1)
	case *ClassNode:
		return f.exportObject(n, indent+1)
	case *ReferenceNode:
		return fmt.Sprintf(`<span class="cake-debug-ref">%s%s%s<a class="cake-debug-ref" href="#cake-db-object-%s-%d">id: %d</a>%s</span>`,
			f.style("punct", "object("),
			f.style("class", n.Class),
			f.style("punct", ") "),
			f.id, n.ID, n.ID,
			f.style("punct", " {}"),
		)
	case *SpecialNode:
		return f.style("special", n.Val)
	default:
		return f.style("special", fmt.Sprintf("(unknown node %T)", node))
	}
}

func (f *HTMLFormatter) exportScalar(n *ScalarNode) string {
	switch n.Type {
	case "bool":
		if b, ok := n.Val.(bool); ok && b {
			return f.style("const", "true")
		}
		return f.style("const", "false")
	case "null":
		return f.style("const", "null")
	case "string":
		return f.style("string", fmt.Sprintf("'%v'", n.Val))
	case "int", "float":
		return f.style("visibility", fmt.Sprintf("(%s)", n.Type)) + " " + f.style("number", fmt.Sprintf("%v", n.Val))
	default:
		return core.H(fmt.Sprintf("(%s) %v", n.Type, n.Val))
	}
}

func (f *HTMLFormatter) exportArray(n *ArrayNode, indent int) string {
	if len(n.Items) == 0 {
		return `<span class="cake-debug-array">` + f.style("punct", "[]") + `</span>`
	}
	var b strings.Builder
	b.WriteString(`<span class="cake-debug-array">`)
	b.WriteString(f.style("punct", "["))
	b.WriteString(`<samp class="cake-debug-array-items">`)
	pad := strings.Repeat("  ", indent)
	for _, item := range n.Items {
		b.WriteByte('\n')
		b.WriteString(pad)
		b.WriteString(`<span class="cake-debug-array-item">`)
		b.WriteString(f.export(item.Key, indent))
		b.WriteString(f.style("punct", " => "))
		b.WriteString(f.export(item.Val, indent))
		b.WriteString(f.style("punct", ","))
		b.WriteString(`</span>`)
	}
	b.WriteString(`</samp>`)
	b.WriteByte('\n')
	b.WriteString(strings.Repeat("  ", indent-1))
	b.WriteString(f.style("punct", "]"))
	b.WriteString(`</span>`)
	return b.String()
}

func (f *HTMLFormatter) exportObject(n *ClassNode, indent int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<span class="cake-debug-object" id="cake-db-object-%s-%d">`, f.id, n.ID)
	b.WriteString(f.style("punct", "object("))
	b.WriteString(f.style("class", n.Class))
	b.WriteString(f.style("punct", ") id:"))
	b.WriteString(f.style("number", fmt.Sprintf("%d", n.ID)))
	if len(n.Properties) == 0 {
		b.WriteString(f.style("punct", " {}"))
		b.WriteString(`</span>`)
		return b.String()
	}
	b.WriteString(f.style("punct", " {"))
	b.WriteString(`<samp class="cake-debug-object-props">`)
	pad := strings.Repeat("  ", indent)
	for _, prop := range n.Properties {
		b.WriteByte('\n')
		b.WriteString(pad)
		b.WriteString(`<span class="cake-debug-prop">`)
		if prop.Visibility != "" && prop.Visibility != "public" {
			b.WriteString(f.style("visibility", prop.Visibility))
			b.WriteByte(' ')
		}
		b.WriteString(f.style("property", prop.Name))
		b.WriteString(f.style("punct", " => "))
		b.WriteString(f.export(prop.Val, indent))
		b.WriteString(`</span>`)
	}
	b.WriteString(`</samp>`)
	b.WriteByte('\n')
	b.WriteString(strings.Repeat("  ", indent-1))
	b.WriteString(f.style("punct", "}"))
	b.WriteString(`</span>`)
	return b.String()
}
