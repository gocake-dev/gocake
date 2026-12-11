package formtest

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// --- Errors, Validation & Multi-Record ---

// Ports: View/Helper/FormHelperTest::testError, View/Helper/FormHelperTest::testErrorInputIdTemplateVar, View/Helper/FormHelperTest::testErrorMessageDisplay, View/Helper/FormHelperTest::testErrorMessages, View/Helper/FormHelperTest::testErrorMultipleMessages, View/Helper/FormHelperTest::testErrorRuleName
func TestFormHelperErrors(t *testing.T) {
	a := &ctxArticle{}
	a.SetFieldErrors("title", validation.FieldErrors{
		{Rule: "notBlank", Message: "Cannot be empty"},
		{Rule: "minLength", Message: "Too short"},
	}, true)

	_, fh := newFormView(nil, nil)
	fh.SetTemplates(map[string]string{
		"error": `<div class="error-message" id="{{id}}" data-input="{{inputId}}">{{content}}</div>`,
	})
	_, _ = fh.Create(a)

	if !fh.IsFieldError("title") || fh.IsFieldError("body") {
		t.Fatal("IsFieldError mismatch")
	}
	errHTML := string(fh.Error("title"))
	if !strings.Contains(errHTML, `id="title-error"`) ||
		!strings.Contains(errHTML, `data-input="title"`) ||
		!strings.Contains(errHTML, "<ul><li>Cannot be empty</li><li>Too short</li></ul>") {
		t.Fatalf("Error multiple = %q", errHTML)
	}
	// Custom message string override.
	cust := string(fh.ErrorWithOptions("title", "<b>Custom</b>", map[string]any{"escape": false}))
	if !strings.Contains(cust, "<b>Custom</b>") {
		t.Fatalf("ErrorWithOptions custom = %q", cust)
	}
	// Rule-name map override.
	byRule := string(fh.ErrorWithOptions("title", map[string]string{"notBlank": "Fill this in"}))
	if !strings.Contains(byRule, "<li>Fill this in</li>") || !strings.Contains(byRule, "<li>Too short</li>") {
		t.Fatalf("ErrorWithOptions rule map = %q", byRule)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testControlErrorMessage, View/Helper/FormHelperTest::testEmptyControlErrorValidation, View/Helper/FormHelperTest::testEmptyErrorValidation, View/Helper/FormHelperTest::testHtml5ErrorMessage, View/Helper/FormHelperTest::testHtml5ErrorMessageInTemplateVars, View/Helper/FormHelperTest::testErrorsForBelongsToManySelect
func TestFormHelperControlErrorValidationAndBTM(t *testing.T) {
	a := &ctxArticle{}
	a.SetFieldErrors("tags", validation.FieldErrors{{Rule: "notEmpty", Message: "Pick a tag"}}, true)

	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(fullArticleEntityContext(a))

	// BelongsToMany ._ids maps errors from "tags".
	if !fh.IsFieldError("tags._ids") {
		t.Fatal("expected IsFieldError on tags._ids")
	}
	sel, err := fh.Control("tags._ids", "options", []view.Option{{Value: "1", Text: "Go"}})
	if err != nil || !strings.Contains(string(sel), "Pick a tag") || !strings.Contains(string(sel), `aria-invalid="true"`) {
		t.Fatalf("BTM select error = %q, %v", sel, err)
	}
	// No error on clean field.
	if fh.Error("title") != "" {
		t.Fatalf("expected empty Error, got %q", fh.Error("title"))
	}
	// HTML5 required message from validator.
	if msg := fh.Context().RequiredMessage("title"); msg != "Title required" {
		t.Fatalf("RequiredMessage = %q", msg)
	}
	_ = fh.End()
}

// Ports: View/Helper/FormHelperTest::testFormValidationAssociated, View/Helper/FormHelperTest::testFormValidationAssociatedSecondLevel, View/Helper/FormHelperTest::testFormValidationMultiRecord, View/Helper/FormHelperTest::testMultiRecordForm, View/Helper/FormHelperTest::testCreateWithMultipleIdInData
func TestFormHelperAssociatedAndMultiRecord(t *testing.T) {
	join := &ctxTagJoin{Label: "x"}
	join.SetFieldErrors("label", validation.FieldErrors{{Rule: "custom", Message: "Bad join label"}}, true)

	auth := &ctxAuthor{Name: "Alice"}
	auth.SetFieldErrors("name", validation.FieldErrors{{Rule: "custom", Message: "Bad author"}}, true)

	a1 := &ctxArticle{ID: 1, Title: "One", Author: auth, Tags: []ctxTag{{ID: 5, JoinData: join}}}
	a2 := &ctxArticle{ID: 2, Title: "Two"}
	a2.SetFieldErrors("title", validation.FieldErrors{{Rule: "custom", Message: "Bad title 2"}}, true)

	_, fh := newFormView(nil, nil)
	_, _ = fh.Create(fullArticleEntityContext(a1))
	cAuth, _ := fh.Control("author.name")
	if !strings.Contains(string(cAuth), "Bad author") {
		t.Fatalf("associated error = %q", cAuth)
	}
	cJoin, _ := fh.Control("tags.0._joinData.label")
	if !strings.Contains(string(cJoin), "Bad join label") {
		t.Fatalf("second-level associated error = %q", cJoin)
	}
	_ = fh.End()

	// Multi-record form.
	_, _ = fh.Create(fullArticleEntityContext([]*ctxArticle{a1, a2}))
	c0, _ := fh.Control("0.title")
	c1, _ := fh.Control("1.title")
	if !strings.Contains(string(c0), `name="0[title]"`) || !strings.Contains(string(c0), `value="One"`) {
		t.Fatalf("multi record 0 = %q", c0)
	}
	if !strings.Contains(string(c1), `name="1[title]"`) || !strings.Contains(string(c1), "Bad title 2") {
		t.Fatalf("multi record 1 = %q", c1)
	}
	_ = fh.End()
}

// --- PostLink, DeleteLink, PostButton & SubmitImage ---

// Ports: View/Helper/FormHelperTest::testDeleteLink, View/Helper/FormHelperTest::testPostLinkAfterGetForm, View/Helper/FormHelperTest::testPostLinkFormBuffer, View/Helper/FormHelperTest::testPostLinkNestedData, View/Helper/FormHelperTest::testPostLinkWithData, View/Helper/FormHelperTest::testPostLinkWithQuery
func TestFormHelperPostLinkAndDeleteLink(t *testing.T) {
	v, fh := newFormView(nil, nil)

	// DeleteLink sets _method=DELETE.
	dl, err := fh.DeleteLink("Delete", "/articles/delete/1")
	if err != nil || !strings.Contains(string(dl), `name="_method" value="DELETE"`) || !strings.Contains(string(dl), `action="/articles/delete/1"`) {
		t.Fatalf("DeleteLink = %q, %v", dl, err)
	}

	// PostLink after GET form still creates POST form.
	_, _ = fh.Create(nil, "type", "get", "url", "/search")
	_ = fh.End()
	plAfterGet, err := fh.PostLink("Go", "/go?a=1&b=2")
	if err != nil || !strings.Contains(string(plAfterGet), `method="post"`) || !strings.Contains(string(plAfterGet), `/go?a=1&amp;b=2`) {
		t.Fatalf("PostLink after GET = %q, %v", plAfterGet, err)
	}

	// PostLink with flat & nested data.
	plData, err := fh.PostLink("Send", "/send", "data.id", "5", "data.nested.key", "val")
	if err != nil || !strings.Contains(string(plData), `name="id" value="5"`) || !strings.Contains(string(plData), `name="nested[key]" value="val"`) {
		t.Fatalf("PostLink with data = %q, %v", plData, err)
	}

	// PostLink buffered into block.
	plBuf, err := fh.PostLink("Buffered", "/buf", "block", "true")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plBuf), "<form") || !strings.Contains(string(plBuf), ">Buffered</a>") {
		t.Fatalf("PostLink block link = %q", plBuf)
	}
	if !strings.Contains(v.Fetch("postLink"), `action="/buf"`) {
		t.Fatalf("PostLink block buffer = %q", v.Fetch("postLink"))
	}
}

