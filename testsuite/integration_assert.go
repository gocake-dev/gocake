package testsuite

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

func (it *IntegrationTest) verboseMsg(base string, includeBody bool, msg ...string) string {
	out := formatMsg(base, msg...)
	if it.lastErr != nil {
		out += FormatVerboseError(it.lastErr)
	} else if errVar, ok := it.ViewVariable("error").(error); ok && errVar != nil {
		out += FormatVerboseError(errVar)
	}
	if includeBody && it.debug && it.response != nil {
		out += "\n------\n" + string(it.response.Body()) + "\n------\n"
	}
	return out
}

func (it *IntegrationTest) requireResponse(kind string, msg ...string) bool {
	it.t.Helper()
	if it.response == nil {
		it.t.Errorf("%s", formatMsg(fmt.Sprintf("No response set, cannot assert %s.", kind), msg...))
		return false
	}
	return true
}

// AssertResponseOk asserts that the response status code is between 200 and 204 inclusive.
func (it *IntegrationTest) AssertResponseOk(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	code := it.response.StatusCode()
	if code < 200 || code > 204 {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that %d is between 200 and 204.", code), false, msg...))
	}
}

// AssertResponseSuccess asserts that the response status code is between 200 and 308 inclusive.
func (it *IntegrationTest) AssertResponseSuccess(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	code := it.response.StatusCode()
	if code < 200 || code > 308 {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that %d is between 200 and 308.", code), false, msg...))
	}
}

// AssertResponseError asserts that the response status code is between 400 and 429 inclusive.
func (it *IntegrationTest) AssertResponseError(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	code := it.response.StatusCode()
	if code < 400 || code > 429 {
		it.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %d is between 400 and 429.", code), msg...))
	}
}

// AssertResponseFailure asserts that the response status code is between 500 and 505 inclusive.
func (it *IntegrationTest) AssertResponseFailure(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	code := it.response.StatusCode()
	if code < 500 || code > 505 {
		it.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %d is between 500 and 505.", code), msg...))
	}
}

// AssertResponseCode asserts that the response status code equals expected.
func (it *IntegrationTest) AssertResponseCode(expected int, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	code := it.response.StatusCode()
	if code != expected {
		it.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that `%d` matches response status code `%d`.", expected, code), msg...))
	}
}

// AssertResponseEquals asserts that the response body equals expected.
func (it *IntegrationTest) AssertResponseEquals(expected string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	body := string(it.response.Body())
	if body != expected {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' matches response body.", expected), true, msg...))
	}
}

// AssertResponseNotEquals asserts that the response body does not equal expected.
func (it *IntegrationTest) AssertResponseNotEquals(expected string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	body := string(it.response.Body())
	if body == expected {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' does not match response body.", expected), true, msg...))
	}
}

// AssertResponseContains asserts that the response body contains content.
func (it *IntegrationTest) AssertResponseContains(content string, msg ...string) {
	it.t.Helper()
	it.assertResponseContains(content, false, msg...)
}

// AssertResponseContainsIgnoreCase asserts that the response body contains
// content case-insensitively.
func (it *IntegrationTest) AssertResponseContainsIgnoreCase(content string, msg ...string) {
	it.t.Helper()
	it.assertResponseContains(content, true, msg...)
}

func (it *IntegrationTest) assertResponseContains(content string, ignoreCase bool, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	body := string(it.response.Body())
	matched := false
	if ignoreCase {
		matched = strings.Contains(strings.ToLower(body), strings.ToLower(content))
	} else {
		matched = strings.Contains(body, content)
	}
	if !matched {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is in response body.", content), true, msg...))
	}
}

// AssertResponseNotContains asserts that the response body does not contain content.
func (it *IntegrationTest) AssertResponseNotContains(content string, msg ...string) {
	it.t.Helper()
	it.assertResponseNotContains(content, false, msg...)
}

// AssertResponseNotContainsIgnoreCase asserts that the response body does not
// contain content case-insensitively.
func (it *IntegrationTest) AssertResponseNotContainsIgnoreCase(content string, msg ...string) {
	it.t.Helper()
	it.assertResponseNotContains(content, true, msg...)
}

func (it *IntegrationTest) assertResponseNotContains(content string, ignoreCase bool, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	body := string(it.response.Body())
	matched := false
	if ignoreCase {
		matched = strings.Contains(strings.ToLower(body), strings.ToLower(content))
	} else {
		matched = strings.Contains(body, content)
	}
	if matched {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is not in response body.", content), true, msg...))
	}
}

