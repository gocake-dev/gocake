package viewtest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/view"
)

type articlesCell struct {
	*view.Cell
	counter int
}

func newArticlesCell() view.CellInterface {
	c := &articlesCell{Cell: view.NewCell("Articles")}
	c.SetValidOptions("limit")
	c.SetAction("display", func(_ context.Context, cell *view.Cell, _ []any, _ map[string]any) error {
		return nil
	})
	c.SetAction("teaserList", func(_ context.Context, cell *view.Cell, _ []any, _ map[string]any) error {
		cell.Set("articles", []string{
			"Lorem ipsum",
			"Usectetur adipiscing eli",
			"Topis semper blandit eu non",
			"Suspendisse gravida neque",
		})
		return nil
	})
	c.SetAction("doEcho", func(_ context.Context, cell *view.Cell, args []any, named map[string]any) error {
		var msg1, msg2 string
		if len(args) >= 2 {
			msg1, _ = args[0].(string)
			msg2, _ = args[1].(string)
		} else if len(named) > 0 {
			msg1, _ = named["msg1"].(string)
			msg2, _ = named["msg2"].(string)
		}
		cell.Set("msg", msg1+msg2)
		return nil
	})
	c.SetAction("customTemplatePath", func(_ context.Context, cell *view.Cell, _ []any, _ map[string]any) error {
		cell.ViewBuilder().SetTemplatePath(view.CellTemplateFolder + "/Articles/Subdir")
		return nil
	})
	c.SetAction("customTemplateViewBuilder", func(_ context.Context, cell *view.Cell, _ []any, _ map[string]any) error {
		c.counter++
		cell.ViewBuilder().SetTemplate("alternate_teaser_list")
		return nil
	})
	return c
}

type pluginAwareCell struct {
	*view.Cell
	pluginFromInit   string
	pluginFromAction string
}

func (c *pluginAwareCell) Initialize() {
	c.pluginFromInit = c.Plugin()
}

func newPluginAwareCell() view.CellInterface {
	c := &pluginAwareCell{Cell: view.NewCell("PluginAware")}
	c.SetAction("display", func(_ context.Context, cell *view.Cell, _ []any, _ map[string]any) error {
		c.pluginFromAction = cell.Plugin()
		initVal := c.pluginFromInit
		if initVal == "" {
			initVal = "null"
		}
		actVal := c.pluginFromAction
		if actVal == "" {
			actVal = "null"
		}
		cell.Set("init", initVal)
		cell.Set("action", actVal)
		return nil
	})
	return c
}

func cellTestTemplates() *view.Templates {
	appFS := fstest.MapFS{
		"cell/Articles/display.html":                       {Data: []byte("dummy\n")},
		"cell/Articles/teaser_list.html":                   {Data: []byte(`{{range .articles}}<h2>{{.}}</h2>{{end}}`)},
		"cell/Articles/do_echo.html":                       {Data: []byte(`{{.msg}}`)},
		"cell/Articles/Subdir/custom_template_path.html":   {Data: []byte("Articles subdir custom_template_path template")},
		"cell/Articles/alternate_teaser_list.html":         {Data: []byte("This is the alternate template")},
		"cell/Articles/not_the_alternate_teaser_list.html": {Data: []byte("This is NOT the alternate template")},
		"cell/Cello/display.html":                          {Data: []byte("Cellos\n")},
		"cell/Admin/Menu/display.html":                     {Data: []byte("Admin Menu Cell")},
		"cell/PluginAware/display.html":                    {Data: []byte("Plugin from initialize: {{.init}}\nPlugin from action: {{.action}}")},
		"element/translate.html":                           {Data: []byte("This is a translatable string")},
	}
	pluginFS := fstest.MapFS{
		"cell/Articles/display.html":    {Data: []byte("TestPlugin Articles/display")},
		"cell/Dummy/display.html":       {Data: []byte("dummy")},
		"cell/Dummy/echo_this.html":     {Data: []byte("{{.msg}}")},
		"cell/Admin/Menu/display.html":  {Data: []byte("Test Plugin Admin Menu Cell")},
		"cell/PluginAware/display.html": {Data: []byte("Plugin from initialize: {{.init}}\nPlugin from action: {{.action}}")},
		"element/translate.html":        {Data: []byte("This is a translatable string")},
	}
	themeFS := fstest.MapFS{
		"cell/Articles/display.html": {Data: []byte("Themed cell content.")},
	}

	tpls := view.NewTemplates(appFS, false).
		AddPluginTemplates("TestPlugin", pluginFS).
		AddPluginTemplates("TestTheme", themeFS)

	tpls.RegisterCell("Articles", newArticlesCell)
	tpls.RegisterCell("Cello", func() view.CellInterface {
		c := view.NewCell("Cello")
		c.SetAction("display", func(context.Context, *view.Cell, []any, map[string]any) error { return nil })
		return c
	})
	tpls.RegisterCell("Admin/Menu", func() view.CellInterface {
		c := view.NewCell("Admin/Menu")
		c.SetAction("display", func(context.Context, *view.Cell, []any, map[string]any) error { return nil })
		return c
	})
	tpls.RegisterCell("TestPlugin.Dummy", func() view.CellInterface {
		c := view.NewCell("Dummy")
		c.SetAction("display", func(context.Context, *view.Cell, []any, map[string]any) error { return nil })
		c.SetAction("echoThis", func(_ context.Context, cell *view.Cell, args []any, named map[string]any) error {
			if msg, ok := named["msg"].(string); ok {
				cell.Set("msg", msg)
			} else if len(args) > 0 {
				cell.Set("msg", fmt.Sprint(args[0]))
			}
			return nil
		})
		return c
	})
	tpls.RegisterCell("TestPlugin.Admin/Menu", func() view.CellInterface {
		c := view.NewCell("Admin/Menu")
		c.SetAction("display", func(context.Context, *view.Cell, []any, map[string]any) error { return nil })
		return c
	})
	tpls.RegisterCell("PluginAware", newPluginAwareCell)
	tpls.RegisterCell("TestPlugin.PluginAware", newPluginAwareCell)
	return tpls
}

