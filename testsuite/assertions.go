package testsuite

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

func formatMsg(base string, msg ...string) string {
	extra := strings.TrimSpace(strings.Join(msg, " "))
	if extra == "" {
		return base
	}
	return extra + "\n" + base
}

func normalizeLineEndings(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

// AssertTextEquals asserts that expected and result are equal after normalizing
// CRLF and CR line endings to LF.
func AssertTextEquals(t testing.TB, expected, result string, msg ...string) {
	t.Helper()
	exp := normalizeLineEndings(expected)
	res := normalizeLineEndings(result)
	if exp != res {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that two strings are equal.\nexpected: %q\nactual:   %q", exp, res), msg...))
	}
}

// AssertTextNotEquals asserts that expected and result differ after normalizing
// line endings to LF.
func AssertTextNotEquals(t testing.TB, expected, result string, msg ...string) {
	t.Helper()
	exp := normalizeLineEndings(expected)
	res := normalizeLineEndings(result)
	if exp == res {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q is not equal to %q.", res, exp), msg...))
	}
}

// AssertTextStartsWith asserts that str starts with non-empty prefix after
// normalizing line endings.
func AssertTextStartsWith(t testing.TB, prefix, str string, msg ...string) {
	t.Helper()
	p := normalizeLineEndings(prefix)
	s := normalizeLineEndings(str)
	if p == "" {
		t.Errorf("%s", formatMsg("Failed asserting that prefix is not empty.", msg...))
		return
	}
	if !strings.HasPrefix(s, p) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q starts with %q.", s, p), msg...))
	}
}

// AssertTextStartsNotWith asserts that str does not start with non-empty prefix
// after normalizing line endings.
func AssertTextStartsNotWith(t testing.TB, prefix, str string, msg ...string) {
	t.Helper()
	p := normalizeLineEndings(prefix)
	s := normalizeLineEndings(str)
	if p == "" {
		t.Errorf("%s", formatMsg("Failed asserting that prefix is not empty.", msg...))
		return
	}
	if strings.HasPrefix(s, p) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q does not start with %q.", s, p), msg...))
	}
}

// AssertTextEndsWith asserts that str ends with non-empty suffix after
// normalizing line endings.
func AssertTextEndsWith(t testing.TB, suffix, str string, msg ...string) {
	t.Helper()
	suf := normalizeLineEndings(suffix)
	s := normalizeLineEndings(str)
	if suf == "" {
		t.Errorf("%s", formatMsg("Failed asserting that suffix is not empty.", msg...))
		return
	}
	if !strings.HasSuffix(s, suf) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q ends with %q.", s, suf), msg...))
	}
}

// AssertTextEndsNotWith asserts that str does not end with non-empty suffix
// after normalizing line endings.
func AssertTextEndsNotWith(t testing.TB, suffix, str string, msg ...string) {
	t.Helper()
	suf := normalizeLineEndings(suffix)
	s := normalizeLineEndings(str)
	if suf == "" {
		t.Errorf("%s", formatMsg("Failed asserting that suffix is not empty.", msg...))
		return
	}
	if strings.HasSuffix(s, suf) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q does not end with %q.", s, suf), msg...))
	}
}

// AssertTextContains asserts that haystack contains needle after normalizing
// line endings.
func AssertTextContains(t testing.TB, needle, haystack string, msg ...string) {
	t.Helper()
	n := normalizeLineEndings(needle)
	h := normalizeLineEndings(haystack)
	if !strings.Contains(h, n) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q contains %q.", h, n), msg...))
	}
}

// AssertTextContainsIgnoreCase asserts that haystack contains needle
// case-insensitively after normalizing line endings.
func AssertTextContainsIgnoreCase(t testing.TB, needle, haystack string, msg ...string) {
	t.Helper()
	n := strings.ToLower(normalizeLineEndings(needle))
	h := strings.ToLower(normalizeLineEndings(haystack))
	if !strings.Contains(h, n) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q contains %q (case-insensitive).", haystack, needle), msg...))
	}
}

// AssertTextNotContains asserts that haystack does not contain needle after
// normalizing line endings.
func AssertTextNotContains(t testing.TB, needle, haystack string, msg ...string) {
	t.Helper()
	n := normalizeLineEndings(needle)
	h := normalizeLineEndings(haystack)
	if strings.Contains(h, n) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q does not contain %q.", h, n), msg...))
	}
}