// AssertResponseRegExp asserts that the response body matches pattern.
func (it *IntegrationTest) AssertResponseRegExp(pattern string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	re, err := compileCakeRegExp(pattern)
	if err != nil {
		it.t.Errorf("Invalid regexp %q: %v", pattern, err)
		return
	}
	if !re.Match(it.response.Body()) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that `%s` PCRE pattern found in response body.", pattern), true, msg...))
	}
}

// AssertResponseNotRegExp asserts that the response body does not match pattern.
func (it *IntegrationTest) AssertResponseNotRegExp(pattern string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	re, err := compileCakeRegExp(pattern)
	if err != nil {
		it.t.Errorf("Invalid regexp %q: %v", pattern, err)
		return
	}
	if re.Match(it.response.Body()) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that `%s` PCRE pattern not found in response body.", pattern), true, msg...))
	}
}

// AssertResponseEmpty asserts that the response body is empty.
func (it *IntegrationTest) AssertResponseEmpty(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	if len(it.response.Body()) != 0 {
		out := formatMsg("Failed asserting that response body is empty.", msg...)
		if it.debug {
			out += "\n------\n" + string(it.response.Body()) + "\n------\n"
		}
		it.t.Errorf("%s", out)
	}
}

// AssertResponseNotEmpty asserts that the response body is not empty.
func (it *IntegrationTest) AssertResponseNotEmpty(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	if len(it.response.Body()) == 0 {
		out := formatMsg("Failed asserting that response body is not empty.", msg...)
		if it.debug {
			out += "\n------\n" + string(it.response.Body()) + "\n------\n"
		}
		it.t.Errorf("%s", out)
	}
}

// AssertValidJSON asserts that the response body is valid JSON.
func (it *IntegrationTest) AssertValidJSON(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	if !json.Valid(it.response.Body()) {
		it.t.Errorf("%s", it.verboseMsg("Failed asserting that response body is valid JSON.", true, msg...))
	}
}

// AssertRedirect asserts that the response has a Location header and, if
// expectedURL is non-nil/non-empty, matches it after normalizing both URLs to
// full URLs via routing.URL.
func (it *IntegrationTest) AssertRedirect(expectedURL any, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	loc := it.response.Header().Get("Location")
	if loc == "" {
		it.t.Errorf("%s", it.verboseMsg("Failed asserting that response has header 'Location'.", false, msg...))
		return
	}
	if expectedURL == nil {
		return
	}
	if s, ok := expectedURL.(string); ok && s == "" {
		return
	}
	resolved, err := it.ResolveURL(expectedURL)
	if err != nil {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed resolving expected redirect URL: %v", err), false, msg...))
		return
	}
	expFull := normalizeRedirectURL(resolved)
	actFull := normalizeRedirectURL(loc)
	if actFull != expFull {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' equals content in header 'Location' (`%s`).", expFull, actFull), false, msg...))
	}
}

// AssertRedirectEquals is an alias for AssertRedirect matching CakePHP 5.
func (it *IntegrationTest) AssertRedirectEquals(expectedURL any, msg ...string) {
	it.t.Helper()
	it.AssertRedirect(expectedURL, msg...)
}

func normalizeRedirectURL(target string) string {
	full := routing.URL(target, true)
	if full != "" {
		return full
	}
	return target
}

// AssertRedirectBack asserts that the response redirects to the configured
// RequestConfig.URL with status in [200,308] (or code when > 0).
func (it *IntegrationTest) AssertRedirectBack(code int, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	if it.requestCfg.URL == "" {
		it.t.Errorf("%s", formatMsg("No `url` set in request, cannot assert header.", msg...))
		return
	}
	if code > 0 {
		it.AssertResponseCode(code, msg...)
	} else {
		it.AssertResponseSuccess(msg...)
	}
	it.AssertRedirect(it.requestCfg.URL, msg...)
}

// AssertRedirectBackToReferer asserts that the response redirects to the
// HTTP_REFERER environment/header value with status in [200,308] (or code when > 0).
func (it *IntegrationTest) AssertRedirectBackToReferer(code int, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	referer := it.requestCfg.Environment["HTTP_REFERER"]
	if referer == "" {
		referer = it.requestCfg.Headers["Referer"]
	}
	if referer == "" {
		it.t.Errorf("%s", formatMsg("No `HTTP_REFERER` set in request environment, cannot assert header.", msg...))
		return
	}
	if code > 0 {
		it.AssertResponseCode(code, msg...)
	} else {
		it.AssertResponseSuccess(msg...)
	}
	it.AssertRedirect(referer, msg...)
}

