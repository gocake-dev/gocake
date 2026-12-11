package view

import (
	"fmt"
	"html"
	"html/template"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/datasource/paging"
)

// boundary is the first or last option of Numbers, First and Last: a
// number of page links (an int) or the text of one link (a string). PHP's
// falsy values (0, "", "0", false, null) are "not given".
type boundary struct {
	count int
	text  string
	isInt bool
	set   bool
}

// readBoundary reads v as a boundary.
func readBoundary(name string, v any) (boundary, error) {
	switch v := v.(type) {
	case nil:
		return boundary{}, nil
	case bool:
		if v {
			return boundary{}, fmt.Errorf("paginator: %s must be a page count or a text, not true", name)
		}
		return boundary{}, nil
	case int:
		return boundary{count: v, isInt: true, set: v != 0}, nil
	case string:
		// PHP's (int) cast of a string, which last() applies to a text.
		n, _ := strconv.Atoi(leadingDigits(v))
		return boundary{count: n, text: v, set: v != "" && v != "0"}, nil
	default:
		return boundary{}, fmt.Errorf("paginator: %s must be an int or a string, not %T", name, v)
	}
}

// leadingDigits returns the optional sign and digits s starts with.
func leadingDigits(s string) string {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	end := 0
	if end < len(s) && (s[end] == '-' || s[end] == '+') {
		end++
	}
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[:end]
}

// formatNumber writes a page number as NumberHelper::format does in the
// default locale (en_US): digits grouped by three with commas. The I18n
// locales are not ported.
func formatNumber(n int) string {
	digits := strconv.Itoa(n)
	sign := ""
	if n < 0 {
		sign, digits = "-", digits[1:]
	}
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	return sign + b.String()
}

// numbersOptions are the options of Numbers.
type numbersOptions struct {
	before, after string
	modulus       int
	noModulus     bool
	escape        bool
	first, last   boundary
	templates     *StringTemplate
	url           map[string]any
}

// Numbers writes links to the pages around the current one,
// PaginatorHelper::numbers. With more pages than the modulus (8) it shows
// a window of modulus+1 pages around the current one; otherwise every
// page. Options: "modulus" (an int, or false for every page), "first" and
// "last" (an int: that many links to the first or last pages; a string:
// one link with that text, see First and Last), "before" and "after"
// (HTML written around the numbers, not escaped) and "templates" (a
// map[string]string of templates, or the name of a registered template
// set; for this call only, its paginator templates are added over the
// helper's, as StringTemplate::load adds a file's, so a template the set
// does not name stays the helper's). "escape" (default true) controls
// escaping of first/last link text. One page or none writes nothing.
func (h *PaginatorHelper) Numbers(opts ...any) (template.HTML, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	o, err := h.numbersOptions(opts)
	if err != nil {
		return "", err
	}
	if p.CurrentPage == 0 {
		p.CurrentPage = 1
	}
	if p.PageCount <= 1 {
		return "", nil
	}
	var out string
	if !o.noModulus && p.PageCount > o.modulus {
		out, err = h.modulusNumbers(p, o)
	} else {
		out, err = h.allNumbers(p, o)
	}
	return template.HTML(out), err //nolint:gosec // values escaped; before and after are the template author's HTML
}

// numbersOptions reads the options of Numbers.
func (h *PaginatorHelper) numbersOptions(opts []any) (numbersOptions, error) {
	m, err := anyOptions(opts, "before", "after", "modulus", "first", "last", "templates", "url", "escape")
	if err != nil {
		return numbersOptions{}, err
	}
	o := numbersOptions{modulus: 8, templates: h.templater()}
	if o.escape, err = m.boolOr("escape", true); err != nil {
		return o, err
	}
	if u, ok := m["url"].(map[string]any); ok {
		o.url = u
	}
	for _, name := range []string{"before", "after"} {
		v, ok := m[name]
		if !ok || v == nil {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return o, fmt.Errorf("paginator: %s must be a string, not %T", name, v)
		}
		if name == "before" {
			o.before = s
		} else {
			o.after = s
		}
	}
	switch v := m["modulus"].(type) {
	case nil:
	case int:
		o.modulus = v
	case bool:
		if v {
			return o, fmt.Errorf("paginator: modulus must be an int or false, not true")
		}
		o.noModulus = true
	default:
		return o, fmt.Errorf("paginator: modulus must be an int or false, not %T", v)
	}
	if o.first, err = readBoundary("first", m["first"]); err != nil {
		return o, err
	}
	if o.last, err = readBoundary("last", m["last"]); err != nil {
		return o, err
	}
	switch v := m["templates"].(type) {
	case nil:
	case map[string]string:
		o.templates = o.templates.Clone().Add(v)
	case string:
		set, ok := LookupTemplateSet(v)
		if !ok {
			return o, fmt.Errorf("paginator: no template set named %q", v)
		}
		o.templates = o.templates.Clone().Add(set.Paginator)
	default:
		return o, fmt.Errorf("paginator: templates must be a map[string]string or a template set name, not %T", v)
	}
	return o, nil
}

