package mailer_test

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/network"
)

type mockSocket struct {
	mu           sync.Mutex
	connected    bool
	reads        []string
	writes       []string
	connectCalls int
	discCalls    int
	cryptoCalls  []string
	connectErr   error
	cryptoErr    error
	isConnSeq    []bool
	useIsConnSeq bool
	autoConnect  bool
}

func newMockSocket(reads ...string) *mockSocket {
	return &mockSocket{reads: reads}
}

func (s *mockSocket) Connect(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connectCalls++
	if s.connectErr != nil {
		return s.connectErr
	}
	if s.autoConnect {
		s.connected = true
	}
	return nil
}

func (s *mockSocket) Disconnect() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discCalls++
	s.connected = false
	return nil
}

func (s *mockSocket) IsConnected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.useIsConnSeq && len(s.isConnSeq) > 0 {
		v := s.isConnSeq[0]
		s.isConnSeq = s.isConnSeq[1:]
		return v
	}
	return s.connected
}

func (s *mockSocket) Write(_ context.Context, data []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, string(data))
	return len(data), nil
}

func (s *mockSocket) Read(context.Context, int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.reads) == 0 {
		return nil, nil
	}
	r := s.reads[0]
	s.reads = s.reads[1:]
	if r == "" {
		return nil, nil
	}
	return []byte(r), nil
}

func (s *mockSocket) EnableCrypto(_ context.Context, method, role string, _ ...bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cryptoCalls = append(s.cryptoCalls, method+"_"+role)
	return s.cryptoErr
}

func newTestSmtp(sock *mockSocket) *mailer.SmtpTransport {
	tr := mailer.NewSmtpTransport(map[string]any{"client": "localhost"})
	tr.SetSocket(sock)
	return tr
}

var (
	testCreds        = map[string]any{"username": "mark", "password": "story"}
	testCredsEncoded = base64.StdEncoding.EncodeToString([]byte("\x00mark\x00story"))
)

