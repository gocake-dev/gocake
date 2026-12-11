package console_test

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
)

// --- BannerHelper ---

// Ports: Console/Helper/BannerHelperTest::testOutputInvalidPadding
func TestBannerHelperInvalidPadding(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewBannerHelper(io)

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic for negative padding")
		}
		err, ok := r.(error)
		if !ok || !errors.Is(err, console.ErrInvalidDefinition) {
			t.Fatalf("panic = %v, want ErrInvalidDefinition", r)
		}
	}()
	h.WithPadding(-1)
}

// Ports: Console/Helper/BannerHelperTest::testOutputSuccess
func TestBannerHelperOutputSuccess(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewBannerHelper(io)

	if err := h.WithPadding(5).WithStyle("info.bg").Output([]string{"All done"}); err != nil {
		t.Fatalf("Output: %v", err)
	}
	want := []string{
		"",
		"<info.bg>                  </info.bg>",
		"<info.bg>     All done     </info.bg>",
		"<info.bg>                  </info.bg>",
		"",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/BannerHelperTest::testOutputPadding
func TestBannerHelperOutputPadding(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewBannerHelper(io)

	if err := h.WithPadding(1).WithStyle("info.bg").Output([]string{"All done"}); err != nil {
		t.Fatalf("Output: %v", err)
	}
	want := []string{
		"",
		"<info.bg>          </info.bg>",
		"<info.bg> All done </info.bg>",
		"<info.bg>          </info.bg>",
		"",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/BannerHelperTest::testOutputLongestLine
func TestBannerHelperOutputLongestLine(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewBannerHelper(io)

	if err := h.WithPadding(1).WithStyle("info.bg").Output([]string{"All done", "This line is longer", "tiny"}); err != nil {
		t.Fatalf("Output: %v", err)
	}
	want := []string{
		"",
		"<info.bg>                     </info.bg>",
		"<info.bg> All done            </info.bg>",
		"<info.bg> This line is longer </info.bg>",
		"<info.bg> tiny                </info.bg>",
		"<info.bg>                     </info.bg>",
		"",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}

	if err := h.Output(nil); !errors.Is(err, console.ErrConsole) {
		t.Fatalf("empty Output err = %v, want ErrConsole", err)
	}
}

// --- ProgressHelper ---

// Ports: Console/Helper/ProgressHelperTest::testInit
func TestProgressHelperInit(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	got := h.Init(console.ProgressOptions{Total: 200, Width: 50})
	if got != h {
		t.Fatal("Init should return receiver for chaining")
	}
}

// Ports: Console/Helper/ProgressHelperTest::testIncrementWithoutInit
func TestProgressHelperIncrementWithoutInit(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	h.Increment(10)
	h.Draw()
	want := []string{
		"",
		"======>                                                                      10%",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testOutputFailure
func TestProgressHelperOutputFailure(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	if err := h.Output(console.ProgressOptions{}); !errors.Is(err, console.ErrConsole) {
		t.Fatalf("err = %v, want ErrConsole", err)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testOutputSuccess
func TestProgressHelperOutputSuccess(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	err := h.Output(console.ProgressOptions{
		Callback: func(p *console.ProgressHelper) {
			p.Increment(20)
		},
	})
	if err != nil {
		t.Fatalf("Output: %v", err)
	}
	want := []string{
		"",
		"",
		"==============>                                                              20%",
		"",
		"=============================>                                               40%",
		"",
		"============================================>                                60%",
		"",
		"===========================================================>                 80%",
		"",
		"==========================================================================> 100%",
		"",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testOutputSuccessOptions
func TestProgressHelperOutputSuccessOptions(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	err := h.Output(console.ProgressOptions{
		Total: 10,
		Width: 20,
		Callback: func(p *console.ProgressHelper) {
			p.Increment(2)
		},
	})
	if err != nil {
		t.Fatalf("Output: %v", err)
	}
	want := []string{
		"",
		"",
		"==>              20%",
		"",
		"=====>           40%",
		"",
		"========>        60%",
		"",
		"===========>     80%",
		"",
		"==============> 100%",
		"",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testIncrementAndRender
func TestProgressHelperIncrementAndRender(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	h.Init()
	h.Increment(20)
	h.Draw()
	h.Increment(40.0)
	h.Draw()
	h.Increment(40)
	h.Draw()

	want := []string{
		"",
		"==============>                                                              20%",
		"",
		"============================================>                                60%",
		"",
		"==========================================================================> 100%",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testIncrementAndRenderChained
func TestProgressHelperIncrementAndRenderChained(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	h.Init().
		Increment(20).Draw().
		Increment(40).Draw().
		Increment(40).Draw()

	want := []string{
		"",
		"==============>                                                              20%",
		"",
		"============================================>                                60%",
		"",
		"==========================================================================> 100%",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testIncrementWithNegatives
func TestProgressHelperIncrementWithNegatives(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	h.Init()
	h.Increment(40).Draw()
	h.Increment(-60).Draw()
	h.Increment(80).Draw()

	want := []string{
		"",
		"=============================>                                               40%",
		"",
		"                                                                              0%",
		"",
		"===========================================================>                 80%",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testIncrementWithOptions
func TestProgressHelperIncrementWithOptions(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	h.Init(console.ProgressOptions{Total: 10, Width: 20})
	h.Increment(4).Draw()
	h.Increment(4).Draw()
	h.Increment(4).Draw()

	want := []string{
		"",
		"=====>           40%",
		"",
		"===========>     80%",
		"",
		"==============> 100%",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/ProgressHelperTest::testIncrementFloatPad
func TestProgressHelperIncrementFloatPad(t *testing.T) {
	stub := consoletest.NewStubOutput()
	io := console.NewConsoleIo(stub, nil, nil)
	h := console.NewProgressHelper(io)

	h.Init(console.ProgressOptions{Total: 50})
	for _, inc := range []float64{7, 7, 7, 7, 7, 3, 4, 8} {
		h.Increment(inc).Draw()
	}

	want := []string{
		"",
		"=========>                                                                   14%",
		"",
		"====================>                                                        28%",
		"",
		"==============================>                                              42%",
		"",
		"=========================================>                                   56%",
		"",
		"===================================================>                         70%",
		"",
		"========================================================>                    76%",
		"",
		"==============================================================>              84%",
		"",
		"==========================================================================> 100%",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// --- TreeHelper ---

// Ports: Console/Helper/TreeHelperTest::testEmptyTree
func TestTreeHelperEmptyTree(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.Output(nil)
	if len(stub.Messages()) != 0 {
		t.Fatalf("messages = %#v, want empty", stub.Messages())
	}
}

// Ports: Console/Helper/TreeHelperTest::testSingleList
func TestTreeHelperSingleList(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.Output([]console.TreeNode{
		console.TreeLeaf("one"),
		console.TreeLeaf("two"),
		console.TreeLeaf("three"),
	})
	want := []string{
		"├── one",
		"├── two",
		"└── three",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/TreeHelperTest::testNestedTree
func TestTreeHelperNestedTree(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.Output([]console.TreeNode{
		console.TreeLeaf("one"),
		console.TreeBranch("two",
			console.TreeBranch("two_1",
				console.TreeLeaf("two_1_1"),
				console.TreeLeaf("two_1_2"),
			),
			console.TreeBranch("two_2",
				console.TreeLeaf("two_2_1"),
				console.TreeLeaf("two_2_2"),
			),
		),
	})
	want := []string{
		"├── one",
		"└── two",
		"    ├── two_1",
		"    │   ├── two_1_1",
		"    │   └── two_1_2",
		"    └── two_2",
		"        ├── two_2_1",
		"        └── two_2_2",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/TreeHelperTest::testNestedTreeCustomIndent
func TestTreeHelperNestedTreeCustomIndent(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.BaseIndent = 1
	h.ElementIndent = 2
	h.Output([]console.TreeNode{
		console.TreeLeaf("one"),
		console.TreeBranch("two",
			console.TreeBranch("two_1",
				console.TreeLeaf("two_1_1"),
				console.TreeLeaf("two_1_2"),
			),
			console.TreeBranch("two_2",
				console.TreeLeaf("two_2_1"),
				console.TreeLeaf("two_2_2"),
			),
		),
	})
	want := []string{
		" ├── one",
		" └── two",
		"       ├── two_1",
		"       │     ├── two_1_1",
		"       │     └── two_1_2",
		"       └── two_2",
		"             ├── two_2_1",
		"             └── two_2_2",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/TreeHelperTest::testClosureValue
func TestTreeHelperClosureValue(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.Output([]console.TreeNode{
		console.TreeLeaf(func() string { return "from closure" }),
	})
	want := []string{"└── from closure"}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

type testUnitEnum int

func (e testUnitEnum) String() string { return "Basic" }

type testBackedEnum string

type testLabelledEnum int

func (e testLabelledEnum) Label() string { return "Is Low" }

var _ database.EnumLabeler = testLabelledEnum(0)

// Ports: Console/Helper/TreeHelperTest::testEnumValue
func TestTreeHelperEnumValue(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.Output([]console.TreeNode{
		console.TreeLeaf(testUnitEnum(0)),
		console.TreeLeaf(testBackedEnum("")),
		console.TreeLeaf(testLabelledEnum(1)),
	})
	want := []string{
		"├── Basic",
		"├── ",
		"└── Is Low",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// Ports: Console/Helper/TreeHelperTest::testBoolValue
func TestTreeHelperBoolValue(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.Output([]console.TreeNode{
		console.TreeLeaf(true),
		console.TreeLeaf(false),
	})
	want := []string{
		"├── true",
		"└── false",
	}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

type testStringer struct{}

func (testStringer) String() string { return "from stringable" }

// Ports: Console/Helper/TreeHelperTest::testStringbleValue
func TestTreeHelperStringableValue(t *testing.T) {
	stub := consoletest.NewStubOutput()
	h := console.NewTreeHelper(console.NewConsoleIo(stub, nil, nil))
	h.Output([]console.TreeNode{
		console.TreeLeaf(testStringer{}),
	})
	want := []string{"└── from stringable"}
	if !slices.Equal(stub.Messages(), want) {
		t.Fatalf("messages = %#v\nwant     = %#v", stub.Messages(), want)
	}
}

// --- HelperRegistry & ConsoleIo.Helper ---

type simpleTestHelper struct {
	io     *console.ConsoleIo
	config map[string]any
}

func (h *simpleTestHelper) Output(args []string) {
	h.io.Out("It works!" + strings.Join(args, " "))
}

type commandTestHelper struct {
	io *console.ConsoleIo
}

type examplePluginHelper struct {
	io *console.ConsoleIo
}

func newTestHelperRegistry() (*console.HelperRegistry, *consoletest.StubOutput, *console.ConsoleIo) {
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	in := consoletest.NewStubInput()
	io := console.NewConsoleIo(out, errOut, in)
	reg := console.NewHelperRegistry(io)
	reg.Register("Simple", func(io *console.ConsoleIo, cfg map[string]any) any {
		return &simpleTestHelper{io: io, config: cfg}
	})
	reg.Register("Command", func(io *console.ConsoleIo, _ map[string]any) any {
		return &commandTestHelper{io: io}
	})
	reg.Register("TestPlugin.Example", func(io *console.ConsoleIo, _ map[string]any) any {
		return &examplePluginHelper{io: io}
	})
	return reg, out, io
}

// Ports: Console/HelperRegistryTest::testLoad
func TestHelperRegistryLoad(t *testing.T) {
	reg, _, _ := newTestHelperRegistry()
	h, err := reg.Load("Simple")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, ok := h.(*simpleTestHelper); !ok {
		t.Fatalf("got %T, want *simpleTestHelper", h)
	}
	got, ok := reg.Get("Simple")
	if !ok || got != h {
		t.Fatalf("Get(Simple) = %v, %v", got, ok)
	}
	if !slices.Equal(reg.Loaded(), []string{"Simple"}) {
		t.Fatalf("Loaded = %v, want [Simple]", reg.Loaded())
	}
}

// Ports: Console/HelperRegistryTest::testLoadCommandNamespace
func TestHelperRegistryLoadCommandNamespace(t *testing.T) {
	reg, _, _ := newTestHelperRegistry()
	h, err := reg.Load("Command")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, ok := h.(*commandTestHelper); !ok {
		t.Fatalf("got %T, want *commandTestHelper", h)
	}
	if !slices.Equal(reg.Loaded(), []string{"Command"}) {
		t.Fatalf("Loaded = %v, want [Command]", reg.Loaded())
	}
}

// Ports: Console/HelperRegistryTest::testLoadWithConfig
func TestHelperRegistryLoadWithConfig(t *testing.T) {
	reg, _, _ := newTestHelperRegistry()
	h, err := reg.Load("Simple", map[string]any{"key": "value"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	sh := h.(*simpleTestHelper)
	if sh.config["key"] != "value" {
		t.Fatalf("config[key] = %v, want value", sh.config["key"])
	}
}

// Ports: Console/HelperRegistryTest::testLoadMissingHelper
func TestHelperRegistryLoadMissingHelper(t *testing.T) {
	reg, _, _ := newTestHelperRegistry()
	_, err := reg.Load("ThisTaskShouldAlwaysBeMissing")
	if !errors.Is(err, console.ErrMissingHelper) {
		t.Fatalf("err = %v, want ErrMissingHelper", err)
	}
}

// Ports: Console/HelperRegistryTest::testLoadWithAlias
func TestHelperRegistryLoadWithAlias(t *testing.T) {
	reg, _, _ := newTestHelperRegistry()
	h1, err := reg.Load("SimpleAliased", map[string]any{"className": "Simple"})
	if err != nil {
		t.Fatalf("Load SimpleAliased: %v", err)
	}
	if _, ok := h1.(*simpleTestHelper); !ok {
		t.Fatalf("got %T, want *simpleTestHelper", h1)
	}
	if !slices.Equal(reg.Loaded(), []string{"SimpleAliased"}) {
		t.Fatalf("Loaded = %v, want [SimpleAliased]", reg.Loaded())
	}

	h2, err := reg.Load("SomeHelper", map[string]any{"className": "TestPlugin.Example"})
	if err != nil {
		t.Fatalf("Load SomeHelper: %v", err)
	}
	if _, ok := h2.(*examplePluginHelper); !ok {
		t.Fatalf("got %T, want *examplePluginHelper", h2)
	}
	if !slices.Equal(reg.Loaded(), []string{"SimpleAliased", "SomeHelper"}) {
		t.Fatalf("Loaded = %v, want [SimpleAliased SomeHelper]", reg.Loaded())
	}
}

// Ports: Console/ConsoleIoTest::testHelper
func TestConsoleIoHelper(t *testing.T) {
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, consoletest.NewStubOutput(), consoletest.NewStubInput())
	io.Helpers().Register("Simple", func(io *console.ConsoleIo, cfg map[string]any) any {
		return &simpleTestHelper{io: io, config: cfg}
	})

	h, err := io.Helper("simple")
	if err != nil {
		t.Fatalf("Helper(simple): %v", err)
	}
	h.(*simpleTestHelper).Output([]string{"well", "ish"})

	if !slices.Equal(out.Messages(), []string{"It works!well ish"}) {
		t.Fatalf("messages = %#v, want [It works!well ish]", out.Messages())
	}
}

// --- ConsoleIo.SetLoggers ---

// Ports: Console/ConsoleIoTest::testSetLoggers
func TestConsoleIoSetLoggers(t *testing.T) {
	t.Cleanup(cakelog.Reset)
	cakelog.Reset()

	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())

	io.SetLoggers(true)
	if _, err := cakelog.GetEngine("stdout"); err != nil {
		t.Fatalf("expected stdout engine, got %v", err)
	}
	if _, err := cakelog.GetEngine("stderr"); err != nil {
		t.Fatalf("expected stderr engine, got %v", err)
	}

	io.SetLoggers(false)
	if _, err := cakelog.GetEngine("stdout"); err == nil {
		t.Fatal("expected stdout engine to be dropped")
	}
	if _, err := cakelog.GetEngine("stderr"); err == nil {
		t.Fatal("expected stderr engine to be dropped")
	}
}

// Ports: Console/ConsoleIoTest::testSetLoggersWithCustom
func TestConsoleIoSetLoggersWithCustom(t *testing.T) {
	t.Cleanup(cakelog.Reset)
	cakelog.Reset()

	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())

	if err := cakelog.SetConfig("console-logger", cakelog.Config{
		Engine: cakelog.NewConsoleOutputLog(out, nil),
		Levels: []slog.Level{cakelog.LevelError, cakelog.LevelWarning},
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}

	io.SetLoggers(true)
	if _, err := cakelog.GetEngine("stdout"); err == nil {
		t.Fatal("expected no stdout engine when custom console logger exists")
	}
	if _, err := cakelog.GetEngine("stderr"); err == nil {
		t.Fatal("expected no stderr engine when custom console logger exists")
	}
	if _, err := cakelog.GetEngine("console-logger"); err != nil {
		t.Fatalf("expected custom console-logger to remain, got %v", err)
	}

	io.SetLoggers(false)
	if _, err := cakelog.GetEngine("console-logger"); err != nil {
		t.Fatalf("expected custom console-logger to remain after SetLoggers(false), got %v", err)
	}
}

// Ports: Console/ConsoleIoTest::testSetLoggersQuiet
func TestConsoleIoSetLoggersQuiet(t *testing.T) {
	t.Cleanup(cakelog.Reset)
	cakelog.Reset()

	io := console.NewConsoleIo(consoletest.NewStubOutput(), consoletest.NewStubOutput(), consoletest.NewStubInput())
	io.SetLoggersForLevel(console.Quiet)

	if _, err := cakelog.GetEngine("stdout"); err == nil {
		t.Fatal("expected no stdout engine in quiet mode")
	}
	if _, err := cakelog.GetEngine("stderr"); err != nil {
		t.Fatalf("expected stderr engine in quiet mode, got %v", err)
	}
}

// Ports: Console/ConsoleIoTest::testSetLoggersVerbose
func TestConsoleIoSetLoggersVerbose(t *testing.T) {
	t.Cleanup(cakelog.Reset)
	cakelog.Reset()

	io := console.NewConsoleIo(consoletest.NewStubOutput(), consoletest.NewStubOutput(), consoletest.NewStubInput())
	io.SetLoggersForLevel(console.Verbose)

	if _, err := cakelog.GetEngine("stderr"); err != nil {
		t.Fatalf("expected stderr engine in verbose mode, got %v", err)
	}
	cfg, ok := cakelog.GetConfig("stdout")
	if !ok {
		t.Fatal("expected stdout config in verbose mode")
	}
	wantLevels := []slog.Level{cakelog.LevelNotice, cakelog.LevelInfo, cakelog.LevelDebug}
	if !slices.Equal(cfg.Levels, wantLevels) {
		t.Fatalf("stdout levels = %v, want %v", cfg.Levels, wantLevels)
	}
}