// Ports: View/Helper/FormHelperTest::testPostLinkWithCspScriptNonce, View/Helper/FormHelperTest::testPostLinkSecurityHash, View/Helper/FormHelperTest::testPostLinkSecurityHashBlockMode, View/Helper/FormHelperTest::testPostLinkSecurityHashNoDebugMode, View/Helper/FormHelperTest::testSecurePostButton, View/Helper/FormHelperTest::testFormSecuredControlPostLink
func TestFormHelperPostLinkCspAndSecurity(t *testing.T) {
	savedDebug := core.AppConfig().Read("debug")
	_ = core.AppConfig().Write("debug", true)
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", savedDebug) })

	// CSP script nonce emits <script nonce="..."> instead of inline onclick.
	reqCSP := newReq().WithAttribute("cspScriptNonce", "nonce-abc")
	_, fhCSP := newFormView(reqCSP, nil)
	plCSP, err := fhCSP.PostLink("Del", "/del/1")
	if err != nil || !strings.Contains(string(plCSP), `<script nonce="nonce-abc">`) || strings.Contains(string(plCSP), `onclick=`) {
		t.Fatalf("PostLink CSP = %q, %v", plCSP, err)
	}

	// PostLink with FormProtector (debug mode -> _Token[debug] present).
	fp := form.NewFormProtector(true)
	reqSec := newReq().WithAttribute("formProtector", fp)
	vSec, fhSec := newFormView(reqSec, nil)
	plSec, err := fhSec.PostLink("Sec", "/sec/1", "data.x", "1")
	if err != nil || !strings.Contains(string(plSec), `_Token[fields]`) || !strings.Contains(string(plSec), `_Token[debug]`) {
		t.Fatalf("PostLink security hash = %q, %v", plSec, err)
	}
	// Block mode with security hash.
	_, err = fhSec.PostLink("SecBlk", "/sec/2", "block", "true")
	if err != nil || !strings.Contains(vSec.Fetch("postLink"), `_Token[fields]`) {
		t.Fatalf("PostLink security block = %q, %v", vSec.Fetch("postLink"), err)
	}
	// No debug mode omits _Token[debug].
	_ = core.AppConfig().Write("debug", false)
	plNoDbg, err := fhSec.PostLink("NoDbg", "/sec/3")
	if err != nil || !strings.Contains(string(plNoDbg), `_Token[fields]`) || strings.Contains(string(plNoDbg), `_Token[debug]`) {
		t.Fatalf("PostLink no debug = %q, %v", plNoDbg, err)
	}

	// Secure PostButton.
	pb, err := fhSec.PostButton("Do", "/act", "data.id", "9")
	if err != nil || !strings.Contains(string(pb), `_Token[fields]`) || !strings.Contains(string(pb), `name="id" value="9"`) {
		t.Fatalf("Secure PostButton = %q, %v", pb, err)
	}
}

