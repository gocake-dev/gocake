package viewtest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/view"
)

type stringerObj struct{ s string }

func (o stringerObj) String() string { return o.s }

type nonStringerObj struct{ x int }

// Ports: View/ViewTest::testBlockSet, View/ViewTest::testBlockSetDecimal, View/ViewTest::testBlockSetNull, View/ViewTest::testBlockSetObjectWithToString, View/ViewTest::testBlockSetObjectWithoutToString, View/ViewTest::testBlockDefaultValue
func TestViewBlockSetAndDefaults(t *testing.T) {
	v := view.NewBuilder().Build(nil, nil)

	if err := v.Assign("test", "some content"); err != nil {
		t.Fatal(err)
	}
	if got := v.Fetch("test"); got != "some content" {
		t.Fatalf("Fetch(test) = %q", got)
	}
	if err := v.Assign("dec", 3.14); err != nil || v.Fetch("dec") != "3.14" {
		t.Fatalf("decimal = %q, %v", v.Fetch("dec"), err)
	}
	if err := v.Assign("nilval", nil); err != nil || v.Fetch("nilval") != "" {
		t.Fatalf("nil = %q, %v", v.Fetch("nilval"), err)
	}
	if err := v.Assign("str", stringerObj{"hello"}); err != nil || v.Fetch("str") != "hello" {
		t.Fatalf("stringer = %q, %v", v.Fetch("str"), err)
	}
	if err := v.Assign("bad", nonStringerObj{1}); err == nil {
		t.Fatal("expected error for non-Stringer object")
	}
	if got := v.Fetch("unset", "fallback"); got != "fallback" {
		t.Fatalf("default fetch = %q", got)
	}
}

// Ports: View/ViewTest::testBlockAppend, View/ViewTest::testBlockAppendUndefined, View/ViewTest::testBlockAppendObjectWithoutToString, View/ViewTest::testBlockPrepend, View/ViewTest::testBlockPrependUndefined, View/ViewTest::testBlockPrependObjectWithoutToString
func TestViewBlockAppendAndPrepend(t *testing.T) {
	v := view.NewBuilder().Build(nil, nil)

	_ = v.Assign("a", "first")
	_ = v.Append("a", " second")
	if v.Fetch("a") != "first second" {
		t.Fatalf("Append = %q", v.Fetch("a"))
	}
	_ = v.Append("undef", "new")
	if v.Fetch("undef") != "new" {
		t.Fatalf("Append undef = %q", v.Fetch("undef"))
	}
	if err := v.Append("a", nonStringerObj{}); err == nil {
		t.Fatal("expected error appending non-Stringer")
	}

	_ = v.Assign("p", "second")
	_ = v.Prepend("p", "first ")
	if v.Fetch("p") != "first second" {
		t.Fatalf("Prepend = %q", v.Fetch("p"))
	}
	_ = v.Prepend("pundef", "hello")
	if v.Fetch("pundef") != "hello" {
		t.Fatalf("Prepend undef = %q", v.Fetch("pundef"))
	}
	if err := v.Prepend("p", nonStringerObj{}); err == nil {
		t.Fatal("expected error prepending non-Stringer")
	}
}

// Ports: View/ViewTest::testBlockCapture, View/ViewTest::testBlockCaptureOverwrite, View/ViewTest::testBlockAppendCapture, View/ViewTest::testNestedBlocks, View/ViewTest::testStartBlocksTwice, View/ViewTest::testBlockExist
func TestViewBlockCaptureAndNesting(t *testing.T) {
	v := view.NewBuilder().Build(nil, nil)

	if v.Exists("cap") {
		t.Fatal("Exists before set")
	}
	if err := v.Start("cap"); err != nil {
		t.Fatal(err)
	}
	v.ViewBlock().WriteString("hello")
	v.End()
	if !v.Exists("cap") || v.Fetch("cap") != "hello" {
		t.Fatalf("captured = %q", v.Fetch("cap"))
	}

	// Overwrite capture
	_ = v.Start("cap")
	v.ViewBlock().WriteString("replaced")
	v.End()
	if v.Fetch("cap") != "replaced" {
		t.Fatalf("overwrite = %q", v.Fetch("cap"))
	}

	// Append capture (Append with nil)
	if err := v.Append("cap"); err != nil {
		t.Fatal(err)
	}
	v.ViewBlock().WriteString(" + more")
	v.End()
	if v.Fetch("cap") != "replaced + more" {
		t.Fatalf("append capture = %q", v.Fetch("cap"))
	}

	// Nested capture
	_ = v.Start("outer")
	v.ViewBlock().WriteString("O1 ")
	_ = v.Start("inner")
	v.ViewBlock().WriteString("INNER")
	v.End()
	v.ViewBlock().WriteString("O2")
	v.End()
	if v.Fetch("outer") != "O1 O2" || v.Fetch("inner") != "INNER" {
		t.Fatalf("nested: outer=%q inner=%q", v.Fetch("outer"), v.Fetch("inner"))
	}

	// Starting same block twice errors
	_ = v.Start("dup")
	if err := v.Start("dup"); !errors.Is(err, view.ErrBlockAlreadyOpen) {
		t.Fatalf("start twice err = %v", err)
	}
	v.End()
}

