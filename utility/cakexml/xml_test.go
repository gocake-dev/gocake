package cakexml

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// obj is an ordered array, the PHP array literal of the reference tests:
// a Go map would visit its keys in cakehash's order instead.
func obj(kv ...any) *ordered {
	o := &ordered{}
	for i := 0; i < len(kv); i += 2 {
		o.keys = append(o.keys, kv[i].(string))
		o.values = append(o.values, kv[i+1])
	}
	return o
}

func list(items ...any) []any { return items }

func mustBuild(t *testing.T, input string, opts BuildOptions) *Document {
	t.Helper()
	doc, err := Build(input, opts)
	if err != nil {
		t.Fatalf("Build(%q): %v", input, err)
	}
	return doc
}

func mustFromArray(t *testing.T, data any, opts ArrayOptions) *Document {
	t.Helper()
	doc, err := FromArray(data, opts)
	if err != nil {
		t.Fatalf("FromArray: %v", err)
	}
	return doc
}

func mustToArray(t *testing.T, e *Element) map[string]any {
	t.Helper()
	out, err := ToArray(e)
	if err != nil {
		t.Fatalf("ToArray: %v", err)
	}
	return out
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join("testdata", name)
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(fixture(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// canonical is PHPUnit's assertXmlStringEqualsXmlString comparison: the
// root in canonical form, attributes sorted, whitespace-only text left
// out.
func canonical(e *Element) string {
	var b strings.Builder
	b.WriteString("<" + e.Name)
	attrs := slices.Clone(e.Attrs)
	slices.SortFunc(attrs, func(x, y Attr) int { return strings.Compare(x.Name, y.Name) })
	for _, a := range attrs {
		b.WriteString(" " + a.Name + `="` + escapeAttr(a.Value) + `"`)
	}
	b.WriteString(">")
	for _, c := range e.Children {
		switch x := c.(type) {
		case *Element:
			b.WriteString(canonical(x))
		case Text:
			if strings.TrimSpace(string(x)) != "" {
				b.WriteString(escapeText(string(x)))
			}
		}
	}
	b.WriteString("</" + e.Name + ">")
	return b.String()
}

func assertXMLEqual(t *testing.T, expected string, actual *Document) {
	t.Helper()
	want := mustBuild(t, expected, BuildOptions{})
	got := mustBuild(t, actual.XML(), BuildOptions{})
	if canonical(want.Root()) != canonical(got.Root()) {
		t.Errorf("XML differs:\nwant %s\ngot  %s", canonical(want.Root()), canonical(got.Root()))
	}
}

func assertEqual(t *testing.T, want, got any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Errorf("want %#v\ngot  %#v", want, got)
	}
}

// Ports: Utility/XmlTest::testExceptionChainingForInvalidInput, Utility/XmlTest::testBuildInvalidDataSimpleXml, Utility/XmlTest::testBuildEmptyTag
//
// Input that is not well-formed is an ErrXML that still carries the
// parser's error, so a caller can tell where the document broke.
func TestBuildInvalidXML(t *testing.T) {
	for _, input := range []string{"invalid-xml-input<<", "<derp", "<tag>"} {
		_, err := Build(input, BuildOptions{})
		if !errors.Is(err, ErrXML) {
			t.Errorf("Build(%q) = %v, want ErrXML", input, err)
		}
		var syntax *xml.SyntaxError
		if !errors.As(err, &syntax) {
			t.Errorf("Build(%q): cause is not the parser's error: %v", input, err)
		}
	}
}

// Ports: Utility/XmlTest::testBuild, Utility/XmlTest::testBuildHuge
//
// Build is the way into every XML a request or a file carries: strings
// with or without a declaration, files only on request, and documents
// built from arrays, which can leave out the encoding.
func TestBuild(t *testing.T) {
	doc := mustBuild(t, "<tag>value</tag>", BuildOptions{})
	if doc.Root().Name != "tag" || doc.Root().Text() != "value" {
		t.Errorf("root = %s %q", doc.Root().Name, doc.Root().Text())
	}
	withDecl := mustBuild(t, `<?xml version="1.0" encoding="UTF-8"?><tag>value</tag>`, BuildOptions{})
	assertEqual(t, doc.Root(), withDecl.Root())
	if withDecl.Encoding != "UTF-8" || withDecl.Version != "1.0" {
		t.Errorf("declaration read as %q %q", withDecl.Version, withDecl.Encoding)
	}

	file := fixture(t, "sample.xml")
	fromFile := mustBuild(t, file, BuildOptions{ReadFile: true})
	if fromFile.Root().Name != "tags" || len(fromFile.Root().Elements()) != 2 {
		t.Errorf("sample.xml read as %s with %d children", fromFile.Root().Name, len(fromFile.Root().Elements()))
	}
	assertEqual(t, fromFile, mustBuild(t, readFixture(t, "sample.xml"), BuildOptions{}))

	built := mustFromArray(t, map[string]any{"tag": "value"}, ArrayOptions{})
	if built.Root().Name != "tag" || built.Root().Text() != "value" {
		t.Errorf("array root = %s %q", built.Root().Name, built.Root().Text())
	}
	noEncoding := mustFromArray(t, map[string]any{"tag": "value"}, ArrayOptions{OmitEncoding: true})
	if strings.Contains(noEncoding.XML(), "encoding") {
		t.Errorf("encoding written: %s", noEncoding.XML())
	}

	huge := mustBuild(t, "<tag>value</tag>", BuildOptions{ParseHuge: true})
	if huge.Root().Name != "tag" || huge.Root().Text() != "value" {
		t.Errorf("huge root = %s %q", huge.Root().Name, huge.Root().Text())
	}
}

// Ports: Utility/XmlTest::testBuildFromFileWhenDisabled, Utility/XmlTest::testBuildInvalidData
//
// A path is only read with ReadFile, so request input naming a local
// file cannot disclose it; text without markup is not XML at all.
func TestBuildRefusesPathsAndText(t *testing.T) {
	for _, input := range []string{fixture(t, "sample.xml"), "", "http://localhost/notthere.xml"} {
		if _, err := Build(input, BuildOptions{}); !errors.Is(err, ErrXML) {
			t.Errorf("Build(%q) = %v, want ErrXML", input, err)
		}
	}
}

// Ports: Utility/XmlTest::testBuildCollection, Utility/XmlTest::testBuildOrmEntity
//
// Objects that read as arrays (CakePHP's toArray: collections, entities)
// are cakehash Containers here, and they serialize like arrays at any
// depth.
func TestFromArrayContainers(t *testing.T) {
	doc := mustFromArray(t, obj("tag", "value"), ArrayOptions{})
	if doc.Root().Name != "tag" || doc.Root().Text() != "value" {
		t.Errorf("root = %s %q", doc.Root().Name, doc.Root().Text())
	}
	doc = mustFromArray(t, obj("response", obj("users", obj("0", "leonardo", "1", "raphael"))), ArrayOptions{})
	if !strings.Contains(doc.XML(), "<users>leonardo</users>") {
		t.Errorf("collection not written: %s", doc.XML())
	}
	user := obj("username", "mark", "email", "mark@example.com")
	doc = mustFromArray(t, obj("response", obj("users", obj("0", user))), ArrayOptions{})
	out := doc.XML()
	for _, want := range []string{"<username>mark</username>", "<email>mark@example.com</email>"} {
		if !strings.Contains(out, want) {
			t.Errorf("%s missing from %s", want, out)
		}
	}
}

var tagsList = obj("tags", obj("tag", list(
	obj("id", "1", "name", "defect"),
	obj("id", "2", "name", "enhancement"),
)))

// Ports: Utility/XmlTest::testFromArray
//
// fromArray is how an API answers in XML: scalars become child elements
// or attributes, lists repeat an element, "@" is an element's text and
// "@name" an attribute in either format.
func TestFromArray(t *testing.T) {
	doc := mustFromArray(t, obj("tag", "value"), ArrayOptions{})
	if doc.Root().Name != "tag" || doc.Root().Text() != "value" {
		t.Errorf("root = %s %q", doc.Root().Name, doc.Root().Text())
	}
	doc = mustFromArray(t, obj("tag", nil), ArrayOptions{})
	if doc.Root().Name != "tag" || doc.Root().Text() != "" {
		t.Errorf("null root = %s %q", doc.Root().Name, doc.Root().Text())
	}
	doc = mustFromArray(t, obj("tag", obj("@", "value")), ArrayOptions{})
	if doc.Root().Name != "tag" || doc.Root().Text() != "value" {
		t.Errorf("@ root = %s %q", doc.Root().Name, doc.Root().Text())
	}

	doc = mustFromArray(t, tagsList, ArrayOptions{Format: Attributes})
	if doc.Root().Name != "tags" || len(doc.Root().Elements()) != 2 {
		t.Errorf("attributes root = %s with %d", doc.Root().Name, len(doc.Root().Elements()))
	}
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<tags>
  <tag id="1" name="defect"/>
  <tag id="2" name="enhancement"/>
</tags>`, doc)

	doc = mustFromArray(t, tagsList, ArrayOptions{})
	if doc.Root().Name != "tags" || len(doc.Root().Elements()) != 2 {
		t.Errorf("tags root = %s with %d", doc.Root().Name, len(doc.Root().Elements()))
	}
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<tags>
  <tag>
    <id>1</id>
    <name>defect</name>
  </tag>
  <tag>
    <id>2</id>
    <name>enhancement</name>
  </tag>
</tags>`, doc)

	doc = mustFromArray(t, obj("tags", obj()), ArrayOptions{})
	if doc.Root().Name != "tags" || doc.Root().Text() != "" {
		t.Errorf("empty root = %s %q", doc.Root().Name, doc.Root().Text())
	}

	doc = mustFromArray(t, obj("tags", obj(
		"bool", true, "int", 1, "float", 10.2, "string", "ok", "null", nil, "array", obj(),
	)), ArrayOptions{Format: Tags})
	root := doc.Root()
	if len(root.Elements()) != 6 {
		t.Errorf("%d children, want 6", len(root.Elements()))
	}
	for name, want := range map[string]string{"bool": "1", "int": "1", "float": "10.2", "string": "ok", "null": "", "array": ""} {
		if got := root.Child(name).Text(); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	doc = mustFromArray(t, obj("tags", obj("tag", list(
		obj("@id", "1", "name", "defect"),
		obj("@id", "2", "name", "enhancement"),
	))), ArrayOptions{Format: Tags})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<tags>
  <tag id="1">
    <name>defect</name>
  </tag>
  <tag id="2">
    <name>enhancement</name>
  </tag>
</tags>`, doc)

	doc = mustFromArray(t, obj("tags", obj(
		"tag", list(
			obj("@id", "1", "name", "defect", "@", "Tag 1"),
			obj("@id", "2", "name", "enhancement"),
		),
		"@", "All tags",
	)), ArrayOptions{Format: Tags})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<tags>All tags<tag id="1">Tag 1<name>defect</name></tag><tag id="2"><name>enhancement</name></tag></tags>`, doc)

	doc = mustFromArray(t, obj("tags", obj("tag", obj("id", 1, "@", "defect"))), ArrayOptions{Format: Attributes})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?><tags><tag id="1">defect</tag></tags>`, doc)
}

// Ports: Utility/XmlTest::testFromArrayZeroValue, Utility/XmlTest::testFromArrayNonSequentialKeys
//
// Zero is a value, not an absence, and a list with gaps in its keys
// still repeats its element: data straight from a database or a filter
// looks like that.
func TestFromArrayZeroAndGaps(t *testing.T) {
	doc := mustFromArray(t, obj("tag", obj("@", 0, "@test", "A test")), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<tag test="A test">0</tag>`, doc)
	doc = mustFromArray(t, obj("tag", list("0")), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<tag>0</tag>`, doc)

	doc = mustFromArray(t, obj("Event", list(obj(
		"id", "235",
		"Attribute", map[int]any{0: obj("id", "9646"), 2: obj("id", "9647")},
	))), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<Event>
  <id>235</id>
  <Attribute>
    <id>9646</id>
  </Attribute>
  <Attribute>
    <id>9647</id>
  </Attribute>
</Event>`, doc)
}

