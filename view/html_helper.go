package view

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"maps"
	"mime"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

// DefaultHtmlTemplates returns CakePHP's HtmlHelper default string templates.
func DefaultHtmlTemplates() map[string]string {
	return map[string]string{
		"meta":            `<meta{{attrs}}>`,
		"metalink":        `<link href="{{url}}"{{attrs}}>`,
		"link":            `<a href="{{url}}"{{attrs}}>{{content}}</a>`,
		"mailto":          `<a href="mailto:{{url}}"{{attrs}}>{{content}}</a>`,
		"image":           `<img src="{{url}}"{{attrs}}>`,
		"tableheader":     `<th{{attrs}}>{{content}}</th>`,
		"tableheaderrow":  `<tr{{attrs}}>{{content}}</tr>`,
		"tablecell":       `<td{{attrs}}>{{content}}</td>`,
		"tablerow":        `<tr{{attrs}}>{{content}}</tr>`,
		"block":           `<div{{attrs}}>{{content}}</div>`,
		"blockstart":      `<div{{attrs}}>`,
		"blockend":        `</div>`,
		"tag":             `<{{tag}}{{attrs}}>{{content}}</{{tag}}>`,
		"tagstart":        `<{{tag}}{{attrs}}>`,
		"tagend":          `</{{tag}}>`,
		"tagselfclosing":  `<{{tag}}{{attrs}}/>`,
		"para":            `<p{{attrs}}>{{content}}</p>`,
		"parastart":       `<p{{attrs}}>`,
		"css":             `<link rel="{{rel}}" href="{{url}}"{{attrs}}>`,
		"style":           `<style{{attrs}}>{{content}}</style>`,
		"charset":         `<meta charset="{{charset}}">`,
		"ul":              `<ul{{attrs}}>{{content}}</ul>`,
		"ol":              `<ol{{attrs}}>{{content}}</ol>`,
		"li":              `<li{{attrs}}>{{content}}</li>`,
		"javascriptblock": `<script{{attrs}}>{{content}}</script>`,
		"javascriptlink":  `<script src="{{url}}"{{attrs}}></script>`,
		"confirmJs":       `{{confirm}}`,
	}
}

// HtmlHelper builds HTML elements (links, meta tags, css, scripts, images,
// tables, lists, media, importmap), CakePHP's HtmlHelper.
type HtmlHelper struct {
	*BaseHelper
	templater          *StringTemplate
	includedCSS        map[string]bool
	includedScripts    map[string]bool
	scriptBlockOptions map[string]any
	scriptBlockBuf     *bytes.Buffer
	tableRowCount      int
}

