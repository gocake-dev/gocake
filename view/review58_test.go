package view_test

import (
	"html/template"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/view"
)

// A mistyped option must not silently change the output: "escape" given
// as the string "false" would otherwise keep escaping on, and a title
// given as template.HTML would otherwise be dropped for the humanized key.
func TestPaginatorOptionTypes(t *testing.T) {
	h := paginatorFor("/accounts/", pageOf(2, 3))
	for name, call := range map[string]func() (template.HTML, error){
		"Sort escape":    func() (template.HTML, error) { return h.Sort("title", "escape", "false") },
		"Sort lock":      func() (template.HTML, error) { return h.Sort("title", "lock", "yes") },
		"Sort direction": func() (template.HTML, error) { return h.Sort("title", "direction", 1) },
		"Sort title":     func() (template.HTML, error) { return h.Sort("title", "title", 3) },
		"Prev escape":    func() (template.HTML, error) { return h.Prev("<", "escape", "false") },
		"Next escape":    func() (template.HTML, error) { return h.Next(">", "escape", 0) },
		"First escape":   func() (template.HTML, error) { return h.First("<b>1</b>", "escape", "false") },
		"Last escape":    func() (template.HTML, error) { return h.Last("<b>3</b>", "escape", "no") },
		"Prev disabledTitle": func() (template.HTML, error) {
			return paginatorFor("/", pageOf(1, 3)).Prev("<", "disabledTitle", 1)
		},
	} {
		got, err := call()
		opt := strings.Fields(name)[1]
		if err == nil || !strings.Contains(err.Error(), opt) {
			t.Errorf("%s: got %q, err %v; want an error naming %s", name, got, err, opt)
		}
	}

	got, err := h.Sort("title", "title", template.HTML("<b>T</b>"))
	if want := `<a href="/accounts/?sort=title&amp;direction=asc">` + "<b>T</b></a>"; err != nil || string(got) != want {
		t.Errorf("Sort(title HTML) = %q, %v; want %q", got, err, want)
	}
	got, err = paginatorFor("/", pageOf(1, 3)).Prev("&lt;", "disabledTitle", template.HTML("<i>none</i>"))
	if err != nil || !strings.Contains(string(got), "<i>none</i>") {
		t.Errorf("Prev(disabledTitle HTML) = %q, %v", got, err)
	}
	got, err = paginatorFor("/", pageOf(1, 3)).Prev("<", "disabledTitle", "<x>")
	if err != nil || !strings.Contains(string(got), "&lt;x&gt;") {
		t.Errorf("Prev(disabledTitle string) = %q, %v; want it escaped", got, err)
	}
}

// A named template set adds its templates over the helper's for one
// call: the ones it names change, the rest stay the helper's.
func TestPaginatorNumbersNamedSetAddsOver(t *testing.T) {
	h := paginatorFor("/", pageOf(2, 3))
	got, err := h.Numbers("templates", htmlhelperTags, "before", "[", "after", "]")
	want := `[<a href="/">1</a><span class="active">2</span><a href="/?page=3">3</a>]`
	if err != nil || string(got) != want {
		t.Errorf("Numbers(named set) = %q, %v; want %q", got, err, want)
	}
	view.RegisterTemplateSet("test-number-only", view.TemplateSet{Paginator: map[string]string{"number": `<b>{{text}}</b>`}})
	got, err = h.Numbers("templates", "test-number-only")
	if err != nil || !strings.Contains(string(got), "<b>1</b>") || !strings.Contains(string(got), h.Template("current")[:3]) {
		t.Errorf("Numbers(partial set) = %q, %v; want the helper's current template kept", got, err)
	}
}

// jsonOptions of another type (a plain int, say) is an error rather than
// the default flags.
func TestJSONViewOptionsType(t *testing.T) {
	_, out, err := renderJSON(t, map[string]any{"s": "<"}, map[string]any{"serialize": "s", "jsonOptions": 0}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "jsonOptions") {
		t.Errorf("jsonOptions int: out %q, err %v; want an error naming jsonOptions", out, err)
	}
}