// Ports: View/ViewTest::testBlockReset, View/ViewTest::testBlockResetFunc, View/ViewTest::testBlocks, View/ViewTest::testExceptionOnOpenBlock, View/ViewTest::testBuffersOpenedDuringTemplateEvaluationAreBeingClosed, View/ViewTest::testBuffersOpenedDuringBlockCachingAreBeingClosed
func TestViewBlockResetKeysAndUnclosed(t *testing.T) {
	ctx := context.Background()
	v := view.NewBuilder().Build(nil, nil)
	_ = v.Assign("one", "1")
	_ = v.Assign("two", "2")
	if !slices.Equal(v.Blocks(), []string{"one", "two"}) {
		t.Fatalf("Blocks = %v", v.Blocks())
	}
	v.Reset("one")
	if v.Fetch("one") != "" {
		t.Fatalf("Reset = %q", v.Fetch("one"))
	}
	_ = v.Assign("two", "")
	if v.Fetch("two") != "" {
		t.Fatalf("Assign empty = %q", v.Fetch("two"))
	}

	// Open block left across template boundary errors and cleans buffers.
	tpls := view.NewTemplates(fstest.MapFS{
		"Pages/open_block.html": {Data: []byte(`{{startBlock "sidebar"}}unclosed`)},
		"Pages/fail_block.html": {Data: []byte(`{{startBlock "x"}}{{element "missing_elem"}}`)},
	}, false)
	vOpen := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("open_block").DisableAutoLayout().Build(tpls, nil)
	if _, err := vOpen.Render(ctx); !errors.Is(err, view.ErrUnclosedBlock) {
		t.Fatalf("open block err = %v", err)
	}
	if vOpen.ViewBlock().ActiveCount() != 0 {
		t.Fatal("active blocks not cleaned after open block error")
	}

	vFail := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("fail_block").DisableAutoLayout().Build(tpls, nil)
	if _, err := vFail.Render(ctx); err == nil {
		t.Fatal("expected error from missing element inside block")
	}
	if vFail.ViewBlock().ActiveCount() != 0 {
		t.Fatal("buffers not cleaned on template error")
	}

	// Cache error cleans opened capture buffers.
	_ = cache.Drop("blk_err")
	_ = cache.SetConfig("blk_err", map[string]any{"className": "Array"})
	defer cache.Drop("blk_err")
	_, err := vFail.Cache(ctx, func() (string, error) {
		_ = vFail.Start("temp")
		return "", errors.New("boom")
	}, view.CacheOptions{Key: "k", Config: "blk_err"})
	if err == nil || vFail.ViewBlock().ActiveCount() != 0 {
		t.Fatalf("cache cleanup failed: err=%v active=%d", err, vFail.ViewBlock().ActiveCount())
	}
}

