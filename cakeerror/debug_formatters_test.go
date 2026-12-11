package cakeerror_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakeerror"
)

func buildSampleGraph() cakeerror.Node {
	root := &cakeerror.ClassNode{Class: "MyObject", ID: 1}
	root.AddProperty(&cakeerror.PropertyNode{
		Name:       "str",
		Visibility: "public",
		Val:        &cakeerror.ScalarNode{Type: "string", Val: "hello"},
	})
	root.AddProperty(&cakeerror.PropertyNode{
		Name:       "num",
		Visibility: "protected",
		Val:        &cakeerror.ScalarNode{Type: "int", Val: 42},
	})
	root.AddProperty(&cakeerror.PropertyNode{
		Name:       "flt",
		Visibility: "private",
		Val:        &cakeerror.ScalarNode{Type: "float", Val: 3.14},
	})
	root.AddProperty(&cakeerror.PropertyNode{
		Name:       "flag",
		Visibility: "public",
		Val:        &cakeerror.ScalarNode{Type: "bool", Val: true},
	})
	root.AddProperty(&cakeerror.PropertyNode{
		Name:       "empty",
		Visibility: "public",
		Val:        &cakeerror.ScalarNode{Type: "null", Val: nil},
	})
	arr := &cakeerror.ArrayNode{}
	arr.Add(&cakeerror.ArrayItemNode{
		Key: &cakeerror.ScalarNode{Type: "string", Val: "k"},
		Val: &cakeerror.SpecialNode{Val: "too much"},
	})
	arr.Add(&cakeerror.ArrayItemNode{
		Key: &cakeerror.ScalarNode{Type: "int", Val: 0},
		Val: &cakeerror.ReferenceNode{Class: "MyObject", ID: 1},
	})
	root.AddProperty(&cakeerror.PropertyNode{
		Name:       "items",
		Visibility: "public",
		Val:        arr,
	})
	return root
}

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// ConsoleFormatter renders every node kind with ANSI color codes so CLI debug
// dumps stay scannable and preserve structure once colors are stripped.
//
// Ports: Error/Debug/ConsoleFormatterTest::testDump
func TestConsoleFormatterDump(t *testing.T) {
	f := cakeerror.NewConsoleFormatter()
	out := f.Dump(buildSampleGraph())

	for _, code := range []string{"\033[1;33m", "\033[0;32m", "\033[1;34m", "\033[0;36m", "\033[0;35m", "\033[0;31m"} {
		if !strings.Contains(out, code) {
			t.Errorf("console dump missing ANSI sequence %q:\n%s", code, out)
		}
	}

	plain := ansiEscapeRe.ReplaceAllString(out, "")
	for _, want := range []string{
		"object(MyObject) id:1 {",
		"str => 'hello'",
		"protected num => (int) 42",
		"private flt => (float) 3.14",
		"flag => true",
		"empty => null",
		"'k' => too much,",
		"(int) 0 => object(MyObject) id:1 {}",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("stripped console dump missing %q:\n%s", want, plain)
		}
	}
}

// HTMLFormatter renders every node kind with semantic CSS classes and HTML
// escaping so browser debug output is collapsible and safe from markup injection.
//
// Ports: Error/Debug/HtmlFormatterTest::testDump
func TestHTMLFormatterDump(t *testing.T) {
	cakeerror.ResetHTMLHeader()
	t.Cleanup(cakeerror.ResetHTMLHeader)

	f := cakeerror.NewHTMLFormatter()
	out := f.Dump(buildSampleGraph())

	for _, cls := range []string{
		"cake-debug-const",
		"cake-debug-string",
		"cake-debug-number",
		"cake-debug-array-items",
		"cake-debug-array-item",
		"cake-debug-array",
		"cake-debug-object",
		"cake-debug-object-props",
		"cake-debug-special",
		"cake-debug-ref",
	} {
		if !strings.Contains(out, cls) {
			t.Errorf("HTML dump missing class %q:\n%s", cls, out)
		}
	}
	if !strings.Contains(out, "id: 1</a>") {
		t.Errorf("HTML dump missing reference anchor:\n%s", out)
	}
	if !strings.Contains(out, "protected") || !strings.Contains(out, "private") {
		t.Errorf("HTML dump missing visibility labels:\n%s", out)
	}
}
