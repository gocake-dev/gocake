package testsuite_test

import (
	"testing"

	"github.com/gocake-dev/gocake/testsuite"
)

// TestEmailTransportSendGetAndClear verifies TestEmailTransport captures cloned messages and clears them on demand.
// Ports: TestSuite/TestEmailTransportTest::testSendGetAndClear
func TestEmailTransportSendGetAndClear(t *testing.T) {
	tr := testsuite.NewTestEmailTransport()
	tr.Send(&testsuite.EmailMessage{
		From:    map[string]string{"from@example.com": "From"},
		To:      map[string]string{"to@example.com": "To"},
		Subject: "Hello",
	})
	if len(tr.Messages()) != 1 {
		t.Fatalf("expected 1 captured message, got %d", len(tr.Messages()))
	}
	tr.Clear()
	if len(tr.Messages()) != 0 {
		t.Fatalf("expected 0 messages after Clear, got %d", len(tr.Messages()))
	}
}

// TestEmailSingleAndMultipleAssertions verifies single-message and indexed assertions across recipients, subjects, bodies, and attachments.
// Ports: TestSuite/EmailTraitTest::testSingleAssertions, TestSuite/EmailTraitTest::testMultipleAssertions, TestSuite/EmailTraitTest::testAssertMultipleMessages, TestSuite/EmailTraitTest::testAssertUsingRegExpCharacters
func TestEmailSingleAndMultipleAssertions(t *testing.T) {
	tr := testsuite.NewTestEmailTransport()
	ea := testsuite.NewEmailAssertions(t, tr)

	ea.AssertNoMailSent()

	reusable := &testsuite.EmailMessage{
		From:            map[string]string{"from@example.com": "From Name"},
		To:              map[string]string{"to@example.com": "To Name", "to2@example.com": ""},
		Cc:              map[string]string{"cc@example.com": "CC"},
		Bcc:             map[string]string{"bcc@example.com": "BCC"},
		ReplyTo:         map[string]string{"reply@example.com": "Reply"},
		Sender:          map[string]string{"sender@example.com": "Sender"},
		Subject:         "Welcome aboard",
		OriginalSubject: "Welcome aboard",
		BodyText:        "Plain text body with regexp chars $/[]",
		BodyHTML:        "<p>HTML body</p>",
		Attachments: map[string]testsuite.EmailAttachment{
			"report.txt": {File: "/tmp/report.txt", MimeType: "text/plain"},
		},
	}
	tr.Send(reusable)

	// Mutate reusable message and send again to verify cloning isolation.
	reusable.From = map[string]string{"second@example.com": "Second"}
	reusable.To = map[string]string{"to3@example.com": ""}
	reusable.Subject = "Second subject"
	reusable.OriginalSubject = "Second subject"
	reusable.BodyText = ""
	reusable.BodyHTML = "<b>Only HTML</b>"
	reusable.BodyString = "<b>Only HTML</b>"
	tr.Send(reusable)

	ea.AssertMailCount(2)
	ea.AssertMailSentFrom("from@example.com")
	ea.AssertMailSentFrom(map[string]string{"from@example.com": "From Name"})
	ea.AssertMailSentFromAt(0, "from@example.com")
	ea.AssertMailSentFromAt(1, "second@example.com")
	ea.AssertMailSentTo("to@example.com")
	ea.AssertMailSentTo("to2@example.com")
	ea.AssertMailSentToAt(0, "to@example.com")
	ea.AssertMailSentToAt(1, "to3@example.com")
	ea.AssertMailContains("Plain text body")
	ea.AssertMailContains("$/[]")
	ea.AssertMailContainsAt(0, "Plain text body")
	ea.AssertMailContainsAt(1, "Only HTML")
	ea.AssertMailContainsText("Plain text body")
	ea.AssertMailContainsTextAt(0, "Plain text body")
	ea.AssertMailContainsHTML("<p>HTML body</p>")
	ea.AssertMailContainsHTMLAt(1, "<b>Only HTML</b>")
	ea.AssertMailSubjectContains("Welcome")
	ea.AssertMailSubjectContainsAt(0, "Welcome")
	ea.AssertMailSubjectContainsAt(1, "Second")
	ea.AssertMailContainsAttachment("report.txt")
	ea.AssertMailContainsAttachment("report.txt", testsuite.EmailAttachment{MimeType: "text/plain"})
	ea.AssertMailSentWith("Welcome aboard", "subject")
	ea.AssertMailSentWithAt(0, "cc@example.com", "cc")
	ea.AssertMailSentWithAt(0, "bcc@example.com", "bcc")
	ea.AssertMailSentWithAt(0, "reply@example.com", "replyTo")
	ea.AssertMailSentWithAt(0, "sender@example.com", "sender")
}