// NewHtmlHelper constructs an HtmlHelper bound to v with optional config.
func NewHtmlHelper(v *View, config ...map[string]any) *HtmlHelper {
	var cfg map[string]any
	if len(config) > 0 {
		cfg = config[0]
	}
	var baseTpl *StringTemplate
	if v != nil && v.templates != nil {
		baseTpl = v.templates.templateSet().html
	} else {
		baseTpl = defaultSet().html
	}
	defaults := map[string]any{
		"defaultScriptBlock": nil,
		"defaultCssBlock":    nil,
		"defaultMetaBlock":   nil,
		"templates":          DefaultHtmlTemplates(),
	}
	h := &HtmlHelper{
		BaseHelper:      NewBaseHelper(v, defaults, cfg),
		templater:       baseTpl.Clone(),
		includedCSS:     map[string]bool{},
		includedScripts: map[string]bool{},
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
func (h *HtmlHelper) Templater() *StringTemplate { return h.templater }

// SetTemplates updates templates on this helper instance.
func (h *HtmlHelper) SetTemplates(templates map[string]string) *HtmlHelper {
	h.templater.Add(templates)
	return h
}

// Template returns a single template by name.
func (h *HtmlHelper) Template(name string) string {
	s, _ := h.templater.Get(name)
	return s
}

// Templates returns a copy of all templates.
func (h *HtmlHelper) Templates() map[string]string { return h.templater.Templates() }

func (h *HtmlHelper) urlHelper() *UrlHelper {
	if h.view != nil {
		return h.view.Url()
	}
	return NewUrlHelper(nil)
}

func (h *HtmlHelper) reqAttr(name string) any {
	if h.view == nil || h.view.request == nil {
		return nil
	}
	v, _ := h.view.request.Attribute(name)
	return v
}

// Meta creates a <meta> or <link> tag, optionally appending to a view block,
// HtmlHelper::meta. typeArg may be a string ("icon", "rss", "atom",
// "keywords", "description", "robots", "viewport", "canonical", "next",
// "prev", "first", "last", "csrf-token", or custom name) or map[string]any
// of attributes.
func (h *HtmlHelper) Meta(typeArg any, content any, options ...map[string]any) (template.HTML, error) {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	var typeAttrs map[string]any
	switch t := typeArg.(type) {
	case map[string]any:
		typeAttrs = maps.Clone(t)
	case string:
		types := map[string]map[string]any{
			"csrf-token":  {"name": "csrf-token"},
			"rss":         {"type": "application/rss+xml", "rel": "alternate", "title": t, "link": content},
			"atom":        {"type": "application/atom+xml", "title": t, "link": content},
			"icon":        {"type": "image/x-icon", "rel": "icon", "link": content},
			"keywords":    {"name": "keywords", "content": content},
			"description": {"name": "description", "content": content},
			"robots":      {"name": "robots", "content": content},
			"viewport":    {"name": "viewport", "content": content},
			"canonical":   {"rel": "canonical", "link": content},
			"next":        {"rel": "next", "link": content},
			"prev":        {"rel": "prev", "link": content},
			"first":       {"rel": "first", "link": content},
			"last":        {"rel": "last", "link": content},
		}
		if t == "icon" && (content == nil || content == "") {
			types["icon"]["link"] = "favicon.ico"
		}
		if t == "csrf-token" {
			types["csrf-token"]["content"] = h.reqAttr(cakehttp.CsrfAttribute)
		}
		if preset, ok := types[t]; ok {
			typeAttrs = preset
		} else if _, hasTypeOpt := opts["type"]; !hasTypeOpt && content != nil {
			if cm, ok := content.(map[string]any); ok {
				if ext, ok := cm["_ext"].(string); ok {
					if preset, ok := types[ext]; ok {
						typeAttrs = preset
					}
				}
			}
			if typeAttrs == nil {
				typeAttrs = map[string]any{"name": t, "content": content}
			}
		} else if to, ok := opts["type"].(string); ok {
			if preset, ok := types[to]; ok {
				typeAttrs = preset
				delete(opts, "type")
			}
		}
	}
	merged := map[string]any{"block": h.GetConfig("defaultMetaBlock")}
	maps.Copy(merged, typeAttrs)
	maps.Copy(merged, opts)

	var out string
	var err error
	if linkVal, ok := merged["link"]; ok && linkVal != nil {
		var u string
		if s, isStr := linkVal.(string); isStr {
			u = h.urlHelper().AssetURL(s)
		} else {
			u, err = h.urlHelper().Build(linkVal)
			if err != nil {
				return "", err
			}
		}
		out, err = h.templater.Format("metalink", map[string]any{
			"url":   u,
			"attrs": FormatAttributesMap(merged, "block", "link"),
		})
	} else {
		out, err = h.templater.Format("meta", map[string]any{
			"attrs": FormatAttributesMap(merged, "block", "type"),
		})
	}
	if err != nil {
		return "", err
	}
	if blk := merged["block"]; blk != nil && blk != false && blk != "" {
		blockName := "meta"
		if s, ok := blk.(string); ok {
			blockName = s
		}
		if h.view != nil {
			_ = h.view.Append(blockName, out)
		}
		return "", nil
	}
	return template.HTML(out), nil //nolint:gosec // escaped by FormatAttributesMap
}

// Charset returns a <meta charset="..."> tag, HtmlHelper::charset.
func (h *HtmlHelper) Charset(charset ...string) template.HTML {
	cs := ""
	if len(charset) > 0 {
		cs = charset[0]
	}
	if cs == "" {
		if enc, ok := core.AppConfig().Read("App.encoding").(string); ok && enc != "" {
			cs = strings.ToLower(enc)
		}
	}
	if cs == "" {
		cs = "utf-8"
	}
	out, _ := h.templater.Format("charset", map[string]any{"charset": html.EscapeString(cs)})
	return template.HTML(out) //nolint:gosec // escaped
}

// Link creates an <a> tag, HtmlHelper::link. When target is nil, title is used
// as both URL and decoded label.
func (h *HtmlHelper) Link(title any, target any, options ...map[string]any) (template.HTML, error) {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	escapeTitle := true
	var u string
	var label string
	var err error
	if target != nil {
		u, err = h.urlHelper().Build(target, opts)
		if err != nil {
			return "", err
		}
		delete(opts, "fullBase")
		label = fmt.Sprint(title)
	} else {
		u, err = h.urlHelper().Build(title)
		if err != nil {
			return "", err
		}
		decoded := html.UnescapeString(u)
		if unesc, uerr := url.QueryUnescape(decoded); uerr == nil {
			decoded = unesc
		}
		label = html.EscapeString(decoded)
		escapeTitle = false
	}
	if et, ok := opts["escapeTitle"]; ok {
		if b, isBool := et.(bool); isBool {
			escapeTitle = b
		}
		delete(opts, "escapeTitle")
	} else if esc, ok := opts["escape"].(bool); ok {
		escapeTitle = esc
	}
	if escapeTitle {
		label = html.EscapeString(label)
	}

	if confirmMsg, ok := opts["confirm"].(string); ok && confirmMsg != "" {
		delete(opts, "confirm")
		opts["data-confirm-message"] = confirmMsg
		code := h.Confirm("return true;", "return false;")
		onClick, _ := h.templater.Format("confirmJs", map[string]any{
			"confirmMessage": html.EscapeString(confirmMsg),
			"confirm":        code,
		})
		if onClick != "" {
			opts["onclick"] = onClick
		}
	} else {
		delete(opts, "confirm")
	}

	out, err := h.templater.Format("link", map[string]any{
		"url":     u,
		"attrs":   FormatAttributesMap(opts),
		"content": label,
	})
	return template.HTML(out), err //nolint:gosec // escaped
}

// LinkFromPath creates an <a> tag from a CakePHP route path string,
// HtmlHelper::linkFromPath.
func (h *HtmlHelper) LinkFromPath(title, routePath string, params map[string]any, options ...map[string]any) (template.HTML, error) {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	u, err := h.urlHelper().BuildFromPath(routePath, params, opts)
	if err != nil {
		return "", err
	}
	delete(opts, "fullBase")
	// URL is already built and escaped according to opts["escape"]; pass via
	// Link with escape disabled on URL by passing raw built string.
	buildOpts := maps.Clone(opts)
	buildOpts["escape"] = false
	rawU, err := h.urlHelper().BuildFromPath(routePath, params, buildOpts)
	if err != nil {
		return "", err
	}
	_ = u
	return h.Link(title, rawU, opts)
}

// CSS creates <link rel="stylesheet"> or <style>@import...</style> tags for
// one or many CSS paths, HtmlHelper::css.
func (h *HtmlHelper) CSS(paths any, options ...map[string]any) template.HTML {
	opts := map[string]any{
		"once":  true,
		"block": h.GetConfig("defaultCssBlock"),
		"rel":   "stylesheet",
		"nonce": h.reqAttr("cspStyleNonce"),
	}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}

	switch p := paths.(type) {
	case []string:
		var b strings.Builder
		for _, item := range p {
			b.WriteString("\n\t")
			b.WriteString(string(h.CSS(item, opts)))
		}
		if isEmptyBlock(opts["block"]) {
			return template.HTML(b.String() + "\n") //nolint:gosec // formatted HTML
		}
		return ""
	case string:
		u := h.urlHelper().CSS(p, opts)
		once, _ := opts["once"].(bool)
		if once && h.includedCSS[p] {
			return ""
		}
		h.includedCSS[p] = true
		cleanOpts := maps.Clone(opts)
		delete(cleanOpts, "fullBase")
		delete(cleanOpts, "pathPrefix")
		delete(cleanOpts, "once")
		delete(cleanOpts, "timestamp")
		delete(cleanOpts, "plugin")
		delete(cleanOpts, "ext")

		rel, _ := cleanOpts["rel"].(string)
		var out string
		if rel == "import" {
			out, _ = h.templater.Format("style", map[string]any{
				"attrs":   FormatAttributesMap(cleanOpts, "rel", "block"),
				"content": "@import url(" + u + ");",
			})
		} else {
			out, _ = h.templater.Format("css", map[string]any{
				"rel":   html.EscapeString(rel),
				"url":   u,
				"attrs": FormatAttributesMap(cleanOpts, "rel", "block"),
			})
		}
		if isEmptyBlock(cleanOpts["block"]) {
			return template.HTML(out) //nolint:gosec // escaped
		}
		blockName := "css"
		if s, ok := cleanOpts["block"].(string); ok {
			blockName = s
		}
		if h.view != nil {
			_ = h.view.Append(blockName, out)
		}
		return ""
	}
	return ""
}

// Script creates <script src="..."> tags for one or many script paths,
// HtmlHelper::script.
func (h *HtmlHelper) Script(paths any, options ...map[string]any) template.HTML {
	opts := map[string]any{
		"block": h.GetConfig("defaultScriptBlock"),
		"once":  true,
		"nonce": h.reqAttr("cspScriptNonce"),
	}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}

	switch p := paths.(type) {
	case []string:
		var b strings.Builder
		for _, item := range p {
			b.WriteString("\n\t")
			b.WriteString(string(h.Script(item, opts)))
		}
		if isEmptyBlock(opts["block"]) {
			return template.HTML(b.String() + "\n") //nolint:gosec // formatted HTML
		}
		return ""
	case string:
		u := h.urlHelper().Script(p, opts)
		once, _ := opts["once"].(bool)
		if once && h.includedScripts[u] {
			return ""
		}
		h.includedScripts[u] = true
		cleanOpts := maps.Clone(opts)
		delete(cleanOpts, "fullBase")
		delete(cleanOpts, "pathPrefix")
		delete(cleanOpts, "timestamp")
		delete(cleanOpts, "plugin")
		delete(cleanOpts, "ext")

		out, _ := h.templater.Format("javascriptlink", map[string]any{
			"url":   u,
			"attrs": FormatAttributesMap(cleanOpts, "block", "once"),
		})
		if isEmptyBlock(cleanOpts["block"]) {
			return template.HTML(out) //nolint:gosec // escaped
		}
		blockName := "script"
		if s, ok := cleanOpts["block"].(string); ok {
			blockName = s
		}
		if h.view != nil {
			_ = h.view.Append(blockName, out)
		}
		return ""
	}
	return ""
}

