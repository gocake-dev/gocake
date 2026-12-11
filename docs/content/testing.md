---
title: "Testing Applications"
linkTitle: "Testing"
group: "Testing"
weight: 10
description: "The testsuite package: HTTP integration testing, console command testing, database fixture strategies, email/log assertions, and HTTP client mocks."
---

The package `github.com/gocake-dev/gocake/testsuite` ports CakePHP 5's
`Cake\TestSuite` on top of Go's standard `testing` and `net/http/httptest`.

| CakePHP | gocake |
|---|---|
| `IntegrationTestTrait` | `testsuite.NewIntegrationTest`, `testsuite.NewIntegrationTestHandler` |
| `ConsoleIntegrationTestTrait` | `testsuite.NewConsoleIntegrationTest` |
| `HttpClientTrait` | `testsuite.NewMockClient`, `testsuite.NewStubResponse` |
| `EmailTrait` | `testsuite.NewTestEmailTransport`, `testsuite.NewEmailAssertions` |
| `LogTrait` | `testsuite.NewLogTest` |
| `FixtureManager` / strategies | `testsuite.NewFixtureManager`, `NewTruncateStrategy`, `NewTransactionStrategy` |

## In-process HTTP integration tests

`IntegrationTest` runs requests through your `cakehttp.Application` or
`cakehttp.Handler` without opening a socket, supporting sessions, cookies,
CSRF tokens, and response assertions:

```go
// AssertHealthEndpoint exercises a handler in-process using testsuite.IntegrationTest.
func AssertHealthEndpoint(t *testing.T, handler cakehttp.Handler) {
	t.Helper()
	it := testsuite.NewIntegrationTestHandler(t, handler)
	if err := it.Get(context.Background(), "/health"); err != nil {
		t.Fatal(err)
	}
	it.AssertResponseOk()
	it.AssertResponseContains("ok")
}
```