// AssertTextNotContainsIgnoreCase asserts that haystack does not contain needle
// case-insensitively after normalizing line endings.
func AssertTextNotContainsIgnoreCase(t testing.TB, needle, haystack string, msg ...string) {
	t.Helper()
	n := strings.ToLower(normalizeLineEndings(needle))
	h := strings.ToLower(normalizeLineEndings(haystack))
	if strings.Contains(h, n) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %q does not contain %q (case-insensitive).", haystack, needle), msg...))
	}
}

// AssertWithinRange asserts that result is within margin of expected
// (expected <= result+margin && expected >= result-margin).
func AssertWithinRange(t testing.TB, expected, result, margin float64, msg ...string) {
	t.Helper()
	upper := result + margin
	lower := result - margin
	if math.IsNaN(expected) || math.IsNaN(result) || math.IsNaN(margin) || !(expected <= upper && expected >= lower) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %v is within %v of %v.", result, margin, expected), msg...))
	}
}

// AssertNotWithinRange asserts that result is outside margin of expected
// (expected > result+margin || expected < result-margin).
func AssertNotWithinRange(t testing.TB, expected, result, margin float64, msg ...string) {
	t.Helper()
	upper := result + margin
	lower := result - margin
	if !(expected > upper || expected < lower) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %v is not within %v of %v.", result, margin, expected), msg...))
	}
}

// AssertPathEquals asserts that two filesystem paths are equal after
// normalizing path separators to forward slashes.
func AssertPathEquals(t testing.TB, expected, result string, msg ...string) {
	t.Helper()
	exp := strings.ReplaceAll(filepath.ToSlash(expected), `\`, "/")
	res := strings.ReplaceAll(filepath.ToSlash(result), `\`, "/")
	if exp != res {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that path %q equals %q.", res, exp), msg...))
	}
}

// AssertEqualsSQL asserts that actual SQL equals expected after stripping
// identifier quote characters (` " [ ]).
func AssertEqualsSQL(t testing.TB, expected, actual string, msg ...string) {
	t.Helper()
	stripped := strings.NewReplacer("`", "", `"`, "", "[", "", "]", "").Replace(actual)
	if expected != stripped {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that SQL %q equals %q.", stripped, expected), msg...))
	}
}

// AssertRegExpSQL asserts that actual SQL matches pattern where < and > stand
// for opening and closing identifier quote characters.
func AssertRegExpSQL(t testing.TB, pattern, actual string, optional bool, msg ...string) {
	t.Helper()
	openQuote := "[`\"\\[]"
	closeQuote := "[`\"\\]]"
	if optional {
		openQuote += "?"
		closeQuote += "?"
	}
	reStr := strings.NewReplacer("<", openQuote, ">", closeQuote).Replace(pattern)
	re, err := regexp.Compile(reStr)
	if err != nil {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Invalid SQL regexp %q: %v", reStr, err), msg...))
		return
	}
	if !re.MatchString(actual) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that SQL %q matches pattern %q.", actual, reStr), msg...))
	}
}

// StringCompare compares string outputs against golden fixture files, porting
// CakePHP's StringCompareTrait.
type StringCompare struct {
	// BasePath is prepended when a relative comparison file path does not exist directly.
	BasePath string
	// UpdateComparisons overwrites comparison files instead of failing when true.
	UpdateComparisons bool
}

// NewStringCompare returns a StringCompare rooted at basePath. If
// UPDATE_TEST_COMPARISON_FILES is non-empty in the environment,
// UpdateComparisons is enabled.
func NewStringCompare(basePath string) *StringCompare {
	return &StringCompare{
		BasePath:          basePath,
		UpdateComparisons: os.Getenv("UPDATE_TEST_COMPARISON_FILES") != "",
	}
}

// AssertSameAsFile compares result against the contents of the file at path
// (falling back to filepath.Join(BasePath, path) when path does not exist).
func (sc *StringCompare) AssertSameAsFile(t testing.TB, path, result string) {
	t.Helper()
	target := path
	if _, err := os.Stat(target); err != nil && sc.BasePath != "" {
		target = filepath.Join(sc.BasePath, path)
	}
	if sc.UpdateComparisons {
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			t.Errorf("Failed creating directory for comparison file %q: %v", target, err)
			return
		}
		if err := os.WriteFile(target, []byte(result), 0o600); err != nil {
			t.Errorf("Failed updating comparison file %q: %v", target, err)
			return
		}
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Errorf("Failed reading comparison file %q: %v", target, err)
		return
	}
	AssertTextEquals(t, string(data), result, "Content does not match file "+target)
}

