package cakexml

import (
	"errors"
	"strings"
	"testing"
)

// libxml normalises a tab or line end written in an attribute value to a
// space, and keeps one written as a character reference: a value read by
// Build must be the value PHP's SimpleXML gives, and XML() writes a
// newline as &#10; so that it survives being read again. (Expected values
// are xmllint's.)
func TestBuildNormalisesAttributeWhitespace(t *testing.T) {
	cases := []struct{ input, want string }{
		{"<a x=\"1\n2\"/>", "1 2"},
		{"<a x=\"1\n2\t3\r\n4&#10;5&#9;6\"/>", "1 2 3 4\n5\t6"},
		{"<a x='a\rb&#13;c&#xA;&amp;\n'/>", "a b\rc\n& "},
		{"<a\n  y=\"plain\"\n  x =\n \"p\nq\"/>", "p q"},
		{"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<a x=\"\xe9\n&#233;&#10;\"/>", "é é\n"},
	}
	for _, c := range cases {
		doc, err := Build(c.input, BuildOptions{})
		if err != nil {
			t.Fatalf("Build(%q): %v", c.input, err)
		}
		root := doc.Root()
		got, _ := root.Attr("x")
		if got != c.want {
			t.Errorf("Build(%q) x = %q, want %q", c.input, got, c.want)
		}
		again, err := Build(doc.XML(), BuildOptions{})
		if err != nil {
			t.Fatalf("Build(XML()): %v", err)
		}
		if v, _ := again.Root().Attr("x"); v != c.want {
			t.Errorf("after XML() and Build x = %q, want %q", v, c.want)
		}
	}

	// The replacement text of an entity is normalised too.
	input := "<!DOCTYPE a [<!ENTITY e \"x\ty\">]><a x=\"&e;\n\"/>"
	doc, err := Build(input, BuildOptions{LoadEntities: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := doc.Root().Attr("x"); got != "x y " {
		t.Errorf("entity in attribute = %q, want %q", got, "x y ")
	}
}

// CakePHP writes the document fromArray built and reads it back, so text,
// attribute values or names XML cannot hold fail with an XmlException
// rather than giving a document that cannot be read again.
func TestFromArrayRejectsCharactersXMLCannotHold(t *testing.T) {
	bad := []any{
		map[string]any{"root": map[string]any{"a": "x\x01y"}},
		map[string]any{"root": map[string]any{"@a": "x\x00"}},
		map[string]any{"root": "\x1b[31m"},
		map[string]any{"root": map[string]any{"a": "\xff\xfe"}},
		map[string]any{"root": map[string]any{"@": "x￾"}},
		map[string]any{"root": map[string]any{"a\xff": "x"}},
		map[string]any{"root": map[string]any{"@a\xff": "x"}},
		map[string]any{"root": map[string]any{"xmlns:a b": "x"}},
		map[string]any{"root": map[string]any{"xmlns:a": "u\x07"}},
	}
	for _, data := range bad {
		if _, err := FromArray(data, ArrayOptions{}); !errors.Is(err, ErrXML) {
			t.Errorf("FromArray(%q) = %v, want ErrXML", data, err)
		}
	}
	doc, err := FromArray(map[string]any{"root": map[string]any{"a": "tab\tnl\ncr\r�😀"}}, ArrayOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(doc.XML(), BuildOptions{}); err != nil {
		t.Errorf("Build(XML()) of allowed characters: %v", err)
	}
}

type point struct{ X, Y int }

type ptrName struct{ name string }

func (p *ptrName) String() string { return p.name }

// Go data holds pointers where PHP holds values: they are followed, a nil
// pointer is PHP's null, and a struct PHP could not cast to a string is an
// error instead of fmt's {1 2}.
func TestFromArrayPointers(t *testing.T) {
	n, s, f := 7, "text", false
	var nilInt *int
	data := map[string]any{"root": &ordered{
		keys: []string{"n", "s", "f", "none", "@at", "list", "item", "named"},
		values: []any{&n, &s, &f, nilInt, &n,
			&[]any{&s, nilInt},
			&map[string]any{"@": &s},
			&ptrName{"pn"}},
	}}
	doc, err := FromArray(data, ArrayOptions{OmitEncoding: true})
	if err != nil {
		t.Fatal(err)
	}
	want := `<root at="7"><n>7</n><s>text</s><f>0</f><none/><list>text</list><list/><item>text</item><named>pn</named></root>`
	if got := doc.Root().XML(); got != want {
		t.Errorf("XML\n got %s\nwant %s", got, want)
	}
	for _, v := range []any{point{1, 2}, &point{1, 2}, func() {}, make(chan int)} {
		if _, err := FromArray(map[string]any{"root": map[string]any{"a": v}}, ArrayOptions{}); !errors.Is(err, ErrXML) {
			t.Errorf("FromArray with %T = %v, want ErrXML", v, err)
		}
	}
	if _, err := FromArray(&map[string]any{"root": "x"}, ArrayOptions{}); err != nil {
		t.Errorf("FromArray of a pointer to a map: %v", err)
	}
}

// A DOCTYPE id is written in the quotes it does not hold: a quote written
// raw would end the literal and let a page loaded with LoadHTML put
// declarations of its own into the XML written from it.
func TestDoctypeIDsKeepTheirQuotes(t *testing.T) {
	doc := &Document{Children: []Node{
		Doctype{Name: "html", PublicID: "-//x//EN", SystemID: `a" [<!ENTITY x SYSTEM "file:///etc/passwd">`},
		&Element{Name: "html"},
	}}
	xmlOut := doc.XML()
	if !strings.Contains(xmlOut, `<!DOCTYPE html PUBLIC "-//x//EN" 'a" [<!ENTITY x SYSTEM "file:///etc/passwd">'>`) {
		t.Errorf("XML() = %s", xmlOut)
	}
	if !strings.Contains(doc.HTML(), `<!DOCTYPE html PUBLIC "-//x//EN" 'a" [<!ENTITY x SYSTEM "file:///etc/passwd">'>`) {
		t.Errorf("HTML() = %s", doc.HTML())
	}
	again, err := Build(xmlOut, BuildOptions{LoadEntities: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(strings.Replace(again.XML(), "<html/>", "<html>&x;</html>", 1), BuildOptions{}); err == nil {
		t.Error("an entity declared inside a quoted id was declared")
	}

	loaded, err := LoadHTML(`<!DOCTYPE html PUBLIC 'a" [<!ENTITY x PUBLIC "p' 'file:///etc/passwd'><p>x</p>`, HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(loaded.XML(), "ENTITY") || strings.Contains(loaded.HTML(), "ENTITY") {
		t.Errorf("output keeps the declaration:\n%s\n%s", loaded.XML(), loaded.HTML())
	}
}

// LoadHTML accepts what XML cannot hold: comments with "--" in them or a
// final "-", and names the tokenizer reads up to a space. XML() of such a
// document must still be XML that Build reads. Names are libxml's (the
// expected output is xmllint's); comments get spaces between hyphens,
// where libxml writes them as they are.
func TestLoadHTMLWritesWellFormedXML(t *testing.T) {
	cases := []struct{ input, body string }{
		{`<p><!-- a -- b --><!-- c- --><!-----></p>`, `<p><!-- a - - b --><!-- c- --><!--- --></p>`},
		{`<div><a"b x"y=1 ok=2>x</a"b>y</div>`, `<div><a x="" ok="2">x</a>y</div>`},
		{`<p "x"=1 y<z=2 ok=3 -c=4 1d=5 e:f=6 checked<x>t</p>`, `<p y="" ok="3" e:f="6" checked="checked">t</p>`},
		{`<p .b=3 é=1 dé=2>t</p>`, `<p d="">t</p>`},
	}
	for _, c := range cases {
		doc, err := LoadHTML(c.input, HTMLOptions{})
		if err != nil {
			t.Fatalf("LoadHTML(%q): %v", c.input, err)
		}
		out := doc.XML()
		if !strings.Contains(out, "<body>"+c.body+"</body>") {
			t.Errorf("LoadHTML(%q).XML() =\n%s\nwant body %s", c.input, out, c.body)
		}
		if _, err := Build(out, BuildOptions{}); err != nil {
			t.Errorf("Build(XML()) of %q: %v", c.input, err)
		}
	}
}
