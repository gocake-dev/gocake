package view

import (
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strings"
)

// Crumb represents a single breadcrumb entry in BreadcrumbsHelper.
type Crumb struct {
	Title   string
	URL     any
	Options map[string]any
}

// DefaultBreadcrumbsTemplates returns CakePHP's BreadcrumbsHelper default
// string templates.
func DefaultBreadcrumbsTemplates() map[string]string {
	return map[string]string{
		"wrapper":         `<ul{{attrs}}>{{content}}</ul>`,
		"item":            `<li{{attrs}}><a href="{{url}}"{{innerAttrs}}>{{title}}</a></li>{{separator}}`,
		"itemWithoutLink": `<li{{attrs}}><span{{innerAttrs}}>{{title}}</span></li>{{separator}}`,
		"separator":       `<li{{attrs}}><span{{innerAttrs}}>{{separator}}</span></li>`,
	}
}

// BreadcrumbsHelper registers and renders breadcrumb navigation trails,
// CakePHP's BreadcrumbsHelper.
type BreadcrumbsHelper struct {
	*BaseHelper
	templater *StringTemplate
	crumbs    []Crumb
}

// NewBreadcrumbsHelper creates a BreadcrumbsHelper bound to v.
func NewBreadcrumbsHelper(v *View, config ...map[string]any) *BreadcrumbsHelper {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	var baseTpl *StringTemplate
	if v != nil && v.templates != nil {
		baseTpl = v.templates.templateSet().breadcrumbs
	} else {
		baseTpl = defaultSet().breadcrumbs
	}
	h := &BreadcrumbsHelper{
		BaseHelper: NewBaseHelper(v, map[string]any{"templates": DefaultBreadcrumbsTemplates()}, cfg),
		templater:  baseTpl.Clone(),
	}
	h.SetDependentHelpers(map[string]map[string]any{"Url": {}})
	if cfg != nil {
		if tmap, ok := cfg["templates"].(map[string]string); ok {
			h.templater.Add(tmap)
		} else if tany, ok := cfg["templates"].(map[string]any); ok {
			_ = h.templater.AddMap(tany)
		}
	}
	return h
}

// Templater returns the helper's StringTemplate.
func (h *BreadcrumbsHelper) Templater() *StringTemplate { return h.templater }

// SetTemplates updates templates on this helper instance.
func (h *BreadcrumbsHelper) SetTemplates(templates map[string]string) *BreadcrumbsHelper {
	h.templater.Add(templates)
	return h
}

// Template returns a single template by name.
func (h *BreadcrumbsHelper) Template(name string) string {
	s, _ := h.templater.Get(name)
	return s
}

// Templates returns a copy of all templates.
func (h *BreadcrumbsHelper) Templates() map[string]string {
	return h.templater.Templates()
}

// Add appends a single crumb to the end of the trail, BreadcrumbsHelper::add.
func (h *BreadcrumbsHelper) Add(title string, url any, options ...map[string]any) *BreadcrumbsHelper {
	var opts map[string]any
	if len(options) > 0 && options[0] != nil {
		opts = maps.Clone(options[0])
	} else {
		opts = map[string]any{}
	}
	h.crumbs = append(h.crumbs, Crumb{Title: title, URL: url, Options: opts})
	return h
}

// AddMany appends multiple crumbs with shared default options,
// BreadcrumbsHelper::addMany.
func (h *BreadcrumbsHelper) AddMany(crumbs []Crumb, sharedOptions ...map[string]any) *BreadcrumbsHelper {
	var shared map[string]any
	if len(sharedOptions) > 0 {
		shared = sharedOptions[0]
	}
	for _, c := range crumbs {
		opts := mergeCrumbOptions(c.Options, shared)
		h.crumbs = append(h.crumbs, Crumb{Title: c.Title, URL: c.URL, Options: opts})
	}
	return h
}

// Prepend inserts a single crumb at the beginning of the trail,
// BreadcrumbsHelper::prepend.
func (h *BreadcrumbsHelper) Prepend(title string, url any, options ...map[string]any) *BreadcrumbsHelper {
	var opts map[string]any
	if len(options) > 0 && options[0] != nil {
		opts = maps.Clone(options[0])
	} else {
		opts = map[string]any{}
	}
	h.crumbs = append([]Crumb{{Title: title, URL: url, Options: opts}}, h.crumbs...)
	return h
}

// PrependMany prepends multiple crumbs in order at the beginning of the trail,
// BreadcrumbsHelper::prependMany.
func (h *BreadcrumbsHelper) PrependMany(crumbs []Crumb, sharedOptions ...map[string]any) *BreadcrumbsHelper {
	var shared map[string]any
	if len(sharedOptions) > 0 {
		shared = sharedOptions[0]
	}
	prep := make([]Crumb, 0, len(crumbs))
	for _, c := range crumbs {
		opts := mergeCrumbOptions(c.Options, shared)
		prep = append(prep, Crumb{Title: c.Title, URL: c.URL, Options: opts})
	}
	h.crumbs = append(prep, h.crumbs...)
	return h
}