// AssertTextEquals delegates to package-level AssertTextEquals.
func (sc *StringCompare) AssertTextEquals(t testing.TB, expected, result string, msg ...string) {
	t.Helper()
	AssertTextEquals(t, expected, result, msg...)
}

// AssertTextNotEquals delegates to package-level AssertTextNotEquals.
func (sc *StringCompare) AssertTextNotEquals(t testing.TB, expected, result string, msg ...string) {
	t.Helper()
	AssertTextNotEquals(t, expected, result, msg...)
}

// HTMLAttr represents a single expected attribute for AssertHtml.
// If PresentOnly is true, the attribute is matched for presence with any value;
// if Name is empty, Value is matched as a raw regex against the attribute list.
type HTMLAttr struct {
	Name        string
	Value       any
	PresentOnly bool
}

// HTMLTag represents an expected opening tag with ordered attributes for AssertHtml.
type HTMLTag struct {
	Tag   string
	Attrs []HTMLAttr
}

var (
	htmlCloseTagRe = regexp.MustCompile(`^\*?/`)
	htmlPregRe     = regexp.MustCompile(`(?i)^preg:/(.+)/$`)
)

type htmlRegexItem struct {
	pattern     string
	description string
	attrs       []htmlAttrItem
}

type htmlAttrItem struct {
	pattern     string
	description string
}

// AssertHtml asserts that html matches the sequence of tag, attribute, text,
// and regex expectations in expected, porting CakePHP's TestCase::assertHtml.
//
// Each entry in expected may be:
//   - string: literal text, "<tag" (opening tag without attributes), "/tag"
//     (closing tag), "*/tag" (any content up to closing tag), or "preg:/re/".
//   - HTMLTag: opening tag with ordered HTMLAttr expectations.
//   - map[string]any: single-entry map of tag name to attribute expectations
//     (true / nil for no attributes, map[string]any for key=value pairs,
//     []string / []any for presence-only attributes or preg:/re/ patterns, or
//     []HTMLAttr).
//   - numeric scalar (int, int64, float64, etc.): formatted with fmt.Sprint.
func AssertHtml(t testing.TB, expected []any, html string) bool {
	t.Helper()
	items, err := compileHTMLItems(expected)
	if err != nil {
		t.Errorf("AssertHtml invalid expectation: %v", err)
		return false
	}

	remaining := html
	for idx, item := range items {
		if len(item.attrs) > 0 {
			next, failMsg, attrErr := matchHTMLAttributes(item.attrs, remaining)
			if attrErr != nil {
				t.Errorf("%v", attrErr)
				return false
			}
			if failMsg != "" {
				t.Errorf("%s", failMsg)
				return false
			}
			remaining = next
			continue
		}
		re, err := regexp.Compile("(?s)^" + item.pattern)
		if err != nil {
			t.Errorf("Item #%d / regex #%d invalid pattern %q: %v", idx+1, idx, item.pattern, err)
			return false
		}
		loc := re.FindStringIndex(remaining)
		if loc == nil {
			t.Errorf("Item #%d / regex #%d failed: %s\nremaining: %q", idx+1, idx, item.description, remaining)
			return false
		}
		remaining = remaining[loc[1]:]
	}
	return true
}

func compileHTMLItems(expected []any) ([]htmlRegexItem, error) {
	var items []htmlRegexItem
	for _, raw := range expected {
		switch v := raw.(type) {
		case HTMLTag:
			items = append(items, compileHTMLTag(v.Tag, v.Attrs)...)
		case map[string]any:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, tag := range keys {
				attrs, err := normalizeHTMLAttrs(v[tag])
				if err != nil {
					return nil, err
				}
				items = append(items, compileHTMLTag(tag, attrs)...)
			}
		default:
			s := fmt.Sprint(v)
			if strings.HasPrefix(s, "<") {
				tag := strings.TrimPrefix(s, "<")
				items = append(items, compileHTMLTag(tag, nil)...)
			} else if s != "//" && htmlCloseTagRe.MatchString(s) {
				prefix := ""
				descPrefix := ""
				tag := s
				if strings.HasPrefix(tag, "*/") {
					prefix = ".*?"
					descPrefix = "Anything, "
					tag = strings.TrimPrefix(tag, "*/")
				} else {
					tag = strings.TrimPrefix(tag, "/")
				}
				items = append(items, htmlRegexItem{
					pattern:     prefix + `\s*<\s*/\s*` + regexp.QuoteMeta(tag) + `\s*>[\n\r]*`,
					description: fmt.Sprintf("%sClose %s tag", descPrefix, tag),
				})
			} else if m := htmlPregRe.FindStringSubmatch(s); m != nil {
				items = append(items, htmlRegexItem{
					pattern:     m[1],
					description: fmt.Sprintf("Regex matches `%s`", m[1]),
				})
			} else {
				items = append(items, htmlRegexItem{
					pattern:     `\s*` + regexp.QuoteMeta(s),
					description: fmt.Sprintf("Text equals `%s`", s),
				})
			}
		}
	}
	return items, nil
}