// Ports: View/ViewTest::testBlockExtend, View/ViewTest::testExtendNested, View/ViewTest::testExtendElement, View/ViewTest::testExtendMissingElement, View/ViewTest::testExtendSelf, View/ViewTest::testExtendLoop
func TestViewExtendTemplatesAndElements(t *testing.T) {
	ctx := context.Background()
	tpls := view.NewTemplates(fstest.MapFS{
		"Pages/parent.html":      {Data: []byte(`<parent>{{fetch "sidebar"}}|{{fetch "content"}}</parent>`)},
		"Pages/child.html":       {Data: []byte(`{{extend "parent"}}{{startBlock "sidebar"}}SIDE{{endBlock}}BODY`)},
		"Pages/grandchild.html":  {Data: []byte(`{{extend "child"}}GRAND`)},
		"Pages/self.html":        {Data: []byte(`{{extend "self"}}`)},
		"Pages/loop_a.html":      {Data: []byte(`{{extend "loop_b"}}`)},
		"Pages/loop_b.html":      {Data: []byte(`{{extend "loop_a"}}`)},
		"element/parent_el.html": {Data: []byte(`<el>{{fetch "content"}}</el>`)},
		"element/child_el.html":  {Data: []byte(`{{extend "parent_el"}}INNER`)},
		"element/bad_el.html":    {Data: []byte(`{{extend "no_such_el"}}`)},
	}, false)

	got, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("child").DisableAutoLayout().Build(tpls, nil).Render(ctx)
	if err != nil || got != "<parent>SIDE|BODY</parent>" {
		t.Fatalf("extend = %q, %v", got, err)
	}

	got, err = view.NewBuilder().SetTemplatePath("Pages").SetTemplate("grandchild").DisableAutoLayout().Build(tpls, nil).Render(ctx)
	if err != nil || got != "<parent>SIDE|BODY</parent>" {
		t.Fatalf("nested extend = %q, %v", got, err)
	}

	v := view.NewBuilder().Build(tpls, nil)
	elOut, err := v.Element(ctx, "child_el", nil)
	if err != nil || elOut != "<el>INNER</el>" {
		t.Fatalf("extend element = %q, %v", elOut, err)
	}

	if _, err := v.Element(ctx, "bad_el", nil); !errors.Is(err, view.ErrExtendLogic) {
		t.Fatalf("extend missing element err = %v", err)
	}

	if _, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("self").DisableAutoLayout().Build(tpls, nil).Render(ctx); !errors.Is(err, view.ErrExtendLogic) {
		t.Fatalf("extend self err = %v", err)
	}

	if _, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("loop_a").DisableAutoLayout().Build(tpls, nil).Render(ctx); !errors.Is(err, view.ErrExtendLogic) {
		t.Fatalf("extend loop err = %v", err)
	}
}

// Ports: View/ViewTest::testExtendPrefixElement, View/ViewTest::testExtendWithElementBeforeExtend, View/ViewTest::testExtendWithPrefixElementBeforeExtend, View/ViewTest::testPrefixElement, View/ViewTest::testPrefixedPluginElementTakesPrecedenceOverNonPrefixedAppOverride
func TestViewExtendAndPrefixedElements(t *testing.T) {
	ctx := context.Background()
	appFS := fstest.MapFS{
		"Pages/parent.html":                {Data: []byte(`<p>{{fetch "content"}}</p>`)},
		"Pages/with_el.html":               {Data: []byte(`{{element "bit"}}{{extend "parent"}}MAIN`)},
		"element/bit.html":                 {Data: []byte(`[bit]`)},
		"Admin/element/bit.html":           {Data: []byte(`[admin-bit]`)},
		"Admin/element/parent_p.html":      {Data: []byte(`<ap>{{fetch "content"}}</ap>`)},
		"Admin/element/child_p.html":       {Data: []byte(`{{extend "parent_p"}}CH`)},
		"plugin/TestPlugin/element/x.html": {Data: []byte(`app-non-prefixed-override`)},
	}
	pluginFS := fstest.MapFS{
		"Admin/element/x.html": {Data: []byte(`plugin-admin-element`)},
		"element/x.html":       {Data: []byte(`plugin-default-element`)},
	}
	tpls := view.NewTemplates(appFS, false).AddPluginTemplates("TestPlugin", pluginFS)

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/admin/pages", nil)).
		WithAttribute("params", map[string]any{"prefix": "Admin"})

	v := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("with_el").DisableAutoLayout().Build(tpls, nil)
	if got, err := v.Render(ctx); err != nil || got != "<p>[bit]MAIN</p>" {
		t.Fatalf("element before extend = %q, %v", got, err)
	}

	vAdmin := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("with_el").DisableAutoLayout().Build(tpls, req)
	if got, err := vAdmin.Render(ctx); err != nil || got != "<p>[admin-bit]MAIN</p>" {
		t.Fatalf("prefix element before extend = %q, %v", got, err)
	}

	if got, err := vAdmin.Element(ctx, "child_p", nil); err != nil || got != "<ap>CH</ap>" {
		t.Fatalf("extend prefix element = %q, %v", got, err)
	}

	// Prefixed plugin element beats non-prefixed app override.
	if got, err := vAdmin.Element(ctx, "TestPlugin.x", nil); err != nil || got != "plugin-admin-element" {
		t.Fatalf("prefixed plugin element = %q, %v", got, err)
	}
}

