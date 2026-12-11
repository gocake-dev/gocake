package viewtest

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/view"
)

// Ports: View/XmlViewTest::testRenderWithoutView, View/XmlViewTest::testRenderSerializeNoHelpers, View/XmlViewTest::testRenderSerializeWithOptions, View/XmlViewTest::testRenderSerializeWithString, View/XmlViewTest::testRenderWithoutViewMultiple
func TestXmlViewSerialize(t *testing.T) {
	ctx := context.Background()

	// Single associative root map.
	data := map[string]any{"users": map[string]any{"user": []any{"user1", "user2"}}}
	v, err := view.NewBuilder().
		SetClassName("Xml").
		SetVar("users", data).
		SetOption("serialize", "users").
		BuildWith(nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := v.Render(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "<users><user>user1</user><user>user2</user></users>") {
		t.Fatalf("xml output = %s", out)
	}
	if v.Response().Type() != "application/xml" {
		t.Fatalf("content type = %q", v.Response().Type())
	}

	// List wrapped in default <response> or custom rootNode.
	list := []any{
		map[string]any{"User": map[string]any{"username": "user1"}},
		map[string]any{"User": map[string]any{"username": "user2"}},
	}
	v, _ = view.NewBuilder().SetClassName("Xml").SetVar("users", list).SetOption("serialize", "users").BuildWith(nil, nil, nil, nil)
	out, err = v.Render(ctx)
	if err != nil || !strings.Contains(out, "<response><users><User><username>user1</username></User></users>") {
		t.Fatalf("list xml = %s, %v", out, err)
	}

	v, _ = view.NewBuilder().SetClassName("Xml").SetVar("users", list).SetOption("serialize", "users").SetOption("rootNode", "custom_name").BuildWith(nil, nil, nil, nil)
	out, err = v.Render(ctx)
	if err != nil || !strings.Contains(out, "<custom_name>") {
		t.Fatalf("custom_name xml = %s, %v", out, err)
	}

	// Serialize does not eagerly load helpers.
	vNoH, _ := view.NewBuilder().SetClassName("Xml").AddHelper("Html").SetVar("tags", []string{"cakephp"}).SetOption("serialize", "tags").BuildWith(nil, nil, nil, nil)
	if _, err := vNoH.Render(ctx); err != nil {
		t.Fatal(err)
	}
	if vNoH.Helpers().Has("Html") {
		t.Fatal("serialize should not load helpers")
	}

	// xmlOptions format=attributes with []string and string serialize.
	tagData := map[string]any{
		"tag": []any{
			map[string]any{"id": "1", "name": "defect"},
			map[string]any{"id": "2", "name": "enhancement"},
		},
	}
	vOpt, _ := view.NewBuilder().SetClassName("Xml").
		SetVar("tags", tagData).
		SetOption("serialize", []string{"tags", "nope"}).
		SetOption("xmlOptions", map[string]any{"format": "attributes"}).
		BuildWith(nil, nil, nil, nil)
	out, err = vOpt.Render(ctx)
	if err != nil || !strings.Contains(out, `id="1"`) || !strings.Contains(out, `name="defect"`) {
		t.Fatalf("xmlOptions attributes = %s, %v", out, err)
	}

	vStrOpt, _ := view.NewBuilder().SetClassName("Xml").
		SetVar("tags", map[string]any{"tags": tagData}).
		SetOption("serialize", "tags").
		SetOption("xmlOptions", map[string]any{"format": "attributes"}).
		BuildWith(nil, nil, nil, nil)
	out, err = vStrOpt.Render(ctx)
	if err != nil || !strings.Contains(out, `<tags><tag id="1" name="defect"`) {
		t.Fatalf("string xmlOptions = %s, %v", out, err)
	}

	// Multiple vars.
	vMulti, _ := view.NewBuilder().SetClassName("Xml").
		SetVars(map[string]any{"no": "nope", "user": "fake"}, true).
		SetOption("serialize", []string{"no", "user"}).
		BuildWith(nil, nil, nil, nil)
	out, err = vMulti.Render(ctx)
	if err != nil || !strings.Contains(out, "<response><no>nope</no><user>fake</user></response>") {
		t.Fatalf("multi xml = %s, %v", out, err)
	}
}

// Ports: View/XmlViewTest::testRenderWithoutViewMultipleAndAlias, View/XmlViewTest::testRenderWithSerializeTrue, View/XmlViewTest::testRenderSerializeWithFalseyValue, View/XmlViewTest::testRenderWithView, View/XmlViewTest::testSerializingResultSet
func TestXmlViewAliasFalseyTemplateAndResultSet(t *testing.T) {
	ctx := context.Background()

	// Multiple with alias.
	v, _ := view.NewBuilder().SetClassName("Xml").
		SetVars(map[string]any{"original_name": "my epic name", "user": "fake"}, true).
		SetOption("serialize", [][2]string{{"new_name", "original_name"}, {"user", "user"}}).
		BuildWith(nil, nil, nil, nil)
	out, err := v.Render(ctx)
	if err != nil || !strings.Contains(out, "<response><new_name>my epic name</new_name><user>fake</user></response>") {
		t.Fatalf("alias xml = %s, %v", out, err)
	}

	// serialize: true (single root vs multiple).
	v, _ = view.NewBuilder().SetClassName("Xml").
		SetVar("users", map[string]any{"users": map[string]any{"user": []any{"user1", "user2"}}}).
		SetOption("serialize", true).
		BuildWith(nil, nil, nil, nil)
	out, err = v.Render(ctx)
	if err != nil || !strings.Contains(out, "<users><user>user1</user><user>user2</user></users>") {
		t.Fatalf("serialize true single = %s, %v", out, err)
	}

	v, _ = view.NewBuilder().SetClassName("Xml").
		SetVars(map[string]any{"no": "nope", "user": "fake"}, true).
		SetOption("serialize", true).
		BuildWith(nil, nil, nil, nil)
	out, err = v.Render(ctx)
	if err != nil || !strings.Contains(out, "<response><no>nope</no><user>fake</user></response>") {
		t.Fatalf("serialize true multi = %s, %v", out, err)
	}

	// Falsey values.
	for _, tc := range []struct {
		val  any
		want string
	}{
		{0, "<testing>0</testing>"},
		{"0", "<testing>0</testing>"},
		{false, "<testing>0</testing>"},
		{"", "<testing/>"},
		{[]any{}, "<testing/>"},
		{nil, "<testing/>"},
	} {
		vf, _ := view.NewBuilder().SetClassName("Xml").
			SetVar("testing", tc.val).
			SetOption("serialize", "testing").
			BuildWith(nil, nil, nil, nil)
		got, err := vf.Render(ctx)
		if err != nil || !strings.Contains(got, tc.want) {
			t.Errorf("falsey %#v: got %q, %v; want %q", tc.val, got, err, tc.want)
		}
	}

	// Render with XML template (subDir = "xml").
	tpls := view.NewTemplates(fstest.MapFS{
		"Posts/xml/index.html": {Data: []byte(`<users>{{range .users}}<user>{{.}}</user>{{end}}</users>`)},
	}, false)
	vt, _ := view.NewBuilder().SetClassName("Xml").SetTemplatePath("Posts").SetTemplate("index").
		SetVar("users", []string{"user1", "user2"}).BuildWith(tpls, nil, nil, nil)
	out, err = vt.Render(ctx)
	if err != nil || out != "<users><user>user1</user><user>user2</user></users>" {
		t.Fatalf("xml template = %q, %v", out, err)
	}

	// ResultSet / slice of entity structs.
	type author struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	vr, _ := view.NewBuilder().SetClassName("Xml").
		SetVar("authors", []author{{ID: 1, Name: "mariano"}}).
		SetOption("serialize", true).
		BuildWith(nil, nil, nil, nil)
	out, err = vr.Render(ctx)
	want := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<response><authors><id>1</id><name>mariano</name></authors></response>\n"
	if err != nil || out != want {
		t.Fatalf("result set xml:\ngot  %q\nwant %q\nerr  %v", out, want, err)
	}
}

// Ports: View/StringTemplateTest::testAddWithInvalidTemplate, View/StringTemplateTest::testFormatAttributesArray, View/StringTemplateTest::testLoad, View/StringTemplateTest::testLoadErrorNoFile, View/StringTemplateTest::testLoadPlugin
func TestStringTemplateExtended(t *testing.T) {
	st := view.NewStringTemplate(nil)
	if err := st.AddMap(map[string]any{"link": "<a>", "invalid": nil}); !errors.Is(err, view.ErrInvalidStringTemplate) {
		t.Fatalf("AddMap invalid = %v", err)
	}

	got := view.FormatAttributesMap(map[string]any{"name": []string{"bruce", "wayne"}})
	if got != ` name="bruce wayne"` {
		t.Fatalf("FormatAttributesMap array = %q", got)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test_templates.json"), []byte(`{"link":"<a href=\"{{url}}\">{{text}}</a>"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	st = view.NewStringTemplate(nil)
	if err := st.Load("test_templates", dir); err != nil {
		t.Fatal(err)
	}
	if link, _ := st.Get("link"); link != `<a href="{{url}}">{{text}}</a>` {
		t.Fatalf("loaded link = %q", link)
	}

	if err := st.Load("no_such_file", dir); err == nil {
		t.Fatal("expected error for missing template file")
	}

	// Plugin template config file.
	pluginDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pluginDir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "config", "test_templates.json"), []byte(`{"italic":"<em>{{text}}</em>"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := core.NewBasePlugin(core.PluginOptions{Name: "TestStringPlugin", Path: pluginDir})
	if err := core.AppPlugins().Add(p); err != nil {
		t.Fatal(err)
	}
	defer core.AppPlugins().Remove("TestStringPlugin")
	if err := st.Load("TestStringPlugin.test_templates"); err != nil {
		t.Fatal(err)
	}
	if em, _ := st.Get("italic"); em != "<em>{{text}}</em>" {
		t.Fatalf("plugin italic = %q", em)
	}
}

// Ports: View/StringTemplateTest::testAddClassWithArray, View/StringTemplateTest::testAddClassNamesMap, View/StringTemplateTest::testAddClassMethodUnique, View/StringTemplateTest::testAddClassMethodUseIndex
func TestStringTemplateAddClass(t *testing.T) {
	if got := view.AddClass(map[string]any{}, "new-class"); !reflect.DeepEqual(got, map[string]any{"class": []string{"new-class"}}) {
		t.Fatalf("AddClass empty = %#v", got)
	}
	if got := view.AddClass(map[string]any{"class": []string{"existing"}}, "new-class"); !reflect.DeepEqual(got, map[string]any{"class": []string{"existing", "new-class"}}) {
		t.Fatalf("AddClass existing = %#v", got)
	}
	if got := view.AddClass(map[string]any{"class": []string{"dup"}}, "dup"); !reflect.DeepEqual(got, map[string]any{"class": []string{"dup"}}) {
		t.Fatalf("AddClass unique = %#v", got)
	}
	if got := view.AddClass(map[string]any{"my_class": "cur"}, "new", "my_class"); !reflect.DeepEqual(got, map[string]any{"my_class": []string{"cur", "new"}}) {
		t.Fatalf("AddClass useIndex = %#v", got)
	}

	gotMap := view.AddClassNamesAny([]string{"clear", "one"}, map[string]any{"new": true, "clear": false, "nullish": nil})
	if !reflect.DeepEqual(gotMap, []string{"one", "new"}) {
		t.Fatalf("AddClassNamesAny map = %#v", gotMap)
	}
}

// Ports: View/StringTemplateTraitTest::testInitStringTemplates, View/StringTemplateTraitTest::testInitStringTemplatesArrayForm, View/StringTemplateTraitTest::testFormatStringTemplate, View/StringTemplateTraitTest::testGetTemplater
func TestStringTemplateTrait(t *testing.T) {
	m := view.NewStringTemplateMixin(nil)
	m.SetTemplates(map[string]string{"text": "<p>{{text}}</p>"})
	if got := m.Templates(); !maps.Equal(got, map[string]string{"text": "<p>{{text}}</p>"}) {
		t.Fatalf("Templates = %v", got)
	}
	if out, err := m.FormatTemplate("text", map[string]any{"text": "CakePHP"}); err != nil || out != "<p>CakePHP</p>" {
		t.Fatalf("FormatTemplate = %q, %v", out, err)
	}
	if m.Templater() == nil {
		t.Fatal("Templater() is nil")
	}

	m2 := view.NewStringTemplateMixin(nil)
	_ = m2.SetConfig("templates.text", "<p>{{text}}</p>")
	if got := m2.Template("text"); got != "<p>{{text}}</p>" {
		t.Fatalf("array form Template = %q", got)
	}
}
