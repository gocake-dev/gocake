package view

import (
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/utility"
)

// ErrNoPaginated is returned by a PaginatorHelper method when the view
// has no paginated result to read.
var ErrNoPaginated = errors.New("you must set a pagination instance using `SetPaginated()` first")

// PaginatorHelper writes the links that page through and sort a
// paginated result, CakePHP's PaginatorHelper. A template reaches the
// view's helper with the `paginator` function:
//
//	{{(paginator).Sort "title"}}
//	{{range .articles.Items}}...{{end}}
//	{{(paginator).Prev "« previous"}}{{(paginator).Next "next »"}}
//
// The helper reads the paging parameters of the view variable that holds
// a paging.Paginated (what controller.Paginate returns), or of the result
// given to SetPaginated. Options are name, value pairs, as CakePHP's
// options arrays. Links point at the request's path with its query
// parameters, the paging ones replaced; every value is escaped.
type PaginatorHelper struct {
	view           *View
	paginated      paging.Paginated
	paramsOverride *paging.Params
	config         map[string]any
	// templates are the helper's own templates after SetTemplates; nil
	// uses the view's template set.
	templates *StringTemplate
}

// newPaginatorHelper returns the paginator helper of v.
func newPaginatorHelper(v *View) *PaginatorHelper {
	return &PaginatorHelper{view: v, config: map[string]any{"sortFormat": "separate"}}
}

// templater returns the helper's templates: the view's template set,
// unless SetTemplates gave the helper its own.
func (h *PaginatorHelper) templater() *StringTemplate {
	if h.templates != nil {
		return h.templates
	}
	if h.view == nil {
		return defaultSet().paginator
	}
	return h.view.templates.templateSet().paginator
}

// SetTemplates adds templates to (or replaces templates of) this helper
// only, PaginatorHelper::setTemplates; the template set shared by the
// application's views is not changed.
func (h *PaginatorHelper) SetTemplates(templates map[string]string) *PaginatorHelper {
	h.templates = h.templater().Clone().Add(templates)
	return h
}

// Template returns the template name, or "" when there is none,
// PaginatorHelper::getTemplate.
func (h *PaginatorHelper) Template(name string) string {
	t, _ := h.templater().Get(name)
	return t
}

// Templates returns a copy of the helper's templates,
// PaginatorHelper::getTemplates.
func (h *PaginatorHelper) Templates() map[string]string { return h.templater().Templates() }

// format fills the template name of t with vars, which are already
// escaped.
func format(t *StringTemplate, name string, vars map[string]string) (string, error) {
	data := make(map[string]any, len(vars))
	for k, v := range vars {
		data[k] = v
	}
	return t.Format(name, data)
}

// formatHTML is format for a method's whole output.
func formatHTML(t *StringTemplate, name string, vars map[string]string) (template.HTML, error) {
	out, err := format(t, name, vars)
	return template.HTML(out), err //nolint:gosec // every value was escaped by the caller
}

// SetPaginated makes the helper read p instead of looking for a
// paginated view variable.
func (h *PaginatorHelper) SetPaginated(p paging.Paginated) string {
	h.paginated = p
	return ""
}

// result returns the paginated result: the one set, or the view's only
// variable holding one. Go maps have no order, so with several such
// variables the template must choose with SetPaginated.
func (h *PaginatorHelper) result() (paging.Paginated, error) {
	if h.paginated != nil {
		return h.paginated, nil
	}
	var found []paging.Paginated
	if h.view != nil {
		for _, v := range h.view.vars {
			if p, ok := v.(paging.Paginated); ok {
				found = append(found, p)
			}
		}
	}
	if len(found) != 1 {
		return nil, ErrNoPaginated
	}
	h.paginated = found[0]
	return h.paginated, nil
}

// Params returns the paging parameters.
func (h *PaginatorHelper) Params() (paging.Params, error) {
	if h.paramsOverride != nil {
		return *h.paramsOverride, nil
	}
	p, err := h.result()
	if err != nil {
		return paging.Params{}, err
	}
	return p.PagingParams(), nil
}

// Current returns the current page number.
func (h *PaginatorHelper) Current() (int, error) {
	p, err := h.Params()
	return p.CurrentPage, err
}