// Ports: Utility/XmlTest::testFromArrayPretty
//
// Pretty output is what a person reads in a response or a file; it must
// be libxml's layout so that documents compare byte for byte.
func TestFromArrayPretty(t *testing.T) {
	cases := []struct {
		opts ArrayOptions
		want string
	}{
		{ArrayOptions{}, `<?xml version="1.0" encoding="UTF-8"?>
<tags><tag><id>1</id><name>defect</name></tag><tag><id>2</id><name>enhancement</name></tag></tags>
`},
		{ArrayOptions{Pretty: true}, `<?xml version="1.0" encoding="UTF-8"?>
<tags>
  <tag>
    <id>1</id>
    <name>defect</name>
  </tag>
  <tag>
    <id>2</id>
    <name>enhancement</name>
  </tag>
</tags>
`},
		{ArrayOptions{Format: Attributes}, `<?xml version="1.0" encoding="UTF-8"?>
<tags><tag id="1" name="defect"/><tag id="2" name="enhancement"/></tags>
`},
		{ArrayOptions{Pretty: true, Format: Attributes}, `<?xml version="1.0" encoding="UTF-8"?>
<tags>
  <tag id="1" name="defect"/>
  <tag id="2" name="enhancement"/>
</tags>
`},
	}
	for _, c := range cases {
		if got := mustFromArray(t, tagsList, c.opts).XML(); got != c.want {
			t.Errorf("%+v:\n%s\nwant\n%s", c.opts, got, c.want)
		}
	}
}