// Ports: View/CellTest::testCellRender, View/CellTest::testDebugInfo, View/CellTest::testCellImplictRenderWithError, View/CellTest::testCellWithArguments, View/CellTest::testCellWithNamedArguments, View/CellTest::testDefaultCellAction
func TestCellRenderAndArgs(t *testing.T) {
	tpls := cellTestTemplates()
	v, _ := view.NewBuilder().BuildWith(tpls, newReq(), cakehttp.NewResponse(), nil)

	c, err := v.Cell("Articles::teaserList", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ac := c.(*articlesCell)
	out := ac.String()
	if ac.ViewBuilder().Template() != "teaser_list" {
		t.Fatalf("template = %q", ac.ViewBuilder().Template())
	}
	for _, want := range []string{"<h2>Lorem ipsum</h2>", "<h2>Usectetur adipiscing eli</h2>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}

	// DebugInfo
	info := ac.DebugInfo()
	if info["action"] != "teaserList" || info["request"] == nil || info["response"] == nil {
		t.Fatalf("DebugInfo = %#v", info)
	}

	// Cello cell
	cello, err := v.Cell("Cello", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := cello.(*view.Cell).Render(context.Background()); err != nil || got != "Cellos\n" {
		t.Fatalf("Cello = %q, %v", got, err)
	}

	// Implicit String() error warning
	var warned string
	view.SetCellWarningHandler(func(msg string) { warned = msg })
	defer view.SetCellWarningHandler(nil)
	bad, _ := v.Cell("Articles::teaserList", nil, nil)
	bad.(*articlesCell).ViewBuilder().SetTemplate("nope")
	_ = bad.(*articlesCell).String()
	if !strings.Contains(warned, "Could not render cell - Cell template file") {
		t.Fatalf("warning = %q", warned)
	}

	// Positional & named arguments
	argCell, _ := v.Cell("Articles::doEcho", []any{"dummy", " message"}, nil)
	if got := argCell.(*articlesCell).String(); got != "dummy message" {
		t.Fatalf("positional args = %q", got)
	}
	namedCell, _ := v.Cell("Articles::doEcho", map[string]any{"msg2": " dummy", "msg1": "message"}, nil)
	if got := namedCell.(*articlesCell).String(); got != "message dummy" {
		t.Fatalf("named args = %q", got)
	}

	// Default action (display)
	defCell, _ := v.Cell("Articles", nil, nil)
	if defCell.(*articlesCell).ViewBuilder().Template() != "display" || !strings.Contains(defCell.(*articlesCell).String(), "dummy") {
		t.Fatal("default cell action failed")
	}
	plugCell, _ := v.Cell("TestPlugin.Dummy", nil, nil)
	if !strings.Contains(plugCell.(*view.Cell).String(), "dummy") {
		t.Fatal("plugin default cell action failed")
	}
}

// Ports: View/CellTest::testSettingCellTemplatePathFromAction, View/CellTest::testSettingCellTemplateFromActionViewBuilder, View/CellTest::testCellManualRender, View/CellTest::testCellManualRenderError, View/CellTest::testCellRenderThemed, View/CellTest::testCellRenderPluginTemplate
func TestCellTemplatesThemeAndErrors(t *testing.T) {
	ctx := context.Background()
	tpls := cellTestTemplates()
	v, _ := view.NewBuilder().BuildWith(tpls, newReq(), cakehttp.NewResponse(), nil)

	c1, _ := v.Cell("Articles::customTemplatePath", nil, nil)
	if got := c1.(*articlesCell).String(); !strings.Contains(got, "Articles subdir custom_template_path template") {
		t.Fatalf("customTemplatePath = %q", got)
	}

	c2, _ := v.Cell("Articles::customTemplateViewBuilder", nil, nil)
	if got := c2.(*articlesCell).String(); !strings.Contains(got, "This is the alternate template") {
		t.Fatalf("customTemplateViewBuilder = %q", got)
	}

	c3, _ := v.Cell("Articles::doEcho", map[string]any{"msg1": "dummy", "msg2": " message"}, nil)
	if got, err := c3.(*articlesCell).Render(ctx); err != nil || got != "dummy message" {
		t.Fatalf("manual render = %q, %v", got, err)
	}
	c3.(*articlesCell).Set("articles", []string{"Lorem ipsum"})
	if got, err := c3.(*articlesCell).Render(ctx, "teaser_list"); err != nil || !strings.Contains(got, "<h2>Lorem ipsum</h2>") {
		t.Fatalf("manual render alternate = %q, %v", got, err)
	}

	// Missing cell template error wraps MissingTemplateError
	cErr, _ := v.Cell("Articles", nil, nil)
	_, err := cErr.(*articlesCell).Render(ctx, "fooBar")
	var mce *view.MissingCellTemplateError
	if !errors.As(err, &mce) || !errors.Is(err, view.ErrMissingTemplate) || !strings.Contains(err.Error(), "cell/Articles/foo_bar.html") {
		t.Fatalf("missing cell template err = %v", err)
	}

	// Themed cell
	v.SetTheme("TestTheme")
	cThemed, _ := v.Cell("Articles", nil, nil)
	if cThemed.(*articlesCell).ViewBuilder().Theme() != "TestTheme" {
		t.Fatal("theme not inherited")
	}
	if got, err := cThemed.(*articlesCell).Render(ctx); err != nil || !strings.Contains(got, "Themed cell content.") {
		t.Fatalf("themed cell = %q, %v", got, err)
	}

	// Plugin template render
	v.SetTheme("")
	cPlug, _ := v.Cell("Articles", nil, nil)
	if got, err := cPlug.(*articlesCell).Render(ctx, "TestPlugin.display"); err != nil || !strings.Contains(got, "TestPlugin Articles/display") {
		t.Fatalf("plugin template = %q, %v", got, err)
	}
	cPlug2, _ := v.Cell("Articles", nil, nil)
	cPlug2.(*articlesCell).ViewBuilder().SetPlugin("TestPlugin")
	if got, err := cPlug2.(*articlesCell).Render(ctx, "display"); err != nil || !strings.Contains(got, "TestPlugin Articles/display") {
		t.Fatalf("plugin builder template = %q, %v", got, err)
	}
}

// Ports: View/CellTest::testPluginCell, View/CellTest::testNamespacedCell, View/CellTest::testPluginNamespacedCell, View/CellTest::testPluginCellAlternateTemplate, View/CellTest::testPluginCellAlternateTemplateRenderParam, View/CellTest::testPluginAccessibleDuringInitialize
func TestCellPluginsNamespacesAndAlternateTemplates(t *testing.T) {
	ctx := context.Background()
	tpls := cellTestTemplates()
	v, _ := view.NewBuilder().BuildWith(tpls, newReq(), cakehttp.NewResponse(), nil)

	c1, _ := v.Cell("TestPlugin.Dummy::echoThis", map[string]any{"msg": "hello world!"}, nil)
	if got := c1.(*view.Cell).String(); got != "hello world!" {
		t.Fatalf("plugin cell = %q", got)
	}

	c2, _ := v.Cell("Admin/Menu", nil, nil)
	if got, err := c2.(*view.Cell).Render(ctx); err != nil || got != "Admin Menu Cell" {
		t.Fatalf("namespaced cell = %q, %v", got, err)
	}

	c3, _ := v.Cell("TestPlugin.Admin/Menu", nil, nil)
	if got, err := c3.(*view.Cell).Render(ctx); err != nil || got != "Test Plugin Admin Menu Cell" {
		t.Fatalf("plugin namespaced cell = %q, %v", got, err)
	}

	c4, _ := v.Cell("TestPlugin.Dummy::echoThis", map[string]any{"msg": "hello"}, nil)
	c4.(*view.Cell).ViewBuilder().SetTemplate("../../element/translate")
	if got := c4.(*view.Cell).String(); !strings.Contains(got, "This is a translatable string") {
		t.Fatalf("alternate template via builder = %q", got)
	}

	c5, _ := v.Cell("TestPlugin.Dummy::echoThis", map[string]any{"msg": "hello"}, nil)
	if got, err := c5.(*view.Cell).Render(ctx, "../../element/translate"); err != nil || !strings.Contains(got, "This is a translatable string") {
		t.Fatalf("alternate template via render = %q, %v", got, err)
	}

	c6, _ := v.Cell("TestPlugin.PluginAware", nil, nil)
	pa := c6.(*pluginAwareCell)
	if pa.pluginFromInit != "TestPlugin" {
		t.Fatalf("pluginFromInit = %q", pa.pluginFromInit)
	}
	out, err := pa.Render(ctx)
	if err != nil || !strings.Contains(out, "Plugin from initialize: TestPlugin") || pa.pluginFromAction != "TestPlugin" {
		t.Fatalf("PluginAware = %q, %v", out, err)
	}
}

// Ports: View/CellTest::testNonPluginCellDuringInitialize, View/CellTest::testNonExistentCell, View/CellTest::testCellMissingMethod, View/CellTest::testCellOptions, View/CellTest::testCellInheritsHelperConfig, View/CellTest::testCellInheritsCustomViewClass
func TestCellInitErrorsOptionsAndInheritance(t *testing.T) {
	ctx := context.Background()
	tpls := cellTestTemplates()
	v, _ := view.NewBuilder().SetHelpers("Url", "Form").SetClass(view.JSONView).SetTheme("Pretty").
		BuildWith(tpls, newReq(), cakehttp.NewResponse(), nil)

	cNonPlug, _ := v.Cell("PluginAware", nil, nil)
	if cNonPlug.(*pluginAwareCell).pluginFromInit != "" {
		t.Fatal("non-plugin cell should have empty plugin during initialize")
	}

	if _, err := v.Cell("Void::echoThis", nil, nil); !errors.Is(err, view.ErrMissingCell) {
		t.Fatalf("missing cell err = %v", err)
	}

	cMissingAction, _ := v.Cell("Articles::nope", nil, nil)
	if _, err := cMissingAction.(*articlesCell).Render(ctx); !errors.Is(err, view.ErrMissingCellAction) {
		t.Fatalf("missing method err = %v", err)
	}

	cOpt, _ := v.Cell("Articles", nil, view.CellOptions{"limit": 10, "nope": "nope"})
	ac := cOpt.(*articlesCell)
	if lim, ok := ac.Option("limit"); !ok || lim != 10 {
		t.Fatalf("valid option limit = %v, %v", lim, ok)
	}
	if _, ok := ac.Option("nope"); ok {
		t.Fatal("invalid option nope should not be set")
	}

	// Inherits helpers, class, theme
	if _, hasUrl := ac.ViewBuilder().Helpers()["Url"]; !hasUrl {
		t.Fatalf("helpers not inherited: %#v", ac.ViewBuilder().Helpers())
	}
	if ac.ViewBuilder().Class() != view.JSONView || ac.ViewBuilder().Theme() != "Pretty" {
		t.Fatalf("class/theme not inherited")
	}
}

// Ports: View/CellTest::testCellInheritsController, View/CellTest::testCellRenderDispatchesEvents, View/CellTest::testCachedRenderSimple, View/CellTest::testReadCachedCell, View/CellTest::testCachedRenderArrayConfig
func TestCellControllerEventsAndBasicCache(t *testing.T) {
	ctx := context.Background()
	tpls := cellTestTemplates()

	// Controller ViewBuilder inheritance
	ctrlBuilder := view.NewBuilder().SetTheme("Pretty").SetClassName("Json")
	inst, err := view.CreateCell(tpls, newReq(), cakehttp.NewResponse(), nil, ctrlBuilder, nil, "Articles", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if inst.(*articlesCell).ViewBuilder().Theme() != "Pretty" || inst.(*articlesCell).ViewBuilder().ClassName() != "Json" {
		t.Fatal("cell did not inherit controller builder theme/className")
	}

	// Events
	em := event.NewManager()
	beforeCalled, afterCalled := false, false
	em.On("Cell.beforeAction", event.Func(func(_ context.Context, e *event.Event) error {
		beforeCalled = e.Data("action") == "doEcho"
		return nil
	}))
	em.On("Cell.afterAction", event.Func(func(_ context.Context, e *event.Event) error {
		afterCalled = e.Data("action") == "doEcho"
		return nil
	}))
	vEv, _ := view.NewBuilder().BuildWith(tpls, newReq(), cakehttp.NewResponse(), em)
	cEv, _ := vEv.Cell("Articles::doEcho", map[string]any{"msg1": "a", "msg2": "b"}, nil)
	if _, err := cEv.(*articlesCell).Render(ctx); err != nil {
		t.Fatal(err)
	}
	if !beforeCalled || !afterCalled {
		t.Fatalf("events: before=%v after=%v", beforeCalled, afterCalled)
	}

	// Caching
	_ = cache.Drop("cell_default")
	if err := cache.SetConfig("cell_default", map[string]any{"className": "Array"}); err != nil {
		t.Fatal(err)
	}
	defer cache.Drop("cell_default")

	v, _ := view.NewBuilder().BuildWith(tpls, newReq(), cakehttp.NewResponse(), nil)
	cCached, _ := v.Cell("Articles", nil, view.CellOptions{"cache": map[string]string{"config": "cell_default"}})
	got, err := cCached.(*articlesCell).Render(ctx)
	if err != nil || got != "dummy\n" {
		t.Fatalf("cached render = %q, %v", got, err)
	}

	// Pre-populated cache read
	if err := cache.Write(ctx, "my_key", "from cache", "cell_default"); err != nil {
		t.Fatal(err)
	}
	cRead, _ := v.Cell("Articles", nil, view.CellOptions{"cache": view.CellCacheConfig{Key: "my_key", Config: "cell_default"}})
	if got, err := cRead.(*articlesCell).Render(ctx); err != nil || got != "from cache" {
		t.Fatalf("cached read = %q, %v", got, err)
	}
}

// Ports: View/CellTest::testCachedRenderSimpleCustomTemplate, View/CellTest::testCachedRenderSimpleCustomTemplateViewBuilder, View/CellTest::testACachedViewCellReRendersWhenGivenADifferentTemplate
func TestCellCachedCustomTemplates(t *testing.T) {
	ctx := context.Background()
	tpls := cellTestTemplates()
	_ = cache.Drop("cell_custom")
	if err := cache.SetConfig("cell_custom", map[string]any{"className": "Array"}); err != nil {
		t.Fatal(err)
	}
	defer cache.Drop("cell_custom")

	v, _ := view.NewBuilder().BuildWith(tpls, newReq(), cakehttp.NewResponse(), nil)

	c1, _ := v.Cell("Articles::customTemplateViewBuilder", nil, view.CellOptions{"cache": view.CellCacheConfig{Key: "celltest", Config: "cell_custom"}})
	ac1 := c1.(*articlesCell)
	r1, err := ac1.Render(ctx)
	if err != nil || !strings.Contains(r1, "This is the alternate template") || ac1.counter != 1 {
		t.Fatalf("first render = %q, counter=%d, err=%v", r1, ac1.counter, err)
	}
	r2, err := ac1.Render(ctx)
	if err != nil || r2 != r1 || ac1.counter != 1 {
		t.Fatalf("second render should hit cache: %q, counter=%d, err=%v", r2, ac1.counter, err)
	}

	c2, _ := v.Cell("Articles::customTemplateViewBuilder", nil, view.CellOptions{"cache": view.CellCacheConfig{Config: "cell_custom"}})
	ac2 := c2.(*articlesCell)
	outA, err := ac2.Render(ctx, "alternate_teaser_list")
	if err != nil || !strings.Contains(outA, "This is the alternate template") {
		t.Fatalf("outA = %q, %v", outA, err)
	}
	outB, err := ac2.Render(ctx, "not_the_alternate_teaser_list")
	if err != nil || !strings.Contains(outB, "This is NOT the alternate template") {
		t.Fatalf("outB = %q, %v", outB, err)
	}
}