// Importmap generates a <script type="importmap"> block resolving asset paths,
// HtmlHelper::importmap.
func (h *HtmlHelper) Importmap(importMap map[string]any, options ...map[string]any) (template.HTML, error) {
	opts := map[string]any{"pathPrefix": "js/"}
	if jsBase, ok := core.AppConfig().Read("App.jsBaseUrl").(string); ok && jsBase != "" {
		opts["pathPrefix"] = jsBase
	}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}

	m := maps.Clone(importMap)
	if _, hasImports := m["imports"]; !hasImports {
		m = map[string]any{"imports": m}
	}
	if imp, ok := m["imports"].(map[string]string); ok {
		m["imports"] = h.resolveImportPaths(imp, opts)
	} else if impAny, ok := m["imports"].(map[string]any); ok {
		conv := make(map[string]string, len(impAny))
		for k, v := range impAny {
			conv[k] = fmt.Sprint(v)
		}
		m["imports"] = h.resolveImportPaths(conv, opts)
	}
	if scopes, ok := m["scopes"].(map[string]map[string]string); ok {
		resolved := make(map[string]map[string]string, len(scopes))
		for sk, sub := range scopes {
			resolved[sk] = h.resolveImportPaths(sub, opts)
		}
		m["scopes"] = resolved
	}
	if integrity, ok := m["integrity"].(map[string]string); ok {
		resolved := make(map[string]string, len(integrity))
		for p, hash := range integrity {
			resolved[h.urlHelper().Script(p, opts)] = hash
		}
		m["integrity"] = resolved
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if h.view != nil && h.view.templates != nil && h.view.templates.debug {
		enc.SetIndent("", "    ")
	}
	if err := enc.Encode(m); err != nil {
		return "", err
	}
	raw := strings.TrimSuffix(buf.String(), "\n")
	return h.ScriptBlock(raw, map[string]any{"type": "importmap"}), nil
}