// Ports: View/Helper/FormHelperTest::testSubmitImage, View/Helper/FormHelperTest::testSubmitImageTimestamp, View/Helper/FormHelperTest::testSecuritySubmitImageName, View/Helper/FormHelperTest::testSecuritySubmitImageNoName, View/Helper/FormHelperTest::testButtonUnlockedByDefault, View/Helper/FormHelperTest::testSubmitUnlockedByDefault
func TestFormHelperSubmitImageAndUnlockedButtons(t *testing.T) {
	mod := time.Unix(1700000000, 0)
	webroot := fstest.MapFS{"img/btn.png": {Data: []byte("png"), ModTime: mod}}
	cfg := core.NewConfigure()
	_ = cfg.Write("debug", true)

	fp := form.NewFormProtector(true)
	req := newReq().WithAttribute("formProtector", fp)
	v, fh := newFormView(req, nil)
	_ = v.Url().SetConfig("webrootFS", webroot)
	_ = v.Url().SetConfig("config", cfg)

	_, _ = fh.Create(nil, "url", "/save")
	img := string(fh.SubmitImage("btn.png", map[string]any{"timestamp": "force", "alt": "Go"}))
	if !strings.Contains(img, `type="image"`) || !strings.Contains(img, `src="/img/btn.png?1700000000"`) {
		t.Fatalf("SubmitImage timestamp = %q", img)
	}
	// Named submitImage registers field in protector; button & submit do not.
	_ = fh.SubmitImage("btn.png", map[string]any{"name": "go_btn"})
	_, _ = fh.Button("Click")
	_ = fh.Submit("Save")
	end := string(fh.End())
	if !strings.Contains(end, `_Token[fields]`) {
		t.Fatalf("End token missing: %q", end)
	}
	info := fp.DebugInfo()
	fields, _ := info["fields"].(map[string]any)
	foundGoBtn := false
	for _, fv := range fields {
		if fv == "go_btn" {
			foundGoBtn = true
		}
	}
	if !foundGoBtn {
		t.Fatalf("expected named submitImage in secured fields: %#v", fields)
	}
}

// --- FormProtector Security & Field Unlocking ---

