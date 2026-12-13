package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

var testClassMap = map[string]string{
	"file":    "FileLog",
	"mail":    "MailTransport",
	"console": "ConsoleLog",
}

// Ports: Core/StaticConfigTraitTest::testSimpleParseDsn
//
// An unset DSN (an empty environment variable) must mean "no configuration",
// not an error, so that configuration can fall back to its defaults.
func TestParseDSNEmpty(t *testing.T) {
	got, err := ParseDSN("", testClassMap)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("ParseDSN(\"\") = %v, want an empty map", got)
	}
}

// Ports: Core/StaticConfigTraitTest::testParseDsnQuerystring
//
// Query-string arguments become configuration keys, with true/false/null
// turned into values, lists from "a[]=", and host forms such as IPv6
// literals and fragments kept intact.
func TestParseDSNQueryString(t *testing.T) {
	cases := []struct {
		dsn  string
		want map[string]any
	}{
		{"file:///?url=test", map[string]any{
			"className": "FileLog", "path": "/", "scheme": "file", "url": "test",
		}},
		{"file:///?file=debug&key=value", map[string]any{
			"className": "FileLog", "file": "debug", "key": "value", "path": "/", "scheme": "file",
		}},
		{"file:///tmp?file=debug&types[]=notice&types[]=info&types[]=debug", map[string]any{
			"className": "FileLog", "file": "debug", "path": "/tmp", "scheme": "file",
			"types": []any{"notice", "info", "debug"},
		}},
		{"mail:///?timeout=30&key=true&key2=false&client=null&tls=null", map[string]any{
			"className": "MailTransport", "client": nil, "key": true, "key2": false,
			"path": "/", "scheme": "mail", "timeout": "30", "tls": nil,
		}},
		{"mail://true:false@null/1?timeout=30&key=true&key2=false&client=null&tls=null", map[string]any{
			"className": "MailTransport", "client": nil, "host": "null", "key": true, "key2": false,
			"password": "false", "path": "/1", "scheme": "mail", "timeout": "30", "tls": nil, "username": "true",
		}},
		{"mail://user:secret@localhost:25?timeout=30&client=null&tls=null#fragment", map[string]any{
			"className": "MailTransport", "client": nil, "host": "localhost", "password": "secret",
			"port": 25, "scheme": "mail", "timeout": "30", "tls": nil, "username": "user", "fragment": "fragment",
		}},
		{"mail://user:secret@192.168.0.1:25?timeout=30&client=null&tls=null#fragment", map[string]any{
			"className": "MailTransport", "client": nil, "host": "192.168.0.1", "password": "secret",
			"port": 25, "scheme": "mail", "timeout": "30", "tls": nil, "username": "user", "fragment": "fragment",
		}},
		{"mysql://user:secret@[2a00:1450:4002:416::200e]:3306?timeout=30&client=null&tls=null#fragment", map[string]any{
			"className": "mysql", "client": nil, "host": "[2a00:1450:4002:416::200e]", "password": "secret",
			"port": 3306, "scheme": "mysql", "timeout": "30", "tls": nil, "username": "user", "fragment": "fragment",
		}},
		{"file:///?prefix=myapp_cake_translations_&serialize=true&duration=%2B2 minutes", map[string]any{
			"className": "FileLog", "duration": "+2 minutes", "path": "/",
			"prefix": "myapp_cake_translations_", "scheme": "file", "serialize": true,
		}},
	}
	for _, c := range cases {
		got, err := ParseDSN(c.dsn, testClassMap)
		if err != nil {
			t.Errorf("ParseDSN(%q): %v", c.dsn, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseDSN(%q)\n got %#v\nwant %#v", c.dsn, got, c.want)
		}
	}
}

// Ports: Core/StaticConfigTraitTest::testParseDsnPathSetting
//
// A path in the query string replaces the URL path, so file engines can be
// pointed at a directory with trailing slash intact.
func TestParseDSNPathSetting(t *testing.T) {
	got, err := ParseDSN("file:///?path=/tmp/persistent/", testClassMap)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"className": "FileLog", "path": "/tmp/persistent/", "scheme": "file"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// Strings that are not DSN URLs, and ports that cannot be a TCP port, are
// errors that wrap ErrInvalidDSN rather than half-parsed configurations.
func TestParseDSNRejectsMalformedInput(t *testing.T) {
	for _, dsn := range []string{
		"bagof:nope",
		"no scheme",
		"mysql://host:99999999999999999999/db",
		"mysql://host:70000/db",
		"mysql://host/db?a=%zz",
	} {
		_, err := ParseDSN(dsn, nil)
		if !errors.Is(err, ErrInvalidDSN) {
			t.Errorf("ParseDSN(%q) error = %v, want ErrInvalidDSN", dsn, err)
		}
	}
}

// Nested brackets build nested maps, as PHP's parse_str does, and dots in
// top-level names become underscores.
func TestParseDSNNestedQueryArguments(t *testing.T) {
	got, err := ParseDSN("cache://?opt[a]=1&opt[b][]=2&opt[b][]=3&my.key=x", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"scheme": "cache", "className": "cache", "my_key": "x",
		"opt": map[string]any{"a": "1", "b": []any{"2", "3"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// REV-26: the error about a malformed DSN ends up in startup logs, so it
// must not quote the password, whether it sits in the user-info or in the
// query string.
func TestParseDSNErrorHidesPassword(t *testing.T) {
	for _, dsn := range []string{
		"mysql://u:s3cret@h:99999/db",
		"mysql://u:s3cret@h/db?a=%zz",
		"mysql://u@h:99999/db?password=s3cret",
		"mysql://u:s3cret@h/db?x=1&password=s3cret&a=%zz",
		"mysql://u:s3cret%zz@h/db",
	} {
		_, err := ParseDSN(dsn, nil)
		if err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("ParseDSN(%q) error = %v, want an error without the password", dsn, err)
		}
	}
}

func TestParseDSNPercentDecodedCredentials(t *testing.T) {
	got, err := ParseDSN("postgres://user%40corp:p%40ss%3Aw%2Ford+1%25@db.example:5432/app", nil)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	if got["username"] != "user@corp" {
		t.Errorf("username = %q, want %q", got["username"], "user@corp")
	}
	if got["password"] != "p@ss:w/ord+1%" {
		t.Errorf("password = %q, want %q", got["password"], "p@ss:w/ord+1%")
	}

	for _, bad := range []string{
		"mysql://bad%zz:pass@localhost/db",
		"mysql://user:bad%zz@localhost/db",
	} {
		if _, err := ParseDSN(bad, nil); !errors.Is(err, ErrInvalidDSN) {
			t.Errorf("ParseDSN(%q): err = %v, want ErrInvalidDSN", bad, err)
		}
	}
}

func TestParseDSNErrorHidesSecrets(t *testing.T) {
	cases := []struct {
		dsn    string
		secret string
	}{
		{"resend://?apiKey=s3cret_apikey&a=%zz", "s3cret_apikey"},
		{"sendgrid://?api_key=s3cret_api_key&a=%zz", "s3cret_api_key"},
		{"postmark://?APIKEY=s3cret_upper&a=%zz", "s3cret_upper"},
		{"postmark://?serverToken=s3cret_srvtok&a=%zz", "s3cret_srvtok"},
		{"smtp://host:99999?token=s3cret_tok", "s3cret_tok"},
		{"smtp://host:99999?SECRET=s3cret_sec", "s3cret_sec"},
		{"resend://re_shorthand_secret?a=%zz", "re_shorthand_secret"},
		{"resend://re_shorthand_secret:99999", "re_shorthand_secret"},
		{"resend://re_user_secret@api.resend.com:99999", "re_user_secret"},
		{"sendgrid://SG.shorthand_secret?a=%zz", "SG.shorthand_secret"},
		{"postmark://pm_shorthand_secret/bad?a=%zz", "pm_shorthand_secret"},
	}
	for _, tc := range cases {
		_, err := ParseDSN(tc.dsn, nil)
		if !errors.Is(err, ErrInvalidDSN) {
			t.Errorf("ParseDSN(%q) error = %v, want ErrInvalidDSN", tc.dsn, err)
			continue
		}
		if strings.Contains(err.Error(), tc.secret) {
			t.Errorf("ParseDSN(%q) error leaked secret %q: %v", tc.dsn, tc.secret, err)
		}
	}
}
