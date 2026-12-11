package acceptance

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// The user interface contract, checked on the HTML the applications serve.
//
// The framework ships one default look: Bootstrap 5, vendored and served by
// the application itself, a layout with landmarks, forms whose controls are
// labelled and carry Bootstrap's classes, validation errors next to their
// field, flash messages as alerts. An application restyles it with CSS
// variables and its own stylesheet, never by editing framework files.

func hasClass(n *html.Node, class string) bool {
	v, _ := attr(n, "class")
	for _, c := range strings.Fields(v) {
		if c == class {
			return true
		}
	}
	return false
}

func hasAnyClass(n *html.Node, classes ...string) bool {
	for _, c := range classes {
		if hasClass(n, c) {
			return true
		}
	}
	return false
}

func (p *page) elements(tag string) []*html.Node {
	var out []*html.Node
	walk(p.doc(), func(n *html.Node) bool {
		if isElement(n, tag) {
			out = append(out, n)
		}
		return true
	})
	return out
}

func (p *page) withClass(class string) []*html.Node {
	var out []*html.Node
	walk(p.doc(), func(n *html.Node) bool {
		if n.Type == html.ElementNode && hasClass(n, class) {
			out = append(out, n)
		}
		return true
	})
	return out
}

// assetURLs returns what the page loads: stylesheets, scripts, images.
func (p *page) assetURLs() (styles, others []string) {
	walk(p.doc(), func(n *html.Node) bool {
		switch {
		case isElement(n, "link"):
			rel, _ := attr(n, "rel")
			if href, ok := attr(n, "href"); ok && strings.Contains(strings.ToLower(rel), "stylesheet") {
				styles = append(styles, href)
			} else if ok && strings.Contains(strings.ToLower(rel), "icon") {
				others = append(others, href)
			}
		case isElement(n, "script"), isElement(n, "img"):
			if src, ok := attr(n, "src"); ok {
				others = append(others, src)
			}
		}
		return true
	})
	return styles, others
}