func normalizeHTMLAttrs(raw any) ([]HTMLAttr, error) {
	switch a := raw.(type) {
	case nil, bool:
		return nil, nil
	case []HTMLAttr:
		return a, nil
	case []string:
		out := make([]HTMLAttr, len(a))
		for i, s := range a {
			if htmlPregRe.MatchString(s) {
				out[i] = HTMLAttr{Value: s}
			} else {
				out[i] = HTMLAttr{Name: s, PresentOnly: true}
			}
		}
		return out, nil
	case []any:
		out := make([]HTMLAttr, 0, len(a))
		for _, elem := range a {
			switch e := elem.(type) {
			case HTMLAttr:
				out = append(out, e)
			case string:
				if htmlPregRe.MatchString(e) {
					out = append(out, HTMLAttr{Value: e})
				} else {
					out = append(out, HTMLAttr{Name: e, PresentOnly: true})
				}
			default:
				out = append(out, HTMLAttr{Name: fmt.Sprint(e), PresentOnly: true})
			}
		}
		return out, nil
	case map[string]any:
		keys := make([]string, 0, len(a))
		for k := range a {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]HTMLAttr, 0, len(keys))
		for _, k := range keys {
			out = append(out, HTMLAttr{Name: k, Value: a[k]})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported attribute specification type %T", raw)
	}
}

func compileHTMLTag(tag string, attrs []HTMLAttr) []htmlRegexItem {
	items := []htmlRegexItem{{
		pattern:     `\s*<` + regexp.QuoteMeta(tag),
		description: fmt.Sprintf("Open %s tag", tag),
	}}
	if len(attrs) > 0 {
		var compiled []htmlAttrItem
		for _, attr := range attrs {
			if attr.Name == "" {
				s := fmt.Sprint(attr.Value)
				if m := htmlPregRe.FindStringSubmatch(s); m != nil {
					compiled = append(compiled, htmlAttrItem{
						pattern:     m[1],
						description: fmt.Sprintf("Regex `%s` matches", m[1]),
					})
				} else {
					compiled = append(compiled, htmlAttrItem{
						pattern:     `\s+` + regexp.QuoteMeta(s) + `=["'].+?["']`,
						description: fmt.Sprintf("Attribute `%s` present", s),
					})
				}
				continue
			}
			if attr.PresentOnly {
				compiled = append(compiled, htmlAttrItem{
					pattern:     `\s+` + regexp.QuoteMeta(attr.Name) + `=["'].+?["']`,
					description: fmt.Sprintf("Attribute `%s` present", attr.Name),
				})
				continue
			}
			valStr := fmt.Sprint(attr.Value)
			if m := htmlPregRe.FindStringSubmatch(valStr); m != nil {
				pat := m[1]
				quoted := `["']?`
				if strings.Contains(pat, ".*") || strings.Contains(pat, ".+") {
					pat = strings.ReplaceAll(pat, ".*", ".*?")
					pat = strings.ReplaceAll(pat, ".+", ".+?")
					quoted = `["']`
				}
				compiled = append(compiled, htmlAttrItem{
					pattern:     `\s+` + regexp.QuoteMeta(attr.Name) + `=` + quoted + pat + quoted,
					description: fmt.Sprintf("Attribute `%s` matches `%s`", attr.Name, valStr),
				})
			} else {
				compiled = append(compiled, htmlAttrItem{
					pattern:     `\s+` + regexp.QuoteMeta(attr.Name) + `=["']` + regexp.QuoteMeta(valStr) + `["']`,
					description: fmt.Sprintf("Attribute `%s` == `%s`", attr.Name, valStr),
				})
			}
		}
		items = append(items, htmlRegexItem{attrs: compiled})
	}
	items = append(items, htmlRegexItem{
		pattern:     `\s*/?\s*>[\n\r]*`,
		description: fmt.Sprintf("End %s tag", tag),
	})
	return items
}