// numbersStartAndEnd is PaginatorHelper::_getNumbersStartAndEnd.
func numbersStartAndEnd(p paging.Params, o numbersOptions) (int, int) {
	half := o.modulus / 2
	end := max(1+o.modulus, p.CurrentPage+half)
	start := min(p.PageCount-o.modulus, p.CurrentPage-half-o.modulus%2)
	if o.first.set {
		first := 1
		if o.first.isInt {
			first = o.first.count
		}
		if start <= first+2 {
			start = 1
		}
	}
	if o.last.set {
		last := 1
		if o.last.isInt {
			last = o.last.count
		}
		if end >= p.PageCount-last-1 {
			end = p.PageCount
		}
	}
	return max(1, start), min(p.PageCount, end)
}

// number writes the link to page with the text of number n.
func (h *PaginatorHelper) number(t *StringTemplate, p paging.Params, name string, n, page int, urlOpts map[string]any) (string, error) {
	u, err := h.GenerateURL(map[string]any{"page": page}, urlOpts)
	if err != nil {
		return "", err
	}
	return format(t, name, map[string]string{"text": formatNumber(n), "url": u})
}

// modulusNumbers is PaginatorHelper::_modulusNumbers.
func (h *PaginatorHelper) modulusNumbers(p paging.Params, o numbersOptions) (string, error) {
	t := o.templates
	ellipsis, err := format(t, "ellipsis", nil)
	if err != nil {
		return "", err
	}
	start, end := numbersStartAndEnd(p, o)
	var b strings.Builder
	first, err := h.firstNumber(t, p, ellipsis, start, o)
	if err != nil {
		return "", err
	}
	b.WriteString(first)
	b.WriteString(o.before)
	write := func(name string, n, page int) error {
		s, err := h.number(t, p, name, n, page, o.url)
		b.WriteString(s)
		return err
	}
	for i := start; i < p.CurrentPage; i++ {
		if err := write("number", i, i); err != nil {
			return "", err
		}
	}
	if err := write("current", p.CurrentPage, p.CurrentPage); err != nil {
		return "", err
	}
	i := p.CurrentPage + 1
	for ; i < end; i++ {
		if err := write("number", i, i); err != nil {
			return "", err
		}
	}
	if end != p.CurrentPage {
		// CakePHP writes the text of i and links to end; they differ only
		// when the window ends before the current page.
		if err := write("number", i, end); err != nil {
			return "", err
		}
	}
	b.WriteString(o.after)
	last, err := h.lastNumber(t, p, ellipsis, end, o)
	b.WriteString(last)
	return b.String(), err
}

// firstNumber is PaginatorHelper::_firstNumber.
func (h *PaginatorHelper) firstNumber(t *StringTemplate, p paging.Params, ellipsis string, start int, o numbersOptions) (string, error) {
	if !o.first.set || start <= 1 {
		return "", nil
	}
	first := 0
	if o.first.isInt {
		first = o.first.count
	}
	offset := o.first
	if start <= first {
		offset = boundary{count: start - 1, isInt: true, set: true}
	}
	out, err := h.first(t, p, offset, o.escape, o.url)
	if first < start-1 {
		out += ellipsis
	}
	return out, err
}

// lastNumber is PaginatorHelper::_lastNumber.
func (h *PaginatorHelper) lastNumber(t *StringTemplate, p paging.Params, ellipsis string, end int, o numbersOptions) (string, error) {
	if !o.last.set || end >= p.PageCount {
		return "", nil
	}
	last := 0
	if o.last.isInt {
		last = o.last.count
	}
	offset := o.last
	if p.PageCount < end+last {
		offset = boundary{count: p.PageCount - end, isInt: true, set: true}
	}
	out := ""
	// PHP compares the offset with the option; a text counts as its
	// (int) cast.
	if offset.count <= o.last.count && p.PageCount-end > last {
		out = ellipsis
	}
	s, err := h.last(t, p, offset, o.escape, o.url)
	return out + s, err
}