// Total returns the number of pages.
func (h *PaginatorHelper) Total() (int, error) {
	p, err := h.Params()
	return p.PageCount, err
}

// HasPrev reports whether there is a page before the current one.
func (h *PaginatorHelper) HasPrev() (bool, error) {
	p, err := h.Params()
	return p.HasPrevPage, err
}

// HasNext reports whether there is a page after the current one.
func (h *PaginatorHelper) HasNext() (bool, error) {
	p, err := h.Params()
	return p.HasNextPage, err
}

// HasPage reports whether page exists.
func (h *PaginatorHelper) HasPage(page int) (bool, error) {
	p, err := h.Params()
	return page <= p.PageCount, err
}

// Prev writes the link to the previous page, or the disabled item on the
// first page. Options: "disabledTitle" (the text when disabled, false for
// no output at all; template.HTML is written as is) and "escape" (a bool;
// false keeps the title as HTML). An option of the wrong type is an error.
func (h *PaginatorHelper) Prev(title string, opts ...any) (template.HTML, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	return h.toggledLink(p, title, p.HasPrevPage, -1, "prevActive", "prevDisabled", opts)
}

// Next writes the link to the next page, or the disabled item on the
// last page; options as Prev.
func (h *PaginatorHelper) Next(title string, opts ...any) (template.HTML, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	return h.toggledLink(p, title, p.HasNextPage, 1, "nextActive", "nextDisabled", opts)
}

// toggledLink is PaginatorHelper::_toggledLink.
func (h *PaginatorHelper) toggledLink(p paging.Params, title string, enabled bool, step int, active, disabled string, opts []any) (template.HTML, error) {
	o, err := anyOptions(opts, "disabledTitle", "escape", "url", "templates")
	if err != nil {
		return "", err
	}
	escape, err := o.boolOr("escape", true)
	if err != nil {
		return "", err
	}
	text := title
	if escape {
		text = html.EscapeString(title)
	}
	tpl := h.templater()
	if rawTpl, ok := o["templates"]; ok && rawTpl != nil {
		switch tv := rawTpl.(type) {
		case map[string]string:
			tpl = tpl.Clone().Add(tv)
		case string:
			if set, found := LookupTemplateSet(tv); found {
				tpl = tpl.Clone().Add(set.Paginator)
			}
		}
	}
	name := active
	if !enabled {
		name = disabled
		if b, ok := o["disabledTitle"].(bool); ok {
			if !b {
				return "", nil
			}
		} else if t, set, err := o.textOr("disabledTitle", escape); err != nil {
			return "", err
		} else if set {
			text = t
		}
	}
	if !enabled {
		return formatHTML(tpl, name, map[string]string{"text": text})
	}
	urlMap, _ := o["url"].(map[string]any)
	u, err := h.GenerateURL(map[string]any{"page": p.CurrentPage + step}, urlMap)
	if err != nil {
		return "", err
	}
	return formatHTML(tpl, name, map[string]string{"url": u, "text": text})
}