func (h *HtmlHelper) resolveImportPaths(m map[string]string, opts map[string]any) map[string]string {
	out := make(map[string]string, len(m))
	for k, p := range m {
		if strings.HasSuffix(k, "/") {
			out[k] = h.urlHelper().AssetURL(p, opts)
		} else {
			out[k] = h.urlHelper().Script(p, opts)
		}
	}
	return out
}

// ScriptBlock wraps script in a <script> tag, optionally appending to a view
// block, HtmlHelper::scriptBlock.
func (h *HtmlHelper) ScriptBlock(script string, options ...map[string]any) template.HTML {
	opts := map[string]any{
		"block": h.GetConfig("defaultScriptBlock"),
		"nonce": h.reqAttr("cspScriptNonce"),
	}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	out, _ := h.templater.Format("javascriptblock", map[string]any{
		"attrs":   FormatAttributesMap(opts, "block"),
		"content": script,
	})
	if isEmptyBlock(opts["block"]) {
		return template.HTML(out) //nolint:gosec // caller-authored script block
	}
	blockName := "script"
	if s, ok := opts["block"].(string); ok {
		blockName = s
	}
	if h.view != nil {
		_ = h.view.Append(blockName, out)
	}
	return ""
}

var reScriptWrapper = regexp.MustCompile(`(?s)^\s*<script>(.*?)</script>\s*$`)