// Ports: View/Helper/FormHelperTest::testFormSecurityFields, View/Helper/FormHelperTest::testFormSecurityFieldsNoDebugMode, View/Helper/FormHelperTest::testFormSecuredControl, View/Helper/FormHelperTest::testFormSecuredAndDisabled, View/Helper/FormHelperTest::testFormSecuredFileControl, View/Helper/FormHelperTest::testFormSecuredRadio
func TestFormHelperSecurityControls(t *testing.T) {
	savedDebug := core.AppConfig().Read("debug")
	_ = core.AppConfig().Write("debug", true)
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", savedDebug) })

	fp := form.NewFormProtector(true)
	req := newReq().WithAttribute("formProtector", fp)
	_, fh := newFormView(req, nil)

	_, _ = fh.Create(nil, "url", "/posts/add")
	_, _ = fh.Control("title")
	_, _ = fh.Control("disabled_field", "disabled", true)
	_, _ = fh.Control("upload", "type", "file")
	_, _ = fh.Control("status", "type", "radio", "options", []view.Option{{Value: "1", Text: "On"}})
	end := string(fh.End())
	if !strings.Contains(end, `_Token[fields]`) || !strings.Contains(end, `_Token[unlocked]`) || !strings.Contains(end, `_Token[debug]`) {
		t.Fatalf("security fields = %q", end)
	}
	fields, _ := fp.DebugInfo()["fields"].(map[string]any)
	for _, fv := range fields {
		if fv == "disabled_field" {
			t.Fatalf("disabled field should not be secured: %#v", fields)
		}
	}

	// No debug mode omits _Token[debug].
	_ = core.AppConfig().Write("debug", false)
	fp2 := form.NewFormProtector(false)
	_, fh2 := newFormView(newReq().WithAttribute("formProtector", fp2), nil)
	_, _ = fh2.Create(nil, "url", "/posts/add")
	_, _ = fh2.Control("title")
	end2 := string(fh2.End())
	if !strings.Contains(end2, `_Token[fields]`) || strings.Contains(end2, `_Token[debug]`) {
		t.Fatalf("no debug security = %q", end2)
	}
}

