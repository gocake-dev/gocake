package testsuite_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/testsuite"
)

// TestAssertHtmlWhitespace verifies that AssertHtml tolerates formatting whitespace around and inside HTML tags.
// Ports: TestSuite/AssertHtmlTest::testAssertHtmlWhitespaceAfter, TestSuite/AssertHtmlTest::testAssertHtmlInnerWhitespace
func TestAssertHtmlWhitespace(t *testing.T) {
	html := "\n<div class=\"box\">\n  <p>Hello</p>\n</div>\n"
	expected := []any{
		map[string]any{"div": map[string]any{"class": "box"}},
		"<p", "Hello", "/p",
		"/div",
	}
	if !testsuite.AssertHtml(t, expected, html) {
		t.Fatal("expected whitespace-padded HTML to match")
	}

	nested := "<div>\n\t<div>\n\t\tInner Text\n\t</div>\n</div>"
	nestedExp := []any{"<div", "<div", "Inner Text", "/div", "/div"}
	if !testsuite.AssertHtml(t, nestedExp, nested) {
		t.Fatal("expected indented inner whitespace HTML to match")
	}
}

// TestAssertHtmlQuotingAndRegex verifies single quotes, double quotes, regex patterns, and attribute presence checks.
// Ports: TestSuite/AssertHtmlTest::testAssertHtmlQuotes, TestSuite/AssertHtmlTest::testAssertHtmlQuoting
func TestAssertHtmlQuotingAndRegex(t *testing.T) {
	html := `<a href="/posts/view.html" class='active' data-id="42">Read</a>`
	expected := []any{
		map[string]any{
			"a": []testsuite.HTMLAttr{
				{Name: "href", Value: `preg:/.*\.html/`},
				{Name: "class", PresentOnly: true},
				{Name: "data-id", Value: "42"},
			},
		},
		"Read",
		"/a",
	}
	if !testsuite.AssertHtml(t, expected, html) {
		t.Fatal("expected quoted and regex attributes to match")
	}

	singleQuoted := `<input type='text' name="title" />`
	if !testsuite.AssertHtml(t, []any{
		map[string]any{"input": map[string]any{"type": "text", "name": "title"}},
	}, singleQuoted) {
		t.Fatal("expected mixed single/double quotes to match")
	}
}

// TestAssertHtmlRuntimeComplexityAndNumeric verifies order-independent matching of many attributes and numeric expectations.
// Ports: TestSuite/AssertHtmlTest::testAssertHtmlRuntimeComplexity, TestSuite/AssertHtmlTest::testNumericValuesInExpectationForAssertHtml
func TestAssertHtmlRuntimeComplexityAndNumeric(t *testing.T) {
	html := `<input a="1" b="2" c="3" d="4" e="5" f="6" g="7" h="8" />`
	expected := []any{
		testsuite.HTMLTag{
			Tag: "input",
			Attrs: []testsuite.HTMLAttr{
				{Name: "h", Value: 8},
				{Name: "g", Value: 7},
				{Name: "f", Value: 6},
				{Name: "e", Value: 5},
				{Name: "d", Value: 4},
				{Name: "c", Value: 3},
				{Name: "b", Value: 2},
				{Name: "a", Value: 1},
			},
		},
	}
	if !testsuite.AssertHtml(t, expected, html) {
		t.Fatal("expected scrambled 8-attribute self-closing tag to match quickly")
	}

	numHTML := `<span data-count="42">100</span>`
	if !testsuite.AssertHtml(t, []any{
		map[string]any{"span": map[string]any{"data-count": 42}},
		100,
		"/span",
	}, numHTML) {
		t.Fatal("expected numeric text and attribute values to match")
	}
}

// TestAssertHtmlFailureMessages verifies descriptive error messages for invalid attributes and malformed tag keys.
// Ports: TestSuite/AssertHtmlTest::testBadAssertHtmlInvalidAttribute, TestSuite/AssertHtmlTest::testBadAssertHtmlMissingTags
func TestAssertHtmlFailureMessages(t *testing.T) {
	spy := newSpyTB(t)
	testsuite.AssertHtml(spy, []any{
		testsuite.HTMLTag{
			Tag: "a",
			Attrs: []testsuite.HTMLAttr{
				{Name: "hRef", Value: "/test.html"},
				{Name: "clAss", Value: "active"},
			},
		},
	}, `<a href="/test.html" class="active">link</a>`)
	requireFailure(t, spy, "Attribute did not match. Was expecting Attribute `clAss` == `active`")

	spy.reset()
	testsuite.AssertHtml(spy, []any{
		map[string]any{"<a": map[string]any{"href": "/test.html"}},
	}, `<a href="/test.html">link</a>`)
	requireFailure(t, spy, "Item #1 / regex #0 failed: Open <a tag")
}

