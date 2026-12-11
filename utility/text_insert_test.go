package utility

import (
	"errors"
	"regexp/syntax"
	"testing"
	"time"
)

func mustInsert(t *testing.T, str string, data map[string]any, opts ...InsertOption) string {
	t.Helper()
	got, err := Insert(str, data, opts...)
	if err != nil {
		t.Fatalf("Insert(%q): %v", str, err)
	}
	return got
}

// Ports: Utility/TextTest::testInsert
// Insert fills validation messages and other templates: longer names must
// win over their prefixes, escapes must survive, values must never be
// re-scanned for placeholders, and the clean modes must drop leftovers.
func TestInsert(t *testing.T) {
	sumAdj := map[string]any{"sum": "4", "adjective": "yummy"}
	cases := []struct {
		str  string
		data map[string]any
		opts []InsertOption
		want string
	}{
		{"some string", nil, nil, "some string"},
		{"2 + 2 = :sum. Cake is :adjective.", sumAdj, nil, "2 + 2 = 4. Cake is yummy."},
		{"2 + 2 = %sum. Cake is %adjective.", sumAdj, []InsertOption{InsertBefore("%")}, "2 + 2 = 4. Cake is yummy."},
		// CakePHP's row uses the back-reference `([\d])%s\1`, which RE2
		// lacks; the RE2 form below matches the same placeholders here.
		{"2 + 2 = 2sum2. Cake is 9adjective9.", sumAdj, []InsertOption{InsertFormat(`[\d]%s[\d]`)}, "2 + 2 = 4. Cake is yummy."},
		{":web :web_site", map[string]any{"web": "www", "web_site": "http"}, nil, "www http"},
		{"2 + 2 = <sum. Cake is <adjective>.", sumAdj, []InsertOption{InsertBefore("<"), InsertAfter(">")}, "2 + 2 = <sum. Cake is yummy."},
		{`2 + 2 = \:sum. Cake is :adjective.`, sumAdj, nil, "2 + 2 = :sum. Cake is yummy."},
		{"2 + 2 = !:sum. Cake is :adjective.", sumAdj, []InsertOption{InsertEscape("!")}, "2 + 2 = :sum. Cake is yummy."},
		{`2 + 2 = \%sum. Cake is %adjective.`, sumAdj, []InsertOption{InsertBefore("%")}, "2 + 2 = %sum. Cake is yummy."},
		{`:a :b \:a :a`, map[string]any{"a": 1, "b": 2}, nil, "1 2 :a 1"},
		{":a :b :c", map[string]any{"b": 2, "c": 3}, []InsertOption{InsertClean(Clean{Method: CleanText})}, "2 3"},
		{":a :b :c", map[string]any{"a": 1, "c": 3}, []InsertOption{InsertClean(Clean{Method: CleanText})}, "1 3"},
		{":a, :b and :c", map[string]any{"b": 2, "c": 3}, []InsertOption{InsertClean(Clean{Method: CleanText})}, "2 and 3"},
		{`":a, :b and :c"`, map[string]any{"a": 1, "b": 2}, []InsertOption{InsertClean(Clean{Method: CleanText})}, `"1, 2"`},
		{`"${a}, ${b} and ${c}"`, map[string]any{"a": 1, "b": 2}, []InsertOption{InsertBefore("${"), InsertAfter("}"), InsertClean(Clean{Method: CleanText})}, `"1, 2"`},
		{`<img src=":src" alt=":alt" class="foo :extra bar"/>`, map[string]any{"src": "foo"}, []InsertOption{InsertClean(Clean{Method: CleanHTML})}, `<img src="foo" class="foo bar"/>`},
		{`<img src=":src" class=":no :extra"/>`, map[string]any{"src": "foo"}, []InsertOption{InsertClean(Clean{Method: CleanHTML})}, `<img src="foo"/>`},
		{`<img src=":src" class=":no :extra"/>`, map[string]any{"src": "foo", "extra": "bar"}, []InsertOption{InsertClean(Clean{Method: CleanHTML})}, `<img src="foo" class="bar"/>`},
		{"update saved_urls set url = :url where id = :id", map[string]any{"url": "http://www.testurl.com/param1:url/param2:id", "id": 1}, nil,
			"update saved_urls set url = http://www.testurl.com/param1:url/param2:id where id = 1"},
		{":me cake. :subject :verb fantastic.", map[string]any{"me": "I :verb", "subject": "cake", "verb": "is"}, nil, "I :verb cake. cake is fantastic."},
		{":I.am: :not.yet: passing.", map[string]any{"I.am": "We are"}, []InsertOption{InsertAfter(":"), InsertClean(Clean{Method: CleanText, Replacement: " of course"})}, "We are of course passing."},
		{":I.am: :not.yet: passing.", map[string]any{"I.am": "We are"}, []InsertOption{InsertAfter(":"), InsertClean(Clean{Method: CleanText})}, "We are passing."},
		{"switching :timeout / :timeout_count", map[string]any{"timeout": 5, "timeout_count": 10}, nil, "switching 5 / 10"},
		{"switching :timeout_count by :timeout", map[string]any{"timeout": 5, "timeout_count": 10}, nil, "switching 10 by 5"},
		{"inserting a :user.email", map[string]any{"user.email": "security@example.com", "user.id": 2, "user.created": time.Date(2016, 1, 1, 0, 0, 0, 0, time.UTC)}, nil,
			"inserting a security@example.com"},
		{"Sum is :sum (:ob).", map[string]any{"sum": 26083, "ob": "foo"}, nil, "Sum is 26083 (foo)."},
	}
	for _, c := range cases {
		if got := mustInsert(t, c.str, c.data, c.opts...); got != c.want {
			t.Errorf("Insert(%q) = %q, want %q", c.str, got, c.want)
		}
	}
}

