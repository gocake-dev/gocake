package utility

import "testing"

// Ports: Utility/InflectorTest::testUnderscore
//
// Command names, table names and file names are derived with Underscore, so
// camelCase, dashes and non-ASCII letters must all come out the same way as
// in CakePHP.
func TestUnderscore(t *testing.T) {
	cases := map[string]string{
		"TestThing":       "test_thing",
		"testThing":       "test_thing",
		"TestThingExtra":  "test_thing_extra",
		"testThingExtra":  "test_thing_extra",
		"test-this-thing": "test_this_thing",
		"testThingExtrå":  "test_thing_extrå",
		"0":               "0",
	}
	for in, want := range cases {
		if got := Underscore(in); got != want {
			t.Errorf("Underscore(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testDasherized
//
// Dashed names appear in URLs and console command names.
func TestDasherize(t *testing.T) {
	cases := map[string]string{
		"TestThing":       "test-thing",
		"testThing":       "test-thing",
		"TestThingExtra":  "test-thing-extra",
		"testThingExtra":  "test-thing-extra",
		"test_this_thing": "test-this-thing",
		"":                "",
		"0":               "0",
	}
	for in, want := range cases {
		if got := Dasherize(in); got != want {
			t.Errorf("Dasherize(%q) = %q, want %q", in, got, want)
		}
	}
}

// Consecutive capitals each start a word, and a capital after a non-word
// character does not get a delimiter.
func TestDelimitEdges(t *testing.T) {
	cases := map[string]string{
		"ABC":       "a_b_c",
		"a.Bc":      "a.bc",
		"Ünder":     "ünder",
		"x1Y":       "x1_y",
		"already_x": "already_x",
	}
	for in, want := range cases {
		if got := Delimit(in, "_"); got != want {
			t.Errorf("Delimit(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testCamelize
//
// Camelize turns the dashed controller names of URLs into class names, so
// which delimiter splits words decides which controller a URL reaches.
func TestCamelize(t *testing.T) {
	cases := []struct{ in, delim, want string }{
		{"test_thing", "_", "TestThing"},
		{"test-thing", "_", "Test-thing"},
		{"test thing", "_", "TestThing"},
		{"test_thing", "-", "Test_thing"},
		{"test-thing", "-", "TestThing"},
		{"test thing", "-", "TestThing"},
		{"test_thing", " ", "Test_thing"},
		{"test-thing", " ", "Test-thing"},
		{"test thing", " ", "TestThing"},
		{"TestPlugin.TestPluginComments", "_", "TestPlugin.TestPluginComments"},
	}
	for _, c := range cases {
		if got := Camelize(c.in, c.delim); got != c.want {
			t.Errorf("Camelize(%q, %q) = %q, want %q", c.in, c.delim, got, c.want)
		}
	}
}

// Ports: Utility/InflectorTest::testVariableNaming
//
// Variable gives the lower camel case of method names, the form action names
// take in a URL-to-method mapping.
func TestVariable(t *testing.T) {
	cases := map[string]string{
		"test_field": "testField",
		"test_fieLd": "testFieLd",
		"test field": "testField",
		"Test_field": "testField",
	}
	for in, want := range cases {
		if got := Variable(in); got != want {
			t.Errorf("Variable(%q) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Utility/InflectorTest::testHumanization
//
// Humanize upper-cases the first letter of each word as a Unicode character,
// so labels made from non-ASCII column names come out right.
func TestHumanize(t *testing.T) {
	cases := map[string]string{
		"posts":        "Posts",
		"posts_tags":   "Posts Tags",
		"file_systems": "File Systems",
		"hello_wörld":  "Hello Wörld",
		"福岡_city":      "福岡 City",
	}
	for in, want := range cases {
		if got := Humanize(in, "_"); got != want {
			t.Errorf("Humanize(%q) = %q, want %q", in, got, want)
		}
	}
}

// Camelize runs on controller names taken from URLs, so invalid UTF-8 must
// come through unchanged rather than panic.
func TestHumanizeInvalidUTF8(t *testing.T) {
	for in, want := range map[string]string{"\xc8": "\xc8", "a_\xc8x": "A \xc8x", "": ""} {
		if got := Humanize(in, "_"); got != want {
			t.Errorf("Humanize(%q) = %q, want %q", in, got, want)
		}
	}
}