// Ports: Utility/XmlTest::testFromArrayFail
//
// Data that cannot be one XML document is an error, never a document
// with a part of the data silently left out.
func TestFromArrayFail(t *testing.T) {
	cases := []any{
		obj(),
		list("numeric key as root"),
		obj("item1", "", "item2", ""),
		obj("items", list("item1", "item2")),
		obj("tags", obj("tag", list(list("string")))),
		obj("tags", obj("@tag", list(
			obj("@id", "1", "name", "defect"),
			obj("@id", "2", "name", "enhancement"),
		))),
		time.Now(),
	}
	for i, data := range cases {
		if _, err := FromArray(data, ArrayOptions{}); !errors.Is(err, ErrXML) {
			t.Errorf("case %d: err = %v, want ErrXML", i, err)
		}
	}
}

// Ports: Utility/XmlTest::testFromArrayUnterminatedError, Utility/XmlTest::testAmpInText, Utility/XmlTest::testClassnameInValueRegressionTest
//
// Text with & or a backslash is data, escaped on output: a company name
// must not break the document or be read as something else.
func TestFromArrayEscapesText(t *testing.T) {
	data := obj(
		"product_ID", "GENERT-DL",
		"deeplink", "http://example.com/deep",
		"image_URL", "http://example.com/image",
		"thumbnail_image_URL", "http://example.com/thumb",
		"brand", "Malte Lange & Co",
		"availability", "in stock",
		"authors", obj("author", list("Malte Lange & Co")),
	)
	doc := mustFromArray(t, obj("products", data), ArrayOptions{Format: Tags})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<products>
  <product_ID>GENERT-DL</product_ID>
  <deeplink>http://example.com/deep</deeplink>
  <image_URL>http://example.com/image</image_URL>
  <thumbnail_image_URL>http://example.com/thumb</thumbnail_image_URL>
  <brand>Malte Lange &amp; Co</brand>
  <availability>in stock</availability>
  <authors>
    <author>Malte Lange &amp; Co</author>
  </authors>
</products>`, doc)

	doc = mustFromArray(t, obj("outer", obj("inner", obj("name", "mark & mark"))), ArrayOptions{})
	if !strings.Contains(doc.XML(), "mark &amp; mark") {
		t.Errorf("ampersand not escaped: %s", doc.XML())
	}
	const classname = `Cake\Test\TestCase\Utility\XmlTest`
	doc = mustFromArray(t, obj("outer", obj("inner", classname)), ArrayOptions{})
	if !strings.Contains(doc.XML(), "<inner>"+classname+"</inner>") {
		t.Errorf("class name changed: %s", doc.XML())
	}
}

// Ports: Utility/XmlTest::testToArray
//
// toArray is how incoming XML is read: attributes as "@name", text as
// "@" beside them, repeated elements as lists, and the same shape back
// from what fromArray wrote.
func TestToArray(t *testing.T) {
	assertEqual(t, map[string]any{"tag": "name"}, mustToArray(t, mustBuild(t, "<tag>name</tag>", BuildOptions{}).Root()))

	doc := mustBuild(t, fixture(t, "sample.xml"), BuildOptions{ReadFile: true})
	assertEqual(t, map[string]any{"tags": map[string]any{"tag": []any{
		map[string]any{"@id": "1", "name": "defect"},
		map[string]any{"@id": "2", "name": "enhancement"},
	}}}, mustToArray(t, doc.Root()))

	tags := map[string]any{"tags": map[string]any{"tag": []any{
		map[string]any{"id": "1", "name": "defect"},
		map[string]any{"id": "2", "name": "enhancement"},
	}}}
	assertEqual(t, tags, mustToArray(t, mustFromArray(t, tagsList, ArrayOptions{Format: Tags}).Root()))
	assertEqual(t, tags, mustToArray(t, mustFromArray(t, tagsList, ArrayOptions{}).Root()))
	assertEqual(t, map[string]any{"tags": map[string]any{"tag": []any{
		map[string]any{"@id": "1", "@name": "defect"},
		map[string]any{"@id": "2", "@name": "enhancement"},
	}}}, mustToArray(t, mustFromArray(t, tagsList, ArrayOptions{Format: Attributes}).Root()))

	nested := obj("tags", obj(
		"tag", obj("id", "1", "posts", list(obj("id", "1"), obj("id", "2"))),
		"tagOther", obj("subtag", obj("id", "1")),
	))
	assertEqual(t, map[string]any{"tags": map[string]any{
		"tag": map[string]any{"@id": "1", "posts": []any{
			map[string]any{"@id": "1"}, map[string]any{"@id": "2"},
		}},
		"tagOther": map[string]any{"subtag": map[string]any{"@id": "1"}},
	}}, mustToArray(t, mustFromArray(t, nested, ArrayOptions{Format: Attributes}).Root()))

	doc = mustBuild(t, "<root>\n<tag id=\"1\">defect</tag>\n</root>", BuildOptions{})
	assertEqual(t, map[string]any{"root": map[string]any{
		"tag": map[string]any{"@id": "1", "@": "defect"},
	}}, mustToArray(t, doc.Root()))

	doc = mustBuild(t, `<root>
	<table xmlns="http://www.w3.org/TR/html4/"><tr><td>Apples</td><td>Bananas</td></tr></table>
	<table xmlns="http://www.cakephp.org"><name>CakePHP</name><license>MIT</license></table>
	<table>The book is on the table.</table>
</root>`, BuildOptions{})
	assertEqual(t, map[string]any{"root": map[string]any{"table": []any{
		map[string]any{"tr": map[string]any{"td": []any{"Apples", "Bananas"}}},
		map[string]any{"name": "CakePHP", "license": "MIT"},
		"The book is on the table.",
	}}}, mustToArray(t, doc.Root()))

	doc = mustBuild(t, `<root xmlns:cake="http://www.cakephp.org/">
<tag>defect</tag>
<cake:bug>1</cake:bug>
</root>`, BuildOptions{})
	assertEqual(t, map[string]any{"root": map[string]any{"tag": "defect", "cake:bug": "1"}}, mustToArray(t, doc.Root()))

	doc = mustBuild(t, `<tag type="myType">0</tag>`, BuildOptions{})
	assertEqual(t, map[string]any{"tag": map[string]any{"@type": "myType", "@": "0"}}, mustToArray(t, doc.Root()))
}

// Ports: Utility/XmlTest::testRss
//
// RSS is the feed format applications both read and publish; prefixed
// elements keep their prefix and a namespace declared in the data is
// written where it was given.
func TestRss(t *testing.T) {
	rss := mustToArray(t, mustBuild(t, readFixture(t, "rss.xml"), BuildOptions{}).Root())
	root := rss["rss"].(map[string]any)
	channel := root["channel"].(map[string]any)
	assertEqual(t, "2.0", root["@version"])
	if items := channel["item"].([]any); len(items) != 2 {
		t.Errorf("%d items, want 2", len(items))
	}
	assertEqual(t, map[string]any{"@href": "http://bakery.cakephp.org/articles/rss", "@rel": "self", "@type": "application/rss+xml"}, channel["atom:link"])
	assertEqual(t, "http://bakery.cakephp.org/", channel["link"])
	assertEqual(t, map[string]any{
		"title":       "Alertpay automated sales via IPN",
		"link":        "http://bakery.cakephp.org/articles/view/alertpay-automated-sales-via-ipn",
		"description": "I'm going to show you how I implemented a payment module via the Alertpay payment processor.",
		"pubDate":     "Tue, 31 Aug 2010 01:42:00 -0500",
		"guid":        "http://bakery.cakephp.org/articles/view/alertpay-automated-sales-via-ipn",
	}, channel["item"].([]any)[1])

	data := obj("rss", obj(
		"xmlns:atom", "http://www.w3.org/2005/Atom",
		"@version", "2.0",
		"channel", obj(
			"atom:link", obj("@href", "http://bakery.cakephp.org/articles/rss", "@rel", "self", "@type", "application/rss+xml"),
			"title", "The Bakery: ",
			"link", "http://bakery.cakephp.org/",
			"description", "Recent  Articles at The Bakery.",
			"pubDate", "Sun, 12 Sep 2010 04:18:26 -0500",
			"item", list(
				obj("title", "CakePHP 1.3.4 released", "link", "http://bakery.cakephp.org/articles/view/cakephp-1-3-4-released"),
				obj("title", "Wizard Component 1.2 Tutorial", "link", "http://bakery.cakephp.org/articles/view/wizard-component-1-2-tutorial"),
			),
		),
	))
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<rss xmlns:atom="http://www.w3.org/2005/Atom" version="2.0">
  <channel>
    <atom:link href="http://bakery.cakephp.org/articles/rss" rel="self" type="application/rss+xml"/>
    <title>The Bakery: </title>
    <link>http://bakery.cakephp.org/</link>
    <description>Recent  Articles at The Bakery.</description>
    <pubDate>Sun, 12 Sep 2010 04:18:26 -0500</pubDate>
    <item>
      <title>CakePHP 1.3.4 released</title>
      <link>http://bakery.cakephp.org/articles/view/cakephp-1-3-4-released</link>
    </item>
    <item>
      <title>Wizard Component 1.2 Tutorial</title>
      <link>http://bakery.cakephp.org/articles/view/wizard-component-1-2-tutorial</link>
    </item>
  </channel>
</rss>`, mustFromArray(t, data, ArrayOptions{}))
}

