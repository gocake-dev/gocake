package view

import (
	"embed"
	"fmt"
	"io/fs"
	"maps"
	"sync"
)

// TemplateSet is a named look for the helpers: the templates FormHelper
// and PaginatorHelper write their markup with, on top of CakePHP's
// defaults (see DefaultFormTemplates and DefaultPaginatorTemplates), and
// template files such as the flash elements. An application picks one set
// for all its views with Templates.UseTemplateSet, and can register its
// own with RegisterTemplateSet.
//
// Besides CakePHP's templates and its class entries (errorClass,
// containerClass, requiredClass, selectedClass), a set may give the class
// every control of a kind carries, which CakePHP's FormHelper has no entry
// for: inputClass (text-like inputs), textareaClass, selectClass,
// checkboxClass, radioClass, rangeClass, fileClass, labelClass,
// nestingLabelClass (the label a checkbox or radio button is nested in),
// and
// buttonClass and submitClass (the class of a button or submit input given
// no class of its own).
type TemplateSet struct {
	// Form holds FormHelper templates that replace the default ones.
	Form map[string]string
	// Paginator holds PaginatorHelper templates that replace the default
	// ones.
	Paginator map[string]string
	// Html holds HtmlHelper templates that replace the default ones.
	Html map[string]string
	// Breadcrumbs holds BreadcrumbsHelper templates that replace the default
	// ones.
	Breadcrumbs map[string]string
	// Files holds template files, laid out like an application's
	// templates/ directory, that views fall back to for a file the
	// application does not have (before the core templates): the bootstrap
	// set ships element/flash/*.html, so an application using it needs no
	// flash elements of its own, and layout/error.html, the error pages'
	// layout linking BootstrapCSS and the application's theme stylesheet
	// /css/style.css. Nil ships none.
	Files fs.FS
}

// The names of the built-in template sets.
const (
	// TemplateSetDefault is CakePHP's own markup, unchanged.
	TemplateSetDefault = "default"
	// TemplateSetBootstrap is Bootstrap 5's form markup: labelled controls
	// with form-control, form-select or form-check-input, an invalid
	// control marked with is-invalid and its message in .invalid-feedback.
	TemplateSetBootstrap = "bootstrap"
)

// DefaultFormTemplates returns FormHelper's default templates, CakePHP's
// FormHelper::$_defaultConfig['templates'] for the controls gocake writes.
func DefaultFormTemplates() map[string]string {
	return map[string]string{
		"button":               "<button{{attrs}}>{{text}}</button>",
		"confirmJs":            "{{confirm}}",
		"checkbox":             `<input type="checkbox" name="{{name}}" value="{{value}}"{{attrs}}>`,
		"checkboxFormGroup":    "{{input}}{{label}}",
		"checkboxWrapper":      `<div class="checkbox">{{label}}</div>`,
		"multicheckboxTitle":   "<legend>{{text}}</legend>",
		"multicheckboxWrapper": "<fieldset{{attrs}}>{{content}}</fieldset>",
		"nestingLabel":         "{{hidden}}<label{{attrs}}>{{input}}{{text}}</label>",
		"radio":                `<input type="radio" name="{{name}}" value="{{value}}"{{attrs}}>`,
		"radioWrapper":         "{{input}}{{label}}",
		"error":                `<div class="error-message" id="{{id}}">{{content}}</div>`,
		"errorList":            "<ul>{{content}}</ul>",
		"errorItem":            "<li>{{text}}</li>",
		"fieldset":             `<fieldset{{attrs}}>{{content}}</fieldset>`,
		"legend":               `<legend>{{text}}</legend>`,
		"file":                 `<input type="file" name="{{name}}"{{attrs}}>`,
		"formStart":            "<form{{attrs}}>",
		"formEnd":              "</form>",
		"formGroup":            "{{label}}{{input}}",
		"hiddenBlock":          "<div{{attrs}}>{{content}}</div>",
		"input":                `<input type="{{type}}" name="{{name}}"{{attrs}}>`,
		"inputSubmit":          `<input type="{{type}}"{{attrs}}>`,
		"inputContainer":       `<div class="{{containerClass}} {{type}}{{required}}">{{content}}</div>`,
		"inputContainerError":  `<div class="{{containerClass}} {{type}}{{required}} error">{{content}}{{error}}</div>`,
		"label":                "<label{{attrs}}>{{text}}</label>",
		"option":               `<option value="{{value}}"{{attrs}}>{{text}}</option>`,
		"optgroup":             `<optgroup label="{{label}}"{{attrs}}>{{content}}</optgroup>`,
		"select":               `<select name="{{name}}"{{attrs}}>{{content}}</select>`,
		"selectMultiple":       `<select name="{{name}}[]" multiple="multiple"{{attrs}}>{{content}}</select>`,
		"textarea":             `<textarea name="{{name}}"{{attrs}}>{{value}}</textarea>`,
		"submitContainer":      `<div class="submit">{{content}}</div>`,
		"selectedClass":        "selected",
		"requiredClass":        "required",
		"errorClass":           "form-error",
		"hiddenClass":          "",
		"containerClass":       "input",
	}
}