func failoverMessage() *mailer.Message {
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	_, _ = m.SetBodyText("First Line")
	return m
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectEhlo
func TestSmtpConnectEhlo(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 Accepted\r\n")
	tr := newTestSmtp(sock)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sock.writes, []string{"EHLO localhost\r\n"}) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectEhloTls
func TestSmtpConnectEhloTls(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 Accepted\r\n",
		"220 Server ready\r\n",
		"250 Accepted\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("tls", true)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantWrites := []string{"EHLO localhost\r\n", "STARTTLS\r\n", "EHLO localhost\r\n"}
	if !reflect.DeepEqual(sock.writes, wantWrites) {
		t.Fatalf("writes = %#v, want %#v", sock.writes, wantWrites)
	}
	if !reflect.DeepEqual(sock.cryptoCalls, []string{"tls_client"}) {
		t.Fatalf("cryptoCalls = %#v", sock.cryptoCalls)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectEhloTlsOnNonTlsServer
func TestSmtpConnectEhloTlsOnNonTlsServer(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 Accepted\r\n",
		"500 5.3.3 Unrecognized command\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("tls", true)
	err := tr.Connect(context.Background())
	if err == nil || !errors.Is(err, mailer.ErrSMTP) {
		t.Fatalf("expected ErrSMTP, got %v", err)
	}
	if !strings.Contains(err.Error(), "SMTP server did not accept the connection or trying to connect to non TLS SMTP server using TLS.") ||
		!strings.Contains(err.Error(), "500 5.3.3 Unrecognized command") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectEhloNoTlsOnRequiredTlsServer
func TestSmtpConnectEhloNoTlsOnRequiredTlsServer(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 Accepted\r\n",
		"504 5.7.4 Unrecognized Authentication Type\r\n",
		"504 5.7.4 Unrecognized authentication type\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(map[string]any{"tls": false, "username": "mark", "password": "story"})
	err := tr.Connect(context.Background())
	if !errors.Is(err, mailer.ErrSMTP) || !strings.Contains(err.Error(), "SMTP authentication method not allowed, check if SMTP server requires TLS") {
		t.Fatalf("got %v", err)
	}
	wantWrites := []string{"EHLO localhost\r\n", "AUTH PLAIN " + testCredsEncoded + "\r\n", "AUTH LOGIN\r\n"}
	if !reflect.DeepEqual(sock.writes, wantWrites) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectEhloWithAuthPlain
func TestSmtpConnectEhloWithAuthPlain(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 Accepted\r\n250 AUTH PLAIN LOGIN\r\n",
		"235 OK\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tr.AuthType() != mailer.AuthPlain {
		t.Fatalf("authType = %q", tr.AuthType())
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectEhloWithAuthLogin
func TestSmtpConnectEhloWithAuthLogin(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 Accepted\r\n250 AUTH LOGIN\r\n",
		"334 Login\r\n",
		"334 Pass\r\n",
		"235 OK\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tr.AuthType() != mailer.AuthLogin {
		t.Fatalf("authType = %q", tr.AuthType())
	}
	wantWrites := []string{"EHLO localhost\r\n", "AUTH LOGIN\r\n", "bWFyaw==\r\n", "c3Rvcnk=\r\n"}
	if !reflect.DeepEqual(sock.writes, wantWrites) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectHelo
func TestSmtpConnectHelo(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "200 Not Accepted\r\n", "250 Accepted\r\n")
	tr := newTestSmtp(sock)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sock.writes, []string{"EHLO localhost\r\n", "HELO localhost\r\n"}) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnectFail
func TestSmtpConnectFail(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "200 Not Accepted\r\n", "200 Not Accepted\r\n")
	tr := newTestSmtp(sock)
	err := tr.Connect(context.Background())
	if err == nil || !errors.Is(err, mailer.ErrSMTP) ||
		!strings.Contains(err.Error(), "SMTP server did not accept the connection.") ||
		!strings.Contains(err.Error(), "200 Not Accepted") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthTypeSet
func TestSmtpAuthTypeSet(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 Accepted\r\n250 AUTH PLAIN LOGIN\r\n")
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("authType", mailer.AuthXoauth2)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tr.AuthType() != mailer.AuthXoauth2 {
		t.Fatalf("authType = %q", tr.AuthType())
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testExceptionInvalidAuthType
func TestSmtpExceptionInvalidAuthType(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 Accepted\r\n250 AUTH PLAIN LOGIN\r\n")
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("authType", "invalid")
	err := tr.Connect(context.Background())
	if !errors.Is(err, mailer.ErrAuth) || !strings.Contains(err.Error(), "Unsupported auth type. Available types are: PLAIN, LOGIN, XOAUTH2") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthTypeUnsupported
func TestSmtpAuthTypeUnsupported(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 Accepted\r\n250 AUTH CRAM-MD5\r\n")
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	err := tr.Connect(context.Background())
	if !errors.Is(err, mailer.ErrAuth) || !strings.Contains(err.Error(), "Unsupported auth type: CRAM-MD5") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthTypeParsingIsSkippedIfNoCredentialsProvided
func TestSmtpAuthTypeParsingSkippedWithoutCredentials(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 Accepted\r\n250 AUTH CRAM-MD5\r\n")
	tr := newTestSmtp(sock)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tr.AuthType() != "" {
		t.Fatalf("expected empty authType, got %q", tr.AuthType())
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthPlain
func TestSmtpAuthPlain(t *testing.T) {
	sock := newMockSocket("235 OK\r\n")
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	if err := tr.Auth(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sock.writes, []string{"AUTH PLAIN " + testCredsEncoded + "\r\n"}) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthLogin
func TestSmtpAuthLogin(t *testing.T) {
	sock := newMockSocket(
		"504 5.7.4 Unrecognized Authentication Type\r\n",
		"334 Login\r\n",
		"334 Pass\r\n",
		"235 OK\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	if err := tr.Auth(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantWrites := []string{
		"AUTH PLAIN " + testCredsEncoded + "\r\n",
		"AUTH LOGIN\r\n",
		"bWFyaw==\r\n",
		"c3Rvcnk=\r\n",
	}
	if !reflect.DeepEqual(sock.writes, wantWrites) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthXoauth2
func TestSmtpAuthXoauth2(t *testing.T) {
	authStr := base64.StdEncoding.EncodeToString([]byte("user=mark\x01auth=Bearer story\x01\x01"))
	sock := newMockSocket("235 OK\r\n")
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	tr.SetAuthType(mailer.AuthXoauth2)
	if err := tr.Auth(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sock.writes, []string{"AUTH XOAUTH2 " + authStr + "\r\n"}) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthNotRecognized
func TestSmtpAuthNotRecognized(t *testing.T) {
	sock := newMockSocket(
		"504 5.7.4 Unrecognized Authentication Type\r\n",
		"500 5.3.3 Unrecognized command\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	err := tr.Auth(context.Background())
	if !errors.Is(err, mailer.ErrSMTP) || !strings.Contains(err.Error(), "AUTH command not recognized or not implemented, SMTP server may not require authentication") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthNotImplemented
func TestSmtpAuthNotImplemented(t *testing.T) {
	sock := newMockSocket(
		"504 5.7.4 Unrecognized Authentication Type\r\n",
		"502 5.3.3 Command not implemented\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	err := tr.Auth(context.Background())
	if !errors.Is(err, mailer.ErrSMTP) || !strings.Contains(err.Error(), "AUTH command not recognized or not implemented, SMTP server may not require authentication") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthBadSequence
func TestSmtpAuthBadSequence(t *testing.T) {
	sock := newMockSocket(
		"504 5.7.4 Unrecognized Authentication Type\r\n",
		"503 5.5.1 Already authenticated\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	err := tr.Auth(context.Background())
	if !errors.Is(err, mailer.ErrSMTP) || !strings.Contains(err.Error(), "SMTP Error: 503 5.5.1 Already authenticated") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthBadUsername
func TestSmtpAuthBadUsername(t *testing.T) {
	sock := newMockSocket(
		"504 5.7.4 Unrecognized Authentication Type\r\n",
		"334 Login\r\n",
		"535 5.7.8 Authentication failed\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	err := tr.Auth(context.Background())
	if !errors.Is(err, mailer.ErrSMTP) ||
		!strings.Contains(err.Error(), "SMTP server did not accept the username.") ||
		!strings.Contains(err.Error(), "535 5.7.8 Authentication failed") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testAuthBadPassword
func TestSmtpAuthBadPassword(t *testing.T) {
	sock := newMockSocket(
		"504 5.7.4 Unrecognized Authentication Type\r\n",
		"334 Login\r\n",
		"334 Pass\r\n",
		"535 5.7.8 Authentication failed\r\n",
	)
	tr := newTestSmtp(sock)
	_ = tr.MergeConfig(testCreds)
	err := tr.Auth(context.Background())
	if !errors.Is(err, mailer.ErrSMTP) ||
		!strings.Contains(err.Error(), "SMTP server did not accept the password.") ||
		!strings.Contains(err.Error(), "535 5.7.8 Authentication failed") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testRcpt
func TestSmtpRcpt(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	_, _ = m.SetBcc("phpnut@cakephp.org")
	_, _ = m.SetCcAddresses(
		mailer.Address{Email: "mark@cakephp.org", Name: "Mark Story"},
		mailer.Address{Email: "juan@cakephp.org", Name: "Juan Basso"},
	)

	sock := newMockSocket("250 OK\r\n", "250 OK\r\n", "250 OK\r\n", "250 OK\r\n", "250 OK\r\n")
	tr := newTestSmtp(sock)
	if err := tr.SendRcpt(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"MAIL FROM:<noreply@cakephp.org>\r\n",
		"RCPT TO:<cake@cakephp.org>\r\n",
		"RCPT TO:<mark@cakephp.org>\r\n",
		"RCPT TO:<juan@cakephp.org>\r\n",
		"RCPT TO:<phpnut@cakephp.org>\r\n",
	}
	if !reflect.DeepEqual(sock.writes, want) {
		t.Fatalf("writes = %#v\nwant   = %#v", sock.writes, want)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testRcptWithReturnPath
func TestSmtpRcptWithReturnPath(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	_, _ = m.SetReturnPath("pleasereply@cakephp.org", "CakePHP Return")

	sock := newMockSocket("250 OK\r\n", "250 OK\r\n")
	tr := newTestSmtp(sock)
	if err := tr.SendRcpt(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"MAIL FROM:<pleasereply@cakephp.org>\r\n",
		"RCPT TO:<cake@cakephp.org>\r\n",
	}
	if !reflect.DeepEqual(sock.writes, want) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSendData
func TestSmtpSendData(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetReturnPath("pleasereply@cakephp.org", "CakePHP Return")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	_, _ = m.SetReplyToAddresses(
		mailer.Address{Email: "mark@cakephp.org", Name: "Mark Story"},
		mailer.Address{Email: "juan@cakephp.org", Name: "Juan Basso"},
	)
	_, _ = m.SetCcAddresses(
		mailer.Address{Email: "mark@cakephp.org", Name: "Mark Story"},
		mailer.Address{Email: "juan@cakephp.org", Name: "Juan Basso"},
	)
	_, _ = m.SetBcc("phpnut@cakephp.org")
	_, _ = m.SetMessageID("<4d9946cf-0a44-4907-88fe-1d0ccbdd56cb@localhost>")
	m.SetSubject("Testing SMTP")
	date := time.Now().Format(time.RFC1123Z)
	_, _ = m.SetHeaders(map[string]any{"Date": date})
	_, _ = m.SetBody(map[string]string{"text": "First Line\nSecond Line\n.Third Line"})

	wantData := "From: CakePHP Test <noreply@cakephp.org>\r\n" +
		"Reply-To: Mark Story <mark@cakephp.org>, Juan Basso <juan@cakephp.org>\r\n" +
		"Return-Path: CakePHP Return <pleasereply@cakephp.org>\r\n" +
		"To: CakePHP <cake@cakephp.org>\r\n" +
		"Cc: Mark Story <mark@cakephp.org>, Juan Basso <juan@cakephp.org>\r\n" +
		"Date: " + date + "\r\n" +
		"Message-ID: <4d9946cf-0a44-4907-88fe-1d0ccbdd56cb@localhost>\r\n" +
		"Subject: Testing SMTP\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit\r\n" +
		"\r\n" +
		"First Line\r\n" +
		"Second Line\r\n" +
		"..Third Line\r\n\r\n" +
		"\r\n" +
		"\r\n\r\n.\r\n"

	sock := newMockSocket("354 OK\r\n", "250 OK\r\n")
	tr := newTestSmtp(sock)
	if err := tr.SendData(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if len(sock.writes) != 2 || sock.writes[0] != "DATA\r\n" || sock.writes[1] != wantData {
		t.Fatalf("writes[0]=%q\nwrites[1]:\n%q\nwant:\n%q", sock.writes[0], sock.writes[1], wantData)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSendHeadersStripNewlines
func TestSmtpSendHeadersStripNewlines(t *testing.T) {
	eol := "\r\n"
	date := time.Now().Format(time.RFC1123Z)

	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	m.SetSubject("injected headers")
	_, _ = m.SetMessageID("<abc0123@example.com>")
	_, _ = m.SetHeadersOrdered([]mailer.Header{
		{Key: "X-crlf", Values: []string{"line one\r\nline two"}},
		{Key: "X-lf", Values: []string{"line one\nline two"}},
		{Key: "X-cr", Values: []string{"line one\rline two"}},
		{Key: "Date", Values: []string{date}},
	})
	_, _ = m.SetBody(map[string]string{"text": "oh no"})

	wantData := "From: CakePHP Test <noreply@cakephp.org>" + eol +
		"To: CakePHP <cake@cakephp.org>" + eol +
		"X-crlf: line oneline two" + eol +
		"X-lf: line oneline two" + eol +
		"X-cr: line oneline two" + eol +
		"Date: " + date + eol +
		"Message-ID: <abc0123@example.com>" + eol +
		"Subject: injected headers" + eol +
		"MIME-Version: 1.0" + eol +
		"Content-Type: text/plain; charset=UTF-8" + eol +
		"Content-Transfer-Encoding: 8bit" + eol +
		"\r\n" +
		"oh no\r\n" +
		"\r\n\r\n" +
		"\r\n\r\n.\r\n"

	sock := newMockSocket("354 OK\r\n", "250 OK\r\n")
	tr := newTestSmtp(sock)
	if err := tr.SendData(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if len(sock.writes) != 2 || sock.writes[0] != "DATA\r\n" || sock.writes[1] != wantData {
		t.Fatalf("got:\n%q\nwant:\n%q", sock.writes[1], wantData)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testQuit
func TestSmtpQuit(t *testing.T) {
	sock := newMockSocket()
	sock.connected = true
	tr := newTestSmtp(sock)
	if err := tr.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sock.writes, []string{"QUIT\r\n"}) {
		t.Fatalf("writes = %#v", sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testEmptyClientName
func TestSmtpEmptyClientName(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 Accepted\r\n")
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("client", "")
	err := tr.Connect(context.Background())
	if !errors.Is(err, mailer.ErrSMTP) || !strings.Contains(err.Error(), "cannot use an empty client name") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testGetLastResponse
func TestSmtpGetLastResponse(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250-PIPELINING\r\n",
		"250-SIZE 102400000\r\n",
		"250-VRFY\r\n",
		"250-ETRN\r\n",
		"250-STARTTLS\r\n",
		"250-AUTH PLAIN LOGIN\r\n",
		"250-AUTH=PLAIN LOGIN\r\n",
		"250-ENHANCEDSTATUSCODES\r\n",
		"250-8BITMIME\r\n",
		"250 DSN\r\n",
	)
	tr := newTestSmtp(sock)
	if len(tr.GetLastResponse()) != 0 {
		t.Fatal("expected empty last response initially")
	}
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantMsgs := []string{
		"PIPELINING", "SIZE 102400000", "VRFY", "ETRN", "STARTTLS",
		"AUTH PLAIN LOGIN", "AUTH=PLAIN LOGIN", "ENHANCEDSTATUSCODES", "8BITMIME", "DSN",
	}
	got := tr.GetLastResponse()
	if len(got) != len(wantMsgs) {
		t.Fatalf("len=%d, want %d: %#v", len(got), len(wantMsgs), got)
	}
	for i, w := range wantMsgs {
		if got[i].Code != "250" || got[i].Message == nil || *got[i].Message != w {
			t.Errorf("[%d] got %#v, want 250 %q", i, got[i], w)
		}
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testGetLastResponseMultipleOperations
func TestSmtpGetLastResponseMultipleOperations(t *testing.T) {
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")

	sock := newMockSocket("250 OK\r\n", "250 OK\r\n")
	tr := newTestSmtp(sock)
	if err := tr.SendRcpt(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	got := tr.GetLastResponse()
	if len(got) != 1 || got[0].Code != "250" || got[0].Message == nil || *got[0].Message != "OK" {
		t.Fatalf("got %#v", got)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testBufferResponseLines
func TestSmtpBufferResponseLines(t *testing.T) {
	tr := mailer.NewSmtpTransport()
	tr.BufferResponseLines([]string{
		"123",
		"456\tFOO",
		"FOOBAR",
		"250-PIPELINING",
		"250-ENHANCEDSTATUSCODES",
		"250-8BITMIME",
		"250 DSN",
	})
	got := tr.GetLastResponse()
	want := []mailer.ResponseLine{
		{Code: "123", Message: nil},
		{Code: "250", Message: mailer.StringPtr("PIPELINING")},
		{Code: "250", Message: mailer.StringPtr("ENHANCEDSTATUSCODES")},
		{Code: "250", Message: mailer.StringPtr("8BITMIME")},
		{Code: "250", Message: mailer.StringPtr("DSN")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testExplicitConnectAlreadyConnected
func TestSmtpExplicitConnectAlreadyConnected(t *testing.T) {
	sock := newMockSocket()
	sock.connected = true
	tr := newTestSmtp(sock)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sock.connectCalls != 0 {
		t.Fatalf("Connect should not be called when already connected, got %d", sock.connectCalls)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testConnected
func TestSmtpConnected(t *testing.T) {
	sock := newMockSocket()
	sock.useIsConnSeq = true
	sock.isConnSeq = []bool{true, false}
	tr := newTestSmtp(sock)
	if !tr.Connected() || tr.Connected() {
		t.Fatal("expected Connected() true then false")
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testExplicitDisconnect
func TestSmtpExplicitDisconnect(t *testing.T) {
	sock := newMockSocket()
	sock.connected = true
	tr := newTestSmtp(sock)
	if err := tr.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sock.writes, []string{"QUIT\r\n"}) || sock.discCalls != 1 {
		t.Fatalf("writes=%#v discCalls=%d", sock.writes, sock.discCalls)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testExplicitDisconnectNotConnected
func TestSmtpExplicitDisconnectNotConnected(t *testing.T) {
	sock := newMockSocket()
	tr := newTestSmtp(sock)
	if err := tr.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sock.writes) != 0 || sock.discCalls != 0 {
		t.Fatalf("writes=%#v discCalls=%d", sock.writes, sock.discCalls)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testKeepAlive
func TestSmtpKeepAlive(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"250 OK\r\n",
		// RSET + second email
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"250 OK\r\n",
	)
	sock.autoConnect = true
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("keepAlive", true)

	msg := failoverMessage()
	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if sock.discCalls != 0 || sock.connectCalls != 1 {
		t.Fatalf("discCalls=%d connectCalls=%d", sock.discCalls, sock.connectCalls)
	}
	if len(sock.writes) != 10 || sock.writes[5] != "RSET\r\n" {
		t.Fatalf("writes = %#v", sock.writes)
	}
	for _, w := range sock.writes {
		if w == "QUIT\r\n" {
			t.Fatal("QUIT must not be sent with keepAlive")
		}
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSendDefaults
func TestSmtpSendDefaults(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"250 OK\r\n",
	)
	sock.autoConnect = true
	tr := newTestSmtp(sock)
	res, err := tr.Send(context.Background(), failoverMessage())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "First Line") {
		t.Fatalf("res.Message = %q", res.Message)
	}
	if sock.connectCalls != 1 || sock.discCalls != 1 || len(sock.writes) != 6 || sock.writes[5] != "QUIT\r\n" {
		t.Fatalf("connect=%d disc=%d writes=%#v", sock.connectCalls, sock.discCalls, sock.writes)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSendMessageTooBigOnWindows
func TestSmtpSendMessageTooBigOnWindows(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"Message size too large",
		"",
	)
	sock.autoConnect = true
	tr := newTestSmtp(sock)
	_, err := tr.Send(context.Background(), failoverMessage())
	if !errors.Is(err, mailer.ErrSMTP) || !strings.Contains(err.Error(), "Message size too large") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSerializeCleanupSocket
func TestSmtpSerializeCleanupSocket(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 OK\r\n")
	sock.autoConnect = true
	tr := newTestSmtp(sock)
	if err := tr.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !tr.Connected() {
		t.Fatal("expected connected before serialization")
	}

	raw, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	var restored mailer.SmtpTransport
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Connected() {
		t.Fatal("expected unserialized transport to have no open socket")
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSendClosesConnectionWhenDataTimesOut
func TestSmtpSendClosesConnectionWhenDataTimesOut(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
	)
	sock.autoConnect = true
	tr := newTestSmtp(sock)

	_, err := tr.Send(context.Background(), failoverMessage())
	if !errors.Is(err, mailer.ErrSMTP) || !strings.Contains(err.Error(), "SMTP timeout") {
		t.Fatalf("got %v", err)
	}
	if tr.Connected() {
		t.Fatal("expected connection closed on DATA timeout")
	}
	for _, w := range sock.writes {
		if w == "QUIT\r\n" {
			t.Fatal("QUIT must not be sent after mid-DATA timeout")
		}
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSendClosesConnectionWhenStartTlsTimesOut
func TestSmtpSendClosesConnectionWhenStartTlsTimesOut(t *testing.T) {
	sock := newMockSocket("220 Welcome message\r\n", "250 OK\r\n")
	sock.autoConnect = true
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("tls", true)

	if _, err := tr.Send(context.Background(), failoverMessage()); err == nil {
		t.Fatal("expected error on unanswered STARTTLS")
	}
	if tr.Connected() {
		t.Fatal("expected connection closed after STARTTLS timeout")
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testSendAfterFailedSendReconnects
func TestSmtpSendAfterFailedSendReconnects(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"",
		// Second email on fresh connection
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"250 OK\r\n",
	)
	sock.autoConnect = true
	tr := newTestSmtp(sock)
	msg := failoverMessage()

	if _, err := tr.Send(context.Background(), msg); err == nil {
		t.Fatal("expected first send to fail")
	}
	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatalf("second send failed: %v", err)
	}
	ehloCount := 0
	for _, w := range sock.writes {
		if w == "RSET\r\n" {
			t.Fatal("RSET must not be issued after failed send")
		}
		if w == "EHLO localhost\r\n" {
			ehloCount++
		}
	}
	if ehloCount != 2 {
		t.Fatalf("expected 2 EHLOs, got %d", ehloCount)
	}
}

// Ports: Mailer/Transport/SmtpTransportTest::testKeepAliveSendAfterFailedResetReconnects
func TestSmtpKeepAliveSendAfterFailedResetReconnects(t *testing.T) {
	sock := newMockSocket(
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"250 OK\r\n",
		// Second email: RSET fails
		"",
		// Third email on fresh connection
		"220 Welcome message\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"250 OK\r\n",
		"354 OK\r\n",
		"250 OK\r\n",
	)
	sock.autoConnect = true
	tr := newTestSmtp(sock)
	_ = tr.SetConfig("keepAlive", true)
	msg := failoverMessage()

	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Send(context.Background(), msg); err == nil {
		t.Fatal("expected second send to fail on RSET")
	}
	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatalf("third send failed: %v", err)
	}
	rsetCount, ehloCount := 0, 0
	for _, w := range sock.writes {
		if w == "RSET\r\n" {
			rsetCount++
		}
		if w == "EHLO localhost\r\n" {
			ehloCount++
		}
	}
	if rsetCount != 1 || ehloCount != 2 {
		t.Fatalf("rset=%d ehlo=%d", rsetCount, ehloCount)
	}
}

// Live in-process SMTP server integration test with real TCP, STARTTLS, AUTH PLAIN,
// MAIL FROM, RCPT TO, DATA (with dot-stuffing), keepAlive RSET, and QUIT over *network.Socket.
func TestSmtpTransportLiveStartTLSAndAuth(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	serverTLS := &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	var (
		srvMu    sync.Mutex
		received []string
		usedTLS  bool
		authed   bool
		rsetSeen bool
		quitSeen bool
		doneCh   = make(chan struct{})
	)

	go func() {
		defer close(doneCh)
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		writeLine := func(c net.Conn, s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		writeLine(conn, "220 localhost ESMTP test")
		r := bufio.NewReader(conn)

		for {
			line, readErr := r.ReadString('\n')
			if readErr != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "EHLO "):
				writeLine(conn, "250-localhost")
				writeLine(conn, "250-STARTTLS")
				writeLine(conn, "250 AUTH PLAIN LOGIN")
			case line == "STARTTLS":
				writeLine(conn, "220 Ready to start TLS")
				tlsConn := tls.Server(conn, serverTLS)
				if hsErr := tlsConn.Handshake(); hsErr != nil {
					return
				}
				conn = tlsConn
				r = bufio.NewReader(conn)
				srvMu.Lock()
				usedTLS = true
				srvMu.Unlock()
			case strings.HasPrefix(line, "AUTH PLAIN "):
				srvMu.Lock()
				authed = true
				srvMu.Unlock()
				writeLine(conn, "235 Authentication successful")
			case strings.HasPrefix(line, "MAIL FROM:") || strings.HasPrefix(line, "RCPT TO:"):
				writeLine(conn, "250 OK")
			case line == "RSET":
				srvMu.Lock()
				rsetSeen = true
				srvMu.Unlock()
				writeLine(conn, "250 OK")
			case line == "DATA":
				writeLine(conn, "354 End data with <CR><LF>.<CR><LF>")
				var body strings.Builder
				for {
					dl, derr := r.ReadString('\n')
					if derr != nil {
						return
					}
					if dl == ".\r\n" {
						break
					}
					body.WriteString(dl)
				}
				srvMu.Lock()
				received = append(received, body.String())
				srvMu.Unlock()
				writeLine(conn, "250 Queued")
			case line == "QUIT":
				srvMu.Lock()
				quitSeen = true
				srvMu.Unlock()
				writeLine(conn, "221 Bye")
				return
			default:
				writeLine(conn, "500 Unknown command")
			}
		}
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	tr := mailer.NewSmtpTransport(map[string]any{
		"host":                  host,
		"port":                  portStr,
		"client":                "localhost",
		"tls":                   true,
		"username":              "mark",
		"password":              "story",
		"keepAlive":             true,
		"ssl_allow_self_signed": true,
		"timeout":               5,
	})
	tr.SetSocketFactory(func(cfg map[string]any) mailer.Socket {
		return network.NewSocket(cfg)
	})

	msg, _ := mailer.NewMessage()
	_, _ = msg.SetFrom("sender@example.com", "Sender")
	_, _ = msg.SetTo("rcpt@example.com", "Recipient")
	msg.SetSubject("Live SMTP Test")
	_, _ = msg.SetBodyText("Hello TLS\n.Dot stuffed line")

	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatalf("first live send failed: %v", err)
	}
	if _, err := tr.Send(context.Background(), msg); err != nil {
		t.Fatalf("second keepAlive live send failed: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	<-doneCh

	srvMu.Lock()
	defer srvMu.Unlock()
	if !usedTLS || !authed || !rsetSeen || !quitSeen || len(received) != 2 {
		t.Fatalf("live server state: tls=%v authed=%v rset=%v quit=%v received=%d", usedTLS, authed, rsetSeen, quitSeen, len(received))
	}
	if !strings.Contains(received[0], "..Dot stuffed line") {
		t.Fatalf("expected dot-stuffed body, got:\n%s", received[0])
	}
}

func TestSmtpMarshalJSONRedactsPassword(t *testing.T) {
	tr := mailer.NewSmtpTransport(map[string]any{
		"host":     "smtp.example.com",
		"port":     587,
		"username": "postmaster",
		"password": "super-secret-smtp-password",
	})
	raw, err := json.Marshal(tr)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(raw), "super-secret-smtp-password") {
		t.Fatalf("SmtpTransport JSON leaked password: %s", raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded["password"] != "[REDACTED]" {
		t.Fatalf("password = %v, want [REDACTED]", decoded["password"])
	}
	if decoded["username"] != "postmaster" || decoded["host"] != "smtp.example.com" {
		t.Fatalf("unexpected serialized config: %v", decoded)
	}
}