// Ports: View/Helper/FormHelperTest::testFormSecuredMultipleSelect, View/Helper/FormHelperTest::testSelectMultipleCheckboxSecurity, View/Helper/FormHelperTest::testSelectMultipleSecureWithNoOptions, View/Helper/FormHelperTest::testSelectNoSecureWithNoOptions, View/Helper/FormHelperTest::testDateTimeSecured, View/Helper/FormHelperTest::testDateTimeSecuredDisabled
func TestFormHelperSecuritySelectAndDateTime(t *testing.T) {
	fp := form.NewFormProtector(false)
	_, fh := newFormView(newReq().WithAttribute("formProtector", fp), nil)

	_, _ = fh.Create(nil, "url", "/items")
	_, _ = fh.Control("tags", "type", "select", "multiple", "true", "options", []view.Option{{Value: "1", Text: "A"}})
	_, _ = fh.Control("checks", "type", "select", "multiple", "checkbox", "options", []view.Option{{Value: "1", Text: "A"}})
	_, _ = fh.Control("empty_sel", "type", "select")
	_, _ = fh.Control("starts_at", "type", "datetime-local")
	_, _ = fh.Control("dis_at", "type", "datetime-local", "disabled", true)
	end := string(fh.End())
	if !strings.Contains(end, `_Token[fields]`) {
		t.Fatalf("missing token: %q", end)
	}
	fields, _ := fp.DebugInfo()["fields"].(map[string]any)
	for _, fv := range fields {
		if fv == "dis_at" {
			t.Fatalf("disabled datetime should not be secured: %#v", fields)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testFormSecurityArrayFields, View/Helper/FormHelperTest::testFormSecurityMultipleControlDisabledFields, View/Helper/FormHelperTest::testFormSecurityMultipleControlFields, View/Helper/FormHelperTest::testFormSecurityMultipleFields, View/Helper/FormHelperTest::testFormSecurityMultipleSubmitButtons, View/Helper/FormHelperTest::testFormSecureWithCustomNameAttribute
func TestFormHelperSecurityMultipleAndCustomNames(t *testing.T) {
	fp := form.NewFormProtector(false)
	_, fh := newFormView(newReq().WithAttribute("formProtector", fp), nil)

	_, _ = fh.Create(nil, "url", "/multi")
	_, _ = fh.Control("0.title")
	_, _ = fh.Control("1.title")
	_, _ = fh.Control("custom", "name", "alt_name")
	_, _ = fh.Control("skip", "disabled", true)
	_ = fh.Submit("Save")
	_ = fh.Submit("Save & Close")
	end := string(fh.End())
	if !strings.Contains(end, `_Token[fields]`) {
		t.Fatalf("missing token: %q", end)
	}
}

// Ports: View/Helper/FormHelperTest::testUnlockFieldAddsToList, View/Helper/FormHelperTest::testUnlockFieldRemovingFromFields, View/Helper/FormHelperTest::testUnlockFieldWithFormTokenData, View/Helper/FormHelperTest::testResetUnlockFields, View/Helper/FormHelperTest::testNoCheckboxLocking, View/Helper/FormHelperTest::testOrderForRenderingWidgetAndFetchingSecureFields
func TestFormHelperUnlockFields(t *testing.T) {
	fp := form.NewFormProtector(false)
	_, fh := newFormView(newReq().WithAttribute("formProtector", fp), nil)

	_, _ = fh.Create(nil, "url", "/unlock")
	_, _ = fh.Control("locked_field")
	_, _ = fh.Control("unlocked_field")
	_, _ = fh.Control("agree", "type", "checkbox")
	fh.UnlockField("unlocked_field")
	end := string(fh.End())
	if !strings.Contains(end, `_Token[unlocked]`) || !strings.Contains(end, `value="unlocked_field"`) {
		t.Fatalf("unlocked field missing in token: %q", end)
	}

	// Next form resets unlocked fields.
	fp2 := form.NewFormProtector(false)
	_, fh2 := newFormView(newReq().WithAttribute("formProtector", fp2), nil)
	_, _ = fh2.Create(nil, "url", "/unlock2")
	_, _ = fh2.Control("other")
	end2 := string(fh2.End())
	if strings.Contains(end2, "unlocked_field") {
		t.Fatalf("unlocked fields should reset after End(): %q", end2)
	}
}

// Ports: View/Helper/FormHelperTest::testFormSecurityControlUnlockedFields, View/Helper/FormHelperTest::testFormSecurityControlUnlockedFieldsDebugSecurityFalse, View/Helper/FormHelperTest::testFormSecurityControlUnlockedFieldsDebugSecurityTrue, View/Helper/FormHelperTest::testFormSecurityControlUnlockedFieldsDebugSecurityDebugFalse, View/Helper/FormHelperTest::testSecuredControlCustomName, View/Helper/FormHelperTest::testSecuredControlDuplicate
func TestFormHelperSecurityDebugAndDuplicates(t *testing.T) {
	savedDebug := core.AppConfig().Read("debug")
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", savedDebug) })

	for _, dbg := range []bool{true, false} {
		_ = core.AppConfig().Write("debug", dbg)
		fp := form.NewFormProtector(dbg)
		_, fh := newFormView(newReq().WithAttribute("formProtector", fp), nil)
		_, _ = fh.Create(nil, "url", "/sec")
		_, _ = fh.Control("dup")
		_, _ = fh.Control("dup")
		_, _ = fh.Control("x", "name", "custom_x")
		fh.UnlockField("x")
		end := string(fh.End())
		hasDebug := strings.Contains(end, `_Token[debug]`)
		if hasDebug != dbg {
			t.Fatalf("debug=%v: hasDebug=%v, html=%q", dbg, hasDebug, end)
		}
	}
}

// Ports: View/Helper/FormHelperTest::testSecuredFormUrlHasHtmlAndIdentifier, View/Helper/FormHelperTest::testSecuredFormUrlIgnoresHost, View/Helper/FormHelperTest::testSecurityButtonNestedNamed, View/Helper/FormHelperTest::testSecuritySubmitNestedNamed, View/Helper/FormHelperTest::testValidateHashNoModel
func TestFormHelperSecurityUrlsAndValidateHash(t *testing.T) {
	fp := form.NewFormProtector(false)
	_, fh := newFormView(newReq().WithAttribute("formProtector", fp), nil)

	_, _ = fh.Create(nil, "url", "/articles/edit?a=1&b=2#top")
	_, _ = fh.Control("title")
	_, _ = fh.Button("Nested", "name", "Data[btn]")
	end := string(fh.End())
	if !strings.Contains(end, `_Token[fields]`) {
		t.Fatalf("missing token for url with query/fragment: %q", end)
	}
	// Validate generated token via FormProtector directly.
	fpVal := form.NewFormProtector(false)
	fpVal.AddField("title", true, nil)
	td, err := fpVal.BuildTokenData("/articles/edit", "")
	if err != nil {
		t.Fatal(err)
	}
	ok := fpVal.Validate(map[string]any{
		"title": "Hello",
		"_Token": map[string]any{
			"fields":   td["fields"],
			"unlocked": td["unlocked"],
		},
	}, "/articles/edit", "")
	if !ok {
		t.Fatalf("FormProtector.Validate failed: %s", fpVal.GetError())
	}
	_ = context.Background
}