// TestEventFiredConstraints verifies EventFired and EventFiredWith matchers, data comparison, and duplicate-event errors.
// Ports: TestSuite/Constraint/EventFiredTest::testMatches, TestSuite/Constraint/EventFiredWithTest::testMatches, TestSuite/Constraint/EventFiredWithTest::testMatchesArrayData, TestSuite/Constraint/EventFiredWithTest::testMatchesInvalid
func TestEventFiredConstraints(t *testing.T) {
	em := event.NewManager()
	em.SetEventList(event.NewList())

	type payloadObj struct{ ID int }
	objA := &payloadObj{ID: 1}
	objB := &payloadObj{ID: 1}

	_ = em.Dispatch(context.Background(), event.New("My.event", nil, map[string]any{
		"str": "hello",
		"nil": nil,
		"obj": objA,
		"arr": map[string]any{"one": 1},
	}))
	_ = em.Dispatch(context.Background(), event.New("My.other", nil, nil))
	_ = em.Dispatch(context.Background(), event.New("My.dup", nil, map[string]any{"k": "v"}))
	_ = em.Dispatch(context.Background(), event.New("My.dup", nil, map[string]any{"k": "v"}))

	ef, err := testsuite.NewEventFired(em)
	if err != nil {
		t.Fatalf("NewEventFired: %v", err)
	}
	if !ef.Matches("My.event") || !ef.Matches("My.other") || ef.Matches("My.missing") {
		t.Fatal("EventFired.Matches returned unexpected results")
	}

	efwStr, err := testsuite.NewEventFiredWith(em, "str", "hello")
	if err != nil {
		t.Fatalf("NewEventFiredWith: %v", err)
	}
	if ok, err := efwStr.Matches("My.event"); err != nil || !ok {
		t.Fatalf("expected string data match, got ok=%v err=%v", ok, err)
	}
	if ok, err := efwStr.Matches("My.missing"); err != nil || ok {
		t.Fatalf("expected missing event not to match")
	}

	efwNil, _ := testsuite.NewEventFiredWith(em, "nil", nil)
	if ok, err := efwNil.Matches("My.event"); err != nil || !ok {
		t.Fatalf("expected explicit nil key to match, got ok=%v err=%v", ok, err)
	}
	efwMissingNil, _ := testsuite.NewEventFiredWith(em, "absent", nil)
	if ok, err := efwMissingNil.Matches("My.event"); err != nil || ok {
		t.Fatalf("expected missing key NOT to match nil value")
	}

	efwObj, _ := testsuite.NewEventFiredWith(em, "obj", objA)
	if ok, err := efwObj.Matches("My.event"); err != nil || !ok {
		t.Fatalf("expected identical pointer to match")
	}
	efwObjOther, _ := testsuite.NewEventFiredWith(em, "obj", objB)
	if ok, err := efwObjOther.Matches("My.event"); err != nil || ok {
		t.Fatalf("expected distinct pointer instance NOT to match")
	}

	efwArr, _ := testsuite.NewEventFiredWith(em, "arr", map[string]any{"one": 1})
	if ok, err := efwArr.Matches("My.event"); err != nil || !ok {
		t.Fatalf("expected map data to match")
	}
	wantStr := "was fired with `arr` matching `{\"one\":1}`"
	if got := efwArr.String(); got != wantStr {
		t.Fatalf("String() = %q, want %q", got, wantStr)
	}

	efwDup, _ := testsuite.NewEventFiredWith(em, "k", "v")
	if _, err := efwDup.Matches("My.dup"); err == nil || !strings.Contains(err.Error(), "was fired 2 times") {
		t.Fatalf("expected error for event fired multiple times, got %v", err)
	}
}