// ScriptStart begins capturing a script block, HtmlHelper::scriptStart.
func (h *HtmlHelper) ScriptStart(options ...map[string]any) {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	h.scriptBlockOptions = opts
	h.scriptBlockBuf = &bytes.Buffer{}
}

// WriteScript appends text to the currently open ScriptStart buffer.
func (h *HtmlHelper) WriteScript(s string) {
	if h.scriptBlockBuf != nil {
		h.scriptBlockBuf.WriteString(s)
	}
}

// ScriptEnd finishes capturing started by ScriptStart and emits/appends the
// script block, HtmlHelper::scriptEnd.
func (h *HtmlHelper) ScriptEnd() template.HTML {
	buf := ""
	if h.scriptBlockBuf != nil {
		buf = h.scriptBlockBuf.String()
		h.scriptBlockBuf = nil
	}
	if m := reScriptWrapper.FindStringSubmatch(buf); m != nil {
		buf = m[1]
	}
	opts := h.scriptBlockOptions
	h.scriptBlockOptions = nil
	return h.ScriptBlock(buf, opts)
}

// Style builds an inline CSS declaration string from data, HtmlHelper::style.
// Pass [][2]string for deterministic order or map[string]string (sorted by key).
func (h *HtmlHelper) Style(data any, oneLine ...bool) string {
	single := true
	if len(oneLine) > 0 {
		single = oneLine[0]
	}
	var pairs [][2]string
	switch d := data.(type) {
	case [][2]string:
		pairs = d
	case map[string]string:
		for _, k := range slices.Sorted(maps.Keys(d)) {
			pairs = append(pairs, [2]string{k, d[k]})
		}
	}
	out := make([]string, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, p[0]+":"+p[1]+";")
	}
	if single {
		return strings.Join(out, " ")
	}
	return strings.Join(out, "\n")
}