// Ports: Utility/XmlTest::testXmlRpc
//
// XML-RPC nests values deeply and leaves elements empty; both directions
// must keep that structure.
func TestXmlRpc(t *testing.T) {
	doc := mustBuild(t, `<methodCall><methodName>test</methodName><params /></methodCall>`, BuildOptions{})
	assertEqual(t, map[string]any{"methodCall": map[string]any{"methodName": "test", "params": ""}}, mustToArray(t, doc.Root()))

	doc = mustBuild(t, `<methodCall><methodName>test</methodName><params><param><value><array><data><value><int>12</int></value><value><string>Egypt</string></value><value><boolean>0</boolean></value><value><int>-31</int></value></data></array></value></param></params></methodCall>`, BuildOptions{})
	assertEqual(t, map[string]any{"methodCall": map[string]any{
		"methodName": "test",
		"params": map[string]any{"param": map[string]any{"value": map[string]any{"array": map[string]any{"data": map[string]any{
			"value": []any{
				map[string]any{"int": "12"}, map[string]any{"string": "Egypt"},
				map[string]any{"boolean": "0"}, map[string]any{"int": "-31"},
			},
		}}}}},
	}}, mustToArray(t, doc.Root()))

	const xmlText = `<?xml version="1.0" encoding="UTF-8"?>
<methodResponse>
  <params>
    <param>
      <value>
        <array>
          <data>
            <value>
              <int>1</int>
            </value>
            <value>
              <string>testing</string>
            </value>
          </data>
        </array>
      </value>
    </param>
  </params>
</methodResponse>`
	expected := map[string]any{"methodResponse": map[string]any{
		"params": map[string]any{"param": map[string]any{"value": map[string]any{"array": map[string]any{"data": map[string]any{
			"value": []any{map[string]any{"int": "1"}, map[string]any{"string": "testing"}},
		}}}}},
	}}
	got := mustToArray(t, mustBuild(t, xmlText, BuildOptions{}).Root())
	assertEqual(t, expected, got)
	assertXMLEqual(t, xmlText, mustFromArray(t, got, ArrayOptions{Format: Tags}))
}

