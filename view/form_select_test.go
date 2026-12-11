package view_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/view"
)

type formTag struct {
	ID   int
	Name string
}

// formTagged is an entity with a belongsToMany property.
type formTagged struct {
	ID   int
	Tags []formTag
}

var goodBad = []view.Option{{Value: "value", Text: "good"}, {Value: "other", Text: "bad"}}

// Ports: View/Helper/FormHelperTest::testSelect
// A select marks the option the request data holds, so a form shown again
// after a failed save keeps the user's choice; options may repeat a
// value, and an empty option comes first when asked for.
func TestFormSelect(t *testing.T) {
	get := formReq(t, "GET", "/", "")
	if got := renderForm(t, `{{(form).Select "Model.field" .none}}`, get, map[string]any{"none": []view.Option{}}); got != `<select name="Model[field]"></select>` {
		t.Errorf("empty: %s", got)
	}
	post := formReq(t, "POST", "/", "Model[field]=value")
	vars := map[string]any{"opts": goodBad}
	want := `<select name="Model[field]"><option value="value" selected="selected">good</option><option value="other">bad</option></select>`
	if got := renderForm(t, `{{(form).Create nil}}{{(form).Select "Model.field" .opts}}`, post, vars); !strings.Contains(got, want) {
		t.Errorf("selected from the request:\n%s", got)
	}
	want = `<select name="Model[field]"><option value="value">good</option><option value="other">bad</option></select>`
	if got := renderForm(t, `{{(form).Select "Model.field" .opts}}`, get, vars); got != want {
		t.Errorf("nothing selected:\n%s", got)
	}
	dup := map[string]any{"opts": []view.Option{{Value: "first", Text: "First"}, {Value: "first", Text: "Another First"}}}
	want = `<select name="Model[field]"><option value="first">First</option><option value="first">Another First</option></select>`
	if got := renderForm(t, `{{(form).Select "Model.field" .opts "empty" "false"}}`, get, dup); got != want {
		t.Errorf("repeated values:\n%s", got)
	}
	post = formReq(t, "POST", "/", "Model[contact_id]=228")
	ids := map[string]any{"opts": []view.Option{{Value: "228", Text: "228 value"}, {Value: "228-1", Text: "228-1 value"}, {Value: "228-2", Text: "228-2 value"}}}
	want = `<select name="Model[contact_id]"><option value="">pick something</option><option value="228" selected="selected">228 value</option><option value="228-1">228-1 value</option><option value="228-2">228-2 value</option></select>`
	if got := renderForm(t, `{{(form).Select "Model.contact_id" .opts "empty" "pick something"}}`, post, ids); got != want {
		t.Errorf("empty option and exact match:\n%s", got)
	}
	post = formReq(t, "POST", "/", "Model[field]=0")
	want = `<select name="Model[field]"><option value="0" selected="selected">No</option><option value="1">Yes</option></select>`
	if got := renderForm(t, `{{(form).Select "Model.field" .opts}}`, post, map[string]any{"opts": []string{"No", "Yes"}}); got != want {
		t.Errorf("zero selected, list options:\n%s", got)
	}
}

// Ports: View/Helper/FormHelperTest::testSelectMultiple
// A multiple select posts a list (name[]), and a hidden empty input before
// it sends an empty list when nothing is chosen, so a save can unlink all.
func TestFormSelectMultiple(t *testing.T) {
	get := formReq(t, "GET", "/", "")
	vars := map[string]any{"opts": []string{"first", "second", "third"}}
	want := `<input type="hidden" name="Model[multi_field]" value="" form="my-form"><select name="Model[multi_field][]" multiple="multiple" form="my-form"><option value="0">first</option><option value="1">second</option><option value="2">third</option></select>`
	for _, multiple := range []string{"true", "multiple"} {
		if got := renderForm(t, `{{(form).Select "Model.multi_field" .opts "form" "my-form" "multiple" "`+multiple+`"}}`, get, vars); got != want {
			t.Errorf("multiple %s:\n%s", multiple, got)
		}
	}
	if got := renderForm(t, `{{(form).Select "Model.multi_field" .opts "form" "my-form" "multiple" "false"}}`, get, vars); strings.Contains(got, "multiple") {
		t.Errorf("multiple false: %s", got)
	}
}