// DefaultPaginatorTemplates returns PaginatorHelper's default templates,
// CakePHP's PaginatorHelper::$_defaultConfig['templates'] for the methods
// gocake has.
func DefaultPaginatorTemplates() map[string]string {
	return map[string]string{
		"nextActive":     `<li class="next"><a rel="next" href="{{url}}">{{text}}</a></li>`,
		"nextDisabled":   `<li class="next disabled"><a>{{text}}</a></li>`,
		"prevActive":     `<li class="prev"><a rel="prev" href="{{url}}">{{text}}</a></li>`,
		"prevDisabled":   `<li class="prev disabled"><a>{{text}}</a></li>`,
		"counterRange":   `{{start}} - {{end}} of {{count}}`,
		"counterPages":   `{{page}} of {{pages}}`,
		"first":          `<li class="first"><a href="{{url}}">{{text}}</a></li>`,
		"last":           `<li class="last"><a href="{{url}}">{{text}}</a></li>`,
		"number":         `<li><a href="{{url}}">{{text}}</a></li>`,
		"current":        `<li class="active"><a href="">{{text}}</a></li>`,
		"ellipsis":       `<li class="ellipsis">&hellip;</li>`,
		"sort":           `<a href="{{url}}">{{text}}</a>`,
		"sortAsc":        `<a class="asc" href="{{url}}">{{text}}</a>`,
		"sortDesc":       `<a class="desc" href="{{url}}">{{text}}</a>`,
		"sortAscLocked":  `<a class="asc locked" href="{{url}}">{{text}}</a>`,
		"sortDescLocked": `<a class="desc locked" href="{{url}}">{{text}}</a>`,
	}
}

// bootstrapFiles are the bootstrap set's template files.
//
//go:embed templatesets/bootstrap
var bootstrapFiles embed.FS