// Sort writes a link that sorts by key, PaginatorHelper::sort. The link
// sorts ascending, or reverses the current direction when key is the
// sort in effect, and goes back to the first page. Options: "title" (the
// link text, a string or template.HTML written as is; default the
// humanized key without a trailing _id),
// "direction" (the first direction, default asc, or the default of the
// key's first sortable field), "lock" (true keeps the direction; default
// that field's lock) and "escape".
func (h *PaginatorHelper) Sort(key string, opts ...any) (template.HTML, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	o, err := anyOptions(opts, "title", "direction", "lock", "escape", "url")
	if err != nil {
		return "", err
	}
	escape, err := o.boolOr("escape", true)
	if err != nil {
		return "", err
	}
	var titleByDir map[string]string
	var text string
	var set bool
	if tm, ok := o["title"].(map[string]string); ok {
		titleByDir = tm
	} else {
		text, set, err = o.textOr("title", escape)
		if err != nil {
			return "", err
		}
	}
	if titleByDir == nil && (!set || text == "") {
		text = utility.Humanize(strings.TrimSuffix(strings.ReplaceAll(key, ".", " "), "_id"), "_")
		if escape {
			text = html.EscapeString(text)
		}
	}
	// A sortable key's first field gives the link its default direction
	// and lock, unless the options name them.
	dir, locked := "asc", false
	if p.SortableFields != nil {
		if fields, ok := p.SortableFields.Fields(key); ok && len(fields) > 0 {
			dir, locked = fields[0].Direction(paging.Asc, false), fields[0].IsLocked()
		}
	}
	switch d := o["direction"].(type) {
	case nil:
	case string:
		dir = strings.ToLower(d)
	default:
		return "", fmt.Errorf("paginator: option direction must be a string, not %T", d)
	}
	locked, err = o.boolOr("lock", locked)
	if err != nil {
		return "", err
	}

	sortKey, alias := p.Sort, p.Alias
	table, field, _ := strings.Cut(key, ".")
	if field == "" {
		field, table = table, alias
	} else if i := strings.IndexByte(field, '.'); i >= 0 {
		field = field[:i]
	}
	isSorted := sortKey == table+"."+field || sortKey == alias+"."+key || table+"."+field == alias+"."+sortKey
	name := "sort"
	switch {
	case isSorted && locked && dir == "asc":
		name = "sortAscLocked"
	case isSorted && locked:
		name = "sortDescLocked"
	case isSorted && strings.EqualFold(p.Direction, "desc"):
		// Sorted descending: the link sorts ascending and is marked desc.
		dir, name = "asc", "sortDesc"
	case isSorted:
		dir, name = "desc", "sortAsc"
	}
	if titleByDir != nil {
		rawTitle := titleByDir[dir]
		if escape {
			text = html.EscapeString(rawTitle)
		} else {
			text = rawTitle
		}
	}
	urlMap, _ := o["url"].(map[string]any)
	var pagingOpts map[string]any
	if sf, _ := h.config["sortFormat"].(string); sf == "combined" {
		pagingOpts = map[string]any{"sort": key + "-" + dir, "direction": nil, "page": 1}
	} else {
		pagingOpts = map[string]any{"sort": key, "direction": dir, "page": 1}
	}
	u, err := h.GenerateURL(pagingOpts, urlMap)
	if err != nil {
		return "", err
	}
	return formatHTML(h.templater(), name, map[string]string{"url": u, "text": text})
}

// queryPair is one query parameter, in the order it is written.
type queryPair struct{ name, value string }

// pagingKeys are the query parameters the paginator writes itself.
var pagingKeys = []string{"page", "limit", "sort", "direction"}