// TestEmailAssertionFailures verifies exact failure messages across all EmailAssertions methods.
// Ports: TestSuite/EmailTraitTest::testAssertNoMailSentFailure, TestSuite/EmailTraitTest::testAssertContainsHtmlFailure, TestSuite/EmailTraitTest::testAssertContainsTextFailure, TestSuite/EmailTraitTest::testFailureMessages
func TestEmailAssertionFailures(t *testing.T) {
	tr := testsuite.NewTestEmailTransport()
	spy := newSpyTB(t)
	ea := testsuite.NewEmailAssertions(spy, tr)

	// No mail sent failure checks across assertion variants.
	cases := []struct {
		name string
		fn   func()
		want string
	}{
		{"count", func() { ea.AssertMailCount(2) }, "Failed asserting that 2 emails were sent."},
		{"sentTo", func() { ea.AssertMailSentTo("a@example.com") }, "Failed asserting that 'a@example.com' was sent an email."},
		{"sentToAt", func() { ea.AssertMailSentToAt(1, "a@example.com") }, "Failed asserting that 'a@example.com' was sent email #1."},
		{"sentFrom", func() { ea.AssertMailSentFrom("b@example.com") }, "Failed asserting that 'b@example.com' sent an email."},
		{"sentFromAt", func() { ea.AssertMailSentFromAt(1, "b@example.com") }, "Failed asserting that 'b@example.com' sent email #1."},
		{"contains", func() { ea.AssertMailContains("hello") }, "Failed asserting that 'hello' is in an email."},
		{"containsAt", func() { ea.AssertMailContainsAt(1, "hello") }, "Failed asserting that 'hello' is in email #1."},
		{"containsHtml", func() { ea.AssertMailContainsHTML("<p>") }, "Failed asserting that '<p>' is in the html message of an email."},
		{"containsHtmlAt", func() { ea.AssertMailContainsHTMLAt(1, "<p>") }, "Failed asserting that '<p>' is in the html message of email #1."},
		{"containsText", func() { ea.AssertMailContainsText("plain") }, "Failed asserting that 'plain' is in the text message of an email."},
		{"containsTextAt", func() { ea.AssertMailContainsTextAt(1, "plain") }, "Failed asserting that 'plain' is in the text message of email #1."},
		{"attachment", func() { ea.AssertMailContainsAttachment("a.txt") }, "Failed asserting that 'a.txt' is an attachment of an email."},
		{"sentWith", func() { ea.AssertMailSentWith("sub", "subject") }, "Failed asserting that 'sub' is in an email `subject`."},
		{"sentWithAt", func() { ea.AssertMailSentWithAt(1, "sub", "subject") }, "Failed asserting that 'sub' is in email #1 `subject`."},
		{"subject", func() { ea.AssertMailSubjectContains("sub") }, "Failed asserting that 'sub' is in an email subject."},
		{"subjectAt", func() { ea.AssertMailSubjectContainsAt(1, "sub") }, "Failed asserting that 'sub' is in an email subject #1."},
	}
	for _, tc := range cases {
		spy.reset()
		tc.fn()
		requireFailure(t, spy, tc.want)
	}

	// Send one text-only and one HTML-only email to verify failure on mismatched MIME part and AssertNoMailSent.
	tr.Send(&testsuite.EmailMessage{BodyText: "only text"})
	tr.Send(&testsuite.EmailMessage{BodyHTML: "<p>only html</p>"})

	spy.reset()
	ea.AssertNoMailSent()
	requireFailure(t, spy, "Failed asserting that no emails were sent.")

	spy.reset()
	ea.AssertMailContainsHTMLAt(0, "only text")
	requireFailure(t, spy, "is in the html message of an email")

	spy.reset()
	ea.AssertMailContainsTextAt(1, "only html")
	requireFailure(t, spy, "is in the text message of email #1")
}