// TestAssertEventHelpers verifies AssertEventFired and AssertEventFiredWith including misconfigured event list errors.
// Ports: TestSuite/TestCaseTest::testEventFired, TestSuite/TestCaseTest::testEventFiredMisconfiguredEventList, TestSuite/TestCaseTest::testEventFiredWith, TestSuite/TestCaseTest::testEventFiredWithMisconfiguredEventList
func TestAssertEventHelpers(t *testing.T) {
	untracked := event.NewManager()
	spy := newSpyTB(t)
	testsuite.AssertEventFired(spy, "Any.event", untracked)
	requireFailure(t, spy, "not configured to track events")

	spy.reset()
	testsuite.AssertEventFiredWith(spy, "Any.event", "k", "v", untracked)
	requireFailure(t, spy, "not configured to track events")

	tracked := event.NewManager()
	tracked.SetEventList(event.NewList())
	_ = tracked.Dispatch(context.Background(), event.New("App.started", nil, map[string]any{"mode": "test"}))

	testsuite.AssertEventFired(t, "App.started", tracked)
	testsuite.AssertEventFiredWith(t, "App.started", "mode", "test", tracked)

	spy.reset()
	testsuite.AssertEventFired(spy, "App.stopped", tracked)
	requireFailure(t, spy, "was fired")

	spy.reset()
	testsuite.AssertEventFiredWith(spy, "App.started", "mode", "prod", tracked)
	requireFailure(t, spy, "was fired with `mode`")
}

// TestTextEqualsAndNotEquals verifies CRLF/CR normalization in text equality assertions.
// Ports: TestSuite/TestCaseTest::testAssertTextEquals, TestSuite/TestCaseTest::testAssertTextNotEquals
func TestTextEqualsAndNotEquals(t *testing.T) {
	testsuite.AssertTextEquals(t, "line1\nline2\nline3", "line1\r\nline2\rline3")
	testsuite.AssertTextNotEquals(t, "line1\nline2", "line1\nline3")

	spy := newSpyTB(t)
	testsuite.AssertTextEquals(spy, "a\nb", "a\nc")
	requireFailure(t, spy, "equal")

	spy.reset()
	testsuite.AssertTextNotEquals(spy, "a\nb", "a\r\nb")
	requireFailure(t, spy, "not equal")
}

// TestTextStartsEndsAndContains verifies line-ending normalized prefix, suffix, and substring assertions.
// Ports: TestSuite/TestCaseTest::testAssertTextStartsWith, TestSuite/TestCaseTest::testAssertTextStartsNotWith, TestSuite/TestCaseTest::testAssertTextEndsWith, TestSuite/TestCaseTest::testAssertTextEndsNotWith, TestSuite/TestCaseTest::testAssertTextContains, TestSuite/TestCaseTest::testAssertTextNotContains
func TestTextStartsEndsAndContains(t *testing.T) {
	text := "first\r\nsecond\rthird"
	testsuite.AssertTextStartsWith(t, "first\nsecond", text)
	testsuite.AssertTextStartsNotWith(t, "second", text)
	testsuite.AssertTextEndsWith(t, "second\nthird", text)
	testsuite.AssertTextEndsNotWith(t, "first", text)
	testsuite.AssertTextContains(t, "first\nsecond", text)
	testsuite.AssertTextContainsIgnoreCase(t, "FIRST\nSECOND", text)
	testsuite.AssertTextNotContains(t, "fourth", text)
	testsuite.AssertTextNotContainsIgnoreCase(t, "FOURTH", text)

	spy := newSpyTB(t)
	testsuite.AssertTextStartsWith(spy, "", text)
	requireFailure(t, spy, "not empty")

	spy.reset()
	testsuite.AssertTextEndsWith(spy, "", text)
	requireFailure(t, spy, "not empty")
}

// TestWithinRangeAssertions verifies numeric range boundary checks.
// Ports: TestSuite/TestCaseTest::testAssertWithinRange, TestSuite/TestCaseTest::testAssertNotWithinRange
func TestWithinRangeAssertions(t *testing.T) {
	testsuite.AssertWithinRange(t, 21, 22, 1)
	testsuite.AssertWithinRange(t, 21, 20, 1)
	testsuite.AssertNotWithinRange(t, 21, 23, 1)
	testsuite.AssertNotWithinRange(t, 21, 19, 1)

	spy := newSpyTB(t)
	testsuite.AssertWithinRange(spy, 21, 25, 1)
	requireFailure(t, spy, "within")

	spy.reset()
	testsuite.AssertNotWithinRange(spy, 21, 21.5, 1)
	requireFailure(t, spy, "not within")
}

