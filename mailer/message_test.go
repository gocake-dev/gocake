package mailer_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/quotedprintable"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/mailer"
)

func assertLineLengths(t *testing.T, msg string) {
	t.Helper()
	for _, line := range strings.Split(msg, "\r\n") {
		if len(line) > mailer.LineLengthMust {
			t.Errorf("line length %d exceeds LineLengthMust (%d): %q", len(line), mailer.LineLengthMust, line)
		}
	}
}

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp file %s: %v", p, err)
	}
	return p
}

// Ports: Mailer/MessageTest::testWrap
func TestMessageWrap(t *testing.T) {
	m, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		text string
		len  int
		want []string
	}{
		{
			text: "Lorem ipsum dolor sit amet, consectetur adipiscing elit. Donec ac turpis orci, non commodo odio. Morbi nibh nisi, vehicula pellentesque accumsan amet.",
			len:  mailer.LineLengthShould,
			want: []string{
				"Lorem ipsum dolor sit amet, consectetur adipiscing elit. Donec ac turpis orci,",
				"non commodo odio. Morbi nibh nisi, vehicula pellentesque accumsan amet.",
				"",
			},
		},
		{
			text: "Lorem ipsum dolor sit amet, consectetur < adipiscing elit. Donec ac turpis orci, non commodo odio. Morbi nibh nisi, vehicula > pellentesque accumsan amet.",
			len:  mailer.LineLengthShould,
			want: []string{
				"Lorem ipsum dolor sit amet, consectetur < adipiscing elit. Donec ac turpis",
				"orci, non commodo odio. Morbi nibh nisi, vehicula > pellentesque accumsan",
				"amet.",
				"",
			},
		},
		{
			text: "<p>Lorem ipsum dolor sit amet,<br> consectetur adipiscing elit.<br> Donec ac turpis orci, non <b>commodo</b> odio. <br /> Morbi nibh nisi, vehicula pellentesque accumsan amet.<hr></p>",
			len:  mailer.LineLengthShould,
			want: []string{
				"<p>Lorem ipsum dolor sit amet,<br> consectetur adipiscing elit.<br> Donec ac",
				"turpis orci, non <b>commodo</b> odio. <br /> Morbi nibh nisi, vehicula",
				"pellentesque accumsan amet.<hr></p>",
				"",
			},
		},
		{
			text: `Lorem ipsum dolor sit amet, consectetur adipiscing elit. Donec ac <a href="http://cakephp.org">turpis</a> orci, non commodo odio. Morbi nibh nisi, vehicula pellentesque accumsan amet.`,
			len:  mailer.LineLengthShould,
			want: []string{
				"Lorem ipsum dolor sit amet, consectetur adipiscing elit. Donec ac",
				`<a href="http://cakephp.org">turpis</a> orci, non commodo odio. Morbi nibh`,
				"nisi, vehicula pellentesque accumsan amet.",
				"",
			},
		},
		{
			text: `Lorem ipsum <a href="http://www.cakephp.org/controller/action/param1/param2" class="nice cool fine amazing awesome">ok</a>`,
			len:  mailer.LineLengthShould,
			want: []string{
				"Lorem ipsum",
				`<a href="http://www.cakephp.org/controller/action/param1/param2" class="nice cool fine amazing awesome">`,
				"ok</a>",
				"",
			},
		},
		{
			text: "Lorem ipsum withonewordverybigMorethanthelineshouldsizeofrfcspecificationbyieeeavailableonieeesite ok.",
			len:  mailer.LineLengthShould,
			want: []string{
				"Lorem ipsum",
				"withonewordverybigMorethanthelineshouldsizeofrfcspecificationbyieeeavailableonieeesite",
				"ok.",
				"",
			},
		},
	}

	line := "some text <b>with html</b>"
	trailing := strings.Repeat("X", mailer.LineLengthMust-len(line))
	cases = append(cases, struct {
		text string
		len  int
		want []string
	}{
		text: line + trailing,
		len:  mailer.LineLengthMust,
		want: []string{
			"some text <b>with",
			"html</b>" + trailing,
			"",
		},
	})

	for i, tc := range cases {
		got := m.Wrap(tc.text, tc.len)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("case %d:\n got %#v\nwant %#v", i, got, tc.want)
		}
	}
}