// subFS returns the directory dir of fsys.
func subFS(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

var (
	templateSetsMu sync.RWMutex
	templateSets   = map[string]TemplateSet{
		TemplateSetDefault: {},
		TemplateSetBootstrap: {Form: map[string]string{
			"error":     `<div class="invalid-feedback" id="{{id}}">{{content}}</div>`,
			"errorList": `<ul class="mb-0">{{content}}</ul>`,
			// Bootstrap's checks put the input before its label, inside a
			// .form-check; the hidden input of a checkbox goes first.
			"nestingLabel":           "{{hidden}}{{input}}<label{{attrs}}>{{text}}</label>",
			"nestingLabelClass":      "form-check-label",
			"radioWrapper":           `<div class="form-check">{{label}}</div>`,
			"checkboxContainer":      `<div class="{{containerClass}} form-check {{type}}{{required}}">{{content}}</div>`,
			"checkboxContainerError": `<div class="{{containerClass}} form-check {{type}}{{required}} error">{{content}}{{error}}</div>`,
			// The message of a radio set follows the .form-check divs, so
			// the is-invalid wrapper is what shows it.
			"radioContainerError": `<div class="{{containerClass}} {{type}}{{required}} error"><div class="is-invalid">{{content}}</div>{{error}}</div>`,
			"submitContainer":     `<div class="mb-3">{{content}}</div>`,
			// No inline confirm handler on buttons (a strict
			// Content-Security-Policy): ConfirmScript asks for
			// data-confirm-message instead. PostLink still writes an
			// onclick to submit its form; strict-CSP pages use PostButton.
			"confirmJs":      "",
			"errorClass":     "is-invalid",
			"containerClass": "mb-3",
			"labelClass":     "form-label",
			"inputClass":     "form-control",
			"textareaClass":  "form-control",
			"fileClass":      "form-control",
			"selectClass":    "form-select",
			"checkboxClass":  "form-check-input",
			"radioClass":     "form-check-input",
			"rangeClass":     "form-range",
			"buttonClass":    "btn btn-primary",
			"submitClass":    "btn btn-primary",
		},
			// Bootstrap's pagination component: the page wraps these items
			// in <ul class="pagination">.
			Paginator: map[string]string{
				"nextActive":   `<li class="page-item"><a class="page-link" rel="next" href="{{url}}">{{text}}</a></li>`,
				"nextDisabled": `<li class="page-item disabled"><a class="page-link" aria-disabled="true">{{text}}</a></li>`,
				"prevActive":   `<li class="page-item"><a class="page-link" rel="prev" href="{{url}}">{{text}}</a></li>`,
				"prevDisabled": `<li class="page-item disabled"><a class="page-link" aria-disabled="true">{{text}}</a></li>`,
				"first":        `<li class="page-item"><a class="page-link" href="{{url}}">{{text}}</a></li>`,
				"last":         `<li class="page-item"><a class="page-link" href="{{url}}">{{text}}</a></li>`,
				"number":       `<li class="page-item"><a class="page-link" href="{{url}}">{{text}}</a></li>`,
				"current":      `<li class="page-item active" aria-current="page"><a class="page-link" href="{{url}}">{{text}}</a></li>`,
				"ellipsis":     `<li class="page-item disabled"><span class="page-link">&hellip;</span></li>`,
			},
			Files: subFS(bootstrapFiles, "templatesets/bootstrap"),
		},
	}
)

// RegisterTemplateSet adds a template set under name, for applications to
// choose with Templates.UseTemplateSet. Register sets at start-up; a name
// that is empty or already taken is a programming error and panics. To
// change a built-in set, copy it with LookupTemplateSet and register the
// copy under a new name.
func RegisterTemplateSet(name string, set TemplateSet) {
	if name == "" {
		panic("view: template set with an empty name")
	}
	templateSetsMu.Lock()
	defer templateSetsMu.Unlock()
	if _, ok := templateSets[name]; ok {
		panic(fmt.Sprintf("view: template set %q registered twice", name))
	}
	templateSets[name] = set.clone()
}

// clone returns a copy of s whose maps are its own.
func (s TemplateSet) clone() TemplateSet {
	return TemplateSet{
		Form:        maps.Clone(s.Form),
		Paginator:   maps.Clone(s.Paginator),
		Html:        maps.Clone(s.Html),
		Breadcrumbs: maps.Clone(s.Breadcrumbs),
		Files:       s.Files,
	}
}

// LookupTemplateSet returns a copy of the template set registered as
// name.
func LookupTemplateSet(name string) (TemplateSet, bool) {
	templateSetsMu.RLock()
	defer templateSetsMu.RUnlock()
	set, ok := templateSets[name]
	return set.clone(), ok
}

// compiledSet is a template set ready for views: its helper templates
// compiled on top of the defaults. Views share it read-only; a helper that
// changes its templates clones them first.
type compiledSet struct {
	form        *StringTemplate
	paginator   *StringTemplate
	html        *StringTemplate
	breadcrumbs *StringTemplate
	files       fs.FS
}

// compileTemplateSet compiles the set registered as name.
func compileTemplateSet(name string) (*compiledSet, error) {
	set, ok := LookupTemplateSet(name)
	if !ok {
		return nil, fmt.Errorf("view: no template set named %q", name)
	}
	form := NewStringTemplate(DefaultFormTemplates()).Add(set.Form)
	form.required = DefaultFormTemplates()
	return &compiledSet{
		form:        form,
		paginator:   NewStringTemplate(DefaultPaginatorTemplates()).Add(set.Paginator),
		html:        NewStringTemplate(DefaultHtmlTemplates()).Add(set.Html),
		breadcrumbs: NewStringTemplate(DefaultBreadcrumbsTemplates()).Add(set.Breadcrumbs),
		files:       set.Files,
	}, nil
}

// defaultSet is the default set, compiled once for views built without
// Templates or with no set chosen.
var defaultSet = sync.OnceValue(func() *compiledSet {
	s, _ := compileTemplateSet(TemplateSetDefault)
	return s
})

// UseTemplateSet makes every view rendered with these templates use the
// template set name (TemplateSetDefault until it is called): its helper
// templates, and its files for those the application does not have. The
// set is compiled here, once; an unknown name is a programming error and
// panics.
func (s *Templates) UseTemplateSet(name string) *Templates {
	set, err := compileTemplateSet(name)
	if err != nil {
		panic(err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set = set
	s.generation++
	// A cached file may have come from the previous set's files.
	clear(s.cache)
	return s
}

// templateSet returns the chosen set, compiled.
func (s *Templates) templateSet() *compiledSet {
	if s == nil {
		return defaultSet()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.set == nil {
		return defaultSet()
	}
	return s.set
}