// TestBackupConfigPluginsAndRoutes verifies state isolation helpers restore configuration and plugins after a test.
// Ports: TestSuite/TestCaseTest::testSetupBackUpValues, TestSuite/TestCaseTest::testPluginsAreRestoredAfterTest, TestSuite/TestCaseTest::testPluginsLoadedBeforeTestAreKept, TestSuite/TestCaseTest::testLoadRoutes
func TestBackupConfigPluginsAndRoutes(t *testing.T) {
	cfg := core.NewConfigure()
	if err := cfg.Write("debug", true); err != nil {
		t.Fatalf("cfg.Write: %v", err)
	}

	spy := newSpyTB(t)
	snap := testsuite.BackupConfig(spy, cfg)
	if snap["debug"] != true {
		t.Fatalf("expected debug in backup snapshot, got %v", snap)
	}
	_ = cfg.Write("debug", false)
	_ = cfg.Write("extra", "temp")
	spy.runCleanups()
	if cfg.Read("debug") != true || cfg.Check("extra") {
		t.Fatalf("expected BackupConfig cleanup to restore state, got %v", cfg.All())
	}

	plugins := core.NewPluginCollection(cfg)
	initial := core.NewBasePlugin(core.PluginOptions{Name: "ExistingPlugin"})
	if err := plugins.Add(initial); err != nil {
		t.Fatalf("Add initial plugin: %v", err)
	}
	spy2 := newSpyTB(t)
	testsuite.BackupPlugins(spy2, plugins)
	added := core.NewBasePlugin(core.PluginOptions{Name: "TempPlugin"})
	if err := plugins.Add(added); err != nil {
		t.Fatalf("Add temp plugin: %v", err)
	}
	spy2.runCleanups()
	if plugins.Has("TempPlugin") {
		t.Fatal("expected TempPlugin to be removed on cleanup")
	}
	got, err := plugins.Get("ExistingPlugin")
	if err != nil || got != initial {
		t.Fatalf("expected pre-existing plugin instance to be preserved, got %v (err %v)", got, err)
	}

	routes := routing.NewRouteCollection()
	rb := routes.CreateRouteBuilder("/")
	rb.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
	if len(routes.Routes()) != 1 {
		t.Fatalf("expected loaded route in collection, got %d", len(routes.Routes()))
	}
}

// TestStringCompareAndMiscAssertions tests golden file comparisons, update mode, path/SQL assertions, and FsFixture.
func TestStringCompareAndMiscAssertions(t *testing.T) {
	dir := t.TempDir()
	golden := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(golden, []byte("hello\r\nworld\n"), 0o600); err != nil {
		t.Fatalf("write golden: %v", err)
	}

	sc := testsuite.NewStringCompare(dir)
	sc.AssertSameAsFile(t, "sample.txt", "hello\nworld\n")
	sc.AssertTextEquals(t, "a\nb", "a\r\nb")
	sc.AssertTextNotEquals(t, "a", "b")

	sc.UpdateComparisons = true
	sc.AssertSameAsFile(t, "updated.txt", "fresh content\n")
	data, err := os.ReadFile(filepath.Join(dir, "updated.txt"))
	if err != nil || string(data) != "fresh content\n" {
		t.Fatalf("expected UpdateComparisons to write golden file, got %q err=%v", string(data), err)
	}

	testsuite.AssertPathEquals(t, "a/b/c", `a\b\c`)
	testsuite.AssertEqualsSQL(t, "SELECT id FROM articles", "SELECT `id` FROM \"articles\"")
	testsuite.AssertRegExpSQL(t, "SELECT <id> FROM <articles>", `SELECT "id" FROM "articles"`, false)
	testsuite.AssertRegExpSQL(t, "SELECT <id> FROM <articles>", "SELECT id FROM articles", true)

	fsFix := testsuite.NewFsFixture(filepath.Join(dir, "fs"))
	root, err := fsFix.Setup("tree", map[string]any{
		"sub": map[string]any{
			"file.txt": "payload",
		},
	})
	if err != nil {
		t.Fatalf("FsFixture.Setup: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "sub", "file.txt"))
	if err != nil || string(got) != "payload" {
		t.Fatalf("FsFixture file mismatch: %q err=%v", string(got), err)
	}
	if err := fsFix.TearDown(); err != nil {
		t.Fatalf("FsFixture.TearDown: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("expected FsFixture.TearDown to remove directory")
	}
}
