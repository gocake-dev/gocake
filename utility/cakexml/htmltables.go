package cakexml

// libxml's HTML element tables (HTMLparser.c), which decide how the tree
// is built and written.

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// htmlVoid are the elements with no end tag (the table's empty flag).
var htmlVoid = set("area", "base", "basefont", "br", "col", "embed", "frame", "hr",
	"img", "input", "isindex", "link", "meta", "param")

// htmlHeadContent are the tags that imply a head.
var htmlHeadContent = set("script", "style", "meta", "link", "title", "base")

// htmlAllowPCData are the elements in which whitespace is text.
var htmlAllowPCData = set("a", "abbr", "acronym", "address", "applet", "b", "bdo", "big",
	"blockquote", "body", "button", "caption", "center", "cite", "code",
	"dd", "del", "dfn", "div", "dt", "em", "font", "form", "h1", "h2",
	"h3", "h4", "h5", "h6", "i", "iframe", "ins", "kbd", "label", "legend",
	"li", "map", "menu", "object", "ol", "p", "pre", "q", "s", "samp",
	"small", "span", "strike", "strong", "td", "th", "tt", "u", "ul", "var")

// htmlBoolean are the attributes written without a value.
var htmlBoolean = set("checked", "compact", "declare", "defer", "disabled", "ismap",
	"multiple", "nohref", "noresize", "noshade", "nowrap", "readonly", "selected")

// htmlURIAttr reports whether an attribute holds a URI, which the HTML
// output escapes.
func htmlURIAttr(element, attr string) bool {
	return attr == "href" || attr == "action" || attr == "src" || (attr == "name" && element == "a")
}

// htmlStartClose maps a start tag to the open elements it closes. It was
// read off libxml 2.9.13 (xmllint --html) for every pair of HTML 4
// elements: a tag not listed closes nothing.
var htmlStartClose = func() map[string]map[string]bool {
	table := map[string][]string{
		"a":          {"a", "head"},
		"abbr":       {"head"},
		"acronym":    {"head"},
		"address":    {"head", "p", "ul"},
		"b":          {"head"},
		"bdo":        {"head"},
		"big":        {"head"},
		"blockquote": {"head", "p"},
		"body":       {"head", "p", "title"},
		"br":         {"head"},
		"caption":    {"p"},
		"center":     {"b", "font", "head", "i", "p"},
		"cite":       {"head"},
		"code":       {"head"},
		"col":        {"caption", "p"},
		"colgroup":   {"caption", "colgroup", "p"},
		"dd":         {"address", "dir", "dt", "head", "listing", "menu", "p", "pre", "xmp"},
		"dfn":        {"head"},
		"dir":        {"head", "p"},
		"div":        {"head", "p"},
		"dl":         {"address", "dir", "dt", "head", "listing", "menu", "p", "pre", "xmp"},
		"dt":         {"address", "dd", "dir", "head", "listing", "menu", "p", "pre", "xmp"},
		"em":         {"head"},
		"fieldset":   {"a", "h1", "h2", "h3", "h4", "h5", "h6", "head", "legend", "listing", "p", "pre", "xmp"},
		"font":       {"head"},
		"form":       {"address", "dir", "dl", "form", "h1", "h2", "h3", "h4", "h5", "h6", "head", "listing", "menu", "ol", "p", "pre", "ul", "xmp"},
		"frameset":   {"head", "p", "title"},
		"h1":         {"head", "p"},
		"h2":         {"head", "p"},
		"h3":         {"head", "p"},
		"h4":         {"head", "p"},
		"h5":         {"head", "p"},
		"h6":         {"head", "p"},
		"head":       {"head", "p"},
		"hr":         {"head", "p"},
		"html":       {"head"},
		"i":          {"head"},
		"iframe":     {"head"},
		"img":        {"head"},
		"kbd":        {"head"},
		"li":         {"address", "dl", "h1", "h2", "h3", "h4", "h5", "h6", "head", "li", "listing", "p", "pre", "xmp"},
		"listing":    {"head", "p"},
		"map":        {"head"},
		"menu":       {"head", "p", "ul"},
		"ol":         {"head", "p", "ul"},
		"optgroup":   {"option"},
		"option":     {"option"},
		"p":          {"b", "big", "h1", "h2", "h3", "h4", "h5", "h6", "head", "i", "p", "s", "small", "strike", "tt", "u"},
		"pre":        {"head", "p", "ul"},
		"q":          {"head"},
		"s":          {"head"},
		"samp":       {"head"},
		"small":      {"head"},
		"span":       {"head"},
		"strike":     {"head"},
		"strong":     {"head"},
		"sub":        {"head"},
		"sup":        {"head"},
		"table":      {"a", "h1", "h2", "h3", "h4", "h5", "h6", "head", "listing", "p", "pre", "xmp"},
		"tbody":      {"caption", "colgroup", "p", "tbody", "td", "tfoot", "th", "thead", "tr"},
		"td":         {"a", "b", "font", "i", "p", "span", "td", "th", "u"},
		"tfoot":      {"caption", "colgroup", "p", "tbody", "td", "th", "thead", "tr"},
		"th":         {"a", "b", "font", "i", "p", "span", "td", "th", "u"},
		"thead":      {"caption", "colgroup"},
		"title":      {"p"},
		"tr":         {"caption", "colgroup", "p", "td", "th", "tr"},
		"tt":         {"head"},
		"u":          {"head"},
		"ul":         {"address", "dir", "head", "listing", "menu", "ol", "p", "pre", "xmp"},
		"var":        {"head"},
		"xmp":        {"head", "p"},
	}
	out := make(map[string]map[string]bool, len(table))
	for tag, closes := range table {
		out[tag] = set(closes...)
	}
	return out
}()

// htmlStartCloses reports whether a start tag closes the open element.
func htmlStartCloses(tag, open string) bool { return htmlStartClose[tag][open] }

// htmlEndPriority is how hard an end tag of the element is to cross: an
// end tag does not close open elements of a higher priority than its own.
func htmlEndPriority(name string) int {
	switch name {
	case "div":
		return 150
	case "td", "th":
		return 160
	case "tr":
		return 170
	case "thead", "tbody", "tfoot":
		return 180
	case "table":
		return 190
	case "head", "body":
		return 200
	case "html":
		return 220
	}
	return 100
}