// Ports: Mailer/MessageTest::testWrapLongLine
func TestMessageWrapLongLine(t *testing.T) {
	tr := mailer.NewDebugTransport()
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("Wordwrap Test")

	body := `<a href="http://cakephp.org">` + strings.Repeat("x", mailer.LineLengthMust) + `</a>`
	if _, err := m.SetBodyText(body); err != nil {
		t.Fatal(err)
	}
	res, err := tr.Send(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	want := "<a\r\n" + `href="http://cakephp.org">` + strings.Repeat("x", mailer.LineLengthMust-26) + "\r\n" +
		strings.Repeat("x", 26) + "\r\n</a>\r\n\r\n"
	if res.Message != want {
		t.Fatalf("got:\n%q\nwant:\n%q", res.Message, want)
	}
	assertLineLengths(t, res.Message)

	str1, str2 := "a ", " b"
	length := len(str1) + len(str2)

	for _, delta := range []int{-1, 0} {
		msg := str1 + strings.Repeat("x", mailer.LineLengthMust-length+delta) + str2
		_, _ = m.SetBodyText(msg)
		res, _ = tr.Send(context.Background(), m)
		if res.Message != msg+"\r\n\r\n" {
			t.Fatalf("delta %d mismatch", delta)
		}
		assertLineLengths(t, res.Message)
	}

	msg := str1 + strings.Repeat("x", mailer.LineLengthMust-length+1) + str2
	_, _ = m.SetBodyText(msg)
	res, _ = tr.Send(context.Background(), m)
	want = str1 + strings.Repeat("x", mailer.LineLengthMust-length+1) + "\r\n" + strings.TrimSpace(str2) + "\r\n\r\n"
	if res.Message != want {
		t.Fatalf("delta +1:\ngot  %q\nwant %q", res.Message, want)
	}
	assertLineLengths(t, res.Message)
}

// Ports: Mailer/MessageTest::testWrapWithTagsAcrossLines
func TestMessageWrapWithTagsAcrossLines(t *testing.T) {
	str := "<table>\n<th align=\"right\" valign=\"top\"\n        style=\"font-weight: bold\">The tag is across multiple lines</th>\n</table>"
	body := str + strings.Repeat("x", mailer.LineLengthMust+1)

	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("Wordwrap Test")
	_, _ = m.SetBodyText(body)

	res, err := mailer.NewDebugTransport().Send(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.ReplaceAll(body[:len(body)-9], "\n", "\r\n")
	want := prefix + "\r\nxxxxxxxxx\r\n\r\n"
	if res.Message != want {
		t.Fatalf("got:\n%q\nwant:\n%q", res.Message, want)
	}
	assertLineLengths(t, res.Message)
}

// Ports: Mailer/MessageTest::testWrapIncludeLessThanSign
func TestMessageWrapIncludeLessThanSign(t *testing.T) {
	str := "foo<bar"
	body := str + strings.Repeat("x", mailer.LineLengthMust-len(str)+1)

	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("Wordwrap Test")
	_, _ = m.SetBodyText(body)

	res, _ := mailer.NewDebugTransport().Send(context.Background(), m)
	want := body[:len(body)-1] + "\r\nx\r\n\r\n"
	if res.Message != want {
		t.Fatalf("got %q, want %q", res.Message, want)
	}
	assertLineLengths(t, res.Message)
}

// Ports: Mailer/MessageTest::testWrapForJapaneseEncoding
func TestMessageWrapForJapaneseEncoding(t *testing.T) {
	// Pre-encoded ISO-2022-JP bytes for '受け付けました'
	jpMsg := "\x1b$B<u$1IU$1$^$7$?\x1b(B"

	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("cake@cakephp.org")
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetSubject("Wordwrap Test")
	m.SetCharset("iso-2022-jp")
	m.SetHeaderCharset("iso-2022-jp")
	if _, err := m.SetBodyText(jpMsg); err != nil {
		t.Fatal(err)
	}

	res, _ := mailer.NewDebugTransport().Send(context.Background(), m)
	want := jpMsg + "\r\n\r\n"
	if res.Message != want {
		t.Fatalf("got %q, want %q", res.Message, want)
	}
}

// Ports: Mailer/MessageTest::testHeaders
func TestMessageHeaders(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetMessageID(false)
	date := time.Now().Format(time.RFC1123Z)

	if _, err := m.SetHeadersOrdered([]mailer.Header{
		{Key: "X-Something", Values: []string{"nice"}},
		{Key: "Date", Values: []string{date}},
	}); err != nil {
		t.Fatal(err)
	}
	got := m.GetHeaders()
	want := map[string]any{
		"X-Something":               "nice",
		"Date":                      date,
		"MIME-Version":              "1.0",
		"Content-Type":              "text/plain; charset=UTF-8",
		"Content-Transfer-Encoding": "8bit",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	if _, err := m.AddHeaders(map[string]any{"X-Something": "very nice", "X-Other": "cool"}); err != nil {
		t.Fatal(err)
	}
	want["X-Something"] = "very nice"
	want["X-Other"] = "cool"
	if !reflect.DeepEqual(m.GetHeaders(), want) {
		t.Fatalf("after AddHeaders: got %#v, want %#v", m.GetHeaders(), want)
	}

	_, _ = m.SetFrom("cake@cakephp.org")
	if !reflect.DeepEqual(m.GetHeaders(), want) {
		t.Fatalf("From should not appear unless included")
	}

	want["From"] = "cake@cakephp.org"
	if !reflect.DeepEqual(m.GetHeaders("from"), want) {
		t.Fatalf("with from: got %#v, want %#v", m.GetHeaders("from"), want)
	}

	_, _ = m.SetFrom("cake@cakephp.org", "CakePHP")
	want["From"] = "CakePHP <cake@cakephp.org>"
	if !reflect.DeepEqual(m.GetHeaders("from"), want) {
		t.Fatalf("with named from: got %#v", m.GetHeaders("from"))
	}

	_, _ = m.SetToAddresses(
		mailer.Address{Email: "cake@cakephp.org"},
		mailer.Address{Email: "php@cakephp.org", Name: "CakePHP"},
	)
	want["To"] = "cake@cakephp.org, CakePHP <php@cakephp.org>"
	if !reflect.DeepEqual(m.GetHeaders("from", "to"), want) {
		t.Fatalf("with to: got %#v", m.GetHeaders("from", "to"))
	}

	m.SetCharset("ISO-2022-JP")
	want["Content-Type"] = "text/plain; charset=ISO-2022-JP"
	want["Content-Transfer-Encoding"] = "7bit"
	if !reflect.DeepEqual(m.GetHeaders("from", "to"), want) {
		t.Fatalf("ISO-2022-JP headers: got %#v", m.GetHeaders("from", "to"))
	}

	res, err := m.SetHeaders(map[string]any{})
	if err != nil || res != m {
		t.Fatalf("SetHeaders([]) err=%v", err)
	}

	_, _ = m.SetHeaders(map[string]any{"test-multi": []string{"foo"}})
	_, _ = m.AddHeaders(map[string]any{"test-multi": []string{"bar"}})
	hdrs := m.GetHeaders()
	if !reflect.DeepEqual(hdrs["test-multi"], []string{"foo", "bar"}) {
		t.Fatalf("multi-value header got %#v, want [foo bar]", hdrs["test-multi"])
	}
}

// Ports: Mailer/MessageTest::testHeadersString
func TestMessageHeadersString(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetMessageID(false)
	date := time.Now().Format(time.RFC1123Z)
	_, _ = m.SetHeadersOrdered([]mailer.Header{
		{Key: "X-Something", Values: []string{"nice"}},
		{Key: "Date", Values: []string{date}},
	})
	want := strings.Join([]string{
		"X-Something: nice",
		"Date: " + date,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
	}, "\r\n")
	if got := m.GetHeadersString(nil, "\r\n", nil); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Ports: Mailer/MessageTest::testHeadersStringInvalidKey
func TestMessageHeadersStringInvalidKey(t *testing.T) {
	m, _ := mailer.NewMessage()
	invalids := []string{"part-\ntwo", "part-\rtwo", "part-\r\ntwo", "part-\ttwo", "part two"}
	for _, key := range invalids {
		_, err := m.SetHeaders(map[string]any{key: "nice"})
		if !errors.Is(err, mailer.ErrInvalidArgument) {
			t.Errorf("key %q: expected ErrInvalidArgument, got %v", key, err)
		}
		if err == nil || !strings.Contains(err.Error(), key+"` is not a valid header key") {
			t.Errorf("key %q: unexpected message %v", key, err)
		}
	}
}

// Ports: Mailer/MessageTest::testFrom
func TestMessageFrom(t *testing.T) {
	m, _ := mailer.NewMessage()
	if len(m.GetFrom()) != 0 {
		t.Fatalf("expected empty From, got %v", m.GetFrom())
	}
	_, _ = m.SetFrom("cake@cakephp.org")
	if !reflect.DeepEqual(m.GetFrom(), map[string]string{"cake@cakephp.org": "cake@cakephp.org"}) {
		t.Fatalf("got %v", m.GetFrom())
	}
	_, _ = m.SetFromAddresses(mailer.Address{Email: "cake@cakephp.org"})
	if !reflect.DeepEqual(m.GetFrom(), map[string]string{"cake@cakephp.org": "cake@cakephp.org"}) {
		t.Fatalf("got %v", m.GetFrom())
	}
	res, err := m.SetFrom("cake@cakephp.org", "CakePHP")
	if err != nil || res != m {
		t.Fatalf("SetFrom err=%v", err)
	}
	if !reflect.DeepEqual(m.GetFrom(), map[string]string{"cake@cakephp.org": "CakePHP"}) {
		t.Fatalf("got %v", m.GetFrom())
	}
	_, err = m.SetFromAddresses(
		mailer.Address{Email: "cake@cakephp.org", Name: "CakePHP"},
		mailer.Address{Email: "fail@cakephp.org", Name: "From can only be one address"},
	)
	if !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected error for multiple From addresses, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testFromWithColonsAndQuotes
func TestMessageFromWithColonsAndQuotes(t *testing.T) {
	m, _ := mailer.NewMessage()
	if _, err := m.SetFrom("info@example.com", `70:20:00 " Forum`); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.GetFrom(), map[string]string{"info@example.com": `70:20:00 " Forum`}) {
		t.Fatalf("got %v", m.GetFrom())
	}
	res := m.GetHeadersString([]string{"from"}, "\r\n", nil)
	want := `From: "70:20:00 \" Forum" <info@example.com>`
	if !strings.Contains(res, want) {
		t.Fatalf("expected %q in %q", want, res)
	}
}

// Ports: Mailer/MessageTest::testSender
func TestMessageSender(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.Reset()
	if len(m.GetSender()) != 0 {
		t.Fatal("expected empty sender")
	}
	_, _ = m.SetSender("cake@cakephp.org", "Name")
	if !reflect.DeepEqual(m.GetSender(), map[string]string{"cake@cakephp.org": "Name"}) {
		t.Fatalf("got %v", m.GetSender())
	}
	hdrs := m.GetHeaders("from", "sender")
	if hdrs["From"] != "" || hdrs["Sender"] != "Name <cake@cakephp.org>" {
		t.Fatalf("got From=%q Sender=%q", hdrs["From"], hdrs["Sender"])
	}
	_, _ = m.SetFrom("cake@cakephp.org", "CakePHP")
	hdrs = m.GetHeaders("from", "sender")
	if hdrs["From"] != "CakePHP <cake@cakephp.org>" || hdrs["Sender"] != "" {
		t.Fatalf("expected empty Sender when matching From: got From=%q Sender=%q", hdrs["From"], hdrs["Sender"])
	}
}

// Ports: Mailer/MessageTest::testTo
func TestMessageTo(t *testing.T) {
	m, _ := mailer.NewMessage()
	if len(m.GetTo()) != 0 {
		t.Fatal("expected empty To")
	}
	res, err := m.SetTo("cake@cakephp.org")
	if err != nil || res != m {
		t.Fatalf("err=%v", err)
	}
	if !reflect.DeepEqual(m.GetTo(), map[string]string{"cake@cakephp.org": "cake@cakephp.org"}) {
		t.Fatalf("got %v", m.GetTo())
	}
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	if !reflect.DeepEqual(m.GetTo(), map[string]string{"cake@cakephp.org": "CakePHP"}) {
		t.Fatalf("got %v", m.GetTo())
	}

	_, err = m.SetToAddresses(
		mailer.Address{Email: "root@localhost", Name: "root"},
		mailer.Address{Email: "bjørn@hammeröath.com", Name: "Bjorn"},
		mailer.Address{Email: "cake.php@cakephp.org", Name: "Cake PHP"},
		mailer.Address{Email: "cake-php@googlegroups.com", Name: "Cake Groups"},
		mailer.Address{Email: "root@cakephp.org"},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.AddTo("jrbasso@cakephp.org")
	_, _ = m.AddTo("mark_story@cakephp.org", "Mark Story")
	_, _ = m.AddTo("foobar@ætdcadsl.dk")
	res, err = m.AddToAddresses(
		mailer.Address{Email: "phpnut@cakephp.org", Name: "PhpNut"},
		mailer.Address{Email: "jose_zap@cakephp.org"},
	)
	if err != nil || res != m {
		t.Fatalf("AddToAddresses err=%v", err)
	}
	want := map[string]string{
		"root@localhost":            "root",
		"bjørn@hammeröath.com":      "Bjorn",
		"cake.php@cakephp.org":      "Cake PHP",
		"cake-php@googlegroups.com": "Cake Groups",
		"root@cakephp.org":          "root@cakephp.org",
		"jrbasso@cakephp.org":       "jrbasso@cakephp.org",
		"mark_story@cakephp.org":    "Mark Story",
		"foobar@ætdcadsl.dk":        "foobar@ætdcadsl.dk",
		"phpnut@cakephp.org":        "PhpNut",
		"jose_zap@cakephp.org":      "jose_zap@cakephp.org",
	}
	if !reflect.DeepEqual(m.GetTo(), want) {
		t.Fatalf("got %v, want %v", m.GetTo(), want)
	}
}

// Ports: Mailer/MessageTest::testToUnderscoreDomain
func TestMessageToUnderscoreDomain(t *testing.T) {
	m, _ := mailer.NewMessage()
	res, err := m.SetTo("cake@cake_php.org")
	if err != nil || res != m {
		t.Fatalf("err=%v", err)
	}
	if !reflect.DeepEqual(m.GetTo(), map[string]string{"cake@cake_php.org": "cake@cake_php.org"}) {
		t.Fatalf("got %v", m.GetTo())
	}
}

// Ports: Mailer/MessageTest::testInvalidEmail
func TestMessageInvalidEmail(t *testing.T) {
	m, _ := mailer.NewMessage()
	for _, bad := range []string{"", "string", "<tag>"} {
		if _, err := m.SetTo(bad); !errors.Is(err, mailer.ErrInvalidArgument) {
			t.Errorf("SetTo(%q): want ErrInvalidArgument, got %v", bad, err)
		}
	}
	_, err := m.SetToAddresses(
		mailer.Address{Email: "ok@cakephp.org"},
		mailer.Address{Email: "1.0"},
		mailer.Address{Email: ""},
		mailer.Address{Email: "string"},
	)
	if !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Errorf("SetToAddresses mixed invalid: want ErrInvalidArgument, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testInvalidEmailAdd
func TestMessageInvalidEmailAdd(t *testing.T) {
	m, _ := mailer.NewMessage()
	for _, bad := range []string{"", "string", "<tag>"} {
		if _, err := m.AddTo(bad); !errors.Is(err, mailer.ErrInvalidArgument) {
			t.Errorf("AddTo(%q): want ErrInvalidArgument, got %v", bad, err)
		}
	}
	_, err := m.AddToAddresses(
		mailer.Address{Email: "ok@cakephp.org"},
		mailer.Address{Email: "1.0"},
	)
	if !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Errorf("AddToAddresses mixed invalid: want ErrInvalidArgument, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testEmailPattern
func TestMessageEmailPattern(t *testing.T) {
	m, _ := mailer.NewMessage()
	regex := "/.+@.+\\..+/i"
	got := m.SetEmailPattern(mailer.StringPtr(regex)).GetEmailPattern()
	if got == nil || *got != regex {
		t.Fatalf("got %v, want %q", got, regex)
	}
}

// Ports: Mailer/MessageTest::testConfigEmailPattern
func TestMessageConfigEmailPattern(t *testing.T) {
	regex := "/.+@.+\\..+/i"
	m, err := mailer.NewMessage(map[string]any{"emailPattern": regex})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.GetEmailPattern(); got == nil || *got != regex {
		t.Fatalf("got %v, want %q", got, regex)
	}
}

// Ports: Mailer/MessageTest::testCustomEmailValidation
func TestMessageCustomEmailValidation(t *testing.T) {
	regex := `/^[\.a-z0-9!#$%&'*+\/=?^_` + "`" + `{|}~-]+@[-a-z0-9]+(\.[-a-z0-9]+)*\.[a-z]{2,6}$/i`
	m, _ := mailer.NewMessage()
	if _, err := m.SetEmailPattern(mailer.StringPtr(regex)).SetTo("pass.@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddTo("pass..old.docomo@example.com"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"pass.@example.com":            "pass.@example.com",
		"pass..old.docomo@example.com": "pass..old.docomo@example.com",
	}
	if !reflect.DeepEqual(m.GetTo(), want) {
		t.Fatalf("got %v", m.GetTo())
	}

	m.Reset()
	_, err := m.SetEmailPattern(mailer.StringPtr(regex)).SetToAddresses(
		mailer.Address{Email: "pass.@example.com"},
		mailer.Address{Email: "pass..old.docomo@example.com"},
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.AddToAddresses(
		mailer.Address{Email: ".extend.@example.com"},
		mailer.Address{Email: ".docomo@example.com"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.GetTo()) != 4 {
		t.Fatalf("expected 4 addresses, got %v", m.GetTo())
	}
}

// Ports: Mailer/MessageTest::testUnsetEmailPattern
func TestMessageUnsetEmailPattern(t *testing.T) {
	m, _ := mailer.NewMessage()
	if p := m.GetEmailPattern(); p == nil || *p != mailer.EmailPattern {
		t.Fatalf("default pattern got %v", p)
	}
	m.SetEmailPattern(nil)
	if m.GetEmailPattern() != nil {
		t.Fatal("expected nil email pattern")
	}
	if _, err := m.SetTo("pass@example.com"); err != nil {
		t.Fatalf("expected pass@example.com to pass, got %v", err)
	}
	_, err := m.SetTo("fail.@example.com")
	if !errors.Is(err, mailer.ErrInvalidArgument) || !strings.Contains(err.Error(), "invalid email set for `to`: you passed `fail.@example.com`") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/MessageTest::testEmptyTo
func TestMessageEmptyTo(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, err := m.SetTo("")
	if !errors.Is(err, mailer.ErrInvalidArgument) || !strings.Contains(err.Error(), "the email set for `to` is empty") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/MessageTest::testFormatAddress
func TestMessageFormatAddress(t *testing.T) {
	m, _ := mailer.NewMessage()
	cases := []struct {
		in   []mailer.Address
		want []string
	}{
		{
			[]mailer.Address{{Email: "cake@cakephp.org", Name: "cake@cakephp.org"}},
			[]string{"cake@cakephp.org"},
		},
		{
			[]mailer.Address{
				{Email: "cake@cakephp.org", Name: "cake@cakephp.org"},
				{Email: "php@cakephp.org", Name: "php@cakephp.org"},
			},
			[]string{"cake@cakephp.org", "php@cakephp.org"},
		},
		{
			[]mailer.Address{
				{Email: "cake@cakephp.org", Name: "CakePHP"},
				{Email: "php@cakephp.org", Name: "Cake"},
			},
			[]string{"CakePHP <cake@cakephp.org>", "Cake <php@cakephp.org>"},
		},
		{
			[]mailer.Address{{Email: "me@example.com", Name: "Last, First"}},
			[]string{`"Last, First" <me@example.com>`},
		},
		{
			[]mailer.Address{{Email: "me@example.com", Name: `"Last" First`}},
			[]string{`"\"Last\" First" <me@example.com>`},
		},
		{
			[]mailer.Address{{Email: "me@example.com", Name: "Last First"}},
			[]string{"Last First <me@example.com>"},
		},
		{
			[]mailer.Address{{Email: "cake@cakephp.org", Name: "ÄÖÜTest"}},
			[]string{"=?UTF-8?B?w4TDlsOcVGVzdA==?= <cake@cakephp.org>"},
		},
		{
			[]mailer.Address{{Email: "cake@cakephp.org", Name: "日本語Test"}},
			[]string{"=?UTF-8?B?5pel5pys6KqeVGVzdA==?= <cake@cakephp.org>"},
		},
	}
	for i, tc := range cases {
		got := m.FormatAddress(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("case %d: got %#v, want %#v", i, got, tc.want)
		}
	}
}

// Ports: Mailer/MessageTest::testFormatAddressJapanese
func TestMessageFormatAddressJapanese(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetHeaderCharset("ISO-2022-JP")

	got := m.FormatAddress([]mailer.Address{{Email: "cake@cakephp.org", Name: "日本語Test"}})
	want := []string{"=?ISO-2022-JP?B?GyRCRnxLXDhsGyhCVGVzdA==?= <cake@cakephp.org>"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("short JP:\ngot  %#v\nwant %#v", got, want)
	}

	longJP := "寿限無寿限無五劫の擦り切れ海砂利水魚の水行末雲来末風来末食う寝る処に住む処やぶら小路の藪柑子パイポパイポパイポのシューリンガンシューリンガンのグーリンダイグーリンダイのポンポコピーのポンポコナーの長久命の長助"
	got = m.FormatAddress([]mailer.Address{{Email: "cake@cakephp.org", Name: longJP}})
	want = []string{
		"\"=?ISO-2022-JP?B?GyRCPHc4Qkw1PHc4Qkw1OF45ZSROOyQkakBaJGwzJDo9TXg/ZTV7GyhC?=\r\n" +
			" =?ISO-2022-JP?B?GyRCJE4/ZTlUS3YxQE1oS3ZJd01oS3Y/KSQmPzIkaz1oJEs9OyRgGyhC?=\r\n" +
			" =?ISO-2022-JP?B?GyRCPWgkZCRWJGk+Lk8pJE5pLjQ7O1IlUSUkJV0lUSUkJV0lUSUkGyhC?=\r\n" +
			" =?ISO-2022-JP?B?GyRCJV0kTiU3JWUhPCVqJXMlLCVzJTclZSE8JWolcyUsJXMkTiUwGyhC?=\r\n" +
			" =?ISO-2022-JP?B?GyRCITwlaiVzJUAlJCUwITwlaiVzJUAlJCROJV0lcyVdJTMlVCE8GyhC?=\r\n" +
			" =?ISO-2022-JP?B?GyRCJE4lXSVzJV0lMyVKITwkTkQ5NVdMPyRORDk9dRsoQg==?=\" <cake@cakephp.org>",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("long JP:\ngot  %#v\nwant %#v", got, want)
	}
}

// Ports: Mailer/MessageTest::testAddresses
func TestMessageAddresses(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.Reset()
	_, _ = m.SetFrom("cake@cakephp.org", "CakePHP")
	_, _ = m.SetReplyTo("replyto@cakephp.org", "ReplyTo CakePHP")
	_, _ = m.SetReadReceipt("readreceipt@cakephp.org", "ReadReceipt CakePHP")
	_, _ = m.SetReturnPath("returnpath@cakephp.org", "ReturnPath CakePHP")
	_, _ = m.SetTo("to@cakephp.org", "To, CakePHP")
	_, _ = m.SetCc("cc@cakephp.org", "Cc CakePHP")
	_, _ = m.SetBcc("bcc@cakephp.org", "Bcc CakePHP")
	_, _ = m.AddTo("to2@cakephp.org", "To2 CakePHP")
	_, _ = m.AddCc("cc2@cakephp.org", "Cc2 CakePHP")
	_, _ = m.AddBcc("bcc2@cakephp.org", "Bcc2 CakePHP")
	_, _ = m.AddReplyTo("replyto2@cakephp.org", "ReplyTo2 CakePHP")

	hdrs := m.GetHeaders("from", "replyTo", "readReceipt", "returnPath", "to", "cc", "bcc")
	checks := map[string]string{
		"From":                        "CakePHP <cake@cakephp.org>",
		"Reply-To":                    "ReplyTo CakePHP <replyto@cakephp.org>, ReplyTo2 CakePHP <replyto2@cakephp.org>",
		"Disposition-Notification-To": "ReadReceipt CakePHP <readreceipt@cakephp.org>",
		"Return-Path":                 "ReturnPath CakePHP <returnpath@cakephp.org>",
		"To":                          `"To, CakePHP" <to@cakephp.org>, To2 CakePHP <to2@cakephp.org>`,
		"Cc":                          "Cc CakePHP <cc@cakephp.org>, Cc2 CakePHP <cc2@cakephp.org>",
		"Bcc":                         "Bcc CakePHP <bcc@cakephp.org>, Bcc2 CakePHP <bcc2@cakephp.org>",
	}
	for k, want := range checks {
		if hdrs[k] != want {
			t.Errorf("%s: got %q, want %q", k, hdrs[k], want)
		}
	}
}

// Ports: Mailer/MessageTest::testResetAddresses
func TestMessageResetAddresses(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("cake@cakephp.org", "CakePHP")
	_, _ = m.SetReplyTo("replyto@cakephp.org", "ReplyTo CakePHP")
	_, _ = m.SetReadReceipt("readreceipt@cakephp.org", "ReadReceipt CakePHP")
	_, _ = m.SetReturnPath("returnpath@cakephp.org", "ReturnPath CakePHP")
	_, _ = m.SetTo("to@cakephp.org", "To, CakePHP")
	_, _ = m.SetCc("cc@cakephp.org", "Cc CakePHP")
	_, _ = m.SetBcc("bcc@cakephp.org", "Bcc CakePHP")

	_, _ = m.SetFromAddresses()
	_, _ = m.SetReplyToAddresses()
	_, _ = m.SetReadReceiptAddresses()
	_, _ = m.SetReturnPathAddresses()
	_, _ = m.SetToAddresses()
	_, _ = m.SetCcAddresses()
	_, _ = m.SetBccAddresses()

	if len(m.GetFrom()) != 0 || len(m.GetReplyTo()) != 0 || len(m.GetReadReceipt()) != 0 ||
		len(m.GetReturnPath()) != 0 || len(m.GetTo()) != 0 || len(m.GetCc()) != 0 || len(m.GetBcc()) != 0 {
		t.Fatal("expected all address fields to be empty")
	}
}

// Ports: Mailer/MessageTest::testMessageId
func TestMessageID(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetMessageID(true)
	if _, ok := m.GetHeaders()["Message-ID"]; !ok {
		t.Fatal("expected Message-ID header")
	}

	_, _ = m.SetMessageID(false)
	if _, ok := m.GetHeaders()["Message-ID"]; ok {
		t.Fatal("expected no Message-ID header when false")
	}

	res, err := m.SetMessageID("<my-email@localhost>")
	if err != nil || res != m {
		t.Fatalf("err=%v", err)
	}
	if m.GetHeaders()["Message-ID"] != "<my-email@localhost>" {
		t.Fatalf("got %v", m.GetHeaders()["Message-ID"])
	}
	if m.GetMessageID() != "<my-email@localhost>" {
		t.Fatalf("GetMessageID got %v", m.GetMessageID())
	}
}

// Ports: Mailer/MessageTest::testAutoMessageIdIsIdempotent
func TestMessageAutoMessageIDIsIdempotent(t *testing.T) {
	m, _ := mailer.NewMessage()
	h1 := m.GetHeaders()
	h2 := m.GetHeaders()
	if h1["Message-ID"] == "" || h1["Message-ID"] != h2["Message-ID"] {
		t.Fatalf("Message-ID not idempotent: %q vs %q", h1["Message-ID"], h2["Message-ID"])
	}
}

// Ports: Mailer/MessageTest::testPriority
func TestMessagePriority(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetPriority(mailer.IntPtr(4))
	if p := m.GetPriority(); p == nil || *p != 4 {
		t.Fatalf("got %v", p)
	}
	if m.GetHeaders()["X-Priority"] != "4" {
		t.Fatalf("expected X-Priority 4, got %v", m.GetHeaders()["X-Priority"])
	}
}

// Ports: Mailer/MessageTest::testMessageIdInvalid
func TestMessageIDInvalid(t *testing.T) {
	m, _ := mailer.NewMessage()
	if _, err := m.SetMessageID("my-email@localhost"); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testDomain
func TestMessageDomain(t *testing.T) {
	t.Setenv("HTTP_HOST", "")
	m, _ := mailer.NewMessage()
	wantHost, _ := os.Hostname()
	if m.GetDomain() != wantHost {
		t.Fatalf("got %q, want %q", m.GetDomain(), wantHost)
	}
	m.SetDomain("example.org")
	if m.GetDomain() != "example.org" {
		t.Fatalf("got %q", m.GetDomain())
	}
}

// Ports: Mailer/MessageTest::testMessageIdWithDomain
func TestMessageIDWithDomain(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetDomain("example.org")
	id, _ := m.GetHeaders()["Message-ID"].(string)
	if !strings.Contains(id, "@example.org>") {
		t.Fatalf("got %q", id)
	}

	t.Setenv("HTTP_HOST", "example.org:81")
	m2, _ := mailer.NewMessage()
	id2, _ := m2.GetHeaders()["Message-ID"].(string)
	if !strings.Contains(id2, "@example.org>") || strings.Contains(id2, ":81") {
		t.Fatalf("expected port stripped from Message-ID, got %q", id2)
	}
}

// Ports: Mailer/MessageTest::testSubject
func TestMessageSubject(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetSubject("You have a new message.")
	if m.GetSubject() != "You have a new message." {
		t.Fatalf("got %q", m.GetSubject())
	}
	m.SetSubject("You have a new message, I think.")
	if m.GetSubject() != "You have a new message, I think." {
		t.Fatalf("got %q", m.GetSubject())
	}
	m.SetSubject("1")
	if m.GetSubject() != "1" {
		t.Fatalf("got %q", m.GetSubject())
	}

	input := "هذه رسالة بعنوان طويل مرسل للمستلم"
	m.SetSubject(input)
	want := "=?UTF-8?B?2YfYsNmHINix2LPYp9mE2Kkg2KjYudmG2YjYp9mGINi32YjZitmEINmF2LE=?=\r\n =?UTF-8?B?2LPZhCDZhNmE2YXYs9iq2YTZhQ==?="
	if m.GetSubject() != want {
		t.Fatalf("got  %q\nwant %q", m.GetSubject(), want)
	}
	if m.GetOriginalSubject() != input {
		t.Fatalf("GetOriginalSubject got %q, want %q", m.GetOriginalSubject(), input)
	}
}

// Ports: Mailer/MessageTest::testSubjectJapanese
func TestMessageSubjectJapanese(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetHeaderCharset("ISO-2022-JP")
	m.SetSubject("日本語のSubjectにも対応するよ")
	want := "=?ISO-2022-JP?B?GyRCRnxLXDhsJE4bKEJTdWJqZWN0GyRCJEskYkJQMX4kOSRrJGgbKEI=?="
	if m.GetSubject() != want {
		t.Fatalf("short:\ngot  %q\nwant %q", m.GetSubject(), want)
	}

	m.SetSubject("長い長い長いSubjectの場合はfoldingするのが正しいんだけどいったいどうなるんだろう？")
	want = "=?ISO-2022-JP?B?GyRCRDkkJEQ5JCREOSQkGyhCU3ViamVjdBskQiROPmw5ZyRPGyhCZm9s?=\r\n" +
		" =?ISO-2022-JP?B?ZGluZxskQiQ5JGskTiQsQDUkNyQkJHMkQCQxJEkkJCRDJD8kJCRJGyhC?=\r\n" +
		" =?ISO-2022-JP?B?GyRCJCYkSiRrJHMkQCRtJCYhKRsoQg==?="
	if m.GetSubject() != want {
		t.Fatalf("long:\ngot  %q\nwant %q", m.GetSubject(), want)
	}
}

// Ports: Mailer/MessageTest::testSetAttachments
func TestMessageSetAttachments(t *testing.T) {
	dir := t.TempDir()
	msgFile := writeTempFile(t, dir, "Message.php", "<?php // msg")
	bootFile := writeTempFile(t, dir, "bootstrap.php", "<?php // boot")
	licFile := writeTempFile(t, dir, "LICENSE", "MIT License\n")
	up := mailer.NewUploadedFile(msgFile, "MessageTest.php", "text/x-php")

	m, _ := mailer.NewMessage()
	if _, err := m.SetAttachments(
		mailer.Attachment{File: msgFile},
		mailer.Attachment{Uploaded: up},
	); err != nil {
		t.Fatal(err)
	}
	atts := m.GetAttachments()
	if atts["Message.php"].Mimetype != "text/x-php" || atts["MessageTest.php"].Mimetype != "text/x-php" {
		t.Fatalf("unexpected attachments: %#v", atts)
	}

	_, _ = m.SetAttachments()
	if len(m.GetAttachments()) != 0 {
		t.Fatal("expected empty attachments")
	}

	_, _ = m.SetAttachments(mailer.Attachment{File: msgFile, Mimetype: "text/plain"})
	_, _ = m.AddAttachments(mailer.Attachment{File: bootFile})
	_, _ = m.AddAttachments(mailer.Attachment{File: bootFile})
	_, _ = m.AddAttachments(
		mailer.Attachment{Name: "other.txt", File: bootFile},
		mailer.Attachment{Name: "license", File: licFile},
	)
	atts = m.GetAttachments()
	if len(atts) != 4 || atts["Message.php"].Mimetype != "text/plain" || atts["bootstrap.php"].Mimetype != "text/x-php" ||
		atts["other.txt"].Mimetype != "text/x-php" || atts["license"].Mimetype != "text/plain" {
		t.Fatalf("unexpected attachments: %#v", atts)
	}

	_, err := m.SetAttachmentsAny([]any{map[string]any{"nofile": msgFile, "mimetype": "text/plain"}})
	if !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for missing file/data, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testSetAttachmentDataNoMimetype
func TestMessageSetAttachmentDataNoMimetype(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, err := m.SetAttachments(mailer.Attachment{
		Name:    "cake.icon.gif",
		RawData: []byte("test"),
	})
	if err != nil {
		t.Fatal(err)
	}
	att := m.GetAttachments()["cake.icon.gif"]
	wantData := base64.StdEncoding.EncodeToString([]byte("test")) + "\r\n"
	if att.Data != wantData || att.Mimetype != "application/octet-stream" {
		t.Fatalf("got %#v", att)
	}
}

// Ports: Mailer/MessageTest::testAddAttachment
func TestMessageAddAttachment(t *testing.T) {
	dir := t.TempDir()
	msgFile := writeTempFile(t, dir, "Message.php", "<?php // msg")
	up := mailer.NewUploadedFile(msgFile, "MessageTest.php", "text/x-php")

	m, _ := mailer.NewMessage()
	if _, err := m.AddAttachment(msgFile, "", "text/plain", "attached", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddAttachment(up, "", "", "", mailer.BoolPtr(false)); err != nil {
		t.Fatal(err)
	}
	atts := m.GetAttachments()
	if atts["Message.php"].ContentID != "attached" || atts["Message.php"].ContentDisposition != nil {
		t.Fatalf("Message.php att: %#v", atts["Message.php"])
	}
	if atts["MessageTest.php"].Mimetype != "text/x-php" || atts["MessageTest.php"].ContentDisposition == nil || *atts["MessageTest.php"].ContentDisposition {
		t.Fatalf("MessageTest.php att: %#v", atts["MessageTest.php"])
	}
}

// Ports: Mailer/MessageTest::testSetAttachmentInvalidFile
func TestMessageSetAttachmentInvalidFile(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, err := m.SetConfig(map[string]any{
		"attachments": map[string]any{
			"cake.icon.gif": map[string]any{"file": true},
		},
	})
	if !errors.Is(err, mailer.ErrInvalidArgument) ||
		!strings.Contains(err.Error(), "file must be a filepath or UploadedFileInterface instance, found `boolean` instead") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/MessageTest::testReset
func TestMessageReset(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetTo("cake@cakephp.org")
	m.SetEmailPattern(mailer.StringPtr("/.+@.+\\..+/i"))
	m.Reset()
	if len(m.GetTo()) != 0 {
		t.Fatal("expected empty To after Reset")
	}
	if p := m.GetEmailPattern(); p == nil || *p != mailer.EmailPattern {
		t.Fatalf("expected default pattern after Reset, got %v", p)
	}
}

// Ports: Mailer/MessageTest::testResetWithCharset
func TestMessageResetWithCharset(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetCharset("ISO-2022-JP")
	m.Reset()
	if m.GetCharset() != "utf-8" || m.GetHeaderCharset() != "utf-8" {
		t.Fatalf("got charset=%q headerCharset=%q", m.GetCharset(), m.GetHeaderCharset())
	}
}

// Ports: Mailer/MessageTest::testEmailFormat
func TestMessageEmailFormat(t *testing.T) {
	m, _ := mailer.NewMessage()
	if m.GetEmailFormat() != "text" {
		t.Fatalf("default format got %q", m.GetEmailFormat())
	}
	res, err := m.SetEmailFormat("html")
	if err != nil || res != m || m.GetEmailFormat() != "html" {
		t.Fatalf("err=%v format=%q", err, m.GetEmailFormat())
	}
	if _, err := m.SetEmailFormat("invalid"); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testConfigCharset
func TestMessageConfigCharset(t *testing.T) {
	prev := core.AppConfig().Read("App.encoding")
	_ = core.AppConfig().Write("App.encoding", "UTF-8")
	t.Cleanup(func() {
		_ = core.AppConfig().Write("App.encoding", prev)
	})

	m, _ := mailer.NewMessage()
	if m.GetCharset() != "UTF-8" || m.GetHeaderCharset() != "UTF-8" {
		t.Fatalf("got %q / %q", m.GetCharset(), m.GetHeaderCharset())
	}

	m, _ = mailer.NewMessage(map[string]any{"charset": "iso-2022-jp", "headerCharset": "iso-2022-jp-ms"})
	if m.GetCharset() != "iso-2022-jp" || m.GetHeaderCharset() != "iso-2022-jp-ms" {
		t.Fatalf("got %q / %q", m.GetCharset(), m.GetHeaderCharset())
	}

	m, _ = mailer.NewMessage(map[string]any{"charset": "iso-2022-jp"})
	if m.GetCharset() != "iso-2022-jp" || m.GetHeaderCharset() != "iso-2022-jp" {
		t.Fatalf("got %q / %q", m.GetCharset(), m.GetHeaderCharset())
	}

	m, _ = mailer.NewMessage(map[string]any{"headerCharset": "iso-2022-jp-ms"})
	if m.GetCharset() != "UTF-8" || m.GetHeaderCharset() != "iso-2022-jp-ms" {
		t.Fatalf("got %q / %q", m.GetCharset(), m.GetHeaderCharset())
	}
}

// Ports: Mailer/MessageTest::testGetBody
func TestMessageGetBody(t *testing.T) {
	raw := []byte("uploaded file content for base64 check")
	up := mailer.NewUploadedBytes(raw, "MessageTest.php", "text/x-php")
	m, _ := mailer.NewMessage()
	_, _ = m.SetAttachments(mailer.Attachment{Uploaded: up})
	_, _ = m.SetBodyText("Attached an uploaded file")
	body := strings.Join(m.GetBody(), "\r\n")
	if !strings.Contains(body, base64.StdEncoding.EncodeToString(raw)) {
		t.Fatalf("expected base64 attachment in body:\n%s", body)
	}
}

// Ports: Mailer/MessageTest::testGetBodyInlineAttachment
func TestMessageGetBodyInlineAttachment(t *testing.T) {
	dir := t.TempDir()
	versionFile := writeTempFile(t, dir, "VERSION.txt", "5.0.0\n")
	up := mailer.NewUploadedFile(versionFile, "blob.txt", "text/plain\rInject: badstuff")

	m, _ := mailer.NewMessage()
	_, _ = m.AddAttachment(up, "", "", "", nil)
	_, _ = m.AddAttachment(versionFile, "", "text\nhas newline", "abcd\r\nhas crlf", nil)
	_, _ = m.SetBodyText("Attached an uploaded file")

	result := strings.Join(m.GetBody(), "\r\n")
	if !strings.Contains(result, "Attached an uploaded file\r\n") {
		t.Fatalf("missing text body in %q", result)
	}
	want1 := "Content-Disposition: attachment; filename=\"blob.txt\"\r\nContent-Type: text/plainInject: badstuff"
	if !strings.Contains(result, want1) {
		t.Fatalf("missing sanitized attachment header:\nwant: %q\ngot:\n%s", want1, result)
	}
	want2 := strings.Join([]string{
		`Content-Disposition: inline; filename="VERSION.txt"`,
		"Content-Type: texthas newline",
		"Content-Transfer-Encoding: base64",
		"Content-ID: <abcdhas crlf>",
	}, "\r\n")
	if !strings.Contains(result, want2) {
		t.Fatalf("missing sanitized inline header:\nwant: %q\ngot:\n%s", want2, result)
	}
}

// Ports: Mailer/MessageTest::testBodyEncodingIso2022Jp
func TestMessageBodyEncodingIso2022Jp(t *testing.T) {
	m, _ := mailer.NewMessage(map[string]any{
		"charset":       "iso-2022-jp",
		"headerCharset": "iso-2022-jp",
	})
	m.SetSubject("あれ？もしかしての前と")
	hdrs := m.GetHeaders("subject")
	if !strings.Contains(hdrs["Subject"].(string), "?ISO-2022-JP?B?GyRCJCIkbCEpJGIkNyQrJDckRiROQTAkSBsoQg==?=") {
		t.Fatalf("Subject got %q", hdrs["Subject"])
	}
	_, _ = m.SetBodyHtml("①㈱ ってテーブルを作ってやってたらう")
	hdrStr := m.GetHeadersString(nil, "\r\n", nil)
	if !strings.Contains(hdrStr, "Content-Type: text/plain; charset=ISO-2022-JP") {
		t.Fatalf("got headers:\n%s", hdrStr)
	}
	if strings.Contains(hdrStr, "ISO-2022-JP-MS") {
		t.Fatalf("should not expose ISO-2022-JP-MS in headers:\n%s", hdrStr)
	}
	// Under strict ISO-2022-JP, NEC special characters ①㈱ are not encoded with row-13 bytes 0x2D 0x21 / 0x2D 0x6A.
	msEncoded := "\x1b$B-!-j\x1b(B"
	if strings.Contains(strings.Join(m.GetBody(), ""), msEncoded) {
		t.Fatal("strict ISO-2022-JP should not contain ISO-2022-JP-MS sequence")
	}
}

// Ports: Mailer/MessageTest::testBodyEncodingIso2022JpMs
func TestMessageBodyEncodingIso2022JpMs(t *testing.T) {
	m, _ := mailer.NewMessage(map[string]any{
		"charset":       "iso-2022-jp-ms",
		"headerCharset": "iso-2022-jp-ms",
	})
	m.SetSubject("あれ？もしかしての前と")
	hdrs := m.GetHeaders("subject")
	if !strings.Contains(hdrs["Subject"].(string), "?ISO-2022-JP?B?GyRCJCIkbCEpJGIkNyQrJDckRiROQTAkSBsoQg==?=") {
		t.Fatalf("Subject got %q", hdrs["Subject"])
	}
	_, _ = m.SetBodyText("①㈱ ってテーブルを作ってやってたらう")
	hdrStr := m.GetHeadersString(nil, "\r\n", nil)
	if !strings.Contains(hdrStr, "Content-Type: text/plain; charset=ISO-2022-JP") || strings.Contains(strings.ToLower(hdrStr), "iso-2022-jp-ms") {
		t.Fatalf("got headers:\n%s", hdrStr)
	}
	body := strings.Join(m.GetBody(), "")
	// ① (0x2D 0x21) and ㈱ (0x2D 0x6A) in JIS escape sequence.
	if !strings.Contains(body, "\x1b$B-!-j\x1b(B") {
		t.Fatalf("expected ISO-2022-JP-MS NEC special sequence in body, got %x", body)
	}
}

// Ports: Mailer/MessageTest::testEncodingMixed
func TestMessageEncodingMixed(t *testing.T) {
	m, _ := mailer.NewMessage(map[string]any{
		"headerCharset": "iso-2022-jp-ms",
		"charset":       "iso-2022-jp",
	})
	_, _ = m.SetBodyText("ってテーブルを作ってやってたらう")
	if !strings.Contains(m.GetHeadersString(nil, "\r\n", nil), "Content-Type: text/plain; charset=ISO-2022-JP") {
		t.Fatal("expected ISO-2022-JP content-type")
	}
	body := strings.Join(m.GetBody(), "")
	if !strings.Contains(body, "\x1b$B") {
		t.Fatalf("expected ISO-2022-JP encoded body, got %q", body)
	}
}

// Ports: Mailer/MessageTest::testEncode
func TestMessageEncode(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetHeaderCharset("ISO-2022-JP")
	if got := m.EncodeForHeader("日本語"); got != "=?ISO-2022-JP?B?GyRCRnxLXDhsGyhC?=" {
		t.Fatalf("got %q", got)
	}
	long := "長い長い長いSubjectの場合はfoldingするのが正しいんだけどいったいどうなるんだろう？"
	want := "=?ISO-2022-JP?B?GyRCRDkkJEQ5JCREOSQkGyhCU3ViamVjdBskQiROPmw5ZyRPGyhCZm9s?=\r\n" +
		" =?ISO-2022-JP?B?ZGluZxskQiQ5JGskTiQsQDUkNyQkJHMkQCQxJEkkJCRDJD8kJCRJGyhC?=\r\n" +
		" =?ISO-2022-JP?B?GyRCJCYkSiRrJHMkQCRtJCYhKRsoQg==?="
	if got := m.EncodeForHeader(long); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// Ports: Mailer/MessageTest::testDecode
func TestMessageDecode(t *testing.T) {
	m, _ := mailer.NewMessage()
	m.SetHeaderCharset("ISO-2022-JP")
	if got := m.DecodeForHeader("=?ISO-2022-JP?B?GyRCRnxLXDhsGyhC?="); got != "日本語" {
		t.Fatalf("got %q", got)
	}
	encoded := "=?ISO-2022-JP?B?GyRCRDkkJEQ5JCREOSQkGyhCU3ViamVjdBskQiROPmw5ZyRPGyhCZm9s?=\r\n" +
		" =?ISO-2022-JP?B?ZGluZxskQiQ5JGskTiQsQDUkNyQkJHMkQCQxJEkkJCRDJD8kJCRJGyhC?=\r\n" +
		" =?ISO-2022-JP?B?GyRCJCYkSiRrJHMkQCRtJCYhKRsoQg==?="
	want := "長い長い長いSubjectの場合はfoldingするのが正しいんだけどいったいどうなるんだろう？"
	if got := m.DecodeForHeader(encoded); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// Ports: Mailer/MessageTest::testCharset
func TestMessageCharset(t *testing.T) {
	m, _ := mailer.NewMessage()
	if m.SetCharset("UTF-8").GetCharset() != "UTF-8" {
		t.Fatal("UTF-8 failed")
	}
	if m.SetCharset("ISO-2022-JP").GetCharset() != "ISO-2022-JP" {
		t.Fatal("ISO-2022-JP failed")
	}
	if m.SetCharset("Shift_JIS").GetCharset() != "Shift_JIS" {
		t.Fatal("Shift_JIS failed")
	}
}

// Ports: Mailer/MessageTest::testHeaderCharset
func TestMessageHeaderCharset(t *testing.T) {
	m, _ := mailer.NewMessage()
	if m.SetHeaderCharset("UTF-8").GetHeaderCharset() != "UTF-8" {
		t.Fatal("UTF-8 failed")
	}
	if m.SetHeaderCharset("ISO-2022-JP").GetHeaderCharset() != "ISO-2022-JP" {
		t.Fatal("ISO-2022-JP failed")
	}
	if m.SetHeaderCharset("Shift_JIS").GetHeaderCharset() != "Shift_JIS" {
		t.Fatal("Shift_JIS failed")
	}
}

// Ports: Mailer/MessageTest::testConfigTransferEncoding
func TestMessageConfigTransferEncoding(t *testing.T) {
	m, _ := mailer.NewMessage()
	if m.GetTransferEncoding() != nil || m.GetContentTransferEncoding() != "8bit" {
		t.Fatalf("got %v / %q", m.GetTransferEncoding(), m.GetContentTransferEncoding())
	}
	m, err := mailer.NewMessage(map[string]any{"transferEncoding": "quoted-printable"})
	if err != nil {
		t.Fatal(err)
	}
	if te := m.GetTransferEncoding(); te == nil || *te != "quoted-printable" || m.GetContentTransferEncoding() != "quoted-printable" {
		t.Fatalf("got %v / %q", te, m.GetContentTransferEncoding())
	}
}

// Ports: Mailer/MessageTest::testBodyIsBase64EncodedWhenDeclared
func TestMessageBodyIsBase64EncodedWhenDeclared(t *testing.T) {
	body := "Line one with a non-ascii character: \u00e4\nLine two\n" + strings.Repeat("x", 90)
	m, err := mailer.NewMessage(map[string]any{"transferEncoding": "base64"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.SetEmailFormat(mailer.MessageText)
	_, _ = m.SetBody(map[string]string{mailer.MessageText: body})

	wire := strings.Join(m.GetBody(), "\r\n")
	if strings.Contains(wire, "Line one") {
		t.Fatal("body must not go out in the clear")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(wire, "\r\n", ""))
	if err != nil {
		t.Fatalf("invalid base64: %v", err)
	}
	want := strings.ReplaceAll(body, "\n", "\r\n")
	if strings.TrimRight(string(decoded), "\r\n") != want {
		t.Fatalf("decoded %q, want %q", string(decoded), want)
	}
	for _, line := range strings.Split(wire, "\r\n") {
		if len(line) > 76 {
			t.Errorf("base64 line length %d > 76", len(line))
		}
	}
}

// Ports: Mailer/MessageTest::testBodyIsQuotedPrintableEncodedWhenDeclared
func TestMessageBodyIsQuotedPrintableEncodedWhenDeclared(t *testing.T) {
	body := "Line one with a non-ascii character: \u00e4\nLine two\n" + strings.Repeat("x", 90)
	m, err := mailer.NewMessage(map[string]any{"transferEncoding": "quoted-printable"})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.SetEmailFormat(mailer.MessageText)
	_, _ = m.SetBody(map[string]string{mailer.MessageText: body})

	wire := strings.Join(m.GetBody(), "\r\n")
	if !strings.Contains(wire, "=C3=A4") {
		t.Fatalf("expected =C3=A4 in wire %q", wire)
	}
	decoded, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(wire)))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(body, "\n", "\r\n")
	if strings.TrimRight(string(decoded), "\r\n") != want {
		t.Fatalf("decoded %q, want %q", string(decoded), want)
	}
}

// Ports: Mailer/MessageTest::testBodyIsNotEncodedForPassThroughEncodings
func TestMessageBodyIsNotEncodedForPassThroughEncodings(t *testing.T) {
	for _, enc := range []string{"7bit", "8bit", "binary"} {
		m, err := mailer.NewMessage(map[string]any{"transferEncoding": enc})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = m.SetEmailFormat(mailer.MessageText)
		_, _ = m.SetBody(map[string]string{mailer.MessageText: "Plain body"})
		if !strings.Contains(strings.Join(m.GetBody(), "\r\n"), "Plain body") {
			t.Errorf("%s must not transform body", enc)
		}
	}
}

// Ports: Mailer/MessageTest::testRepeatedGetBodyDoesNotEncodeTwice
func TestMessageRepeatedGetBodyDoesNotEncodeTwice(t *testing.T) {
	m, _ := mailer.NewMessage(map[string]any{"transferEncoding": "base64"})
	_, _ = m.SetEmailFormat(mailer.MessageText)
	_, _ = m.SetBody(map[string]string{mailer.MessageText: "Plain body"})
	if !reflect.DeepEqual(m.GetBody(), m.GetBody()) {
		t.Fatal("repeated GetBody calls differed")
	}
}

// Ports: Mailer/MessageTest::testConfigTransferEncodingInvalid
func TestMessageConfigTransferEncodingInvalid(t *testing.T) {
	if _, err := mailer.NewMessage(map[string]any{"transferEncoding": "invalid"}); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testTransferEncoding
func TestMessageTransferEncoding(t *testing.T) {
	m, _ := mailer.NewMessage()
	if _, err := m.SetTransferEncoding(mailer.StringPtr("quoted-printable")); err != nil {
		t.Fatal(err)
	}
	if te := m.GetTransferEncoding(); te == nil || *te != "quoted-printable" || m.GetContentTransferEncoding() != "quoted-printable" {
		t.Fatalf("got %v / %q", te, m.GetContentTransferEncoding())
	}
	m.Reset()
	if m.GetTransferEncoding() != nil || m.GetContentTransferEncoding() != "8bit" {
		t.Fatalf("after reset got %v / %q", m.GetTransferEncoding(), m.GetContentTransferEncoding())
	}
	if _, err := m.SetTransferEncoding(mailer.StringPtr("invalid")); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument, got %v", err)
	}
}

// Ports: Mailer/MessageTest::testCharsetsCompatible
func TestMessageCharsetsCompatible(t *testing.T) {
	build := func(cfg map[string]any, charset, headerCharset string) *mailer.Message {
		m, _ := mailer.NewMessage(cfg)
		if charset != "" {
			m.SetCharset(charset)
		}
		if headerCharset != "" {
			m.SetHeaderCharset(headerCharset)
		}
		_, _ = m.SetFrom("someone@example.com", "どこかの誰か")
		_, _ = m.SetTo("someperson@example.jp", "どこかのどなたか")
		_, _ = m.SetCc("miku@example.net", "ミク")
		m.SetSubject("テストメール")
		_, _ = m.SetBodyText("テストメールの本文")
		return m
	}

	combos := [][2]string{
		{"iso-2022-jp", ""},
		{"iso-2022-jp", "utf-8"},
		{"utf-8", "iso-2022-jp"},
	}
	for _, c := range combos {
		m1 := build(map[string]any{"transport": "debug"}, c[0], c[1])
		m2 := build(nil, c[0], c[1])
		h1 := m1.GetHeaders("from", "to", "cc", "subject")
		h2 := m2.GetHeaders("from", "to", "cc", "subject")
		for _, k := range []string{"From", "To", "Cc", "Subject"} {
			if h1[k] != h2[k] {
				t.Errorf("combo %v header %s: %q != %q", c, k, h1[k], h2[k])
			}
		}
	}
}

// Ports: Mailer/MessageTest::testSerialization
func TestMessageSerialization(t *testing.T) {
	for _, prop := range []string{"subject", "emailFormat", "textMessage", "htmlMessage"} {
		if !slices.Contains(mailer.SerializableProperties, prop) {
			t.Fatalf("SerializableProperties missing %q", prop)
		}
	}

	m, _ := mailer.NewMessage()
	m.SetSubject("I haz Cake")
	_, _ = m.SetEmailFormat(mailer.MessageBoth)
	_, _ = m.SetBody(map[string]string{
		mailer.MessageText: "text message",
		mailer.MessageHTML: "<strong>html message</strong>",
	})

	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "text message") {
		t.Fatalf("serialized JSON missing text message: %s", data)
	}

	var restored mailer.Message
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.GetSubject() != "I haz Cake" {
		t.Fatalf("restored subject got %q", restored.GetSubject())
	}
	body := restored.GetBodyString()
	if !strings.Contains(body, "text message") || !strings.Contains(body, "<strong>html message</strong>") {
		t.Fatalf("restored body missing parts:\n%s", body)
	}
}

type failingUploadedFile struct {
	name    string
	openErr error
	readErr error
}

func (f failingUploadedFile) ClientFilename() string  { return f.name }
func (f failingUploadedFile) ClientMediaType() string { return "application/octet-stream" }
func (f failingUploadedFile) Open() (io.ReadCloser, error) {
	if f.openErr != nil {
		return nil, f.openErr
	}
	return failingReadCloser{err: f.readErr}, nil
}

type failingReadCloser struct {
	err error
}

func (r failingReadCloser) Read([]byte) (int, error) { return 0, r.err }
func (r failingReadCloser) Close() error             { return nil }

func TestMessageMarshalJSONAttachmentErrorsAndSizeLimit(t *testing.T) {
	if mailer.DefaultMaxSerializedAttachmentBytes != 10*1024*1024 {
		t.Fatalf("DefaultMaxSerializedAttachmentBytes = %d, want 10 MiB", mailer.DefaultMaxSerializedAttachmentBytes)
	}

	// 1. Missing attachment file removed after SetAttachments returns error from MarshalJSON.
	dir := t.TempDir()
	path := writeTempFile(t, dir, "gone.txt", "hello")
	mMissing, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mMissing.SetAttachments(mailer.Attachment{File: path}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(mMissing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("MarshalJSON with removed file = %v, want os.ErrNotExist", err)
	}

	// 2. Uploaded.Open() failure propagates from MarshalJSON.
	openErr := errors.New("upload open boom")
	mOpenFail, _ := mailer.NewMessage()
	if _, err := mOpenFail.SetAttachments(mailer.Attachment{
		Uploaded: failingUploadedFile{name: "openfail.bin", openErr: openErr},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(mOpenFail); !errors.Is(err, openErr) {
		t.Fatalf("MarshalJSON with failing Uploaded.Open = %v, want %v", err, openErr)
	}

	// 3. Uploaded Read() failure propagates from MarshalJSON.
	readErr := errors.New("upload read boom")
	mReadFail, _ := mailer.NewMessage()
	if _, err := mReadFail.SetAttachments(mailer.Attachment{
		Uploaded: failingUploadedFile{name: "readfail.bin", readErr: readErr},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(mReadFail); !errors.Is(err, readErr) {
		t.Fatalf("MarshalJSON with failing Uploaded.Read = %v, want %v", err, readErr)
	}

	// 4. Oversized attachments fail with ErrAttachmentTooLarge across File, Uploaded, and RawData/Data;
	//    exact-limit attachments succeed.
	const limit = 64
	exactFile := writeTempFile(t, dir, "exact.bin", strings.Repeat("a", limit))
	bigFile := writeTempFile(t, dir, "big.bin", strings.Repeat("b", limit+1))

	mExact, _ := mailer.NewMessage()
	mExact.SetMaxAttachmentBytes(limit)
	if _, err := mExact.SetAttachments(
		mailer.Attachment{File: exactFile},
		mailer.Attachment{Uploaded: mailer.NewUploadedBytes(bytes.Repeat([]byte("c"), limit), "exact-up.bin", "application/octet-stream")},
		mailer.Attachment{Name: "exact-raw.bin", RawData: bytes.Repeat([]byte("d"), limit)},
	); err != nil {
		t.Fatal(err)
	}
	if _, err := json.Marshal(mExact); err != nil {
		t.Fatalf("MarshalJSON at exact limit failed: %v", err)
	}

	for _, tc := range []struct {
		name string
		att  mailer.Attachment
	}{
		{
			name: "file_over_limit",
			att:  mailer.Attachment{File: bigFile},
		},
		{
			name: "uploaded_over_limit",
			att:  mailer.Attachment{Uploaded: mailer.NewUploadedBytes(bytes.Repeat([]byte("x"), limit+1), "big-up.bin", "application/octet-stream")},
		},
		{
			name: "rawdata_over_limit",
			att:  mailer.Attachment{Name: "big-raw.bin", RawData: bytes.Repeat([]byte("y"), limit+1)},
		},
		{
			name: "data_over_limit",
			att:  mailer.Attachment{Name: "big-data.bin", Data: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("z"), limit+1))},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg, _ := mailer.NewMessage()
			msg.SetMaxAttachmentBytes(limit)
			if _, err := msg.SetAttachments(tc.att); err != nil {
				t.Fatal(err)
			}
			if _, err := json.Marshal(msg); !errors.Is(err, mailer.ErrAttachmentTooLarge) {
				t.Fatalf("MarshalJSON(%s) = %v, want ErrAttachmentTooLarge", tc.name, err)
			}
		})
	}
}