// Ports: View/ViewTest::testElement, View/ViewTest::testElementExists, View/ViewTest::testElementMissing, View/ViewTest::testElementMissingPluginElement, View/ViewTest::testElementPathEscape, View/ViewTest::testElementPathTemplate
func TestViewElementsAndValidation(t *testing.T) {
	ctx := context.Background()
	tpls := view.NewTemplates(fstest.MapFS{
		"element/simple.html":     {Data: []byte(`hello {{.name}}`)},
		"element/sub/nested.html": {Data: []byte(`sub`)},
	}, false).AddPluginTemplates("TestPlugin", fstest.MapFS{})

	v := view.NewBuilder().SetVar("name", "world").Build(tpls, nil)
	if got, err := v.Element(ctx, "simple", nil); err != nil || got != "hello world" {
		t.Fatalf("Element = %q, %v", got, err)
	}
	if !v.ElementExists("simple") || !v.ElementExists("sub/nested") || v.ElementExists("nope") {
		t.Fatal("ElementExists mismatch")
	}
	if got, err := v.ElementWithOptions(ctx, "nope", nil, view.ElementOptions{IgnoreMissing: true}); err != nil || got != "" {
		t.Fatalf("IgnoreMissing = %q, %v", got, err)
	}
	if _, err := v.Element(ctx, "nope", nil); !errors.Is(err, view.ErrMissingTemplate) {
		t.Fatalf("missing element err = %v", err)
	}
	if _, err := v.Element(ctx, "TestPlugin.missing", nil); !errors.Is(err, view.ErrMissingTemplate) {
		t.Fatalf("missing plugin element err = %v", err)
	}
	if _, err := v.Element(ctx, "../secret", nil); !errors.Is(err, view.ErrInvalidTemplatePath) {
		t.Fatalf("traversal element err = %v", err)
	}
	if got, err := v.Element(ctx, "sub/nested", nil); err != nil || got != "sub" {
		t.Fatalf("subfolder element = %q, %v", got, err)
	}
}