// Image creates an <img> tag (wrapped in <a> if options["url"] is set),
// HtmlHelper::image. Options may be passed as a single map[string]any (Go callers)
// or as alternating key-value pairs (template callers).
func (h *HtmlHelper) Image(path any, options ...any) (template.HTML, error) {
	opts := map[string]any{}
	if len(options) == 1 {
		if m, ok := options[0].(map[string]any); ok {
			maps.Copy(opts, m)
		} else if options[0] != nil {
			return "", fmt.Errorf("htmlHelper.Image: expected map[string]any or key-value pairs")
		}
	} else if len(options) > 1 {
		if len(options)%2 != 0 {
			return "", fmt.Errorf("htmlHelper.Image: odd number of option arguments")
		}
		for i := 0; i < len(options); i += 2 {
			k, ok := options[i].(string)
			if !ok {
				return "", fmt.Errorf("htmlHelper.Image: option key %d must be string", i)
			}
			opts[k] = options[i+1]
		}
	}
	var src string
	var err error
	if s, ok := path.(string); ok {
		src = h.urlHelper().Image(s, opts)
	} else {
		src, err = h.urlHelper().Build(path, opts)
		if err != nil {
			return "", err
		}
	}
	delete(opts, "fullBase")
	delete(opts, "pathPrefix")
	delete(opts, "timestamp")
	delete(opts, "plugin")
	delete(opts, "ext")
	if _, hasAlt := opts["alt"]; !hasAlt {
		opts["alt"] = ""
	}
	linkURL := opts["url"]
	delete(opts, "url")

	img, err := h.templater.Format("image", map[string]any{
		"url":   src,
		"attrs": FormatAttributesMap(opts),
	})
	if err != nil {
		return "", err
	}
	if linkURL != nil && linkURL != false && linkURL != "" {
		built, err := h.urlHelper().Build(linkURL)
		if err != nil {
			return "", err
		}
		wrapped, err := h.templater.Format("link", map[string]any{
			"url":     built,
			"attrs":   "",
			"content": img,
		})
		return template.HTML(wrapped), err //nolint:gosec // escaped
	}
	return template.HTML(img), nil //nolint:gosec // escaped
}

// TableCellDef represents a table header or body cell with optional attributes.
type TableCellDef struct {
	Content string
	Attrs   map[string]any
}

// TableHeaders renders a <tr> of <th> elements, HtmlHelper::tableHeaders.
// Each item in names may be a string or a TableCellDef.
func (h *HtmlHelper) TableHeaders(names []any, trOptions map[string]any, thOptions map[string]any) template.HTML {
	parts := make([]string, 0, len(names))
	for _, arg := range names {
		var content string
		var attrs map[string]any
		switch x := arg.(type) {
		case string:
			content = x
			attrs = thOptions
		case TableCellDef:
			content = x.Content
			attrs = x.Attrs
		case map[string]map[string]any:
			for k, v := range x {
				content = k
				attrs = v
				break
			}
		default:
			content = fmt.Sprint(arg)
			attrs = thOptions
		}
		th, _ := h.templater.Format("tableheader", map[string]any{
			"attrs":   FormatAttributesMap(attrs),
			"content": content,
		})
		parts = append(parts, th)
	}
	return h.TableRow(strings.Join(parts, " "), trOptions)
}

// TableRow renders a <tr> element, HtmlHelper::tableRow.
func (h *HtmlHelper) TableRow(content string, options ...map[string]any) template.HTML {
	var opts map[string]any
	if len(options) > 0 {
		opts = options[0]
	}
	out, _ := h.templater.Format("tablerow", map[string]any{
		"attrs":   FormatAttributesMap(opts),
		"content": content,
	})
	return template.HTML(out) //nolint:gosec // formatted HTML
}

// TableCell renders a <td> element, HtmlHelper::tableCell.
func (h *HtmlHelper) TableCell(content string, options ...map[string]any) template.HTML {
	var opts map[string]any
	if len(options) > 0 {
		opts = options[0]
	}
	out, _ := h.templater.Format("tablecell", map[string]any{
		"attrs":   FormatAttributesMap(opts),
		"content": content,
	})
	return template.HTML(out) //nolint:gosec // formatted HTML
}