// A format is a Go regular expression; an invalid one is reported rather
// than panicking, since the pattern may come from configuration.
func TestInsertInvalidFormat(t *testing.T) {
	_, err := Insert(":a", map[string]any{"a": 1}, InsertFormat(`(%s`))
	var se *syntax.Error
	if !errors.As(err, &se) {
		t.Errorf("Insert with bad format: err %v, want a syntax error", err)
	}
	_, err = CleanInsert(":a", InsertClean(Clean{Method: CleanText, Word: "["}))
	if !errors.As(err, &se) {
		t.Errorf("CleanInsert with bad word: err %v, want a syntax error", err)
	}
}

// Ports: Utility/TextTest::testCleanInsert
// Cleaning removes placeholders and their joining words so that partially
// filled sentences and attributes read naturally.
func TestCleanInsert(t *testing.T) {
	cases := []struct {
		str  string
		cl   Clean
		want string
	}{
		{":incomplete", Clean{Method: CleanText}, ""},
		{":incomplete", Clean{Method: CleanText, Replacement: "complete"}, "complete"},
		{":in.complete", Clean{Method: CleanText}, ""},
		{":in.complete and", Clean{Method: CleanText}, ""},
		{":in.complete or stuff", Clean{Method: CleanText}, "stuff"},
		{`<p class=":missing" id=":missing">Text here</p>`, Clean{Method: CleanHTML}, "<p>Text here</p>"},
	}
	for _, c := range cases {
		got, err := CleanInsert(c.str, InsertClean(c.cl))
		if err != nil || got != c.want {
			t.Errorf("CleanInsert(%q, %+v) = %q, %v; want %q", c.str, c.cl, got, err, c.want)
		}
	}
	if got, _ := CleanInsert(":incomplete"); got != ":incomplete" {
		t.Errorf("CleanInsert without a clean option = %q", got)
	}
}

// Ports: Utility/TextTest::testAutoIgnoreBadInsertData, Utility/TextTest::testReplaceWithQuestionMarkInString
// A slice value has no text form and inserts nothing; a "?" after a
// placeholder is ordinary text, not regular-expression syntax.
func TestInsertSkipsSlicesAndKeepsQuestionMarks(t *testing.T) {
	data := map[string]any{"foo": "alpha", "bar": "beta", "fale": []any{}}
	if got := mustInsert(t, "(:foo > :bar || :fale!)", data, InsertClean(Clean{Method: CleanText})); got != "(alpha > beta || !)" {
		t.Errorf("slice value: got %q", got)
	}
	if got := mustInsert(t, ":a, :b and :c?", map[string]any{"b": 2, "c": 3}, InsertClean(Clean{Method: CleanText})); got != "2 and 3?" {
		t.Errorf("question mark: got %q", got)
	}
}