// Ports: View/ViewTest::testElementCache, View/ViewTest::testElementCacheHelperNoCache, View/ViewTest::testElementCacheSubfolder, View/ViewTest::testElementCallbacks
func TestViewElementCacheAndCallbacks(t *testing.T) {
	ctx := context.Background()
	_ = cache.Drop("elem_cache")
	if err := cache.SetConfig("elem_cache", map[string]any{"className": "Array"}); err != nil {
		t.Fatal(err)
	}
	defer cache.Drop("elem_cache")

	calls := 0
	fsys := fstest.MapFS{
		"element/cached.html":     {Data: []byte(`v1 {{.k}}`)},
		"element/sub/cached.html": {Data: []byte(`sub-v1`)},
	}
	tpls := view.NewTemplates(fsys, true)
	em := event.NewManager()
	var events []string
	em.On("View.beforeRender", event.Func(func(_ context.Context, _ *event.Event) error {
		events = append(events, "beforeRender")
		return nil
	}))
	em.On("View.afterRender", event.Func(func(_ context.Context, _ *event.Event) error {
		events = append(events, "afterRender")
		return nil
	}))

	v, _ := view.NewBuilder().BuildWith(tpls, nil, nil, em)
	v.SetElementCache("elem_cache")

	out1, err := v.ElementWithOptions(ctx, "cached", map[string]any{"k": "a"}, view.ElementOptions{Cache: true})
	if err != nil || out1 != "v1 a" {
		t.Fatalf("cached 1 = %q, %v", out1, err)
	}
	fsys["element/cached.html"] = &fstest.MapFile{Data: []byte(`v2 {{.k}}`)}
	out2, err := v.ElementWithOptions(ctx, "cached", map[string]any{"k": "a"}, view.ElementOptions{Cache: true})
	if err != nil || out2 != "v1 a" {
		t.Fatalf("cached 2 should hit cache = %q, %v", out2, err)
	}
	// Subfolder cache
	sub1, err := v.ElementWithOptions(ctx, "sub/cached", nil, view.ElementOptions{Cache: true})
	if err != nil || sub1 != "sub-v1" {
		t.Fatalf("sub cached = %q, %v", sub1, err)
	}
	// Element callbacks
	_, err = v.ElementWithOptions(ctx, "cached", map[string]any{"k": "b"}, view.ElementOptions{Callbacks: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(events, []string{"beforeRender", "afterRender"}) {
		t.Fatalf("element callbacks = %v", events)
	}
	_ = calls
}

// Ports: View/ViewTest::testBeforeLayout, View/ViewTest::testAfterLayout, View/ViewTest::testViewEvent, View/ViewTest::testHelperCallbackTriggering, View/ViewTest::testInitialize, View/ViewTest::testContentType
func TestViewEventsCallbacksAndContentType(t *testing.T) {
	ctx := context.Background()
	tpls := view.NewTemplates(fstest.MapFS{
		"Pages/home.html":     {Data: []byte(`BODY`)},
		"layout/default.html": {Data: []byte(`<L>{{fetch "content"}}</L>`)},
	}, false)

	var order []string
	em := event.NewManager()
	for _, evName := range []string{
		"View.beforeRender", "View.beforeRenderFile", "View.afterRenderFile",
		"View.afterRender", "View.beforeLayout", "View.afterLayout",
	} {
		n := evName
		em.On(n, event.Func(func(_ context.Context, _ *event.Event) error {
			order = append(order, n)
			return nil
		}))
	}

	v, err := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("home").BuildWith(tpls, nil, nil, em)
	if err != nil {
		t.Fatal(err)
	}
	// Helper subscribed to View.afterRenderFile modifies output
	h := view.NewBaseHelper(v, nil, nil)
	h.OnEvent("View.afterRenderFile", event.Func(func(_ context.Context, e *event.Event) error {
		if s, ok := e.Data("content").(string); ok && s == "BODY" {
			e.SetResult("MODIFIED")
		}
		return nil
	}))
	v.Helpers().Set("Mod", h)

	out, err := v.Render(ctx)
	if err != nil || out != "<L>MODIFIED</L>" {
		t.Fatalf("rendered = %q, %v", out, err)
	}
	wantOrder := []string{
		"View.beforeRender", "View.beforeRenderFile", "View.afterRenderFile",
		"View.afterRender", "View.beforeLayout", "View.beforeRenderFile",
		"View.afterRenderFile", "View.afterLayout",
	}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("event order = %v\nwant %v", order, wantOrder)
	}
	if v.Class().ContentType() != "" {
		t.Fatalf("HTMLView contentType = %q", v.Class().ContentType())
	}
}

// Ports: View/ViewTest::testAutoLayout, View/ViewTest::testDisableAutoLayout, View/ViewTest::testRender, View/ViewTest::testRenderLayout, View/ViewTest::testRenderUsingLayoutArgument, View/ViewTest::testRenderUsingViewProperty
func TestViewRenderAndLayoutControls(t *testing.T) {
	ctx := context.Background()
	tpls := view.NewTemplates(fstest.MapFS{
		"Pages/home.html":     {Data: []byte(`HOME`)},
		"layout/default.html": {Data: []byte(`[D:{{fetch "content"}}]`)},
		"layout/alt.html":     {Data: []byte(`[A:{{fetch "content"}}]`)},
	}, false)

	v := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("home").Build(tpls, nil)
	if !v.IsAutoLayoutEnabled() {
		t.Fatal("autoLayout should default true")
	}
	if out, err := v.Render(ctx); err != nil || out != "[D:HOME]" {
		t.Fatalf("Render = %q, %v", out, err)
	}
	if out, err := v.RenderWith(ctx, "home", "alt"); err != nil || out != "[A:HOME]" {
		t.Fatalf("RenderWith layout = %q, %v", out, err)
	}
	if v.Layout() != "default" {
		t.Fatalf("layout should be restored, got %q", v.Layout())
	}
	if out, err := v.RenderWith(ctx, "home", false); err != nil || out != "HOME" {
		t.Fatalf("RenderWith false = %q, %v", out, err)
	}
	if out, err := v.RenderLayout(ctx, "RAW", "alt"); err != nil || out != "[A:RAW]" {
		t.Fatalf("RenderLayout = %q, %v", out, err)
	}
	v.DisableAutoLayout()
	if v.IsAutoLayoutEnabled() {
		t.Fatal("DisableAutoLayout failed")
	}
	if out, err := v.Render(ctx); err != nil || out != "HOME" {
		t.Fatalf("Render no autoLayout = %q, %v", out, err)
	}
}

// Ports: View/ViewTest::testGetSetLayout, View/ViewTest::testGetSetLayoutPath, View/ViewTest::testGetSetTemplate, View/ViewTest::testGetSetTemplatePath, View/ViewTest::testGetSetTheme, View/ViewTest::testGetTemplate
func TestViewAccessors(t *testing.T) {
	v := view.NewBuilder().Build(nil, nil)
	v.SetLayout("custom").SetLayoutPath("Admin").SetTemplate("view").SetTemplatePath("Posts").SetTheme("Dark")
	if v.Layout() != "custom" || v.LayoutPath() != "Admin" || v.Template() != "view" || v.TemplatePath() != "Posts" || v.Theme() != "Dark" {
		t.Fatal("accessor mismatch")
	}
}

// Ports: View/ViewTest::testGetLayoutFileName, View/ViewTest::testGetLayoutFileNamePlugin, View/ViewTest::testGetLayoutFileNamePrefix, View/ViewTest::testMissingLayout, View/ViewTest::testMissingTemplate, View/ViewTest::testMultipleAppPaths
func TestViewFileNamesLayoutsAndMultiPaths(t *testing.T) {
	app1 := fstest.MapFS{
		"layout/default.html":     {Data: []byte(`app1`)},
		"Admin/layout/admin.html": {Data: []byte(`admin`)},
		"Pages/one.html":          {Data: []byte(`one`)},
	}
	app2 := fstest.MapFS{
		"Pages/two.html": {Data: []byte(`two`)},
	}
	pluginFS := fstest.MapFS{
		"layout/plug.html": {Data: []byte(`plug`)},
	}
	tpls := view.NewTemplates(app1, false).AddPaths(app2).AddPluginTemplates("TestPlugin", pluginFS)

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/admin", nil)).
		WithAttribute("params", map[string]any{"prefix": "Admin"})

	v := view.NewBuilder().SetTemplatePath("Pages").Build(tpls, req)
	if got, err := v.GetLayoutFileName("default"); err != nil || !strings.HasSuffix(got, "layout/default.html") {
		t.Fatalf("default layout = %q, %v", got, err)
	}
	if got, err := v.GetLayoutFileName("TestPlugin.plug"); err != nil || !strings.Contains(got, "TestPlugin") {
		t.Fatalf("plugin layout = %q, %v", got, err)
	}
	if got, err := v.GetLayoutFileName("admin"); err != nil || !strings.Contains(got, "Admin/layout/admin.html") {
		t.Fatalf("prefix layout = %q, %v", got, err)
	}
	if _, err := v.GetLayoutFileName("nope"); !errors.Is(err, view.ErrMissingTemplate) {
		t.Fatalf("missing layout err = %v", err)
	}
	if _, err := v.GetTemplateFileName("nope"); !errors.Is(err, view.ErrMissingTemplate) {
		t.Fatalf("missing template err = %v", err)
	}
	if got, err := v.GetTemplateFileName("two"); err != nil || !strings.HasSuffix(got, "Pages/two.html") {
		t.Fatalf("second app path = %q, %v", got, err)
	}
}

// Ports: View/ViewTest::testPathPluginGeneration, View/ViewTest::testPathThemedPluginGeneration, View/ViewTest::testPluginGetTemplate, View/ViewTest::testPluginGetTemplateAbsoluteFail, View/ViewTest::testPluginThemedGetTemplate, View/ViewTest::testCamelCasePluginGetTemplate
func TestViewPluginAndThemedPaths(t *testing.T) {
	appFS := fstest.MapFS{
		"plugin/TestPlugin/Posts/index.html": {Data: []byte(`app-override`)},
	}
	pluginFS := fstest.MapFS{
		"Posts/index.html":     {Data: []byte(`plugin-index`)},
		"Posts/only_plug.html": {Data: []byte(`plugin-only`)},
		"Posts/my_view.html":   {Data: []byte(`camel-view`)},
	}
	themeFS := fstest.MapFS{
		"plugin/TestPlugin/Posts/index.html": {Data: []byte(`theme-plugin-index`)},
	}
	tpls := view.NewTemplates(appFS, false).
		AddPluginTemplates("TestPlugin", pluginFS).
		AddPluginTemplates("TestTheme", themeFS)

	v := view.NewBuilder().SetTemplatePath("Posts").SetPlugin("TestPlugin").Build(tpls, nil)
	paths := v.Paths("TestPlugin")
	if len(paths) < 3 || !strings.Contains(paths[0], "plugin/TestPlugin") {
		t.Fatalf("plugin paths = %v", paths)
	}
	if got, err := v.GetTemplateFileName("only_plug"); err != nil || !strings.Contains(got, "plugins/TestPlugin") {
		t.Fatalf("plugin template = %q, %v", got, err)
	}
	if got, err := v.GetTemplateFileName("myView"); err != nil || !strings.HasSuffix(got, "Posts/my_view.html") {
		t.Fatalf("camelCase plugin template = %q, %v", got, err)
	}
	if _, err := v.GetTemplateFileName("/Missing/abs"); !errors.Is(err, view.ErrMissingTemplate) {
		t.Fatalf("absolute fail err = %v", err)
	}

	v.SetTheme("TestTheme")
	tpaths := v.Paths("TestPlugin")
	if !strings.Contains(tpaths[0], "TestTheme") {
		t.Fatalf("themed plugin paths = %v", tpaths)
	}
	if got, err := v.GetTemplateFileName("index"); err != nil || !strings.Contains(got, "TestTheme") {
		t.Fatalf("themed plugin template = %q, %v", got, err)
	}
}

// Ports: View/ViewTest::testGetNamePlugin, View/ViewTest::testGetTemplateFileNameNestedPathWithPluginWhenTemplatePathDiffersFromName, View/ViewTest::testGetTemplateFileNameNoPluginNestedPath, View/ViewTest::testGetTemplateFileNamePluginDotSyntaxNoDuplication, View/ViewTest::testGetTemplateFileNamePluginPathNotDuplicatedWhenTemplatePathEqualsName, View/ViewTest::testGetTemplateFileNamePluginPathPrependedWhenTemplatePathDiffersFromName
func TestViewNestedAndPluginTemplateFileNames(t *testing.T) {
	appFS := fstest.MapFS{
		"Posts/Sub/index.html": {Data: []byte(`sub`)},
	}
	pluginFS := fstest.MapFS{
		"Posts/index.html":      {Data: []byte(`p-idx`)},
		"Custom/Sub/index.html": {Data: []byte(`p-custom-sub`)},
		"Posts/Sub/index.html":  {Data: []byte(`p-posts-sub`)},
	}
	tpls := view.NewTemplates(appFS, false).AddPluginTemplates("TestPlugin", pluginFS)

	vNoPlug := view.NewBuilder().SetName("Posts").SetTemplatePath("Posts").Build(tpls, nil)
	if got, err := vNoPlug.GetTemplateFileName("Sub/index"); err != nil || !strings.HasSuffix(got, "Posts/Sub/index.html") {
		t.Fatalf("no plugin nested = %q, %v", got, err)
	}

	vPlug := view.NewBuilder().SetName("Posts").SetTemplatePath("Posts").SetPlugin("TestPlugin").Build(tpls, nil)
	if vPlug.Name() != "Posts" || vPlug.Plugin() != "TestPlugin" {
		t.Fatal("name/plugin mismatch")
	}
	// When templatePath == name with plugin, "Posts/index" is NOT duplicated to "Posts/Posts/index".
	if got, err := vPlug.GetTemplateFileName("Posts/index"); err != nil || !strings.HasSuffix(got, "Posts/index.html") {
		t.Fatalf("plugin no dup = %q, %v", got, err)
	}
	if got, err := vPlug.GetTemplateFileName("TestPlugin.Posts/index"); err != nil || !strings.HasSuffix(got, "Posts/index.html") {
		t.Fatalf("plugin dot no dup = %q, %v", got, err)
	}

	// When templatePath differs from name, templatePath IS prepended.
	vDiff := view.NewBuilder().SetName("Articles").SetTemplatePath("Custom").SetPlugin("TestPlugin").Build(tpls, nil)
	if got, err := vDiff.GetTemplateFileName("Sub/index"); err != nil || !strings.HasSuffix(got, "Custom/Sub/index.html") {
		t.Fatalf("diff templatePath = %q, %v", got, err)
	}
}

// Ports: View/ViewTest::testGetTemplateFileNameSubdirWithPluginAndViewPath, View/ViewTest::testGetViewFileNameSubDir, View/ViewTest::testGetViewFileNameSubDirLength, View/ViewTest::testGetViewFileNames, View/ViewTest::testViewFileName
func TestViewSubDirAndFileNames(t *testing.T) {
	appFS := fstest.MapFS{
		"Posts/json/index.html": {Data: []byte(`{}`)},
		"Posts/index.html":      {Data: []byte(`idx`)},
		"Posts/my_action.html":  {Data: []byte(`act`)},
	}
	pluginFS := fstest.MapFS{
		"Posts/xml/index.html": {Data: []byte(`<x/>`)},
	}
	tpls := view.NewTemplates(appFS, false).AddPluginTemplates("TestPlugin", pluginFS)

	v := view.NewBuilder().SetName("Posts").SetTemplatePath("Posts/json").Build(tpls, nil)
	v.SetSubDir("json")
	if got, err := v.GetTemplateFileName("index"); err != nil || !strings.HasSuffix(got, "Posts/json/index.html") {
		t.Fatalf("subDir already in templatePath = %q, %v", got, err)
	}

	v2 := view.NewBuilder().SetName("Posts").SetTemplatePath("Posts").SetPlugin("TestPlugin").Build(tpls, nil)
	v2.SetSubDir("xml")
	if got, err := v2.GetTemplateFileName("index"); err != nil || !strings.HasSuffix(got, "Posts/xml/index.html") {
		t.Fatalf("plugin subDir = %q, %v", got, err)
	}

	v3 := view.NewBuilder().SetTemplatePath("Posts").Build(tpls, nil)
	if got, err := v3.GetTemplateFileName("myAction"); err != nil || !strings.HasSuffix(got, "Posts/my_action.html") {
		t.Fatalf("underscored file name = %q, %v", got, err)
	}
}

// Ports: View/ViewTest::testAddHelper, View/ViewTest::testHelpers, View/ViewTest::testLoadHelper, View/ViewTest::testLoadHelperDuplicate, View/ViewTest::testLoadHelpers, View/ViewTest::testRenderLoadHelper
func TestViewHelperLoading(t *testing.T) {
	ctx := context.Background()
	tpls := view.NewTemplates(fstest.MapFS{
		"Pages/h.html": {Data: []byte(`{{(url).Build "/ok"}}`)},
	}, false)

	v := view.NewBuilder().SetTemplatePath("Pages").SetTemplate("h").DisableAutoLayout().Build(tpls, nil)
	v.AddHelper("Html").AddHelper("Url")
	if err := v.LoadHelpers(); err != nil {
		t.Fatal(err)
	}
	if !v.Helpers().Has("Html") || !v.Helpers().Has("Url") {
		t.Fatal("LoadHelpers did not load Html/Url")
	}
	if _, err := v.LoadHelper("Html"); err != nil {
		t.Fatalf("duplicate LoadHelper same config failed: %v", err)
	}
	if _, err := v.LoadHelper("Html", map[string]any{"defaultCssBlock": "custom"}); err == nil {
		t.Fatal("duplicate LoadHelper different config should fail")
	}
	if out, err := v.Render(ctx); err != nil || out != "/ok" {
		t.Fatalf("render with helper = %q, %v", out, err)
	}
}

// Ports: View/ViewTest::testLazyLoadHelpers, View/ViewTest::testLazyLoadHelpersPlugin, View/ViewTest::testViewVars, View/ViewTest::testViewVarDefaultValue
func TestViewLazyHelpersAndVars(t *testing.T) {
	view.RegisterHelperType("MyPlug.Custom", func(v *view.View, cfg map[string]any) any {
		return view.NewBaseHelper(v, nil, cfg)
	})
	defer view.UnregisterHelperType("MyPlug.Custom")

	v := view.NewBuilder().SetPlugin("MyPlug").Build(nil, nil)
	if h, err := v.Helpers().LazyGet("Html"); err != nil || h == nil {
		t.Fatalf("lazy Html = %v, %v", h, err)
	}
	if h, err := v.Helpers().LazyGet("Custom"); err != nil || h == nil {
		t.Fatalf("lazy plugin Custom = %v, %v", h, err)
	}

	v.Set("a", 1).SetMap(map[string]any{"b": 2})
	if v.Get("a") != 1 || v.Get("b") != 2 || v.Get("missing", "def") != "def" {
		t.Fatalf("vars mismatch: %v", v.VarNames())
	}
	if _, err := v.SetCombined([]string{"x", "y"}, []any{10, 20}); err != nil || v.Get("y") != 20 {
		t.Fatalf("SetCombined failed: %v", err)
	}
	if _, err := v.SetCombined([]string{"x"}, []any{10, 20}); err == nil {
		t.Fatal("mismatched SetCombined should fail")
	}
	_ = fmt.Sprint(v.VarNames())
}

// Ports: View/ViewTest::testElementParamsDontOverwriteHelpers, View/ViewTest::testViewVarOverwritingLocalHelperVar
func TestViewVarsAndElementParamsDoNotOverwriteHelpers(t *testing.T) {
	ctx := context.Background()
	tpls := view.NewTemplates(fstest.MapFS{
		"element/type_check.html": {Data: []byte(`{{.form}}|{{(form).Button "Ok"}}`)},
		"Posts/helper_ov.html":    {Data: []byte(`{{.html}}|{{(htmlHelper).Link "Test link" "/test"}}`)},
	}, false)

	v := view.NewBuilder().SetTemplatePath("Posts").SetTemplate("helper_ov").DisableAutoLayout().
		SetVar("html", "I am some test html").
		Build(tpls, newReq())

	out, err := v.Render(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "I am some test html") || !strings.Contains(out, `<a href="/test">Test link</a>`) {
		t.Fatalf("view var + helper = %q", out)
	}

	elOut, err := v.ElementWithOptions(ctx, "type_check", map[string]any{"form": "string"}, view.ElementOptions{Callbacks: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(elOut), "string|<button ") {
		t.Fatalf("element param + helper = %q", elOut)
	}
}