// Ports: View/Helper/FormHelperTest::testHabtmSelectBox
// tags._ids is a multiple select whose selected options are the ids of the
// entity's tags (50 and not 50f5c0cf), and whose options can come from the
// view variable named after the association.
func TestFormHabtmSelectBox(t *testing.T) {
	get := formReq(t, "GET", "/", "")
	article := &formTagged{Tags: []formTag{{ID: 1, Name: "blue"}, {ID: 3, Name: "green"}}}
	opts := []view.Option{{Value: "1", Text: "blue"}, {Value: "2", Text: "red"}, {Value: "3", Text: "green"}}
	got := renderForm(t, `{{(form).Create .article}}{{(form).Control "tags._ids"}}`, get, map[string]any{"article": article, "tags": opts})
	want := `<div class="input select"><label for="tags-ids">Tags</label><input type="hidden" name="tags[_ids]" value=""><select name="tags[_ids][]" multiple="multiple" id="tags-ids"><option value="1" selected="selected">blue</option><option value="2">red</option><option value="3" selected="selected">green</option></select></div>`
	if !strings.Contains(got, want) {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	article = &formTagged{Tags: []formTag{{ID: 1, Name: "blue"}, {ID: 50, Name: "green"}}}
	opts = []view.Option{{Value: "1", Text: "blue"}, {Value: "50f5c0cf", Text: "red"}, {Value: "50", Text: "green"}}
	got = renderForm(t, `{{(form).Create .article}}{{(form).Control "tags._ids"}}`, get, map[string]any{"article": article, "tags": opts})
	if !strings.Contains(got, `<option value="50f5c0cf">red</option><option value="50" selected="selected">green</option>`) {
		t.Errorf("only 50 is selected: %s", got)
	}

	spacecraft := []orm.ListEntry{{Key: 1, Value: "Orion"}, {Key: 2, Value: "Helios"}}
	got = renderForm(t, `{{(form).Create nil}}{{(form).Control "spacecraft._ids"}}`, get, map[string]any{"spacecraft": spacecraft})
	want = `<div class="input select"><label for="spacecraft-ids">Spacecraft</label><input type="hidden" name="spacecraft[_ids]" value=""><select name="spacecraft[_ids][]" multiple="multiple" id="spacecraft-ids"><option value="1">Orion</option><option value="2">Helios</option></select></div>`
	if !strings.Contains(got, want) {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	post := formReq(t, "POST", "/", "tags[_ids]=&tags[_ids][]=2")
	got = renderForm(t, `{{(form).Create .article}}{{(form).Control "tags._ids"}}`, post, map[string]any{"article": article, "tags": opts})
	if !strings.Contains(got, `<option value="1">blue</option><option value="50f5c0cf">red</option><option value="50">green</option>`) {
		t.Errorf("the request's choice wins over the entity's: %s", got)
	}
}

// Ports: View/Helper/FormHelperTest::testControlMagicSelectForTypeNumber, View/Helper/FormHelperTest::testControlOverridingMagicSelectType
// A field whose plural names a view variable of options is a select with
// the entity's value chosen, unless the template asks for another type:
// that is how a belongsTo key becomes a choice of related records.
func TestFormControlMagicSelect(t *testing.T) {
	get := formReq(t, "GET", "/", "")
	type user struct{ Balance int }
	balances := []view.Option{{Value: "0", Text: "nothing"}, {Value: "1", Text: "some"}, {Value: "100", Text: "a lot"}}
	got := renderForm(t, `{{(form).Create .user}}{{(form).Control "balance"}}`, get, map[string]any{"user": &user{Balance: 1}, "balances": balances})
	want := `<div class="input select"><label for="balance">Balance</label><select name="balance" id="balance"><option value="0">nothing</option><option value="1" selected="selected">some</option><option value="100">a lot</option></select></div>`
	if !strings.Contains(got, want) {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	vars := map[string]any{"users": goodBad, "types": goodBad}
	got = renderForm(t, `{{(form).Control "Model.user_id" "type" "text"}}`, get, vars)
	want = `<div class="input text"><label for="model-user-id">User</label><input type="text" name="Model[user_id]" id="model-user-id"></div>`
	if got != want {
		t.Errorf("type text wins:\n%s", got)
	}
	got = renderForm(t, `{{(form).Control "Model.type"}}`, get, vars)
	want = `<div class="input select"><label for="model-type">Type</label><select name="Model[type]" id="model-type"><option value="value">good</option><option value="other">bad</option></select></div>`
	if got != want {
		t.Errorf("plural variable:\n%s", got)
	}
	got = renderForm(t, `{{(form).Control "Model.user_id" "empty" "true"}}`, formReq(t, "POST", "/", "Model[user_id]=value"), vars)
	want = `<div class="input select"><label for="model-user-id">User</label><select name="Model[user_id]" id="model-user-id"><option value=""></option><option value="value" selected="selected">good</option><option value="other">bad</option></select></div>`
	if got != want {
		t.Errorf("belongsTo key:\n%s", got)
	}
	// A variable that holds no options (entities, say) is not read; a
	// field ending in _id is still a select (_inputType), an empty one.
	got = renderForm(t, `{{(form).Control "Model.user_id"}}`, get, map[string]any{"users": []formTag{{ID: 1}}})
	if !strings.Contains(got, `<select name="Model[user_id]" id="model-user-id"></select>`) {
		t.Errorf("not options: %s", got)
	}
	// Option texts are escaped.
	got = renderForm(t, `{{(form).Select "f" .o}}`, get, map[string]any{"o": []view.Option{{Value: `"x`, Text: `first "html" <chars>`}}})
	if got != `<select name="f"><option value="&#34;x">first &#34;html&#34; &lt;chars&gt;</option></select>` {
		t.Errorf("escaping: %s", got)
	}
}

// An explicit "options" value makes the control a select of those options
// whatever the field is called, with no view variable read: a belongsTo
// whose key does not name its list (parent_id listed as
// parentCategories) still gets its select, as Bake's forms write it.
func TestFormControlExplicitOptions(t *testing.T) {
	get := formReq(t, "GET", "/", "")
	parents := []orm.ListEntry{{Key: 1, Value: "Tools"}, {Key: 2, Value: "Toys"}}
	vars := map[string]any{"parentCategories": parents, "parents": goodBad}
	got := renderForm(t, `{{(form).Control "parent_id" "options" .parentCategories "empty" "true"}}`, get, vars)
	want := `<div class="input select"><label for="parent-id">Parent</label><select name="parent_id" id="parent-id"><option value=""></option><option value="1">Tools</option><option value="2">Toys</option></select></div>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	got = renderForm(t, `{{(form).Control "email" "options" .parentCategories "type" "select"}}`, get, vars)
	if !strings.Contains(got, `<select name="email" id="email"><option value="1">Tools</option>`) {
		t.Errorf("type select with options: %s", got)
	}
	got = renderForm(t, `{{(form).Control "categories._ids" "options" .parentCategories}}`, get, vars)
	if !strings.Contains(got, `<select name="categories[_ids][]" multiple="multiple" id="categories-ids">`) {
		t.Errorf("_ids with options is still a multiple select: %s", got)
	}

	for _, src := range []string{
		`{{(form).Control "parent_id" "options" .parentCategories "type" "checkbox"}}`,
		`{{(form).Control "parent_id" "rows" 3.5}}`,
		`{{(form).Control "parent_id" "options"}}`,
		`{{(form).Control "parent_id" 1 "x"}}`,
	} {
		if _, err := renderFormErr(src, get, vars); err == nil {
			t.Errorf("%s did not fail", src)
		}
	}
	if _, err := renderFormErr(`{{(form).Control "parent_id" "options" 42}}`, get, vars); !errors.Is(err, view.ErrSelectOptions) {
		t.Errorf("options of a type a select cannot take: %v", err)
	}
}

// renderFormErr renders src as renderForm does, returning the error.
func renderFormErr(src string, req *cakehttp.ServerRequest, vars map[string]any) (string, error) {
	set := view.NewTemplates(fstest.MapFS{"Forms/f.html": {Data: []byte(src)}}, false)
	return view.NewBuilder().SetTemplatePath("Forms").SetTemplate("f").DisableAutoLayout().
		SetVars(vars, false).Build(set, req).Render(context.Background())
}
