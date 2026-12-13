// Package testsuite provides application testing helpers for gocake, porting
// CakePHP 5's Cake\TestSuite on top of Go's testing and net/http/httptest
// packages.
//
// The package provides:
//   - IntegrationTest for in-process HTTP request dispatch, session and cookie
//     injection, CSRF and FormProtector security tokens, flash retention, and
//     status/header/body/redirect/cookie/session/flash/template/layout/file
//     assertions.
//   - ConsoleIntegrationTest and CommandStringToArgs for running console
//     commands with stubbed I/O and asserting exit codes, stdout, and stderr.
//   - ConnectionHelper, TestFixture, FixtureHelper, FixtureManager,
//     TransactionStrategy, TruncateStrategy, and SchemaLoader for database
//     test setup and teardown.
//   - EmailAssertions, TestEmailTransport, MailerAssertions, and AssertMail*
//     helpers for capturing and asserting outbound emails.
//   - LogTest for capturing and asserting cakelog records with automatic
//     configuration restoration.
//   - MockClient and StubResponse for stubbing net/http client calls.
//   - Text, range, path, SQL, HTML, event, file-comparison (StringCompare),
//     filesystem fixture (FsFixture), and config/plugin backup helpers.
package testsuite