// allNumbers is PaginatorHelper::_numbers: every page.
func (h *PaginatorHelper) allNumbers(p paging.Params, o numbersOptions) (string, error) {
	var b strings.Builder
	b.WriteString(o.before)
	for i := 1; i <= p.PageCount; i++ {
		name := "number"
		if i == p.CurrentPage {
			name = "current"
		}
		s, err := h.number(o.templates, p, name, i, i, o.url)
		if err != nil {
			return "", err
		}
		b.WriteString(s)
	}
	b.WriteString(o.after)
	return b.String(), nil
}

// First writes links to the first pages, PaginatorHelper::first. first
// is an int (links to that many first pages, written while the current
// page is at least that far in) or a string (one link to page 1 with that
// text, written after page 1); default "<< first". Options: "escape"
// (false keeps the text as HTML). One page or none writes nothing.
func (h *PaginatorHelper) First(first any, opts ...any) (template.HTML, error) {
	return h.boundaryLinks(first, "<< first", opts, h.first)
}

// Last writes links to the last pages, PaginatorHelper::last: last is an
// int (links to that many last pages, written while the current page is
// not past the first of them) or a string (one link to the last page
// with that text, written before the last page); default "last >>".
// Options as First.
func (h *PaginatorHelper) Last(last any, opts ...any) (template.HTML, error) {
	return h.boundaryLinks(last, "last >>", opts, h.last)
}

// boundaryLinks reads the arguments of First and Last and writes with
// write.
func (h *PaginatorHelper) boundaryLinks(v any, def string, opts []any, write func(*StringTemplate, paging.Params, boundary, bool, map[string]any) (string, error)) (template.HTML, error) {
	p, err := h.Params()
	if err != nil {
		return "", err
	}
	o, err := anyOptions(opts, "escape", "url")
	if err != nil {
		return "", err
	}
	if v == nil {
		v = def
	}
	var b boundary
	switch v := v.(type) {
	case int:
		b = boundary{count: v, isInt: true}
	case string:
		n, _ := strconv.Atoi(leadingDigits(v))
		b = boundary{count: n, text: v}
	default:
		return "", fmt.Errorf("paginator: a page count or a text is needed, not %T", v)
	}
	escape, err := o.boolOr("escape", true)
	if err != nil {
		return "", err
	}
	urlOpts, _ := o["url"].(map[string]any)
	out, err := write(h.templater(), p, b, escape, urlOpts)
	return template.HTML(out), err //nolint:gosec // escaped unless the caller asked for HTML with escape false
}

// first is PaginatorHelper::first with the templates t.
func (h *PaginatorHelper) first(t *StringTemplate, p paging.Params, b boundary, escape bool, urlOpts map[string]any) (string, error) {
	if p.PageCount <= 1 {
		return "", nil
	}
	switch {
	case b.isInt && p.CurrentPage >= b.count:
		var out strings.Builder
		for i := 1; i <= b.count; i++ {
			s, err := h.number(t, p, "number", i, i, urlOpts)
			if err != nil {
				return "", err
			}
			out.WriteString(s)
		}
		return out.String(), nil
	case !b.isInt && p.CurrentPage > 1:
		u, err := h.GenerateURL(map[string]any{"page": 1}, urlOpts)
		if err != nil {
			return "", err
		}
		return format(t, "first", map[string]string{"url": u, "text": escapeIf(b.text, escape)})
	}
	return "", nil
}

// last is PaginatorHelper::last with the templates t.
func (h *PaginatorHelper) last(t *StringTemplate, p paging.Params, b boundary, escape bool, urlOpts map[string]any) (string, error) {
	if p.PageCount <= 1 {
		return "", nil
	}
	lower := p.PageCount - b.count + 1
	switch {
	case b.isInt && p.CurrentPage <= lower:
		var out strings.Builder
		for i := lower; i <= p.PageCount; i++ {
			s, err := h.number(t, p, "number", i, i, urlOpts)
			if err != nil {
				return "", err
			}
			out.WriteString(s)
		}
		return out.String(), nil
	case !b.isInt && p.CurrentPage < p.PageCount:
		u, err := h.GenerateURL(map[string]any{"page": p.PageCount}, urlOpts)
		if err != nil {
			return "", err
		}
		return format(t, "last", map[string]string{"url": u, "text": escapeIf(b.text, escape)})
	}
	return "", nil
}

// escapeIf returns s HTML-escaped when escape is true.
func escapeIf(s string, escape bool) string {
	if escape {
		return html.EscapeString(s)
	}
	return s
}