// TableCells renders rows of <tr><td>...</td></tr>, HtmlHelper::tableCells.
func (h *HtmlHelper) TableCells(rows [][]any, oddTrOptions, evenTrOptions map[string]any, useCount, continueOddEven bool) template.HTML {
	count := 0
	if continueOddEven {
		count = h.tableRowCount
	}
	out := make([]string, 0, len(rows))
	for _, line := range rows {
		count++
		cells := make([]string, 0, len(line))
		for i, item := range line {
			var content string
			var cellOpts map[string]any
			switch x := item.(type) {
			case TableCellDef:
				content = x.Content
				cellOpts = maps.Clone(x.Attrs)
			default:
				content = fmt.Sprint(item)
				cellOpts = map[string]any{}
			}
			if useCount {
				colClass := fmt.Sprintf("column-%d", i+1)
				if existing, ok := cellOpts["class"].(string); ok && existing != "" {
					cellOpts["class"] = existing + " " + colClass
				} else {
					cellOpts["class"] = colClass
				}
			}
			cells = append(cells, string(h.TableCell(content, cellOpts)))
		}
		trOpts := evenTrOptions
		if count%2 == 1 {
			trOpts = oddTrOptions
		}
		out = append(out, string(h.TableRow(strings.Join(cells, " "), trOpts)))
	}
	if continueOddEven {
		h.tableRowCount = count
	}
	return template.HTML(strings.Join(out, "\n")) //nolint:gosec // formatted HTML
}

// Tag renders an HTML element (or start tag when text is nil), HtmlHelper::tag.
func (h *HtmlHelper) Tag(name string, text any, options ...map[string]any) template.HTML {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	tmpl := "tag"
	var content string
	if text == nil {
		tmpl = "tagstart"
	} else {
		content = fmt.Sprint(text)
		if esc, ok := opts["escape"].(bool); ok && esc {
			content = html.EscapeString(content)
			delete(opts, "escape")
		}
	}
	out, _ := h.templater.Format(tmpl, map[string]any{
		"attrs":   FormatAttributesMap(opts),
		"tag":     name,
		"content": content,
	})
	return template.HTML(out) //nolint:gosec // formatted HTML
}

// Div renders a <div> tag, HtmlHelper::div.
func (h *HtmlHelper) Div(class string, text any, options ...map[string]any) template.HTML {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	if class != "" {
		opts["class"] = class
	}
	return h.Tag("div", text, opts)
}

// Para renders a <p> tag (or start tag when text is nil), HtmlHelper::para.
func (h *HtmlHelper) Para(class string, text any, options ...map[string]any) template.HTML {
	opts := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	if class != "" {
		opts["class"] = class
	}
	tmpl := "para"
	var content string
	if text == nil {
		tmpl = "parastart"
	} else {
		content = fmt.Sprint(text)
		if esc, ok := opts["escape"].(bool); ok && esc {
			content = html.EscapeString(content)
		}
	}
	out, _ := h.templater.Format(tmpl, map[string]any{
		"attrs":   FormatAttributesMap(opts),
		"content": content,
	})
	return template.HTML(out) //nolint:gosec // formatted HTML
}

// MediaSource describes a source entry for HtmlHelper.Media.
type MediaSource struct {
	Src  string
	Type string
}