// fetchAsset resolves ref against the page and fetches it. It fails the test
// if ref points at another host: pages load nothing from a CDN.
func (p *page) fetchAsset(ref string) (status int, contentType, body string) {
	p.b.t.Helper()
	u, err := p.url.Parse(ref)
	if err != nil {
		p.fail("the page refers to %q, which is not a URL: %v", ref, err)
	}
	base, _ := url.Parse(baseURL)
	if u.Host != base.Host {
		p.fail("the page loads %q from another host; assets are served by the application itself", ref)
	}
	resp, err := http.Get(u.String())
	if err != nil {
		p.fail("GET %s: %v", u, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(data)
}

// mustLoadOnlyLocalAssets checks every stylesheet, script and image of the
// page: same host, answers 200, and at least one stylesheet is Bootstrap 5.
func (p *page) mustLoadOnlyLocalAssets() *page {
	p.b.t.Helper()
	styles, others := p.assetURLs()
	if len(styles) == 0 {
		p.fail("the page links no stylesheet")
	}
	bootstrap := false
	for _, ref := range styles {
		status, ct, body := p.fetchAsset(ref)
		if status != 200 {
			p.fail("stylesheet %q answers %d, want 200", ref, status)
		}
		if !strings.HasPrefix(ct, "text/css") {
			p.fail("stylesheet %q is served as %q, want text/css", ref, ct)
		}
		if strings.Contains(body, "Bootstrap") && strings.Contains(body, "v5.") {
			bootstrap = true
		}
	}
	if !bootstrap {
		p.fail("none of the stylesheets %v is Bootstrap 5", styles)
	}
	for _, ref := range others {
		if status, _, _ := p.fetchAsset(ref); status != 200 {
			p.fail("asset %q answers %d, want 200", ref, status)
		}
	}
	walk(p.doc(), func(n *html.Node) bool {
		if isElement(n, "style") {
			p.fail("the page has an inline <style> element; styles live in stylesheets")
		}
		if _, ok := attr(n, "style"); ok && n.Type == html.ElementNode {
			p.fail("a <%s> element has an inline style attribute; styles live in stylesheets", n.Data)
		}
		if isElement(n, "script") {
			if _, ok := attr(n, "src"); !ok && strings.TrimSpace(rawText(n)) != "" {
				p.fail("the page has an inline <script>; scripts are files")
			}
		}
		for _, a := range n.Attr {
			if n.Type == html.ElementNode && strings.HasPrefix(strings.ToLower(a.Key), "on") {
				p.fail("a <%s> element has an inline %s handler", n.Data, a.Key)
			}
		}
		return true
	})
	return p
}

// mustBeStructured checks the layout: language, viewport, one main landmark,
// a navigation landmark, exactly one first-level heading.
func (p *page) mustBeStructured() *page {
	p.b.t.Helper()
	htmlEl := p.elements("html")
	if len(htmlEl) != 1 {
		p.fail("want one <html> element, got %d", len(htmlEl))
	}
	if lang, _ := attr(htmlEl[0], "lang"); lang == "" {
		p.fail("<html> has no lang attribute")
	}
	viewport := false
	for _, m := range p.elements("meta") {
		if name, _ := attr(m, "name"); name == "viewport" {
			content, _ := attr(m, "content")
			viewport = strings.Contains(content, "width=device-width")
		}
	}
	if !viewport {
		p.fail(`the page has no <meta name="viewport" content="width=device-width, ...">`)
	}
	if n := len(p.elements("main")); n != 1 {
		p.fail("want exactly one <main> element, got %d", n)
	}
	if len(p.elements("nav")) == 0 {
		p.fail("the page has no <nav> element")
	}
	if n := len(p.elements("h1")); n != 1 {
		p.fail("want exactly one <h1>, got %d", n)
	}
	if len(p.withClass("container"))+len(p.withClass("container-fluid")) == 0 {
		p.fail("the layout has no Bootstrap container")
	}
	return p
}

// mustHaveStyledForm checks the form posting to path: every control the user
// fills in has a label pointing at it and the Bootstrap class for its kind,
// and the submit control is a button with class btn.
func (p *page) mustHaveStyledForm(path string) *page {
	p.b.t.Helper()
	var formNode *html.Node
	walk(p.doc(), func(n *html.Node) bool {
		if formNode == nil && isElement(n, "form") {
			action, _ := attr(n, "action")
			if u, err := p.url.Parse(action); err == nil && u.Path == path {
				formNode = n
			}
		}
		return formNode == nil
	})
	if formNode == nil {
		p.fail("the page has no form posting to %s", path)
	}
	labels := map[string]bool{}
	walk(p.doc(), func(n *html.Node) bool {
		if isElement(n, "label") {
			if id, ok := attr(n, "for"); ok && strings.TrimSpace(nodeText(n)) != "" {
				labels[id] = true
			}
		}
		return true
	})
	controls, submit := 0, false
	walk(formNode, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		typ, _ := attr(n, "type")
		typ = strings.ToLower(typ)
		var want []string
		switch {
		case n.Data == "button" && (typ == "" || typ == "submit"), n.Data == "input" && typ == "submit":
			if !hasClass(n, "btn") {
				p.fail("the submit control of the form to %s has no class btn", path)
			}
			submit = true
			return true
		case n.Data == "input" && (typ == "hidden" || typ == "button" || typ == "reset" || typ == "image"):
			return true
		case n.Data == "input" && (typ == "checkbox" || typ == "radio"):
			want = []string{"form-check-input"}
		case n.Data == "input" && typ == "range":
			want = []string{"form-range"}
		case n.Data == "input", n.Data == "textarea":
			want = []string{"form-control"}
		case n.Data == "select":
			want = []string{"form-select"}
		default:
			return true
		}
		controls++
		name, _ := attr(n, "name")
		id, _ := attr(n, "id")
		if id == "" || !labels[id] {
			p.fail("the control %q of the form to %s has no <label for> with text", name, path)
		}
		if !hasAnyClass(n, want...) {
			p.fail("the control %q of the form to %s lacks class %s", name, path, strings.Join(want, " or "))
		}
		return true
	})
	if controls == 0 {
		p.fail("the form to %s has no controls", path)
	}
	if !submit {
		p.fail("the form to %s has no submit button", path)
	}
	return p
}

// mustMarkInvalid checks that the control named name is marked invalid and
// that its message is announced next to it.
func (p *page) mustMarkInvalid(name, message string) *page {
	p.b.t.Helper()
	found := false
	walk(p.doc(), func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		if got, _ := attr(n, "name"); got != name || (n.Data != "input" && n.Data != "select" && n.Data != "textarea") {
			return true
		}
		found = true
		if !hasClass(n, "is-invalid") {
			p.fail("the control %q is not marked with class is-invalid", name)
		}
		if v, _ := attr(n, "aria-invalid"); v != "true" {
			p.fail(`the control %q lacks aria-invalid="true"`, name)
		}
		described, _ := attr(n, "aria-describedby")
		ok := false
		for _, fb := range p.withClass("invalid-feedback") {
			id, _ := attr(fb, "id")
			if id != "" && strings.Contains(" "+described+" ", " "+id+" ") && strings.Contains(nodeText(fb), message) {
				ok = true
			}
		}
		if !ok {
			p.fail("the control %q has no .invalid-feedback element, named by its aria-describedby, saying %q", name, message)
		}
		return false
	})
	if !found {
		p.fail("the page has no control named %q", name)
	}
	return p
}

// mustAlert checks that message is shown in a Bootstrap alert with the given
// contextual class (alert-success, alert-danger, ...) and role="alert".
func (p *page) mustAlert(class, message string) *page {
	p.b.t.Helper()
	for _, n := range p.withClass("alert") {
		role, _ := attr(n, "role")
		if hasClass(n, class) && role == "alert" && strings.Contains(nodeText(n), message) {
			return p
		}
	}
	p.fail(`no <... class="alert %s" role="alert"> says %q`, class, message)
	return p
}

func uiPages(t *testing.T, b *browser, paths ...string) {
	t.Helper()
	for _, path := range paths {
		b.get(path).mustStatus(200).mustLoadOnlyLocalAssets().mustBeStructured()
	}
}