func mergeCrumbOptions(individual, shared map[string]any) map[string]any {
	out := map[string]any{}
	maps.Copy(out, shared)
	maps.Copy(out, individual)
	return out
}

// InsertAt inserts a crumb at index (0..len(crumbs)), returning an error when
// out of bounds, BreadcrumbsHelper::insertAt.
func (h *BreadcrumbsHelper) InsertAt(index int, title string, url any, options ...map[string]any) error {
	if index < 0 || index > len(h.crumbs) {
		return fmt.Errorf("no crumb could be found at index `%d`", index)
	}
	var opts map[string]any
	if len(options) > 0 && options[0] != nil {
		opts = maps.Clone(options[0])
	} else {
		opts = map[string]any{}
	}
	h.crumbs = slices.Insert(h.crumbs, index, Crumb{Title: title, URL: url, Options: opts})
	return nil
}

// InsertBefore inserts a crumb before the first crumb whose title equals
// matchingTitle, BreadcrumbsHelper::insertBefore.
func (h *BreadcrumbsHelper) InsertBefore(matchingTitle, title string, url any, options ...map[string]any) error {
	idx := h.findCrumb(matchingTitle)
	if idx < 0 {
		return fmt.Errorf("no crumb matching `%s` could be found", matchingTitle)
	}
	return h.InsertAt(idx, title, url, options...)
}

// InsertAfter inserts a crumb after the first crumb whose title equals
// matchingTitle, BreadcrumbsHelper::insertAfter.
func (h *BreadcrumbsHelper) InsertAfter(matchingTitle, title string, url any, options ...map[string]any) error {
	idx := h.findCrumb(matchingTitle)
	if idx < 0 {
		return fmt.Errorf("no crumb matching `%s` could be found", matchingTitle)
	}
	return h.InsertAt(idx+1, title, url, options...)
}

func (h *BreadcrumbsHelper) findCrumb(title string) int {
	for i, c := range h.crumbs {
		if c.Title == title {
			return i
		}
	}
	return -1
}

// Crumbs returns a copy of the crumb list, BreadcrumbsHelper::getCrumbs.
func (h *BreadcrumbsHelper) Crumbs() []Crumb {
	return slices.Clone(h.crumbs)
}

// Reset clears all crumbs, BreadcrumbsHelper::reset.
func (h *BreadcrumbsHelper) Reset() *BreadcrumbsHelper {
	h.crumbs = nil
	return h
}

func (h *BreadcrumbsHelper) urlHelper() *UrlHelper {
	if h.view != nil {
		return h.view.Url()
	}
	return NewUrlHelper(nil)
}

// Render renders the breadcrumb trail with optional wrapper attributes and
// separator options, BreadcrumbsHelper::render.
func (h *BreadcrumbsHelper) Render(attributes map[string]any, separator ...map[string]any) (template.HTML, error) {
	if len(h.crumbs) == 0 {
		return "", nil
	}
	var sepMap map[string]any
	if len(separator) > 0 && len(separator[0]) > 0 {
		sepMap = maps.Clone(separator[0])
	}
	sepStr := ""
	if len(sepMap) > 0 {
		if inner, ok := sepMap["innerAttrs"].(map[string]any); ok {
			sepMap["innerAttrs"] = FormatAttributesMap(inner)
		}
		sepMap["attrs"] = FormatAttributesMap(sepMap, "innerAttrs", "separator")
		var err error
		sepStr, err = h.templater.Format("separator", sepMap)
		if err != nil {
			return "", err
		}
	}

	urlH := h.urlHelper()
	var trail strings.Builder
	for i, c := range h.crumbs {
		var u string
		hasURL := false
		if c.URL != nil && c.URL != "" && c.URL != false {
			var err error
			u, err = urlH.Build(c.URL)
			if err != nil {
				return "", err
			}
			hasURL = u != ""
		}
		opts := maps.Clone(c.Options)
		if opts == nil {
			opts = map[string]any{}
		}
		var innerAttrs map[string]any
		if ia, ok := opts["innerAttrs"].(map[string]any); ok {
			innerAttrs = ia
			delete(opts, "innerAttrs")
		}
		tmplName := "item"
		if !hasURL {
			tmplName = "itemWithoutLink"
		}
		sep := ""
		if sepStr != "" && i != len(h.crumbs)-1 {
			sep = sepStr
		}
		params := map[string]any{
			"attrs":        FormatAttributesMap(opts, "templateVars"),
			"innerAttrs":   FormatAttributesMap(innerAttrs),
			"title":        c.Title,
			"url":          u,
			"separator":    sep,
			"templateVars": opts["templateVars"],
		}
		itemHTML, err := h.templater.Format(tmplName, params)
		if err != nil {
			return "", err
		}
		trail.WriteString(itemHTML)
	}

	wrapperParams := map[string]any{
		"content":      trail.String(),
		"attrs":        FormatAttributesMap(attributes, "templateVars"),
		"templateVars": attributes["templateVars"],
	}
	out, err := h.templater.Format("wrapper", wrapperParams)
	return template.HTML(out), err //nolint:gosec // helper template output
}