// url builds a link to the request's path with its query parameters,
// the paging ones replaced by options and the current paging state,
// PaginatorHelper::generateUrlParams: page 1 and the default sort are
// left out, as are empty values.
func (h *PaginatorHelper) url(p paging.Params, options []queryPair) string {
	get := func(name string) (string, bool) {
		for _, o := range options {
			if o.name == name {
				return o.value, true
			}
		}
		return "", false
	}
	optSort, _ := get("sort")
	sort, sortDefault := p.Sort, p.SortDefault
	if sort != "" && optSort != "" && !strings.Contains(optSort, ".") {
		sort = removeAlias(sort, p.Alias)
	}
	if sortDefault != "" && optSort != "" && !strings.Contains(optSort, ".") {
		sortDefault = removeAlias(sortDefault, p.Alias)
	}
	limit := ""
	if p.Limit != 0 {
		limit = strconv.Itoa(p.Limit)
	}
	for _, d := range []queryPair{{"page", strconv.Itoa(p.CurrentPage)}, {"limit", limit}, {"sort", sort}, {"direction", p.Direction}} {
		if _, ok := get(d.name); !ok {
			options = append(options, d)
		}
	}
	for i := range options {
		if options[i].name == "page" && options[i].value == "1" {
			options[i].value = ""
		}
	}
	if s, ok := get("sort"); ok && sortDefault != "" && p.DirectionDefault != "" {
		if d, ok := get("direction"); ok && s != "" && d != "" && s == sortDefault && strings.EqualFold(d, p.DirectionDefault) {
			for i := range options {
				if options[i].name == "sort" || options[i].name == "direction" {
					options[i].value = ""
				}
			}
		}
	}
	var query []string
	add := func(name, value string) {
		if value != "" {
			query = append(query, utility.URLEncode(name)+"="+utility.URLEncode(value))
		}
	}
	// With a scope the paging parameters are written under it
	// ("article[page]=3"), and the request's other parameters under the
	// scope follow them, as generateUrlParams merges them.
	scoped := func(name string) string { return name }
	if p.Scope != "" {
		scoped = func(name string) string { return p.Scope + "[" + name + "]" }
	}
	var scopeExtras []queryPair
	path := "/"
	if req := h.request(); req != nil {
		path = "/" + strings.TrimLeft(req.Path(), `/\`)
		for _, pair := range orderedQuery(req) {
			inner, prefixed := strings.CutPrefix(pair.name, p.Scope+"[")
			inner, closed := strings.CutSuffix(inner, "]")
			inScope := prefixed && closed
			switch {
			case p.Scope != "" && inScope:
				if !slices.Contains(pagingKeys, inner) {
					scopeExtras = append(scopeExtras, pair)
				}
			case p.Scope != "" || !slices.Contains(pagingKeys, pair.name):
				add(pair.name, pair.value)
			}
		}
	}
	for _, o := range options {
		add(scoped(o.name), o.value)
	}
	for _, o := range scopeExtras {
		add(o.name, o.value)
	}
	if len(query) == 0 {
		return path
	}
	return path + "?" + strings.Join(query, "&")
}

// request returns the view's request, or nil.
func (h *PaginatorHelper) request() *cakehttp.ServerRequest {
	if h.view == nil {
		return nil
	}
	return h.view.Request()
}

// removeAlias drops alias from "alias.field", PaginatorHelper::_removeAlias.
func removeAlias(field, alias string) string {
	a, f, ok := strings.Cut(field, ".")
	if !ok {
		return field
	}
	if i := strings.IndexByte(f, '.'); i >= 0 {
		f = f[:i]
	}
	if a == alias {
		return f
	}
	return field
}

// orderedQuery returns the request's query parameters (its Query, read
// within the server's input limits) in the order their names first
// appear in the raw query string.
func orderedQuery(req *cakehttp.ServerRequest) []queryPair {
	query := req.Query()
	var out []queryPair
	seen := map[string]bool{}
	for part := range strings.SplitSeq(req.HTTPRequest().URL.RawQuery, "&") {
		if len(seen) == len(query) {
			break
		}
		k, _, _ := strings.Cut(part, "=")
		name, err := url.QueryUnescape(k)
		if err != nil || seen[name] {
			continue
		}
		values, ok := query[name]
		if !ok {
			continue
		}
		seen[name] = true
		for _, v := range values {
			out = append(out, queryPair{name, v})
		}
	}
	return out
}

// anyOptionMap holds the name, value options of a paginator method.
type anyOptionMap map[string]any

// boolOr returns the bool option name, or def when it is not set (or
// nil). A value of another type, such as the string "false", is an error
// naming the option rather than silently the default.
func (o anyOptionMap) boolOr(name string, def bool) (bool, error) {
	switch v := o[name].(type) {
	case nil:
		return def, nil
	case bool:
		return v, nil
	default:
		return def, fmt.Errorf("paginator: option %s must be a bool, not %T", name, v)
	}
}

// textOr returns the text option name, already escaped unless escape is
// false or the value is template.HTML (trusted markup), and whether it
// was set. A value of another type is an error naming the option.
func (o anyOptionMap) textOr(name string, escape bool) (string, bool, error) {
	switch v := o[name].(type) {
	case nil:
		return "", false, nil
	case string:
		if escape {
			v = html.EscapeString(v)
		}
		return v, true, nil
	case template.HTML:
		return string(v), true, nil
	default:
		return "", false, fmt.Errorf("paginator: option %s must be a string or template.HTML, not %T", name, v)
	}
}

// anyOptions reads name, value pairs whose names are among known.
func anyOptions(pairs []any, known ...string) (anyOptionMap, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("%w: %v", ErrOddOptions, pairs)
	}
	out := anyOptionMap{}
	for i := 0; i < len(pairs); i += 2 {
		name, ok := pairs[i].(string)
		if !ok || !slices.Contains(known, name) {
			return nil, fmt.Errorf("paginator: unknown option %v", pairs[i])
		}
		out[name] = pairs[i+1]
	}
	return out, nil
}
