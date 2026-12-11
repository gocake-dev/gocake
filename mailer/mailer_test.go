package mailer_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/view"
)

func setupMailerEnv(t *testing.T) *mailer.Mailer {
	t.Helper()
	mailer.DefaultTransportFactory.Reset()
	mailer.ResetConfig()
	cakelog.Reset()
	t.Cleanup(func() {
		mailer.DefaultTransportFactory.Reset()
		mailer.ResetConfig()
		cakelog.Reset()
		mailer.ResetMailers()
	})
	if err := mailer.SetTransportConfigs(map[string]any{
		"debug":        map[string]any{"className": "Debug"},
		"badClassName": map[string]any{"className": "TestFalse"},
	}); err != nil {
		t.Fatal(err)
	}
	m, err := mailer.New()
	if err != nil {
		t.Fatal(err)
	}
	attachTestTemplates(m)
	return m
}

func attachTestTemplates(m *mailer.Mailer) {
	appFS := fstest.MapFS{
		"email/text/default.html": &fstest.MapFile{
			Data: []byte(`{{.content}}`),
		},
		"email/html/default.html": &fstest.MapFile{
			Data: []byte(`<p>{{.content}}</p>`),
		},
		"email/text/custom.html": &fstest.MapFile{
			Data: []byte(`Here is your value: {{.value}}`),
		},
		"email/html/custom.html": &fstest.MapFile{
			Data: []byte(`<p>Here is your value: {{.value}}</p>`),
		},
		"email/text/japanese.html": &fstest.MapFile{
			Data: []byte(`ここにあなたの設定した値が入ります: {{.value}}`),
		},
		"email/text/custom_helper.html": &fstest.MapFile{
			Data: []byte(`Right now: {{(time).ToAtom .time}}`),
		},
		"email/html/html.html": &fstest.MapFile{
			Data: []byte(`<h1>HTML Ipsum Presents</h1><p>` + strings.Repeat("Lorem ipsum dolor sit amet ", 60) + `</p>`),
		},
		"email/html/image.html": &fstest.MapFile{
			Data: []byte(`{{(htmlHelper).Image "image.gif" "alt" "cool image" "width" "100" "height" "100" "fullBase" true}}`),
		},
		"layout/email/text/default.html": &fstest.MapFile{
			Data: []byte("{{fetch \"content\"}}\n\nThis email was sent using the CakePHP Framework, https://cakephp.org."),
		},
		"layout/email/html/default.html": &fstest.MapFile{
			Data: []byte("<!DOCTYPE html>\n<html>\n<body>\n{{fetch \"content\"}}\n<p>This email was sent using the <a href=\"https://cakephp.org\">CakePHP Framework</a></p>\n</body>\n</html>\n"),
		},
		"layout/email/text/japanese.html": &fstest.MapFile{
			Data: []byte("{{fetch \"content\"}}\n\nCakePHP Framework を使って送信したメールです。 https://cakephp.org."),
		},
	}
	themeFS := fstest.MapFS{
		"email/text/themed.html": &fstest.MapFile{
			Data: []byte(`In TestTheme {{(htmlHelper).Image "test.jpg"}}`),
		},
		"plugin/TestPlugin/email/text/test_plugin_tpl.html": &fstest.MapFile{
			Data: []byte(`Into TestPlugin. (themed)`),
		},
	}
	plugin1FS := fstest.MapFS{
		"email/text/test_plugin_tpl.html": &fstest.MapFile{
			Data: []byte(`Into TestPlugin.`),
		},
		"layout/email/text/plug_default.html": &fstest.MapFile{
			Data: []byte("{{fetch \"content\"}}\nThis email was sent using the TestPlugin."),
		},
	}
	plugin2FS := fstest.MapFS{
		"layout/email/text/default.html": &fstest.MapFile{
			Data: []byte("{{fetch \"content\"}}\nThis email was sent using TestPluginTwo."),
		},
	}
	m.GetRenderer().
		SetTemplateFS(appFS).
		SetThemeFS("TestTheme", themeFS).
		SetPluginFS("TestPlugin", plugin1FS).
		SetPluginFS("TestPluginTwo", plugin2FS)
}