// AssertRedirectContains asserts that the response Location header contains substr.
func (it *IntegrationTest) AssertRedirectContains(substr string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	loc := it.response.Header().Get("Location")
	if loc == "" {
		it.t.Errorf("%s", it.verboseMsg("Failed asserting that response has header 'Location'.", false, msg...))
		return
	}
	if !strings.Contains(loc, substr) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is in header 'Location' (`%s`).", substr, loc), false, msg...))
	}
}

// AssertRedirectNotContains asserts that the response Location header does not contain substr.
func (it *IntegrationTest) AssertRedirectNotContains(substr string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	loc := it.response.Header().Get("Location")
	if loc == "" {
		it.t.Errorf("%s", it.verboseMsg("Failed asserting that response has header 'Location'.", false, msg...))
		return
	}
	if strings.Contains(loc, substr) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is not in header 'Location' (`%s`).", substr, loc), false, msg...))
	}
}

// AssertNoRedirect asserts that the response does not set a Location header.
func (it *IntegrationTest) AssertNoRedirect(msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	if it.response.Header().Get("Location") != "" {
		it.t.Errorf("%s", it.verboseMsg("Failed asserting that response did not have header `Location`.", false, msg...))
	}
}

// AssertHeader asserts that response header equals expected.
func (it *IntegrationTest) AssertHeader(header, expected string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	vals := it.response.Header().Values(header)
	if len(vals) == 0 {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that response has header '%s'.", header), false, msg...))
		return
	}
	actual := strings.Join(vals, ", ")
	if actual != expected {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' equals content in header '%s' (`%s`).", expected, header, actual), false, msg...))
	}
}

// AssertHeaderContains asserts that response header contains expected.
func (it *IntegrationTest) AssertHeaderContains(header, expected string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	vals := it.response.Header().Values(header)
	if len(vals) == 0 {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that response has header '%s'.", header), false, msg...))
		return
	}
	actual := strings.Join(vals, ", ")
	if !strings.Contains(actual, expected) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is in header '%s' (`%s`).", expected, header, actual), false, msg...))
	}
}

// AssertHeaderNotContains asserts that response header does not contain expected.
func (it *IntegrationTest) AssertHeaderNotContains(header, expected string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("header", msg...) {
		return
	}
	vals := it.response.Header().Values(header)
	if len(vals) == 0 {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that response has header '%s'.", header), false, msg...))
		return
	}
	actual := strings.Join(vals, ", ")
	if strings.Contains(actual, expected) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is not in header '%s' (`%s`).", expected, header, actual), false, msg...))
	}
}

// AssertContentType asserts that the response Content-Type (without parameters)
// matches typeName (which may be a full MIME type or an alias like "json").
func (it *IntegrationTest) AssertContentType(typeName string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	expected := typeName
	if !strings.Contains(typeName, "/") {
		if resolved, ok := cakehttp.MimeType(typeName); ok {
			expected = resolved
		}
	}
	actual := it.response.Type()
	if actual != expected {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is set as the Content-Type (`%s`).", expected, actual), false, msg...))
	}
}

func (it *IntegrationTest) responseCookie(name string) *http.Cookie {
	if it.response == nil {
		return nil
	}
	if c := it.response.Cookie(name); c != nil {
		return c
	}
	raw := it.response.Header().Values("Set-Cookie")
	if len(raw) == 0 {
		return nil
	}
	dummy := &http.Response{Header: http.Header{"Set-Cookie": raw}}
	for _, c := range dummy.Cookies() {
		if strings.EqualFold(c.Name, name) {
			if dec, err := url.PathUnescape(c.Value); err == nil {
				c.Value = dec
			}
			return c
		}
	}
	return nil
}

// AssertCookie asserts that response cookie name is set and equals expected.
func (it *IntegrationTest) AssertCookie(expected, name string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	c := it.responseCookie(name)
	if c == nil || c.Value == "" {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' cookie is set.", name), false, msg...))
		return
	}
	if c.Value != expected {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is in cookie '%s'.", expected, name), false, msg...))
	}
}

// AssertCookieIsSet asserts that response cookie name is set with a non-empty value.
func (it *IntegrationTest) AssertCookieIsSet(name string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	c := it.responseCookie(name)
	if c == nil || c.Value == "" {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' cookie is set.", name), false, msg...))
	}
}

// AssertCookieNotSet asserts that response cookie name is not set (or empty).
func (it *IntegrationTest) AssertCookieNotSet(name string, msg ...string) {
	it.t.Helper()
	if !it.requireResponse("content", msg...) {
		return
	}
	c := it.responseCookie(name)
	if c != nil && c.Value != "" {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' cookie is not set.", name), false, msg...))
	}
}