// Media renders an <audio> or <video> element with optional <source> children,
// HtmlHelper::media.
func (h *HtmlHelper) Media(path any, options ...map[string]any) template.HTML {
	opts := map[string]any{
		"pathPrefix": "files/",
		"text":       "",
	}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(opts, options[0])
	}
	tag, _ := opts["tag"].(string)
	text, _ := opts["text"].(string)

	var firstMime string
	switch p := path.(type) {
	case []any:
		var sources strings.Builder
		for _, item := range p {
			var srcMap map[string]any
			switch s := item.(type) {
			case string:
				srcMap = map[string]any{"src": s}
			case MediaSource:
				srcMap = map[string]any{"src": s.Src}
				if s.Type != "" {
					srcMap["type"] = s.Type
				}
			case map[string]any:
				srcMap = maps.Clone(s)
			}
			srcPath, _ := srcMap["src"].(string)
			if _, hasType := srcMap["type"]; !hasType {
				srcMap["type"] = mediaMimeType(srcPath)
			}
			if firstMime == "" {
				firstMime, _ = srcMap["type"].(string)
			}
			srcMap["src"] = h.urlHelper().AssetURL(srcPath, opts)
			st, _ := h.templater.Format("tagselfclosing", map[string]any{
				"tag":   "source",
				"attrs": FormatAttributesMap(srcMap),
			})
			sources.WriteString(st)
		}
		text = sources.String() + text
		delete(opts, "fullBase")
	case string:
		srcPath := p
		if srcPath == "" {
			if s, ok := opts["src"].(string); ok {
				srcPath = s
			}
		}
		firstMime = mediaMimeType(srcPath)
		opts["src"] = h.urlHelper().AssetURL(srcPath, opts)
	case nil:
		if s, ok := opts["src"].(string); ok {
			firstMime = mediaMimeType(s)
			opts["src"] = h.urlHelper().AssetURL(s, opts)
		}
	}

	if tag == "" {
		if strings.HasPrefix(firstMime, "video/") {
			tag = "video"
		} else {
			tag = "audio"
		}
	}
	if poster, ok := opts["poster"].(string); ok && poster != "" {
		posterOpts := maps.Clone(opts)
		if imgBase, ok := core.AppConfig().Read("App.imageBaseUrl").(string); ok && imgBase != "" {
			posterOpts["pathPrefix"] = imgBase
		} else {
			posterOpts["pathPrefix"] = "img/"
		}
		opts["poster"] = h.urlHelper().AssetURL(poster, posterOpts)
	}
	delete(opts, "tag")
	delete(opts, "fullBase")
	delete(opts, "pathPrefix")
	delete(opts, "text")
	return h.Tag(tag, text, opts)
}

func mediaMimeType(file string) string {
	ext := strings.ToLower(filepath.Ext(file))
	switch ext {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".ogv":
		return "video/ogg"
	case ".webm":
		return "video/webm"
	case ".mp3":
		return "audio/mpeg"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".wav":
		return "audio/wav"
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	return "application/octet-stream"
}

// ListItem represents an item in HtmlHelper.NestedList (with optional nested
// child items).
type ListItem struct {
	Label    string
	Children []ListItem
}

// NestedList builds nested <ul> or <ol> lists, HtmlHelper::nestedList.
func (h *HtmlHelper) NestedList(items []ListItem, options map[string]any, itemOptions ...map[string]any) template.HTML {
	opts := map[string]any{"tag": "ul"}
	maps.Copy(opts, options)
	var iOpts map[string]any
	if len(itemOptions) > 0 && itemOptions[0] != nil {
		iOpts = maps.Clone(itemOptions[0])
	}
	var body strings.Builder
	for idx, item := range items {
		content := item.Label
		if len(item.Children) > 0 {
			content += string(h.NestedList(item.Children, opts, iOpts))
		}
		liOpts := maps.Clone(iOpts)
		if liOpts == nil {
			liOpts = map[string]any{}
		}
		n := idx + 1
		if even, ok := liOpts["even"].(string); ok && n%2 == 0 {
			liOpts["class"] = even
		} else if odd, ok := liOpts["odd"].(string); ok && n%2 == 1 {
			liOpts["class"] = odd
		}
		li, _ := h.templater.Format("li", map[string]any{
			"attrs":   FormatAttributesMap(liOpts, "even", "odd"),
			"content": content,
		})
		body.WriteString(li)
	}
	tag, _ := opts["tag"].(string)
	if tag == "" {
		tag = "ul"
	}
	out, _ := h.templater.Format(tag, map[string]any{
		"attrs":   FormatAttributesMap(opts, "tag"),
		"content": body.String(),
	})
	return template.HTML(out) //nolint:gosec // formatted HTML
}

func isEmptyBlock(v any) bool {
	return v == nil || v == false || v == ""
}
