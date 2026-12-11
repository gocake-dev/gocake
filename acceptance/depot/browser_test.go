package acceptance

import (
	"crypto/rand"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"
)

// browser is a cookie-carrying HTTP client that never follows redirects on its
// own, so tests can assert on each response in a flow.
type browser struct {
	t      *testing.T
	client *http.Client
	mu     sync.Mutex
	seen   []*http.Cookie // every Set-Cookie received, in order
}

func newBrowser(t *testing.T) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return &browser{t: t, client: &http.Client{
		Jar:           jar,
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// page is one HTTP response.
type page struct {
	b      *browser
	method string
	url    *url.URL
	status int
	header http.Header
	body   string
	root   *html.Node
}

func (b *browser) get(target string) *page { return b.do(http.MethodGet, target, nil, nil) }

func (b *browser) post(target string, form url.Values) *page {
	return b.do(http.MethodPost, target, form, nil)
}

func (b *browser) do(method, target string, form url.Values, headers map[string]string) *page {
	b.t.Helper()
	full := target
	if strings.HasPrefix(target, "/") {
		full = baseURL + target
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, full, body)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, target, err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		b.t.Fatalf("%s %s: reading body: %v", method, target, err)
	}
	b.mu.Lock()
	b.seen = append(b.seen, resp.Cookies()...)
	b.mu.Unlock()
	return &page{b: b, method: method, url: req.URL, status: resp.StatusCode, header: resp.Header, body: string(raw)}
}

// cookie returns the browser's current value for a cookie, or "".
func (b *browser) cookie(name string) string {
	u, _ := url.Parse(baseURL + "/")
	for _, c := range b.client.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// cookies returns the browser's current cookies by name.
func (b *browser) cookies() map[string]string {
	u, _ := url.Parse(baseURL + "/")
	out := map[string]string{}
	for _, c := range b.client.Jar.Cookies(u) {
		out[c.Name] = c.Value
	}
	return out
}

func (p *page) describe() string {
	return p.method + " " + p.url.RequestURI() + " -> " + http.StatusText(p.status) + " (" + itoa(p.status) + ")"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func (p *page) fail(format string, args ...any) {
	p.b.t.Helper()
	args = append([]any{p.describe()}, args...)
	p.b.t.Fatalf("%s: "+format+"\n--- body (truncated) ---\n%s", append(args, truncate(p.body, 1500))...)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n... [truncated]"
}

func (p *page) mustStatus(want int) *page {
	p.b.t.Helper()
	if p.status != want {
		p.fail("want status %d", want)
	}
	return p
}

func (p *page) isRedirect() bool {
	switch p.status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// location is the redirect target resolved against the request URL.
func (p *page) location() *url.URL {
	p.b.t.Helper()
	if !p.isRedirect() {
		p.fail("want a redirect")
	}
	loc := p.header.Get("Location")
	if loc == "" {
		p.fail("redirect without a Location header")
	}
	u, err := p.url.Parse(loc)
	if err != nil {
		p.fail("unparseable Location %q: %v", loc, err)
	}
	return u
}

// mustRedirectTo asserts a redirect whose target path is one of paths and
// whose host is the blog itself.
func (p *page) mustRedirectTo(paths ...string) *page {
	p.b.t.Helper()
	u := p.location()
	if u.Host != p.url.Host {
		p.fail("redirect leaves the site: %s", u)
	}
	for _, want := range paths {
		if u.Path == want {
			return p
		}
	}
	p.fail("want redirect to one of %v, got %s", paths, u.RequestURI())
	return p
}

// follow performs the GET a browser would make after a redirect.
func (p *page) follow() *page {
	p.b.t.Helper()
	return p.b.get(p.location().String())
}

func (p *page) doc() *html.Node {
	p.b.t.Helper()
	if p.root == nil {
		root, err := html.Parse(strings.NewReader(p.body))
		if err != nil {
			p.fail("response is not parseable HTML: %v", err)
		}
		p.root = root
	}
	return p.root
}

func walk(n *html.Node, visit func(*html.Node) bool) {
	if n == nil || !visit(n) {
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, visit)
	}
}

func attr(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func isElement(n *html.Node, tag string) bool {
	return n.Type == html.ElementNode && n.Data == tag
}

// nodeText is the text a reader would see inside n, whitespace collapsed.
func nodeText(n *html.Node) string {
	var sb strings.Builder
	walk(n, func(c *html.Node) bool {
		if c.Type == html.ElementNode && (c.Data == "script" || c.Data == "style" || c.Data == "template") {
			return false
		}
		if c.Type == html.TextNode {
			sb.WriteString(c.Data)
			sb.WriteByte(' ')
		}
		return true
	})
	return strings.Join(strings.Fields(sb.String()), " ")
}

// text is the visible text of the page body.
func (p *page) text() string {
	p.b.t.Helper()
	var body *html.Node
	walk(p.doc(), func(n *html.Node) bool {
		if isElement(n, "body") {
			body = n
			return false
		}
		return true
	})
	if body == nil {
		return ""
	}
	return nodeText(body)
}

func (p *page) title() string {
	p.b.t.Helper()
	var out string
	walk(p.doc(), func(n *html.Node) bool {
		if isElement(n, "title") {
			out = nodeText(n)
			return false
		}
		return true
	})
	return out
}

func (p *page) hasHeading(want string) bool {
	p.b.t.Helper()
	found := false
	walk(p.doc(), func(n *html.Node) bool {
		if n.Type == html.ElementNode && (n.Data == "h1" || n.Data == "h2" || n.Data == "h3") && nodeText(n) == want {
			found = true
		}
		return !found
	})
	return found
}

// mustSee asserts that each string appears in the visible text.
func (p *page) mustSee(subs ...string) *page {
	p.b.t.Helper()
	text := p.text()
	for _, s := range subs {
		if !strings.Contains(text, s) {
			p.fail("visible text should contain %q", s)
		}
	}
	return p
}

// mustNotSee asserts that none of the strings appears in the visible text.
func (p *page) mustNotSee(subs ...string) *page {
	p.b.t.Helper()
	text := p.text()
	for _, s := range subs {
		if strings.Contains(text, s) {
			p.fail("visible text should not contain %q", s)
		}
	}
	return p
}

// mustNotContainRaw asserts on the raw response body.
func (p *page) mustNotContainRaw(subs ...string) *page {
	p.b.t.Helper()
	for _, s := range subs {
		if strings.Contains(p.body, s) {
			p.fail("response body should not contain %q", s)
		}
	}
	return p
}

type link struct {
	href string // as written in the document
	path string // resolved path
	text string
	url  *url.URL
}

func (p *page) links() []link {
	p.b.t.Helper()
	var out []link
	walk(p.doc(), func(n *html.Node) bool {
		if isElement(n, "a") {
			if href, ok := attr(n, "href"); ok {
				if u, err := p.url.Parse(href); err == nil {
					out = append(out, link{href: href, path: u.Path, text: nodeText(n), url: u})
				}
			}
		}
		return true
	})
	return out
}

func (p *page) hasLinkTo(path string) bool {
	p.b.t.Helper()
	for _, l := range p.links() {
		if l.path == path {
			return true
		}
	}
	return false
}

const viewPrefix = "/articles/view/"

// articleSlugs lists, in document order and without repeats, the slugs of the
// articles a listing page links to.
func (p *page) articleSlugs() []string {
	p.b.t.Helper()
	seen := map[string]bool{}
	var out []string
	for _, l := range p.links() {
		if !strings.HasPrefix(l.path, viewPrefix) {
			continue
		}
		slug := strings.TrimPrefix(l.path, viewPrefix)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, slug)
	}
	return out
}

// slugOf finds the article link whose text is exactly title.
func (p *page) slugOf(title string) (string, bool) {
	p.b.t.Helper()
	for _, l := range p.links() {
		if strings.HasPrefix(l.path, viewPrefix) && l.text == title {
			return strings.TrimPrefix(l.path, viewPrefix), true
		}
	}
	return "", false
}

// form is an HTML form as a browser would submit it.
type form struct {
	p      *page
	action *url.URL
	method string
	fields url.Values
}

func (p *page) forms() []*form {
	p.b.t.Helper()
	var out []*form
	walk(p.doc(), func(n *html.Node) bool {
		if !isElement(n, "form") {
			return true
		}
		f := &form{p: p, method: http.MethodGet, fields: url.Values{}}
		if m, ok := attr(n, "method"); ok && m != "" {
			f.method = strings.ToUpper(m)
		}
		action, _ := attr(n, "action")
		u, err := p.url.Parse(action) // an empty action means the current URL
		if err != nil {
			p.fail("form with unparseable action %q", action)
		}
		f.action = u
		walk(n, func(c *html.Node) bool {
			if c.Type != html.ElementNode {
				return true
			}
			name, _ := attr(c, "name")
			if name == "" {
				return true
			}
			switch c.Data {
			case "input":
				kind, _ := attr(c, "type")
				switch strings.ToLower(kind) {
				case "submit", "button", "image", "reset", "file":
					return true
				case "checkbox", "radio":
					if _, checked := attr(c, "checked"); !checked {
						return true
					}
				}
				value, _ := attr(c, "value")
				f.put(name, value)
			case "textarea":
				f.put(name, strings.TrimPrefix(rawText(c), "\n"))
			case "select":
				f.put(name, selectedOption(c))
			}
			return true
		})
		out = append(out, f)
		return false
	})
	return out
}

// put mirrors how PHP reads a form: for a plain name the last control wins,
// names ending in [] accumulate.
func (f *form) put(name, value string) {
	if strings.HasSuffix(name, "[]") {
		f.fields.Add(name, value)
		return
	}
	f.fields.Set(name, value)
}

func rawText(n *html.Node) string {
	var sb strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			sb.WriteString(c.Data)
		}
	}
	return sb.String()
}

func selectedOption(sel *html.Node) string {
	first, chosen, haveFirst, haveChosen := "", "", false, false
	walk(sel, func(n *html.Node) bool {
		if isElement(n, "option") {
			value, ok := attr(n, "value")
			if !ok {
				value = nodeText(n)
			}
			if !haveFirst {
				first, haveFirst = value, true
			}
			if _, sel := attr(n, "selected"); sel && !haveChosen {
				chosen, haveChosen = value, true
			}
		}
		return true
	})
	if haveChosen {
		return chosen
	}
	return first
}

// formAt returns the form that posts to the given path. An empty path means
// the first POST form on the page.
func (p *page) formAt(path string) *form {
	p.b.t.Helper()
	for _, f := range p.forms() {
		if f.method != http.MethodPost {
			continue
		}
		if path == "" || f.action.Path == path {
			return f
		}
	}
	p.fail("no POST form with action path %q", path)
	return nil
}

// hasFormAt reports whether the page has a POST form with that action path.
func (p *page) hasFormAt(path string) bool {
	for _, f := range p.forms() {
		if f.method == http.MethodPost && f.action.Path == path {
			return true
		}
	}
	return false
}

func (f *form) has(name string) bool {
	_, ok := f.fields[name]
	return ok
}

func (f *form) value(name string) string { return f.fields.Get(name) }

func (f *form) set(name, value string) *form {
	f.fields.Set(name, value)
	return f
}

func (f *form) remove(name string) *form {
	f.fields.Del(name)
	return f
}

func (f *form) mustHave(names ...string) *form {
	f.p.b.t.Helper()
	for _, name := range names {
		if !f.has(name) {
			f.p.fail("form posting to %s should have a field named %q", f.action.Path, name)
		}
	}
	return f
}

func (f *form) submit() *page {
	f.p.b.t.Helper()
	return f.p.b.do(f.method, f.action.String(), f.fields, nil)
}

// uniq returns a short lower-case token that is safe in titles, slugs, tags
// and e-mail addresses, so tests never collide with each other's data.
func uniq() string {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	buf := make([]byte, 9)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	for i, b := range buf {
		buf[i] = letters[int(b)%len(letters)]
	}
	return "x" + string(buf)
}