// Ports: Utility/XmlTest::testSoap
//
// SOAP envelopes are prefixed throughout: the root is named without its
// prefix, its children and attributes with theirs, and declarations in
// the data come out where they were given.
func TestSoap(t *testing.T) {
	request := mustBuild(t, fixture(t, "soap_request.xml"), BuildOptions{ReadFile: true})
	assertEqual(t, map[string]any{"Envelope": map[string]any{
		"@soap:encodingStyle": "http://www.w3.org/2001/12/soap-encoding",
		"soap:Body":           map[string]any{"m:GetStockPrice": map[string]any{"m:StockName": "IBM"}},
	}}, mustToArray(t, request.Root()))

	response := mustBuild(t, fixture(t, "soap_response.xml"), BuildOptions{ReadFile: true})
	assertEqual(t, map[string]any{"Envelope": map[string]any{
		"@soap:encodingStyle": "http://www.w3.org/2001/12/soap-encoding",
		"soap:Body":           map[string]any{"m:GetStockPriceResponse": map[string]any{"m:Price": "34.5"}},
	}}, mustToArray(t, response.Root()))

	data := obj("soap:Envelope", obj(
		"xmlns:soap", "http://www.w3.org/2001/12/soap-envelope",
		"@soap:encodingStyle", "http://www.w3.org/2001/12/soap-encoding",
		"soap:Body", obj(
			"xmlns:m", "http://www.example.org/stock",
			"m:GetStockPrice", obj("m:StockName", "IBM"),
		),
	))
	doc := mustFromArray(t, data, ArrayOptions{OmitEncoding: true})
	if !strings.HasPrefix(doc.XML(), "<?xml version=\"1.0\"?>\n") {
		t.Errorf("declaration: %s", doc.XML())
	}
	assertXMLEqual(t, `<?xml version="1.0"?>
<soap:Envelope xmlns:soap="http://www.w3.org/2001/12/soap-envelope" soap:encodingStyle="http://www.w3.org/2001/12/soap-encoding">
  <soap:Body xmlns:m="http://www.example.org/stock">
    <m:GetStockPrice>
      <m:StockName>IBM</m:StockName>
    </m:GetStockPrice>
  </soap:Body>
</soap:Envelope>`, doc)
}