// AssertCookieEncrypted asserts that response cookie name is set and decrypts
// under key (or default key/salt) to expected.
func (it *IntegrationTest) AssertCookieEncrypted(expected any, name string, key ...[]byte) {
	it.t.Helper()
	if !it.requireResponse("content") {
		return
	}
	c := it.responseCookie(name)
	if c == nil || c.Value == "" {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' cookie is set.", name), false))
		return
	}
	decKey, err := it.resolveCookieKey(key...)
	if err != nil {
		it.t.Errorf("Failed resolving cookie encryption key: %v", err)
		return
	}
	plain, err := utility.DecryptCookie(c.Value, decKey)
	if err != nil {
		it.t.Errorf("Failed decrypting cookie '%s': %v", name, err)
		return
	}
	expStr, ok := expected.(string)
	if ok {
		if plain != expStr {
			it.t.Errorf("Failed asserting that '%s' is encrypted in cookie '%s'.", expStr, name)
		}
		return
	}
	exploded := utility.ExplodeCookieValue(plain)
	if !reflect.DeepEqual(exploded, expected) {
		it.t.Errorf("Failed asserting that '%v' is encrypted in cookie '%s'.", expected, name)
	}
}

// AssertSession asserts that the session value at dot-path equals expected.
func (it *IntegrationTest) AssertSession(expected any, path string, msg ...string) {
	it.t.Helper()
	if !it.hasSession {
		it.t.Errorf("%s", it.verboseMsg("There is no stored session data. Perhaps you need to run a request?", false, msg...))
		return
	}
	actual := cakehash.Get(it.sessionSnapshot, path, nil)
	if !reflect.DeepEqual(actual, expected) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%v' is in session path '%s' (got '%v').", expected, path, actual), false, msg...))
	}
}

// AssertSessionHasKey asserts that dot-path exists in the session.
func (it *IntegrationTest) AssertSessionHasKey(path string, msg ...string) {
	it.t.Helper()
	if !it.hasSession {
		it.t.Errorf("%s", it.verboseMsg("There is no stored session data. Perhaps you need to run a request?", false, msg...))
		return
	}
	if !cakehash.Check(it.sessionSnapshot, path) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is a path present in the session.", path), false, msg...))
	}
}

// AssertSessionNotHasKey asserts that dot-path does not exist in the session.
func (it *IntegrationTest) AssertSessionNotHasKey(path string, msg ...string) {
	it.t.Helper()
	if !it.hasSession {
		it.t.Errorf("%s", it.verboseMsg("There is no stored session data. Perhaps you need to run a request?", false, msg...))
		return
	}
	if cakehash.Check(it.sessionSnapshot, path) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' is not a path present in the session.", path), false, msg...))
	}
}