func matchHTMLAttributes(attrs []htmlAttrItem, remaining string) (string, string, error) {
	pending := append([]htmlAttrItem(nil), attrs...)
	for len(pending) > 0 {
		matched := false
		var lastDesc string
		for i, a := range pending {
			lastDesc = a.description
			re, err := regexp.Compile("(?s)^" + a.pattern)
			if err != nil {
				return "", "", fmt.Errorf("invalid attribute regex %q: %w", a.pattern, err)
			}
			if loc := re.FindStringIndex(remaining); loc != nil {
				remaining = remaining[loc[1]:]
				pending = append(pending[:i], pending[i+1:]...)
				matched = true
				break
			}
		}
		if !matched {
			return "", fmt.Sprintf("Attribute did not match. Was expecting %s", lastDesc), nil
		}
	}
	return remaining, "", nil
}

// EventFired checks whether an event was recorded on an event.Manager, porting
// CakePHP's TestSuite\Constraint\EventFired.
type EventFired struct {
	manager *event.Manager
}

// NewEventFired constructs an EventFired matcher for manager. It returns an
// error if manager is not tracking events (EventList() == nil).
func NewEventFired(manager *event.Manager) (*EventFired, error) {
	if manager == nil {
		manager = event.Instance()
	}
	if manager.EventList() == nil {
		return nil, fmt.Errorf("%w: the event manager you are asserting against is not configured to track events", ErrTestSuite)
	}
	return &EventFired{manager: manager}, nil
}

// Matches reports whether an event with name was recorded in the event list.
func (e *EventFired) Matches(name string) bool {
	list := e.manager.EventList()
	if list == nil {
		return false
	}
	return list.HasEvent(name)
}

// String returns the human-readable assertion description.
func (e *EventFired) String() string {
	return "was fired"
}

// EventFiredWith checks whether an event was fired exactly once with a given
// data key and value, porting CakePHP's TestSuite\Constraint\EventFiredWith.
type EventFiredWith struct {
	manager   *event.Manager
	dataKey   string
	dataValue any
}

// NewEventFiredWith constructs an EventFiredWith matcher for manager. It
// returns an error if manager is not tracking events (EventList() == nil).
func NewEventFiredWith(manager *event.Manager, dataKey string, dataValue any) (*EventFiredWith, error) {
	if manager == nil {
		manager = event.Instance()
	}
	if manager.EventList() == nil {
		return nil, fmt.Errorf("%w: the event manager you are asserting against is not configured to track events", ErrTestSuite)
	}
	return &EventFiredWith{
		manager:   manager,
		dataKey:   dataKey,
		dataValue: dataValue,
	}, nil
}

// Matches reports whether name was fired once with dataKey strictly equal to
// dataValue. It returns an error if the event was fired more than once.
func (e *EventFiredWith) Matches(name string) (bool, error) {
	list := e.manager.EventList()
	if list == nil {
		return false, nil
	}
	var matching []*event.Event
	for _, ev := range list.Events() {
		if ev.Name() == name {
			matching = append(matching, ev)
		}
	}
	if len(matching) == 0 {
		return false, nil
	}
	if len(matching) > 1 {
		return false, fmt.Errorf("%w: Event `%s` was fired %d times, cannot make data assertion", ErrTestSuite, name, len(matching))
	}
	data := matching[0].AllData()
	val, exists := data[e.dataKey]
	if !exists {
		return false, nil
	}
	return strictValueEquals(val, e.dataValue), nil
}

// String returns the human-readable assertion description matching CakePHP's
// EventFiredWith::toString().
func (e *EventFiredWith) String() string {
	encoded, err := json.Marshal(e.dataValue)
	if err != nil {
		encoded = []byte(fmt.Sprint(e.dataValue))
	}
	return fmt.Sprintf("was fired with `%s` matching `%s`", e.dataKey, string(encoded))
}

func strictValueEquals(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Type() != vb.Type() {
		return false
	}
	if va.Kind() == reflect.Pointer {
		return va.Pointer() == vb.Pointer()
	}
	return reflect.DeepEqual(a, b)
}