// Ports: Utility/XmlTest::testNamespace
//
// Namespaced documents read the same wherever the prefix is declared,
// and "xmlns:" keys in data declare prefixes and default namespaces.
func TestNamespace(t *testing.T) {
	doc := mustBuild(t, `<root xmlns:ns="http://cakephp.org">
	<ns:tag id="1">
		<child>good</child>
		<otherchild>bad</otherchild>
	</ns:tag>
	<tag>Tag without ns</tag>
</root>`, BuildOptions{})
	assertEqual(t, map[string]any{"root": map[string]any{
		"ns:tag": map[string]any{"@id": "1", "child": "good", "otherchild": "bad"},
		"tag":    "Tag without ns",
	}}, mustToArray(t, doc.Root()))

	doc = mustBuild(t, `<root xmlns:ns="http://cakephp.org"><ns:tag id="1" /><tag><id>1</id></tag></root>`, BuildOptions{})
	assertEqual(t, map[string]any{"root": map[string]any{
		"ns:tag": map[string]any{"@id": "1"},
		"tag":    map[string]any{"id": "1"},
	}}, mustToArray(t, doc.Root()))

	want := map[string]any{"root": map[string]any{"ns:attr": "1"}}
	doc = mustBuild(t, `<root xmlns:ns="http://cakephp.org"><ns:attr>1</ns:attr></root>`, BuildOptions{})
	assertEqual(t, want, mustToArray(t, doc.Root()))
	doc = mustBuild(t, `<root><ns:attr xmlns:ns="http://cakephp.org">1</ns:attr></root>`, BuildOptions{})
	assertEqual(t, want, mustToArray(t, doc.Root()))

	doc = mustFromArray(t, obj("root", obj("ns:attr", obj("xmlns:ns", "http://cakephp.org", "@", 1))), ArrayOptions{})
	if got := strings.NewReplacer("\r", "", "\n", "").Replace(doc.XML()); got != `<?xml version="1.0" encoding="UTF-8"?><root><ns:attr xmlns:ns="http://cakephp.org">1</ns:attr></root>` {
		t.Errorf("ns:attr written as %s", got)
	}

	doc = mustFromArray(t, obj("root", obj("tag", obj("xmlns:pref", "http://cakephp.org", "pref:item", list("item 1", "item 2")))), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<root>
  <tag xmlns:pref="http://cakephp.org">
    <pref:item>item 1</pref:item>
    <pref:item>item 2</pref:item>
  </tag>
</root>`, doc)

	doc = mustFromArray(t, obj("root", obj("tag", obj("xmlns:", "http://cakephp.org"))), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?><root><tag xmlns="http://cakephp.org"/></root>`, doc)
	doc = mustFromArray(t, obj("root", obj("xmlns:", "http://cakephp.org")), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?><root xmlns="http://cakephp.org"/>`, doc)
	doc = mustFromArray(t, obj("root", obj("xmlns:ns", "http://cakephp.org")), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?><root xmlns:ns="http://cakephp.org"/>`, doc)
}