func (it *IntegrationTest) flashEntries(key string) ([]map[string]any, bool) {
	if !it.hasSession {
		return nil, false
	}
	raw := cakehash.Get(it.sessionSnapshot, "Flash."+key, nil)
	if raw == nil {
		return nil, true
	}
	switch list := raw.(type) {
	case []any:
		out := make([]map[string]any, 0, len(list))
		for _, item := range list {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out, true
	case []map[string]any:
		return list, true
	case []cakehttp.FlashEntry:
		out := make([]map[string]any, 0, len(list))
		for _, e := range list {
			out = append(out, map[string]any{
				"message": e.Message,
				"key":     e.Key,
				"element": e.Element,
				"params":  e.Params,
			})
		}
		return out, true
	default:
		return nil, true
	}
}

const noFlashSessionMsg = "There is no stored session data. Perhaps you need to run a request? Additionally, ensure `EnableRetainFlashMessages()` has been enabled for the test."

// AssertFlashMessage asserts that a flash message under key (default "flash")
// equals expected.
func (it *IntegrationTest) AssertFlashMessage(expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(nil, "message", expected, k, false, false)
}

// AssertFlashMessageAt asserts that the flash message at index at under key
// (default "flash") equals expected.
func (it *IntegrationTest) AssertFlashMessageAt(at int, expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(&at, "message", expected, k, false, false)
}

// AssertFlashMessageContains asserts that a flash message under key (default
// "flash") contains expected.
func (it *IntegrationTest) AssertFlashMessageContains(expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(nil, "message", expected, k, true, false)
}

// AssertFlashMessageContainsIgnoreCase asserts that a flash message under key
// (default "flash") contains expected case-insensitively.
func (it *IntegrationTest) AssertFlashMessageContainsIgnoreCase(expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(nil, "message", expected, k, true, true)
}

// AssertFlashMessageContainsAt asserts that the flash message at index at
// under key (default "flash") contains expected.
func (it *IntegrationTest) AssertFlashMessageContainsAt(at int, expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(&at, "message", expected, k, true, false)
}

// AssertFlashMessageContainsAtIgnoreCase asserts that the flash message at
// index at under key (default "flash") contains expected case-insensitively.
func (it *IntegrationTest) AssertFlashMessageContainsAtIgnoreCase(at int, expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(&at, "message", expected, k, true, true)
}

// AssertFlashElement asserts that a flash message under key (default "flash")
// has element equal to expected.
func (it *IntegrationTest) AssertFlashElement(expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(nil, "element", expected, k, false, false)
}

// AssertFlashElementAt asserts that the flash message at index at under key
// (default "flash") has element equal to expected.
func (it *IntegrationTest) AssertFlashElementAt(at int, expected string, key ...string) {
	it.t.Helper()
	k := "flash"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	it.assertFlashField(&at, "element", expected, k, false, false)
}

// AssertNoFlashMessage asserts that no flash messages are stored under key
// (or under any key when key is omitted).
func (it *IntegrationTest) AssertNoFlashMessage(key ...string) {
	it.t.Helper()
	if !it.hasSession {
		return
	}
	if len(key) > 0 && key[0] != "" {
		entries, _ := it.flashEntries(key[0])
		if len(entries) > 0 {
			it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that no flash messages exist for key '%s'.", key[0]), false))
		}
		return
	}
	if raw := cakehash.Get(it.sessionSnapshot, "Flash", nil); raw != nil {
		if m, ok := raw.(map[string]any); ok && len(m) > 0 {
			for k, v := range m {
				if list, ok := v.([]any); ok && len(list) > 0 {
					it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that no flash messages exist (found key '%s').", k), false))
					return
				}
			}
		}
	}
}

func (it *IntegrationTest) assertFlashField(at *int, field, expected, key string, contains, ignoreCase bool) {
	it.t.Helper()
	entries, hasSess := it.flashEntries(key)
	if !hasSess {
		it.t.Errorf("%s", it.verboseMsg(noFlashSessionMsg, false))
		return
	}
	check := func(entry map[string]any) bool {
		val, _ := entry[field].(string)
		if contains {
			if ignoreCase {
				return strings.Contains(strings.ToLower(val), strings.ToLower(expected))
			}
			return strings.Contains(val, expected)
		}
		return val == expected
	}
	if at != nil {
		if *at >= 0 && *at < len(entries) && check(entries[*at]) {
			return
		}
		verb := "is in"
		if contains {
			verb = "contains in"
		}
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' %s '%s' %s #%d.", expected, verb, key, field, *at), false))
		return
	}
	for _, entry := range entries {
		if check(entry) {
			return
		}
	}
	verb := "is in"
	if contains {
		verb = "contains in"
	}
	it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' %s '%s' %s.", expected, verb, key, field), false))
}

// AssertTemplate asserts that the rendered template name contains expected.
func (it *IntegrationTest) AssertTemplate(expected string, msg ...string) {
	it.t.Helper()
	if !strings.Contains(it.viewName, expected) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' equals template file `%s`.", expected, it.viewName), false, msg...))
	}
}

// AssertLayout asserts that the rendered layout name contains expected.
func (it *IntegrationTest) AssertLayout(expected string, msg ...string) {
	it.t.Helper()
	if !strings.Contains(it.layoutName, expected) {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' equals layout file `%s`.", expected, it.layoutName), false, msg...))
	}
}

// AssertFileResponse asserts that the response sent the file at expectedPath
// and closes any open file handle so callers can unlink temporary files.
func (it *IntegrationTest) AssertFileResponse(expectedPath string, msg ...string) {
	it.t.Helper()
	defer func() {
		if it.fileCloser != nil {
			_ = it.fileCloser.Close()
			it.fileCloser = nil
		}
		if it.response != nil {
			_ = it.response.Close()
		}
	}()
	if !it.requireResponse("content", msg...) {
		return
	}
	if it.filePath == "" {
		it.t.Errorf("%s", it.verboseMsg("Failed asserting that file was sent.", false, msg...))
		return
	}
	if it.filePath != expectedPath {
		it.t.Errorf("%s", it.verboseMsg(fmt.Sprintf("Failed asserting that '%s' file was sent (got `%s`).", expectedPath, it.filePath), false, msg...))
	}
}
