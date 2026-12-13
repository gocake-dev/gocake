package testsuite_test

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/testsuite"
)

func TestMailerAssertionsAndPackageHelpers(t *testing.T) {
	tr := mailer.NewMemoryTransport()
	spy := newSpyTB(t)
	ma := testsuite.NewMailerAssertions(spy, tr)

	ma.AssertNotSent()
	ma.AssertCount(0)

	msg, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = msg.SetFrom("noreply@example.com", "GoCake")
	_, _ = msg.SetTo("user@example.com", "User")
	msg.SetSubject("Password Reset")
	_, _ = msg.SetEmailFormat(mailer.MessageBoth)
	_, _ = msg.SetBody(map[string]string{
		mailer.MessageText: "Reset token: xyz",
		mailer.MessageHTML: "<p>Reset token: <b>xyz</b></p>",
	})
	_, _ = msg.SetAttachments(mailer.Attachment{Name: "instructions.txt", RawData: []byte("steps")})

	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}

	ma.AssertSent()
	ma.AssertCount(1)
	ma.AssertSentTo("user@example.com")
	ma.AssertSentFrom("noreply@example.com")
	ma.AssertSubjectContains("Password")
	ma.AssertBodyContains("Reset token: xyz")
	ma.AssertTextBodyContains("Reset token: xyz")
	ma.AssertHTMLBodyContains("<b>xyz</b>")
	ma.AssertHasAttachment("instructions.txt")

	testsuite.AssertMailSent(t, tr)
	testsuite.AssertMailCount(t, tr, 1)
	testsuite.AssertMailSentTo(t, tr, "user@example.com")
	testsuite.AssertMailSentFrom(t, tr, "noreply@example.com")
	testsuite.AssertMailSubjectContains(t, tr, "Reset")
	testsuite.AssertMailBodyContains(t, tr, "Reset token")
	testsuite.AssertMailHasAttachment(t, tr, "instructions.txt")

	if spy.Failed() {
		t.Fatalf("unexpected failures: %s", spy.joined())
	}

	// Verify cleanup resets captured messages.
	spy.runCleanups()
	testsuite.AssertMailNotSent(t, tr)

	// Verify nil transport fails gracefully via spy.
	spy.reset()
	testsuite.AssertMailSent(spy, nil)
	requireFailure(t, spy, "MemoryTransport is nil")

	// Verify default transport creation when omitted.
	maDefault := testsuite.NewMailerAssertions(t)
	if maDefault.Transport() == nil {
		t.Fatal("expected non-nil default MemoryTransport")
	}
	maDefault.AssertNotSent()
}