type priority int

const priorityMedium priority = 2

type articleStatus string

const statusPublished articleStatus = "Y"

type nonBacked struct{ name string }

func (n nonBacked) String() string { return n.name }

// Ports: Utility/XmlTest::testEnum
//
// Go's enums are named types: an int or string kind writes its value
// (PHP's backed enum), another type its String (a pure enum's name).
func TestEnum(t *testing.T) {
	doc := mustFromArray(t, obj("root", obj("tag", obj(
		"xmlns:pref", "http://cakephp.org",
		"backed-int", priorityMedium,
		"backend-string", statusPublished,
		"non-backed", nonBacked{"Basic"},
	))), ArrayOptions{})
	assertXMLEqual(t, `<?xml version="1.0" encoding="UTF-8"?>
<root>
  <tag xmlns:pref="http://cakephp.org">
     <backed-int>2</backed-int>
     <backend-string>Y</backend-string>
     <non-backed>Basic</non-backed>
  </tag>
</root>`, doc)
}

// Ports: Utility/XmlTest::testCdata
//
// CDATA content is text, whitespace kept.
func TestCdata(t *testing.T) {
	doc := mustBuild(t, `<?xml version="1.0" encoding="UTF-8"?><people><name><![CDATA[ Mark ]]></name></people>`, BuildOptions{})
	if got := doc.Root().Child("name").Text(); got != " Mark " {
		t.Errorf("CDATA read as %q", got)
	}
}

// Ports: Utility/XmlTest::testNoEntityLoading
//
// An external entity in request XML must not read a local file (XXE):
// by default declared entities read as nothing.
func TestNoEntityLoading(t *testing.T) {
	file, err := filepath.Abs(fixture(t, "sample.xml"))
	if err != nil {
		t.Fatal(err)
	}
	input := `<!DOCTYPE cakephp [
  <!ENTITY payload SYSTEM "file://` + file + `" >]>
<request>
  <xxe>&payload;</xxe>
</request>`
	for _, opts := range []BuildOptions{{}, {LoadEntities: true}} {
		doc := mustBuild(t, input, opts)
		if got := doc.Root().Child("xxe").Text(); got != "" {
			t.Errorf("%+v: entity read as %q", opts, got)
		}
	}
}

