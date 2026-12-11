package view_test

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/view"
)

// Ports: View/StringTemplateTest::testConstructorAdd, View/StringTemplateTest::testAdd, View/StringTemplateTest::testRemove
// Template sets are maps of templates that later ones override; Add returns
// the same set so it can be chained, and Remove forgets a template.
func TestStringTemplateAddRemove(t *testing.T) {
	link := `<a href="{{url}}">{{text}}</a>`
	tpl := view.NewStringTemplate(map[string]string{"link": link})
	if got, ok := tpl.Get("link"); !ok || got != link {
		t.Errorf("Get(link) = %q, %v", got, ok)
	}
	other := view.NewStringTemplate(nil)
	if other.Add(map[string]string{"link": link}) != other {
		t.Error("Add should return the same instance")
	}
	if got, _ := other.Get("link"); got != link {
		t.Errorf("after Add: %q", got)
	}
	other.Remove("link")
	if _, ok := other.Get("link"); ok {
		t.Error("template should be gone")
	}
	if n := len(other.Templates()); n != 0 {
		t.Errorf("Templates() has %d entries", n)
	}
}

// Ports: View/StringTemplateTest::testFormat, View/StringTemplateTest::testFormatUrlEncoding, View/StringTemplateTest::testFormatArrayData
// Format is how every helper writes markup: a missing value is empty, a
// literal % in the template is kept, lists are joined, and templateVars
// fill placeholders the data does not.
func TestStringTemplateFormat(t *testing.T) {
	tpl := view.NewStringTemplate(map[string]string{
		"link":   `<a href="{{url}}">{{text}}</a>`,
		"text":   "{{text}}",
		"custom": `<custom {{standard}} v1="{{var1}}" v2="{{var2}}" />`,
		"test":   `<img src="/img/foo%20bar.jpg">{{text}}`,
	})
	cases := []struct {
		name string
		data map[string]any
		want string
	}{
		{"text", map[string]any{"text": ""}, ""},
		{"text", nil, ""},
		{"link", map[string]any{"url": "/", "text": "example"}, `<a href="/">example</a>`},
		{"custom", map[string]any{"standard": "default", "templateVars": map[string]string{"var1": "foo"}}, `<custom default v1="foo" v2="" />`},
		{"test", map[string]any{"text": "stuff!"}, `<img src="/img/foo%20bar.jpg">stuff!`},
		{"link", map[string]any{"url": "/", "text": []string{"example", "text"}}, `<a href="/">exampletext</a>`},
	}
	for _, c := range cases {
		got, err := tpl.Format(c.name, c.data)
		if err != nil || got != c.want {
			t.Errorf("Format(%s, %v) = %q, %v; want %q", c.name, c.data, got, err, c.want)
		}
	}
}

// Ports: View/StringTemplateTest::testFormatMissingTemplate
// A typo in a template name is an error, not empty output.
func TestStringTemplateFormatMissing(t *testing.T) {
	tpl := view.NewStringTemplate(map[string]string{"text": "{{text}}"})
	_, err := tpl.Format("missing", map[string]any{"text": "missing"})
	if !errors.Is(err, view.ErrMissingStringTemplate) || err.Error() != "cannot find template named `missing`" {
		t.Errorf("err = %v", err)
	}
}

// Ports: View/StringTemplateTest::testFormatAttributesCompact, View/StringTemplateTest::testFormatAttributes
// Attributes are escaped (names too, when they are not plain words) so that
// values from users cannot break out of the tag, and boolean attributes are
// written minimized or not at all.
func TestFormatAttributes(t *testing.T) {
	cases := []struct {
		attrs   [][2]string
		exclude []string
		want    string
	}{
		{[][2]string{{"disabled", "true"}, {"selected", "1"}, {"checked", "1"}, {"multiple", "multiple"}}, nil,
			` disabled="disabled" selected="selected" checked="checked" multiple="multiple"`},
		{[][2]string{{"disabled", "false"}, {"selected", "0"}, {"checked", "0"}, {"multiple", ""}}, nil, ""},
		{[][2]string{{"name", "bruce"}, {"data-hero", "<batman>"}, {"spellcheck", "true"}}, nil,
			` name="bruce" data-hero="&lt;batman&gt;" spellcheck="true"`},
		{[][2]string{{"escape", "false"}, {"name", "bruce"}, {"data-hero", "<batman>"}}, nil, ` name="bruce" data-hero="<batman>"`},
		{[][2]string{{"name", "bruce"}, {"data-hero", "<batman>"}}, []string{"name"}, ` data-hero="&lt;batman&gt;"`},
		{[][2]string{{"name", "bruce"}, {"data-hero", "<batman>"}, {"templateVars", "x"}}, []string{"name"}, ` data-hero="&lt;batman&gt;"`},
		{[][2]string{{"><script>alert(1)</script>", "some value"}}, nil, ` &gt;&lt;script&gt;alert(1)&lt;/script&gt;="some value"`},
	}
	for _, c := range cases {
		if got := view.FormatAttributes(c.attrs, c.exclude...); got != c.want {
			t.Errorf("FormatAttributes(%v, %v) = %q, want %q", c.attrs, c.exclude, got, c.want)
		}
	}
}

// Ports: View/StringTemplateTest::testPushPopTemplates
// A helper can change templates for one block of output and put them back.
func TestStringTemplatePushPop(t *testing.T) {
	tpl := view.NewStringTemplate(map[string]string{"name": "{{name}} is my name"})
	tpl.Push()
	tpl.Add(map[string]string{"name": "my name"})
	if got, _ := tpl.Get("name"); got != "my name" {
		t.Errorf("after Add: %q", got)
	}
	tpl.Pop()
	if got, _ := tpl.Get("name"); got != "{{name}} is my name" {
		t.Errorf("after Pop: %q", got)
	}
	tpl.Pop()
	tpl.Pop()
	if got, _ := tpl.Get("name"); got != "{{name}} is my name" {
		t.Errorf("Pop with nothing pushed changed the templates: %q", got)
	}
}

// Ports: View/StringTemplateTest::testAddClassNames
// Adding a class never duplicates one, so a template set's class and an
// error class can both be added to what the template author wrote.
func TestAddClassNames(t *testing.T) {
	cases := [][3]string{
		{"existing", "new", "existing new"},
		{"class-one class-two", "class-three class-four", "class-one class-two class-three class-four"},
		{"duplicate", "duplicate", "duplicate"},
		{"", "new", "new"},
		{"existing", "", "existing"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := view.AddClassNames(c[0], c[1]); got != c[2] {
			t.Errorf("AddClassNames(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
