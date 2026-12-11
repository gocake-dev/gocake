package view

import (
	"errors"
	"fmt"
	"html"
	"html/template"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

// Options configures default pagination options (such as "url",
// "sortFormat": "separate"|"combined", "routePlaceholders": []string,
// "paging": paging.Params), CakePHP's PaginatorHelper::options.
func (h *PaginatorHelper) Options(opts map[string]any) *PaginatorHelper {
	if h.config == nil {
		h.config = map[string]any{"sortFormat": "separate"}
	}
	for k, v := range opts {
		if k == "paging" {
			if p, ok := v.(paging.Params); ok {
				h.paramsOverride = &p
			}
			continue
		}
		if v == nil || v == false || v == "" {
			delete(h.config, k)
			continue
		}
		h.config[k] = v
	}
	return h
}

// Param returns a single pagination parameter by CakePHP's key name
// ("currentPage", "pageCount", "perPage", "count", "totalCount", "start",
// "end", "sort", "direction", "sortDefault", "directionDefault", "limit",
// "maxLimit", "scope", "alias", "hasPrevPage", "hasNextPage",
// "sortableFields"), PaginatorHelper::param.
func (h *PaginatorHelper) Param(key string) (any, error) {
	p, err := h.Params()
	if err != nil {
		return nil, err
	}
	switch key {
	case "currentPage", "page":
		return p.CurrentPage, nil
	case "requestedPage":
		return p.RequestedPage, nil
	case "pageCount":
		return p.PageCount, nil
	case "perPage":
		return p.PerPage, nil
	case "count":
		return p.Count, nil
	case "totalCount":
		return p.TotalCount, nil
	case "start":
		return p.Start, nil
	case "end":
		return p.End, nil
	case "hasPrevPage":
		return p.HasPrevPage, nil
	case "hasNextPage":
		return p.HasNextPage, nil
	case "sort":
		return p.Sort, nil
	case "direction":
		return p.Direction, nil
	case "sortDefault":
		return p.SortDefault, nil
	case "directionDefault":
		return p.DirectionDefault, nil
	case "limit":
		if p.Limit == 0 {
			return nil, nil
		}
		return p.Limit, nil
	case "maxLimit":
		if p.MaxLimit == 0 {
			return nil, nil
		}
		return p.MaxLimit, nil
	case "alias":
		return p.Alias, nil
	case "scope":
		return p.Scope, nil
	case "sortableFields":
		return p.SortableFields, nil
	}
	return nil, nil
}

// Counter returns a formatted counter string for the paginated result set,
// PaginatorHelper::counter. Format may be "pages" (default), "range", or a
// custom template string containing {{page}}, {{pages}}, {{current}},
// {{count}}, {{model}}, {{start}}, {{end}}.
func (h *PaginatorHelper) Counter(format ...string) (string, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	fmtName := "pages"
	if len(format) > 0 && format[0] != "" {
		fmtName = format[0]
	}
	pageCount := p.PageCount
	if pageCount == 0 {
		pageCount = 1
	}

	t := h.templater()
	var tmplName string
	switch fmtName {
	case "pages":
		tmplName = "counterPages"
	case "range":
		tmplName = "counterRange"
	default:
		tmplName = "counterCustom"
		t = t.Clone().Add(map[string]string{tmplName: fmtName})
	}

	data := map[string]any{
		"page":    i18n.FormatNumber(p.CurrentPage),
		"pages":   i18n.FormatNumber(pageCount),
		"current": i18n.FormatNumber(p.Count),
		"count":   i18n.FormatNumber(p.TotalCount),
		"start":   i18n.FormatNumber(p.Start),
		"end":     i18n.FormatNumber(p.End),
	}
	if p.Alias != "" {
		data["model"] = strings.ToLower(utility.Humanize(utility.Tableize(p.Alias), "_"))
	}
	return t.Format(tmplName, data)
}

// Meta generates rel="prev"/"next"/"first"/"last" <link> tags for pagination,
// optionally appending to a view block ("block": true -> "meta", or string),
// PaginatorHelper::meta.
func (h *PaginatorHelper) Meta(opts ...map[string]any) (template.HTML, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	cfg := map[string]any{
		"block": false,
		"prev":  true,
		"next":  true,
		"first": false,
		"last":  false,
	}
	if len(opts) > 0 && opts[0] != nil {
		maps.Copy(cfg, opts[0])
	}
	htmlH := NewHtmlHelper(h.view)
	if h.view != nil {
		htmlH = h.view.Html()
	}

	buildOpts := map[string]any{"escape": false, "fullBase": true}
	var links []string
	if b, _ := cfg["prev"].(bool); b && p.HasPrevPage {
		u, err := h.GenerateURL(map[string]any{"page": p.CurrentPage - 1}, nil, buildOpts)
		if err != nil {
			return "", err
		}
		tag, err := htmlH.Meta("prev", u)
		if err != nil {
			return "", err
		}
		links = append(links, string(tag))
	}
	if b, _ := cfg["next"].(bool); b && p.HasNextPage {
		u, err := h.GenerateURL(map[string]any{"page": p.CurrentPage + 1}, nil, buildOpts)
		if err != nil {
			return "", err
		}
		tag, err := htmlH.Meta("next", u)
		if err != nil {
			return "", err
		}
		links = append(links, string(tag))
	}
	if b, _ := cfg["first"].(bool); b {
		u, err := h.GenerateURL(map[string]any{"page": 1}, nil, buildOpts)
		if err != nil {
			return "", err
		}
		tag, err := htmlH.Meta("first", u)
		if err != nil {
			return "", err
		}
		links = append(links, string(tag))
	}
	if b, _ := cfg["last"].(bool); b && p.PageCount > 0 {
		u, err := h.GenerateURL(map[string]any{"page": p.PageCount}, nil, buildOpts)
		if err != nil {
			return "", err
		}
		tag, err := htmlH.Meta("last", u)
		if err != nil {
			return "", err
		}
		links = append(links, string(tag))
	}

	out := strings.Join(links, "")
	if blk := cfg["block"]; blk != nil && blk != false && blk != "" {
		name := "meta"
		if s, ok := blk.(string); ok {
			name = s
		}
		if h.view != nil {
			_ = h.view.Append(name, out)
		}
		return "", nil
	}
	return template.HTML(out), nil //nolint:gosec // built from escaped HtmlHelper.Meta
}

// GenerateURLParams merges pagingOpts with current pagination state and
// urlOpts to produce a route/query parameter map,
// PaginatorHelper::generateUrlParams.
func (h *PaginatorHelper) GenerateURLParams(pagingOpts map[string]any, urlOpts map[string]any) (map[string]any, error) {
	p, err := h.Params()
	if err != nil {
		return nil, err
	}
	opts := maps.Clone(pagingOpts)
	if opts == nil {
		opts = map[string]any{}
	}

	optSort, _ := opts["sort"].(string)
	sortVal, sortDef := p.Sort, p.SortDefault
	if sortVal != "" && optSort != "" && !strings.Contains(optSort, ".") {
		sortVal = removeAlias(sortVal, p.Alias)
	}
	if sortDef != "" && optSort != "" && !strings.Contains(optSort, ".") {
		sortDef = removeAlias(sortDef, p.Alias)
	}

	if _, ok := opts["page"]; !ok && p.CurrentPage > 0 {
		opts["page"] = p.CurrentPage
	}
	if _, ok := opts["limit"]; !ok && p.Limit > 0 {
		opts["limit"] = p.Limit
	}
	if _, ok := opts["sort"]; !ok && sortVal != "" {
		opts["sort"] = sortVal
	}
	if _, ok := opts["direction"]; !ok && p.Direction != "" {
		opts["direction"] = p.Direction
	}

	// Page 1 is omitted.
	if pageVal, ok := opts["page"]; ok {
		if fmt.Sprint(pageVal) == "1" {
			delete(opts, "page")
		}
	}

	// Default sort + direction are omitted.
	if s, ok := opts["sort"].(string); ok && s != "" && sortDef != "" && p.DirectionDefault != "" {
		if d, ok := opts["direction"].(string); ok && d != "" && s == sortDef && strings.EqualFold(d, p.DirectionDefault) {
			delete(opts, "sort")
			delete(opts, "direction")
		}
	}

	// Filter nil/empty paging opts.
	cleanPaging := map[string]any{}
	for k, v := range opts {
		if v != nil && v != "" {
			cleanPaging[k] = v
		}
	}

	out := map[string]any{}
	if req := h.request(); req != nil {
		if raw, ok := req.Attribute("params"); ok {
			if pm, ok := raw.(map[string]any); ok {
				for _, rk := range []string{"controller", "action", "plugin", "prefix"} {
					if rv, ok := pm[rk]; ok && rv != nil && rv != "" {
						out[rk] = rv
					}
				}
				if pass, ok := pm["pass"]; ok {
					out["pass"] = pass
				}
			}
		}
	}
	// Start from baseUrl configured via Options({"url": ...}).
	if baseURL, ok := h.config["url"].(map[string]any); ok {
		for k, v := range baseURL {
			if k == "?" || k == "fullBase" {
				continue
			}
			if k == "pass" {
				out["pass"] = mergePassArgs(out["pass"], v)
				continue
			}
			out[k] = v
		}
	}
	for k, v := range urlOpts {
		if k == "?" || k == "fullBase" {
			continue
		}
		if k == "pass" {
			out["pass"] = mergePassArgs(out["pass"], v)
			continue
		}
		out[k] = v
	}

	query := map[string]any{}
	// Preserve request query params (excluding paging keys or scoped paging keys).
	if req := h.request(); req != nil {
		for _, pair := range orderedQuery(req) {
			if p.Scope == "" && slices.Contains(pagingKeys, pair.name) {
				continue
			}
			query[pair.name] = pair.value
		}
	}
	if baseURL, ok := h.config["url"].(map[string]any); ok {
		if bq, ok := baseURL["?"].(map[string]any); ok {
			maps.Copy(query, bq)
		}
	}
	if uq, ok := urlOpts["?"].(map[string]any); ok {
		maps.Copy(query, uq)
	}

	var placeholders []string
	if rp, ok := h.config["routePlaceholders"].([]string); ok {
		placeholders = rp
	}

	if p.Scope != "" {
		// Scope nests paging keys under scope[key].
		for _, k := range pagingKeys {
			delete(query, p.Scope+"["+k+"]")
		}
		for k, v := range cleanPaging {
			query[p.Scope+"["+k+"]"] = v
		}
	} else {
		for k, v := range cleanPaging {
			if slices.Contains(placeholders, k) {
				out[k] = v
			} else {
				query[k] = v
			}
		}
	}

	if len(query) > 0 {
		out["?"] = query
	}
	return out, nil
}

// GenerateURL generates a pagination URL string from pagingOpts, urlOpts, and
// optional UrlHelper.Build options ("escape", "fullBase"),
// PaginatorHelper::generateUrl.
func (h *PaginatorHelper) GenerateURL(pagingOpts map[string]any, urlOpts map[string]any, buildOpts ...map[string]any) (string, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	var bOpts map[string]any
	if len(buildOpts) > 0 {
		bOpts = buildOpts[0]
	}
	fullBase, escape := parseBuildOptions(bOpts)
	if !fullBase {
		if fb, ok := urlOpts["fullBase"].(bool); ok && fb {
			fullBase = true
		} else if cfgURL, ok := h.config["url"].(map[string]any); ok {
			if fb, ok := cfgURL["fullBase"].(bool); ok && fb {
				fullBase = true
			}
		}
	}

	// Use router when urlOpts or configured url/routePlaceholders/routes are present.
	hasCustomURL := len(urlOpts) > 0
	if _, ok := h.config["url"]; ok {
		hasCustomURL = true
	}
	if _, ok := h.config["routePlaceholders"]; ok {
		hasCustomURL = true
	}

	var urlH *UrlHelper
	if h.view != nil {
		urlH = h.view.Url()
	}
	if hasCustomURL && urlH != nil && urlH.routeCollection() != nil {
		params, err := h.GenerateURLParams(pagingOpts, urlOpts)
		if err != nil {
			return "", err
		}
		return urlH.Build(params, map[string]any{"fullBase": fullBase, "escape": escape})
	}

	// Build path+query directly preserving CakePHP's query ordering.
	var pairs []queryPair
	for _, k := range []string{"sort", "direction", "page", "limit"} {
		if v, ok := pagingOpts[k]; ok {
			if v == nil {
				pairs = append(pairs, queryPair{k, ""})
			} else {
				pairs = append(pairs, queryPair{k, fmt.Sprint(v)})
			}
		}
	}
	raw := h.urlWithExtras(p, pairs, urlOpts)
	if fullBase {
		if req := h.request(); req != nil {
			raw = routing.RequestContext(req).StringURL(raw, true)
		} else {
			raw = routing.URL(raw, true)
		}
	}
	if escape {
		return html.EscapeString(raw), nil
	}
	return raw, nil
}

func (h *PaginatorHelper) urlWithExtras(p paging.Params, options []queryPair, urlOpts map[string]any) string {
	base := h.url(p, options)
	// Merge any extra query params from urlOpts["?"] or h.config["url"]["?"].
	extraQ := map[string]string{}
	if cfgURL, ok := h.config["url"].(map[string]any); ok {
		if q, ok := cfgURL["?"].(map[string]any); ok {
			for k, v := range q {
				if v != nil && fmt.Sprint(v) != "" {
					extraQ[k] = fmt.Sprint(v)
				}
			}
		}
	}
	if q, ok := urlOpts["?"].(map[string]any); ok {
		for k, v := range q {
			if v != nil && fmt.Sprint(v) != "" {
				extraQ[k] = fmt.Sprint(v)
			}
		}
	}
	if len(extraQ) == 0 {
		return base
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(extraQ)) {
		parts = append(parts, utility.URLEncode(k)+"="+utility.URLEncode(extraQ[k]))
	}
	return base + sep + strings.Join(parts, "&")
}

// LimitControl renders a GET form with a per-page limit select dropdown,
// preserving existing non-pagination query parameters as hidden fields,
// PaginatorHelper::limitControl.
func (h *PaginatorHelper) LimitControl(limits []Option, defaultLimit *int, opts ...map[string]any) (template.HTML, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	optMap := map[string]any{}
	if len(opts) > 0 && opts[0] != nil {
		maps.Copy(optMap, opts[0])
	}

	var steps *int
	if s, ok := optMap["steps"].(int); ok {
		steps = &s
		delete(optMap, "steps")
	}
	prepared, err := h.prepareLimitOptions(p, limits, steps)
	if err != nil {
		return "", err
	}

	def := p.PerPage
	if defaultLimit != nil {
		def = *defaultLimit
	}

	req := h.request()
	action := "/"
	if req != nil {
		action = req.Path()
	}
	var extraURLQuery [][2]string
	if rawURL, hasURL := optMap["url"]; hasURL {
		delete(optMap, "url")
		var urlH *UrlHelper
		if h.view != nil {
			urlH = h.view.Url()
		} else {
			urlH = NewUrlHelper(nil)
		}
		if built, berr := urlH.Build(rawURL, map[string]any{"escape": false}); berr == nil && built != "" {
			if pathPart, qPart, hasQ := strings.Cut(built, "?"); hasQ {
				action = pathPart
				if vals, perr := url.ParseQuery(qPart); perr == nil {
					for _, k := range slices.Sorted(maps.Keys(vals)) {
						for _, v := range vals[k] {
							extraURLQuery = append(extraURLQuery, [2]string{bracketToDot(k), v})
						}
					}
				}
			} else {
				action = built
			}
		}
	}

	var formH *FormHelper
	if h.view != nil {
		formH = h.view.Form()
	} else {
		formH = newFormHelper(req, nil, defaultSet().form)
	}

	var out strings.Builder
	start, err := formH.Create(nil, "type", "get", "url", action)
	if err != nil {
		return "", err
	}
	out.WriteString(string(start))

	// Build hidden fields preserving non-pagination query params (including deeply nested params).
	if len(extraURLQuery) > 0 {
		for _, pair := range extraURLQuery {
			if slices.Contains(pagingKeys, pair[0]) {
				continue
			}
			out.WriteString(formH.hiddenInput(fieldName(pair[0]), pair[1]))
		}
	} else if req != nil {
		hidden := buildLimitHiddenFields(req, p.Scope, p.CurrentPage)
		for _, pair := range hidden {
			out.WriteString(formH.hiddenInput(fieldName(pair[0]), pair[1]))
		}
	} else if p.CurrentPage > 1 {
		pageField := "page"
		if p.Scope != "" {
			pageField = p.Scope + ".page"
		}
		out.WriteString(formH.hiddenInput(fieldName(pageField), "1"))
	}

	field := "limit"
	if p.Scope != "" {
		field = p.Scope + ".limit"
	}

	selectedVal := ""
	if req != nil {
		if lv := req.Query().Get("limit"); lv != "" {
			selectedVal = lv
		} else if p.Scope != "" {
			if lv := req.Query().Get(p.Scope + "[limit]"); lv != "" {
				selectedVal = lv
			}
		}
	}
	if selectedVal == "" && def > 0 {
		selectedVal = strconv.Itoa(def)
	}

	ctrlOpts := []any{
		"type", "select",
		"label", "View",
		"options", prepared,
		"onChange", "this.form.requestSubmit()",
	}
	if selectedVal != "" {
		ctrlOpts = append(ctrlOpts, "value", selectedVal)
	}
	for _, k := range slices.Sorted(maps.Keys(optMap)) {
		ctrlOpts = append(ctrlOpts, k, optMap[k])
	}
	ctrl, err := formH.Control(field, ctrlOpts...)
	if err != nil {
		return "", err
	}
	out.WriteString(string(ctrl))
	out.WriteString(string(formH.End()))
	return template.HTML(out.String()), nil //nolint:gosec // composed from FormHelper escaped output
}

func (h *PaginatorHelper) prepareLimitOptions(p paging.Params, limits []Option, steps *int) ([]Option, error) {
	if steps != nil {
		if len(limits) > 0 {
			return nil, errors.New("cannot use both `steps` option and explicit `limits` slice; use one or the other")
		}
		if *steps <= 0 {
			return nil, fmt.Errorf("paginator: steps must be positive, got %d", *steps)
		}
		upper := 100
		if p.MaxLimit > 0 {
			upper = p.MaxLimit
		}
		var out []Option
		for i := *steps; i <= upper; i += *steps {
			s := strconv.Itoa(i)
			out = append(out, Option{Value: s, Text: s})
		}
		return out, nil
	}

	if len(limits) == 0 {
		limits = []Option{
			{Value: "20", Text: "20"},
			{Value: "50", Text: "50"},
			{Value: "100", Text: "100"},
		}
	}
	if p.MaxLimit > 0 {
		var filtered []Option
		for _, o := range limits {
			n, err := strconv.Atoi(o.Value)
			if err == nil && n <= p.MaxLimit {
				filtered = append(filtered, o)
			}
		}
		if len(filtered) == 0 {
			s := strconv.Itoa(p.MaxLimit)
			filtered = []Option{{Value: s, Text: s}}
		}
		limits = filtered
	}
	return limits, nil
}

// buildLimitHiddenFields extracts query parameters to preserve as hidden
// inputs in LimitControl, converting bracket notation ("filter[date][start]")
// to dot notation ("filter.date.start"), stripping pagination params, and
// adding page=1 when currentPage > 1.
func buildLimitHiddenFields(req *cakehttp.ServerRequest, scope string, currentPage int) [][2]string {
	var out [][2]string
	for _, pair := range orderedQuery(req) {
		dot := bracketToDot(pair.name)
		if scope != "" {
			if dot == scope+".limit" || dot == scope+".page" {
				continue
			}
		} else {
			if slices.Contains(pagingKeys, dot) {
				continue
			}
		}
		out = append(out, [2]string{dot, pair.value})
	}
	if currentPage > 1 {
		pageField := "page"
		if scope != "" {
			pageField = scope + ".page"
		}
		out = append(out, [2]string{pageField, "1"})
	}
	return out
}

func mergePassArgs(existing, incoming any) []string {
	toSlice := func(v any) []string {
		switch x := v.(type) {
		case []string:
			return slices.Clone(x)
		case []any:
			out := make([]string, 0, len(x))
			for _, item := range x {
				out = append(out, fmt.Sprint(item))
			}
			return out
		}
		return nil
	}
	base := toSlice(existing)
	extra := toSlice(incoming)
	for _, item := range extra {
		if !slices.Contains(base, item) {
			base = append(base, item)
		}
	}
	return base
}

func bracketToDot(name string) string {
	if !strings.Contains(name, "[") {
		return name
	}
	s := strings.ReplaceAll(name, "][", ".")
	s = strings.ReplaceAll(s, "[", ".")
	s = strings.TrimSuffix(s, "]")
	return s
}