// libxml's limits stop hostile input from exhausting memory or the stack:
// nesting deeper than 256 is refused unless ParseHuge asks for more.
func TestBuildLimits(t *testing.T) {
	deep := strings.Repeat("<a>", 300) + strings.Repeat("</a>", 300)
	if _, err := Build(deep, BuildOptions{}); !errors.Is(err, ErrXML) {
		t.Errorf("depth 300 = %v, want ErrXML", err)
	}
	mustBuild(t, deep, BuildOptions{ParseHuge: true})
	tooDeep := strings.Repeat("<a>", 3000) + strings.Repeat("</a>", 3000)
	if _, err := Build(tooDeep, BuildOptions{ParseHuge: true}); !errors.Is(err, ErrXML) {
		t.Errorf("depth 3000 = %v, want ErrXML", err)
	}
	for _, input := range []string{`<a x="1" x="2"/>`, `<a></b>`, `<a/><b/>`, `<a/>text`, `<a/><?xml version="1.0"?>`} {
		if _, err := Build(input, BuildOptions{}); !errors.Is(err, ErrXML) {
			t.Errorf("Build(%q) = %v, want ErrXML", input, err)
		}
	}
}

// Internal entities expand only when asked; documents in another
// encoding are read and written in it.
func TestBuildEntitiesAndEncodings(t *testing.T) {
	input := `<!DOCTYPE r [<!ENTITY who "world">]><r>hello &who;</r>`
	if got := mustBuild(t, input, BuildOptions{}).Root().Text(); got != "hello " {
		t.Errorf("entity without LoadEntities = %q", got)
	}
	if got := mustBuild(t, input, BuildOptions{LoadEntities: true}).Root().Text(); got != "hello world" {
		t.Errorf("entity with LoadEntities = %q", got)
	}
	latin := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><r>caf\xe9</r>"
	doc := mustBuild(t, latin, BuildOptions{})
	if got := doc.Root().Text(); got != "café" {
		t.Errorf("latin-1 text = %q", got)
	}
	doc.Root().Children = append(doc.Root().Children, Text(" ☕"))
	if got := doc.XML(); got != "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<r>caf\xe9 &#9749;</r>\n" {
		t.Errorf("latin-1 output = %q", got)
	}
	if _, err := FromArray(obj("r", "x"), ArrayOptions{Encoding: "no-such-charset"}); !errors.Is(err, ErrXML) {
		t.Errorf("unknown encoding = %v, want ErrXML", err)
	}
}

// Comments, processing instructions and the DOCTYPE survive a round
// trip, and text and attributes are escaped as libxml escapes them.
func TestXMLRoundTrip(t *testing.T) {
	input := "<?xml version=\"1.0\"?>\n<!DOCTYPE r>\n<!--top-->\n<r a=\"x&quot;&#10;y\"><!--c--><?pi data?>a &amp; b &lt; c</r>\n"
	doc := mustBuild(t, input, BuildOptions{})
	if got := doc.XML(); got != "<?xml version=\"1.0\"?>\n<!DOCTYPE r>\n<!--top-->\n<r a=\"x&quot;&#10;y\"><!--c--><?pi data?>a &amp; b &lt; c</r>\n" {
		t.Errorf("round trip = %q", got)
	}
	if got := doc.Root().XML(); !strings.HasPrefix(got, "<r ") {
		t.Errorf("element XML = %q", got)
	}
}

// Whatever Build accepts writes back as XML that Build accepts again
// with the same content.
func FuzzBuild(f *testing.F) {
	for _, seed := range []string{
		"<tag>value</tag>",
		`<root xmlns:ns="u"><ns:a x="1">t</ns:a><b/></root>`,
		"<!DOCTYPE r [<!ENTITY e \"v\">]><r>&e;<![CDATA[ x ]]></r>",
		"<a b='&lt;&#9;'>\r\n</a>",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		doc, err := Build(input, BuildOptions{LoadEntities: true})
		if err != nil {
			return
		}
		again, err := Build(doc.XML(), BuildOptions{LoadEntities: true})
		if err != nil {
			t.Fatalf("output does not parse: %v\n%q", err, doc.XML())
		}
		first, _ := ToArray(doc.Root())
		second, _ := ToArray(again.Root())
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("round trip changed\n%#v\n%#v", first, second)
		}
	})
}