// Ports: Mailer/MailerAwareTraitTest::testGetMailer
func TestMailerAwareTraitGetMailer(t *testing.T) {
	t.Cleanup(mailer.ResetMailers)
	mailer.RegisterMailer("Test", func(cfg ...any) (*mailer.Mailer, error) {
		m, err := mailer.New(cfg...)
		if err != nil {
			return nil, err
		}
		m.SetName("TestMailer")
		return m, nil
	})

	type stub struct {
		mailer.MailerAwareTrait
	}
	var s stub
	m, err := s.GetMailer("Test")
	if err != nil || m == nil {
		t.Fatalf("GetMailer err=%v", err)
	}
	m2, err := s.GetMailer("Test", map[string]any{"from": "admad@cakephp.org"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m2.GetFrom(), map[string]string{"admad@cakephp.org": "admad@cakephp.org"}) {
		t.Fatalf("GetFrom = %v", m2.GetFrom())
	}
}

// Ports: Mailer/MailerAwareTraitTest::testGetMailerThrowsException
func TestMailerAwareTraitGetMailerThrowsException(t *testing.T) {
	t.Cleanup(mailer.ResetMailers)
	mailer.ResetMailers()
	var s struct{ mailer.MailerAwareTrait }
	_, err := s.GetMailer("Test")
	if !errors.Is(err, mailer.ErrMissingMailer) || err.Error() != "Mailer class `Test` could not be found." {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/MailerDefaultProfileRestorationTest::testSendAction
func TestMailerDefaultProfileRestorationSendAction(t *testing.T) {
	m, err := mailer.New(map[string]any{"template": "cakephp"})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	m.RegisterAction("test", func(_ context.Context, _ *mailer.Mailer, args ...any) error {
		called = true
		if len(args) != 2 || args[0] != "foo" || args[1] != "bar" {
			t.Errorf("unexpected args: %v", args)
		}
		return nil
	})
	m.SetDeliverFunc(func(context.Context, ...string) (mailer.SendResult, error) {
		return mailer.SendResult{}, nil
	})

	if _, err := m.Send(context.Background(), "test", []any{"foo", "bar"}, nil); err != nil {
		t.Fatal(err)
	}
	if m.ViewBuilder().Template() != "cakephp" || !called {
		t.Fatalf("template=%q called=%v", m.ViewBuilder().Template(), called)
	}
}

// Ports: Mailer/MailerSendActionTest::testSendAction
func TestMailerSendAction(t *testing.T) {
	m, _ := mailer.New()
	called := false
	m.RegisterAction("test", func(_ context.Context, _ *mailer.Mailer, _ ...any) error {
		called = true
		return nil
	})
	m.SetDeliverFunc(func(context.Context, ...string) (mailer.SendResult, error) {
		return mailer.SendResult{}, nil
	})
	if _, err := m.Send(context.Background(), "test", []any{"foo", "bar"}, nil); err != nil {
		t.Fatal(err)
	}
	if m.ViewBuilder().Template() != "" || !called {
		t.Fatalf("expected restored empty template and called=true; got template=%q called=%v", m.ViewBuilder().Template(), called)
	}
}

// Ports: Mailer/MailerSendWithUnsetTemplateDefaultsToActionNameTest::testSendAction
func TestMailerSendWithUnsetTemplateDefaultsToActionName(t *testing.T) {
	m, _ := mailer.New()
	called := false
	var templateDuringDeliver string
	m.RegisterAction("test", func(_ context.Context, _ *mailer.Mailer, _ ...any) error {
		called = true
		return nil
	})
	m.SetDeliverFunc(func(context.Context, ...string) (mailer.SendResult, error) {
		templateDuringDeliver = m.ViewBuilder().Template()
		return mailer.SendResult{}, nil
	})
	if _, err := m.Send(context.Background(), "test", []any{"foo", "bar"}, nil); err != nil {
		t.Fatal(err)
	}
	if templateDuringDeliver != "test" || !called {
		t.Fatalf("templateDuringDeliver=%q called=%v", templateDuringDeliver, called)
	}
}

func TestMailerSendFailsEmailIsRestored(t *testing.T) {
	m, _ := mailer.New(map[string]any{"subject": "Original"})
	m.RegisterAction("welcome", func(_ context.Context, mm *mailer.Mailer, _ ...any) error {
		mm.SetSubject("Mutated")
		return nil
	})
	m.SetDeliverFunc(func(context.Context, ...string) (mailer.SendResult, error) {
		return mailer.SendResult{}, errors.New("kaboom")
	})
	if _, err := m.Send(context.Background(), "welcome", nil, nil); err == nil {
		t.Fatal("expected error to bubble up")
	}
	if m.GetSubject() != "Original" {
		t.Fatalf("expected subject restored to Original, got %q", m.GetSubject())
	}
}

// Ports: Mailer/MailerTest::testTransport
func TestMailerTransport(t *testing.T) {
	m := setupMailerEnv(t)
	res, err := m.SetTransport("debug")
	if err != nil || res != m {
		t.Fatalf("SetTransport err=%v", err)
	}
	tr, err := m.GetTransport()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tr.(*mailer.DebugTransport); !ok {
		t.Fatalf("expected *DebugTransport, got %T", tr)
	}
	custom := mailer.NewDebugTransport()
	_, _ = m.SetTransport(custom)
	got, _ := m.GetTransport()
	if got != custom {
		t.Fatal("expected custom transport instance")
	}
}

// Ports: Mailer/MailerTest::testTransportInvalid
func TestMailerTransportInvalid(t *testing.T) {
	m := setupMailerEnv(t)
	_, err := m.SetTransport("Invalid")
	if !errors.Is(err, mailer.ErrInvalidArgument) || !strings.Contains(err.Error(), "The `Invalid` transport configuration does not exist") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/MailerTest::testSetMessage
func TestMailerSetMessage(t *testing.T) {
	m := setupMailerEnv(t)
	orig := m.GetMessage()
	if orig == nil {
		t.Fatal("expected initial Message")
	}
	nm, _ := mailer.NewMessage()
	m.SetMessage(nm)
	if m.GetMessage() != nm || m.GetMessage() == orig {
		t.Fatal("SetMessage did not replace message")
	}
}

// Ports: Mailer/MailerTest::testConfig
func TestMailerConfig(t *testing.T) {
	_ = setupMailerEnv(t)
	settings := map[string]any{
		"to":   "mark@example.com",
		"from": "noreply@example.com",
	}
	if err := mailer.SetConfig("test", settings); err != nil {
		t.Fatal(err)
	}
	got, ok := mailer.GetConfig("test")
	if !ok || !reflect.DeepEqual(got, settings) {
		t.Fatalf("got %v (%v)", got, ok)
	}
	m, err := mailer.New("test")
	if err != nil {
		t.Fatal(err)
	}
	if m.GetTo()["mark@example.com"] != "mark@example.com" {
		t.Fatalf("GetTo = %v", m.GetTo())
	}
}

// Ports: Mailer/MailerTest::testConfigErrorOnDuplicate
func TestMailerConfigErrorOnDuplicate(t *testing.T) {
	_ = setupMailerEnv(t)
	settings := map[string]any{"to": "mark@example.com", "from": "noreply@example.com"}
	if err := mailer.SetConfig("test", settings); err != nil {
		t.Fatal(err)
	}
	if err := mailer.SetConfig("test", settings); !errors.Is(err, core.ErrConfigExists) {
		t.Fatalf("expected core.ErrConfigExists, got %v", err)
	}
}

// Ports: Mailer/MailerTest::testConstructWithConfigArray
func TestMailerConstructWithConfigArray(t *testing.T) {
	_ = setupMailerEnv(t)
	cfg := map[string]any{
		"from":      map[string]string{"some@example.com": "My website"},
		"to":        "test@example.com",
		"subject":   "Test mail subject",
		"transport": "debug",
	}
	m, err := mailer.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.GetTo(), map[string]string{"test@example.com": "test@example.com"}) {
		t.Fatalf("GetTo = %v", m.GetTo())
	}
	if !reflect.DeepEqual(m.GetFrom(), map[string]string{"some@example.com": "My website"}) {
		t.Fatalf("GetFrom = %v", m.GetFrom())
	}
	if m.GetSubject() != "Test mail subject" {
		t.Fatalf("subject = %q", m.GetSubject())
	}
	tr, _ := m.GetTransport()
	if _, ok := tr.(*mailer.DebugTransport); !ok {
		t.Fatalf("transport = %T", tr)
	}
	res, err := m.Deliver(context.Background(), "This is the message")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Headers, "Message-ID: ") || !strings.Contains(res.Headers, "To: ") {
		t.Fatalf("headers:\n%s", res.Headers)
	}
}

// Ports: Mailer/MailerTest::testConfigArrayWithLayoutWithoutTemplate
func TestMailerConfigArrayWithLayoutWithoutTemplate(t *testing.T) {
	_ = setupMailerEnv(t)
	m, err := mailer.New(map[string]any{
		"from":      map[string]string{"some@example.com": "My website"},
		"to":        "test@example.com",
		"subject":   "Test mail subject",
		"transport": "debug",
		"layout":    "custom",
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.ViewBuilder().Template() != "" || m.ViewBuilder().Layout() != "custom" {
		t.Fatalf("template=%q layout=%q", m.ViewBuilder().Template(), m.ViewBuilder().Layout())
	}
}

// Ports: Mailer/MailerTest::testConstructWithConfigString
func TestMailerConstructWithConfigString(t *testing.T) {
	_ = setupMailerEnv(t)
	cfg := map[string]any{
		"from":      map[string]string{"some@example.com": "My website"},
		"to":        "test@example.com",
		"subject":   "Test mail subject",
		"transport": "debug",
	}
	_ = mailer.SetConfig("test", cfg)
	m, err := mailer.New("test")
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.Deliver(context.Background(), "This is the message")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Headers, "Message-ID: ") || !strings.Contains(res.Headers, "To: ") {
		t.Fatalf("headers:\n%s", res.Headers)
	}
}

// Ports: Mailer/MailerTest::testSetProfile
func TestMailerSetProfile(t *testing.T) {
	m := setupMailerEnv(t)
	if _, err := m.SetProfile(map[string]any{"to": "foo@bar.com"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.GetTo(), map[string]string{"foo@bar.com": "foo@bar.com"}) {
		t.Fatalf("GetTo = %v", m.GetTo())
	}
}

// Ports: Mailer/MailerTest::testDefaultProfile
func TestMailerDefaultProfile(t *testing.T) {
	_ = setupMailerEnv(t)
	_ = mailer.SetConfig("default", map[string]any{"to": "foo@bar.com", "from": "from@bar.com"})
	m, err := mailer.New()
	if err != nil {
		t.Fatal(err)
	}
	if m.GetTo()["foo@bar.com"] != "foo@bar.com" || m.GetFrom()["from@bar.com"] != "from@bar.com" {
		t.Fatalf("to=%v from=%v", m.GetTo(), m.GetFrom())
	}
}

// Ports: Mailer/MailerTest::testProfileInvalid
func TestMailerProfileInvalid(t *testing.T) {
	m := setupMailerEnv(t)
	_, err := m.SetProfile("derp")
	if !errors.Is(err, mailer.ErrInvalidArgument) || !strings.Contains(err.Error(), "unknown email configuration `derp`") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/MailerTest::testUseConfigString
func TestMailerUseConfigString(t *testing.T) {
	m := setupMailerEnv(t)
	cfg := map[string]any{
		"from":       map[string]string{"some@example.com": "My website"},
		"to":         map[string]string{"test@example.com": "Testname"},
		"subject":    "Test mail subject",
		"transport":  "debug",
		"theme":      "TestTheme",
		"helpers":    []string{"Html", "Form"},
		"autoLayout": false,
	}
	_ = mailer.SetConfig("test", cfg)
	if _, err := m.SetProfile("test"); err != nil {
		t.Fatal(err)
	}
	if m.ViewBuilder().Theme() != "TestTheme" || m.ViewBuilder().IsAutoLayoutEnabled() {
		t.Fatalf("theme=%q autoLayout=%v", m.ViewBuilder().Theme(), m.ViewBuilder().IsAutoLayoutEnabled())
	}
	wantHelpers := map[string]map[string]any{"Html": {}, "Form": {}}
	if !reflect.DeepEqual(m.ViewBuilder().GetHelpers(), wantHelpers) {
		t.Fatalf("helpers = %#v", m.ViewBuilder().GetHelpers())
	}
}

// Ports: Mailer/MailerTest::testDefaultTransport
func TestMailerDefaultTransport(t *testing.T) {
	_ = setupMailerEnv(t)
	inst := mailer.NewDebugTransport()
	_ = mailer.SetConfig("default", map[string]any{"from": "tester@example.org", "transport": "default"})
	_ = mailer.SetTransportConfig("default", inst)

	m, err := mailer.New("default")
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.GetTransport()
	if err != nil || got != inst {
		t.Fatalf("got %v, %v", got, err)
	}
}

// Ports: Mailer/MailerTest::testProxies
func TestMailerProxies(t *testing.T) {
	dir := t.TempDir()
	f := writeTempFile(t, dir, "ApplicationWithDefaultRoutes.php", "<?php")
	m, _ := mailer.New()
	res, err := m.SetHeaders(map[string]any{"X-Something": "nice"})
	if err != nil || res != m || m.GetMessage().GetHeaders()["X-Something"] != "nice" {
		t.Fatalf("headers proxy failed: %v", err)
	}
	res, err = m.SetAttachments(mailer.Attachment{File: f, Mimetype: "text/plain"})
	if err != nil || res != m || m.GetMessage().GetAttachments()["ApplicationWithDefaultRoutes.php"].Mimetype != "text/plain" {
		t.Fatalf("attachments proxy failed: %v", err)
	}
}

// Ports: Mailer/MailerTest::testGetSetProxies
func TestMailerGetSetProxies(t *testing.T) {
	m, _ := mailer.New()
	res, err := m.SetTo("test@example.com")
	if err != nil || res != m {
		t.Fatal(err)
	}
	res, err = res.SetCc("cc@example.com")
	if err != nil || res != m {
		t.Fatal(err)
	}
	if m.GetTo()["test@example.com"] != "test@example.com" || m.GetCc()["cc@example.com"] != "cc@example.com" {
		t.Fatalf("to=%v cc=%v", m.GetTo(), m.GetCc())
	}
}

// Ports: Mailer/MailerTest::testSet
func TestMailerSetViewVars(t *testing.T) {
	m, _ := mailer.New()
	res := m.SetViewVar("key", "value")
	if res != m || !reflect.DeepEqual(m.GetRenderer().ViewBuilder().Vars(), map[string]any{"key": "value"}) {
		t.Fatalf("vars = %v", m.GetRenderer().ViewBuilder().Vars())
	}
}

// Ports: Mailer/MailerTest::testRenderWithLayoutAndAttachment
func TestMailerRenderWithLayoutAndAttachment(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "ApplicationWithDefaultRoutes.php", "<?php")

	_, _ = m.SetEmailFormat("html")
	m.ViewBuilder().SetTemplate("html")
	_, _ = m.SetAttachments(mailer.Attachment{File: f})
	if _, err := m.Render(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(m.GetBody()) == 0 {
		t.Fatal("expected non-empty body")
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(m.Boundary()) {
		t.Fatalf("invalid boundary %q", m.Boundary())
	}
}

// Ports: Mailer/MailerTest::testSendWithNoContentDoesNotOverwriteViewVar
func TestMailerSendWithNoContentDoesNotOverwriteViewVar(t *testing.T) {
	m := setupMailerEnv(t)
	m.Reset()
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("text")
	m.ViewBuilder().SetTemplate("default").SetVars(map[string]any{"content": "A message to you"})

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "A message to you") {
		t.Fatalf("got %q", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendWithContent
func TestMailerSendWithContent(t *testing.T) {
	m := setupMailerEnv(t)
	m.Reset()
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")

	res, err := m.Deliver(context.Background(), "Here is my body, with multi lines.\nThis is the second line.\r\n\r\nAnd the last.")
	if err != nil {
		t.Fatal(err)
	}
	want := "Here is my body, with multi lines.\r\nThis is the second line.\r\n\r\nAnd the last.\r\n\r\n"
	if res.Message != want {
		t.Fatalf("got %q, want %q", res.Message, want)
	}
	if !strings.Contains(res.Headers, "Date: ") || !strings.Contains(res.Headers, "Message-ID: ") || !strings.Contains(res.Headers, "To: ") {
		t.Fatalf("headers:\n%s", res.Headers)
	}

	res, err = m.Deliver(context.Background(), "Other body")
	if err != nil {
		t.Fatal(err)
	}
	if res.Message != "Other body\r\n\r\n" {
		t.Fatalf("second body got %q", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendWithoutTransport
func TestMailerSendWithoutTransport(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTo("cake@cakephp.org")
	_, _ = m.SetFrom("cake@cakephp.org")
	m.SetSubject("My title")
	_, err := m.Send(context.Background(), "", nil, nil)
	if !errors.Is(err, mailer.ErrMissingTransport) {
		t.Fatalf("expected ErrMissingTransport, got %v", err)
	}
}

// Ports: Mailer/MailerTest::testSendNoTemplateWithAttachments
func TestMailerSendNoTemplateWithAttachments(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "ApplicationWithDefaultRoutes.php", "<?php // routes")

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("text")
	_, _ = m.SetAttachments(mailer.Attachment{File: f})

	res, err := m.Deliver(context.Background(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	b := m.Boundary()
	if !strings.Contains(res.Headers, `Content-Type: multipart/mixed; boundary="`+b+`"`) {
		t.Fatalf("headers:\n%s", res.Headers)
	}
	want := "--" + b + "\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\nHello\r\n\r\n\r\n" +
		"--" + b + "\r\n" +
		"Content-Disposition: attachment; filename=\"ApplicationWithDefaultRoutes.php\"\r\n" +
		"Content-Type: text/x-php\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n"
	if !strings.Contains(res.Message, want) {
		t.Fatalf("got:\n%s\nwant substring:\n%s", res.Message, want)
	}
}

// Ports: Mailer/MailerTest::testSendNoTemplateWithDataStringAttachment
func TestMailerSendNoTemplateWithDataStringAttachment(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("text")
	data := []byte("GIF89a_fake_gif_payload")
	_, _ = m.SetAttachments(mailer.Attachment{
		Name:     "cake.icon.gif",
		RawData:  data,
		Mimetype: "image/gif",
	})
	res, err := m.Deliver(context.Background(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	b := m.Boundary()
	want := "--" + b + "\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\nHello\r\n\r\n\r\n" +
		"--" + b + "\r\n" +
		"Content-Disposition: attachment; filename=\"cake.icon.gif\"\r\n" +
		"Content-Type: image/gif\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		base64.StdEncoding.EncodeToString(data) + "\r\n"
	if !strings.Contains(res.Message, want) {
		t.Fatalf("got:\n%s\nwant substring:\n%s", res.Message, want)
	}
}

// Ports: Mailer/MailerTest::testSendNoTemplateWithAttachmentsAsBoth
func TestMailerSendNoTemplateWithAttachmentsAsBoth(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "VERSION.txt", "5.0.0\n")

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("both")
	_, _ = m.SetAttachments(mailer.Attachment{File: f})

	res, err := m.Deliver(context.Background(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	b := m.Boundary()
	want := "--" + b + "\r\n" +
		`Content-Type: multipart/alternative; boundary="alt-` + b + "\"\r\n\r\n" +
		"--alt-" + b + "\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\nHello\r\n\r\n\r\n" +
		"--alt-" + b + "\r\n" +
		"Content-Type: text/html; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\nHello\r\n\r\n\r\n" +
		"--alt-" + b + "--\r\n\r\n" +
		"--" + b + "\r\n" +
		"Content-Disposition: attachment; filename=\"VERSION.txt\"\r\n" +
		"Content-Type: text/plain\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n"
	if !strings.Contains(res.Message, want) {
		t.Fatalf("got:\n%s\nwant substring:\n%s", res.Message, want)
	}
}

// Ports: Mailer/MailerTest::testSendWithInlineAttachments
func TestMailerSendWithInlineAttachments(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "VERSION.txt", "5.0.0\n")

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("both")
	_, _ = m.SetAttachments(mailer.Attachment{Name: "cake.png", File: f, ContentID: "abc123"})

	res, err := m.Deliver(context.Background(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	b := m.Boundary()
	want := "--" + b + "\r\n" +
		`Content-Type: multipart/related; boundary="rel-` + b + "\"\r\n\r\n" +
		"--rel-" + b + "\r\n" +
		`Content-Type: multipart/alternative; boundary="alt-` + b + "\"\r\n\r\n" +
		"--alt-" + b + "\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\nHello\r\n\r\n\r\n" +
		"--alt-" + b + "\r\n" +
		"Content-Type: text/html; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\nHello\r\n\r\n\r\n" +
		"--alt-" + b + "--\r\n\r\n" +
		"--rel-" + b + "\r\n" +
		"Content-Disposition: inline; filename=\"cake.png\"\r\n" +
		"Content-Type: text/plain\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"Content-ID: <abc123>\r\n\r\n"
	if !strings.Contains(res.Message, want) || !strings.Contains(res.Message, "--rel-"+b+"--") || !strings.Contains(res.Message, "--"+b+"--") {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendWithInlineAttachmentsHtmlOnly
func TestMailerSendWithInlineAttachmentsHtmlOnly(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "VERSION.txt", "5.0.0\n")

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("html")
	_, _ = m.SetAttachments(mailer.Attachment{Name: "cake.png", File: f, ContentID: "abc123"})

	res, err := m.Deliver(context.Background(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	b := m.Boundary()
	want := "--" + b + "\r\n" +
		`Content-Type: multipart/related; boundary="rel-` + b + "\"\r\n\r\n" +
		"--rel-" + b + "\r\n" +
		"Content-Type: text/html; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n\r\nHello\r\n\r\n\r\n" +
		"--rel-" + b + "\r\n" +
		"Content-Disposition: inline; filename=\"cake.png\"\r\n" +
		"Content-Type: text/plain\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"Content-ID: <abc123>\r\n\r\n"
	if !strings.Contains(res.Message, want) {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendWithInlineAttachmentsMultibyteName
func TestMailerSendWithInlineAttachmentsMultibyteName(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "VERSION.txt", "5.0.0\n")
	name := "日本語の名前"

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("html")
	_, _ = m.SetAttachments(mailer.Attachment{Name: name, File: f, ContentID: "abc123"})

	res, err := m.Deliver(context.Background(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	wantEnc := "filename*=utf-8''%E6%97%A5%E6%9C%AC%E8%AA%9E%E3%81%AE%E5%90%8D%E5%89%8D"
	if !strings.Contains(res.Message, wantEnc) {
		t.Fatalf("missing RFC 5987 filename*:\n%s", res.Message)
	}
	re := regexp.MustCompile(`utf-8''([^\s]+)`)
	match := re.FindStringSubmatch(res.Message)
	if len(match) != 2 {
		t.Fatalf("could not extract encoded filename from:\n%s", res.Message)
	}
	decoded, err := url.PathUnescape(match[1])
	if err != nil || decoded != name {
		t.Fatalf("decoded=%q err=%v, want %q", decoded, err, name)
	}
}

// Ports: Mailer/MailerTest::testSendWithNoContentDispositionAttachments
func TestMailerSendWithNoContentDispositionAttachments(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "VERSION.txt", "5.0.0\n")

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("text")
	_, _ = m.SetAttachments(mailer.Attachment{Name: "cake.png", File: f, ContentDisposition: mailer.BoolPtr(false)})

	res, err := m.Deliver(context.Background(), "Hello")
	if err != nil {
		t.Fatal(err)
	}
	b := m.Boundary()
	want := "--" + b + "\r\n" +
		"Content-Type: text/plain\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n"
	if !strings.Contains(res.Message, want) || strings.Contains(res.Message, "Content-Disposition:") {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRender
func TestMailerSendRender(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("default")

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "This email was sent using the CakePHP Framework") {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRenderNoLayout
func TestMailerSendRenderNoLayout(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("default").SetVar("content", "message body.").DisableAutoLayout()

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "message body.") || strings.Contains(res.Message, "CakePHP Framework") {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRenderBoth
func TestMailerSendRenderBoth(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("default")
	_, _ = m.SetEmailFormat("both")

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := m.Boundary()
	if !strings.Contains(res.Headers, `Content-Type: multipart/alternative; boundary="`+b+`"`) {
		t.Fatalf("headers:\n%s", res.Headers)
	}
	if !strings.Contains(res.Message, "This email was sent using the CakePHP Framework, https://cakephp.org.") ||
		!strings.Contains(res.Message, "<!DOCTYPE html") ||
		!strings.HasSuffix(res.Message, "--"+b+"--\r\n") {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRenderJapanese
func TestMailerSendRenderJapanese(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("default").SetLayout("japanese")
	m.SetCharset("ISO-2022-JP")

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "\x1b$B") || !strings.Contains(res.Message, "https://cakephp.org.") {
		t.Fatalf("expected ISO-2022-JP rendered message, got %q", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRenderThemed
func TestMailerSendRenderThemed(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTheme("TestTheme").SetTemplate("themed")

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "In TestTheme") || !strings.Contains(res.Message, "/test_theme/img/test.jpg") {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRenderWithHTML
func TestMailerSendRenderWithHTML(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	_, _ = m.SetEmailFormat("html")
	m.ViewBuilder().SetTemplate("html")

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "<h1>HTML Ipsum Presents</h1>") {
		t.Fatalf("got:\n%s", res.Message)
	}
	assertLineLengths(t, res.Message)
}

// Ports: Mailer/MailerTest::testSendRenderWithVars
func TestMailerSendRenderWithVars(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("custom")
	m.SetViewVars(map[string]any{"value": 12345})

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "Here is your value: 12345") {
		t.Fatalf("got:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRenderWithVarsJapanese
func TestMailerSendRenderWithVarsJapanese(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("japanese")
	m.SetViewVars(map[string]any{"value": "日本語の差し込み123"})
	m.SetCharset("ISO-2022-JP")

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "\x1b$B") || !strings.Contains(res.Message, "123") {
		t.Fatalf("got %q", res.Message)
	}
}

// Ports: Mailer/MailerTest::testSendRenderWithHelpers
func TestMailerSendRenderWithHelpers(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	ts := time.Now().Unix()
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("custom_helper").SetLayout("default").SetHelpers([]string{"Time"})
	m.SetViewVars(map[string]any{"time": ts})

	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "Right now: " + time.Unix(ts, 0).Format(time.RFC3339)
	if !strings.Contains(res.Message, want) {
		t.Fatalf("got:\n%s\nwant substring: %q", res.Message, want)
	}
	if !reflect.DeepEqual(m.ViewBuilder().GetHelpers(), map[string]map[string]any{"Time": {}}) {
		t.Fatalf("helpers = %#v", m.ViewBuilder().GetHelpers())
	}
}

// Ports: Mailer/MailerTest::testSendRenderWithImage
func TestMailerSendRenderWithImage(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("image")
	_, _ = m.SetEmailFormat("html")

	server := os.Getenv("SERVER_NAME")
	if server == "" {
		server = "localhost"
	}
	if port := os.Getenv("SERVER_PORT"); port != "" && port != "80" {
		server += ":" + port
	}
	want := `<img src="http://` + server + `/img/image.gif" alt="cool image" height="100" width="100"`
	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, want) {
		t.Fatalf("got:\n%s\nwant substring: %q", res.Message, want)
	}
}

// Ports: Mailer/MailerTest::testSendRenderPlugin
func TestMailerSendRenderPlugin(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")

	m.ViewBuilder().SetTemplate("TestPlugin.test_plugin_tpl").SetLayout("default")
	res, err := m.Send(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "Into TestPlugin.") || !strings.Contains(res.Message, "CakePHP Framework") {
		t.Fatalf("case 1 got:\n%s", res.Message)
	}

	m.ViewBuilder().SetTemplate("TestPlugin.test_plugin_tpl").SetLayout("TestPlugin.plug_default")
	res, err = m.Send(context.Background(), "", nil, nil)
	if err != nil || !strings.Contains(res.Message, "Into TestPlugin.") || !strings.Contains(res.Message, "using the TestPlugin.") {
		t.Fatalf("case 2 err=%v got:\n%s", err, res.Message)
	}

	m.ViewBuilder().SetTemplate("TestPlugin.test_plugin_tpl").SetLayout("plug_default")
	res, err = m.Send(context.Background(), "", nil, nil)
	if err != nil || !strings.Contains(res.Message, "Into TestPlugin.") || !strings.Contains(res.Message, "using the TestPlugin.") {
		t.Fatalf("case 3 err=%v got:\n%s", err, res.Message)
	}

	m.ViewBuilder().SetTemplate("TestPlugin.test_plugin_tpl").SetLayout("TestPluginTwo.default")
	res, err = m.Send(context.Background(), "", nil, nil)
	if err != nil || !strings.Contains(res.Message, "Into TestPlugin.") || !strings.Contains(res.Message, "using TestPluginTwo.") {
		t.Fatalf("case 4 err=%v got:\n%s", err, res.Message)
	}

	m.ViewBuilder().SetTheme("TestTheme")
	res, err = m.Send(context.Background(), "", nil, nil)
	if err != nil || !strings.Contains(res.Message, "Into TestPlugin. (themed)") {
		t.Fatalf("case 5 err=%v got:\n%s", err, res.Message)
	}

	m.SetViewVars(map[string]any{"value": 12345})
	m.ViewBuilder().SetTemplate("custom").SetLayout("TestPlugin.plug_default")
	res, err = m.Send(context.Background(), "", nil, nil)
	if err != nil || !strings.Contains(res.Message, "Here is your value: 12345") || !strings.Contains(res.Message, "using the TestPlugin.") {
		t.Fatalf("case 6 err=%v got:\n%s", err, res.Message)
	}
}

// Ports: Mailer/MailerTest::testMissingTemplateException
func TestMailerMissingTemplateException(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("fooo")

	_, err := m.Send(context.Background(), "", nil, nil)
	if !errors.Is(err, view.ErrMissingTemplate) {
		t.Fatalf("expected view.ErrMissingTemplate, got %v", err)
	}
}

// Ports: Mailer/MailerTest::testSendMultipleMIME
func TestMailerSendMultipleMIME(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "ApplicationWithDefaultRoutes.php", "<?php")

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("custom")
	m.SetViewVars(map[string]any{"value": 12345})
	_, _ = m.SetEmailFormat("both")

	if _, err := m.Send(context.Background(), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	body := strings.Join(m.GetBody(), "\n")
	b := m.Boundary()
	if b == "" || !strings.Contains(body, "--"+b) || !strings.Contains(body, "--"+b+"--") {
		t.Fatalf("missing boundary %q in:\n%s", b, body)
	}

	_, _ = m.SetAttachments(mailer.Attachment{Name: "fake.php", File: f})
	if _, err := m.Send(context.Background(), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	body = strings.Join(m.GetBody(), "\n")
	b = m.Boundary()
	if !strings.Contains(body, "--alt-"+b) || !strings.Contains(body, "--alt-"+b+"--") {
		t.Fatalf("missing alt boundary in:\n%s", body)
	}
}

// Ports: Mailer/MailerTest::testSendAttachment
func TestMailerSendAttachment(t *testing.T) {
	m := setupMailerEnv(t)
	dir := t.TempDir()
	f := writeTempFile(t, dir, "ApplicationWithDefaultRoutes.php", "<?php")

	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")

	_, _ = m.SetAttachments(mailer.Attachment{File: f})
	_, _ = m.SetBodyText("body")
	res, _ := m.Send(context.Background(), "", nil, nil)
	if !strings.Contains(res.Message, "Content-Disposition: attachment; filename=\"ApplicationWithDefaultRoutes.php\"\r\nContent-Type: text/x-php\r\nContent-Transfer-Encoding: base64\r\n") {
		t.Fatalf("case 1:\n%s", res.Message)
	}

	_, _ = m.SetAttachments(mailer.Attachment{Name: "my.file.txt", File: f})
	res, _ = m.Send(context.Background(), "", nil, nil)
	if !strings.Contains(res.Message, "Content-Disposition: attachment; filename=\"my.file.txt\"\r\nContent-Type: text/x-php\r\nContent-Transfer-Encoding: base64\r\n") {
		t.Fatalf("case 2:\n%s", res.Message)
	}

	_, _ = m.SetAttachments(mailer.Attachment{Name: "file.txt", File: f, Mimetype: "text/plain"})
	res, _ = m.Send(context.Background(), "", nil, nil)
	if !strings.Contains(res.Message, "Content-Disposition: attachment; filename=\"file.txt\"\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n") {
		t.Fatalf("case 3:\n%s", res.Message)
	}

	_, _ = m.SetAttachments(mailer.Attachment{Name: "file2.txt", File: f, Mimetype: "text/plain", ContentID: "a1b1c1"})
	res, _ = m.Send(context.Background(), "", nil, nil)
	if !strings.Contains(res.Message, "Content-Disposition: inline; filename=\"file2.txt\"\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <a1b1c1>\r\n") {
		t.Fatalf("case 4:\n%s", res.Message)
	}
}

// Ports: Mailer/MailerTest::testGetBody
func TestMailerGetBody(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")
	m.ViewBuilder().SetTemplate("default")
	_, _ = m.SetEmailFormat("both")

	if _, err := m.Send(context.Background(), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.GetBodyHtml(), `<p>This email was sent using the <a href="https://cakephp.org">CakePHP Framework</a></p>`) {
		t.Fatalf("html = %q", m.GetBodyHtml())
	}
	if !strings.Contains(m.GetBodyText(), "This email was sent using the CakePHP Framework, https://cakephp.org.") {
		t.Fatalf("text = %q", m.GetBodyText())
	}
	joined := strings.Join(m.GetBody(), "\n")
	if !strings.Contains(joined, "Content-Type: text/plain; charset=UTF-8") ||
		!strings.Contains(joined, "Content-Type: text/html; charset=UTF-8") ||
		!strings.Contains(joined, "Content-Transfer-Encoding: 8bit") {
		t.Fatalf("UTF-8 body:\n%s", joined)
	}

	m.SetCharset("ISO-2022-JP")
	if _, err := m.Send(context.Background(), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(m.GetBody(), "\n")
	if !strings.Contains(joined, "Content-Type: text/plain; charset=ISO-2022-JP") ||
		!strings.Contains(joined, "Content-Type: text/html; charset=ISO-2022-JP") ||
		!strings.Contains(joined, "Content-Transfer-Encoding: 7bit") {
		t.Fatalf("ISO-2022-JP body:\n%s", joined)
	}
}

// Ports: Mailer/MailerTest::testZeroOnlyLinesNotBeingEmptied
func TestMailerZeroOnlyLinesNotBeingEmptied(t *testing.T) {
	m := setupMailerEnv(t)
	m.Reset()
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("Wordwrap Test")

	msg := "Lorem\r\n0\r\n0\r\nipsum"
	res, err := m.Deliver(context.Background(), msg)
	if err != nil {
		t.Fatal(err)
	}
	if res.Message != msg+"\r\n\r\n" {
		t.Fatalf("got %q, want %q", res.Message, msg+"\r\n\r\n")
	}
}

// Ports: Mailer/MailerTest::testReset
func TestMailerReset(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTo("cake@cakephp.org")
	m.ViewBuilder().SetTheme("TestTheme")
	m.SetEmailPattern(mailer.StringPtr("/.+@.+\\..+/i"))

	m.Reset()
	if len(m.GetTo()) != 0 || m.ViewBuilder().Theme() != "" {
		t.Fatalf("to=%v theme=%q", m.GetTo(), m.ViewBuilder().Theme())
	}
	if p := m.GetEmailPattern(); p == nil || *p != mailer.EmailPattern {
		t.Fatalf("pattern = %v", p)
	}
}

// Ports: Mailer/MailerTest::testRestore
func TestMailerRestore(t *testing.T) {
	m := setupMailerEnv(t)
	m.RegisterAction("dummy", func(_ context.Context, mm *mailer.Mailer, _ ...any) error {
		mm.Reset()
		_, err := mm.SetTransport(mailer.NewDebugTransport())
		return err
	})
	if _, err := m.Send(context.Background(), "dummy", nil, nil); err != nil {
		t.Fatal(err)
	}
}

// Ports: Mailer/MailerTest::testSendWithLog
func TestMailerSendWithLog(t *testing.T) {
	m := setupMailerEnv(t)
	arr := &cakelog.ArrayLog{}
	_ = cakelog.SetConfig("email", arr)

	_, _ = m.SetTransport("debug")
	_, _ = m.SetTo("me@cakephp.org")
	_, _ = m.SetFrom("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetProfile(map[string]any{"log": "debug"})

	if _, err := m.Deliver(context.Background(), "Logging This"); err != nil {
		t.Fatal(err)
	}
	msgs := arr.Read()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Logging This") ||
		!strings.Contains(msgs[0], "cake@cakephp.org") || !strings.Contains(msgs[0], "me@cakephp.org") {
		t.Fatalf("logs = %#v", msgs)
	}
}

// Ports: Mailer/MailerTest::testSendWithLogAndScope
func TestMailerSendWithLogAndScope(t *testing.T) {
	m := setupMailerEnv(t)
	arr := &cakelog.ArrayLog{}
	_ = cakelog.SetConfig("email", cakelog.Config{Engine: arr, Scopes: []string{"email"}})

	_, _ = m.SetTransport("debug")
	_, _ = m.SetTo("me@cakephp.org")
	_, _ = m.SetFrom("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetProfile(map[string]any{"log": map[string]any{"scope": "email"}})

	if _, err := m.Deliver(context.Background(), "Logging This"); err != nil {
		t.Fatal(err)
	}
	msgs := arr.Read()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Logging This") {
		t.Fatalf("logs = %#v", msgs)
	}
}

// Ports: Mailer/MailerTest::testSendWithLogCakeScope
func TestMailerSendWithLogCakeScope(t *testing.T) {
	m := setupMailerEnv(t)
	arr := &cakelog.ArrayLog{}
	_ = cakelog.SetConfig("email", cakelog.Config{Engine: arr, Scopes: []string{"cake.mailer"}})

	_, _ = m.SetTransport("debug")
	_, _ = m.SetTo("me@cakephp.org")
	_, _ = m.SetFrom("cake@cakephp.org")
	m.SetSubject("My title")
	_, _ = m.SetProfile(map[string]any{"log": true})

	if _, err := m.Deliver(context.Background(), "Logging This"); err != nil {
		t.Fatal(err)
	}
	msgs := arr.Read()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Logging This") {
		t.Fatalf("logs = %#v", msgs)
	}
}

// Ports: Mailer/MailerTest::testMissingActionThrowsException
func TestMailerMissingActionThrowsException(t *testing.T) {
	m, _ := mailer.New()
	_, err := m.Send(context.Background(), "test", nil, nil)
	if !errors.Is(err, mailer.ErrMissingAction) || !strings.Contains(err.Error(), "::test() could not be found, or is not accessible.") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/MailerTest::testDeliver
func TestMailerDeliver(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("you@cakephp.org", "You")
	m.SetSubject("My title")

	res, err := m.Deliver(context.Background(), "Here is my body, with multi lines.\nThis is the second line.\r\n\r\nAnd the last.")
	if err != nil {
		t.Fatal(err)
	}
	if res.Message != "Here is my body, with multi lines.\r\nThis is the second line.\r\n\r\nAnd the last.\r\n\r\n" {
		t.Fatalf("got %q", res.Message)
	}
	res, err = m.Deliver(context.Background(), "Other body")
	if err != nil || res.Message != "Other body\r\n\r\n" {
		t.Fatalf("second deliver err=%v msg=%q", err, res.Message)
	}
}

// TestMailerBeforeAndAfterSendEvents verifies Mailer.beforeSend and Mailer.afterSend
// dispatching, message mutation in beforeSend, and stopping delivery via StopPropagation.
func TestMailerBeforeAndAfterSendEvents(t *testing.T) {
	m := setupMailerEnv(t)
	_, _ = m.SetTransport("debug")
	_, _ = m.SetFrom("sender@example.com")
	_, _ = m.SetTo("rcpt@example.com")
	m.SetSubject("Initial")

	var order []string
	var afterHeaders string
	m.EventManager().On(mailer.EventBeforeSend, event.Func(func(_ context.Context, e *event.Event) error {
		order = append(order, e.Name())
		msg := e.Data("message").(*mailer.Message)
		_, _ = msg.AddHeaders(map[string]any{"X-Hook": "beforeSend"})
		return nil
	}))
	m.EventManager().On(mailer.EventAfterSend, event.Func(func(_ context.Context, e *event.Event) error {
		order = append(order, e.Name())
		res := e.Data("result").(mailer.SendResult)
		afterHeaders = res.Headers
		return nil
	}))

	res, err := m.Deliver(context.Background(), "Event body")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{mailer.EventBeforeSend, mailer.EventAfterSend}) {
		t.Fatalf("event order = %v", order)
	}
	if !strings.Contains(res.Headers, "X-Hook: beforeSend") || afterHeaders != res.Headers {
		t.Fatalf("headers missing X-Hook:\n%s", res.Headers)
	}

	// Stopping Mailer.beforeSend aborts transport delivery and skips afterSend.
	m2 := setupMailerEnv(t)
	sendCalled := false
	tr := mailer.NewMailTransport()
	tr.SetMailFunc(func(context.Context, string, string, string, string, string) error {
		sendCalled = true
		return nil
	})
	_, _ = m2.SetTransport(tr)
	_, _ = m2.SetFrom("sender@example.com")
	_, _ = m2.SetTo("rcpt@example.com")

	afterCalled := false
	m2.EventManager().On(mailer.EventBeforeSend, event.Func(func(_ context.Context, e *event.Event) error {
		e.StopPropagation()
		e.SetResult(mailer.SendResult{Headers: "intercepted", Message: "stopped"})
		return nil
	}))
	m2.EventManager().On(mailer.EventAfterSend, event.Func(func(_ context.Context, _ *event.Event) error {
		afterCalled = true
		return nil
	}))

	res2, err := m2.Deliver(context.Background(), "Blocked")
	if err != nil {
		t.Fatal(err)
	}
	if sendCalled || afterCalled || res2.Headers != "intercepted" || res2.Message != "stopped" {
		t.Fatalf("stop propagation failed: sendCalled=%v afterCalled=%v res=%#v", sendCalled, afterCalled, res2)
	}
}