// AssertEventFired asserts that an event with name was fired on manager
// (defaulting to event.Instance() when nil).
func AssertEventFired(t testing.TB, name string, manager *event.Manager, msg ...string) {
	t.Helper()
	ef, err := NewEventFired(manager)
	if err != nil {
		t.Errorf("%s", formatMsg(err.Error(), msg...))
		return
	}
	if !ef.Matches(name) {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%s' %s.", name, ef.String()), msg...))
	}
}

// AssertEventFiredWith asserts that an event with name was fired once on
// manager (defaulting to event.Instance() when nil) with dataKey equal to
// dataValue.
func AssertEventFiredWith(t testing.TB, name, dataKey string, dataValue any, manager *event.Manager, msg ...string) {
	t.Helper()
	ef, err := NewEventFiredWith(manager, dataKey, dataValue)
	if err != nil {
		t.Errorf("%s", formatMsg(err.Error(), msg...))
		return
	}
	ok, err := ef.Matches(name)
	if err != nil {
		t.Errorf("%s", formatMsg(err.Error(), msg...))
		return
	}
	if !ok {
		t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%s' %s.", name, ef.String()), msg...))
	}
}

// FsFixture creates and cleans up temporary directory trees for filesystem
// tests, porting CakePHP's TestSuite\FsFixture.
type FsFixture struct {
	baseDir string
}

// NewFsFixture returns a FsFixture rooted at baseDir (or a process-scoped temp
// directory when omitted).
func NewFsFixture(baseDir ...string) *FsFixture {
	dir := ""
	if len(baseDir) > 0 && baseDir[0] != "" {
		dir = baseDir[0]
	} else {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("gocake-fs-%d", os.Getpid()))
	}
	return &FsFixture{baseDir: dir}
}

// Path returns the absolute path to a named fixture entry inside the base
// directory.
func (f *FsFixture) Path(name string) string {
	return filepath.Join(f.baseDir, filepath.FromSlash(name))
}

// Setup recreates rootDirName under the base directory, populates structure
// (nested map[string]any values are subdirectories; string values are file
// contents), and returns the created root directory path.
func (f *FsFixture) Setup(rootDirName string, structure map[string]any) (string, error) {
	root := f.Path(rootDirName)
	if err := os.RemoveAll(root); err != nil {
		return "", err
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return "", err
	}
	if err := f.Create(structure, root); err != nil {
		return "", err
	}
	return root, nil
}

// Create populates nested directories and files inside parent.
func (f *FsFixture) Create(structure map[string]any, parent string) error {
	for name, val := range structure {
		target := filepath.Join(parent, name)
		switch v := val.(type) {
		case map[string]any:
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
			if err := f.Create(v, target); err != nil {
				return err
			}
		case string:
			if err := os.WriteFile(target, []byte(v), 0o600); err != nil {
				return err
			}
		case []byte:
			if err := os.WriteFile(target, v, 0o600); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: unsupported FsFixture entry %q of type %T", ErrInvalidFixture, name, val)
		}
	}
	return nil
}

// TearDown removes the fixture base directory and all of its contents.
func (f *FsFixture) TearDown() error {
	return os.RemoveAll(f.baseDir)
}

// BackupConfig snapshots cfg (defaulting to core.AppConfig()) and registers a
// t.Cleanup callback to restore it after the test completes, porting
// TestCase's Configure backup.
func BackupConfig(t testing.TB, cfg ...*core.Configure) map[string]any {
	t.Helper()
	target := core.AppConfig()
	if len(cfg) > 0 && cfg[0] != nil {
		target = cfg[0]
	}
	snapshot := target.All()
	t.Cleanup(func() {
		target.Clear()
		_ = target.WriteAll(snapshot)
	})
	return snapshot
}

// BackupPlugins snapshots the loaded plugins in collection (defaulting to
// core.AppPlugins()) and registers a t.Cleanup callback to restore the exact
// plugin instances after the test completes.
func BackupPlugins(t testing.TB, plugins ...*core.PluginCollection) []core.Plugin {
	t.Helper()
	target := core.AppPlugins()
	if len(plugins) > 0 && plugins[0] != nil {
		target = plugins[0]
	}
	var before []core.Plugin
	for p := range target.All() {
		before = append(before, p)
	}
	t.Cleanup(func() {
		target.Clear()
		for _, p := range before {
			_ = target.Add(p)
		}
	})
	return before
}
