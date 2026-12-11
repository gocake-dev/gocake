package i18n_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/i18n"
)

// Ports: I18n/Formatter/IcuFormatterTest::testFormatEmptyValues
// Verifies IcuFormatter returns an empty string without error when given an empty message.
func TestIcuFormatterEmptyValues(t *testing.T) {
	f := i18n.IcuFormatter{}
	got, err := f.Format("en_US", "", nil)
	if err != nil {
		t.Fatalf("Format error: %v", err)
	}
	if got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
}

// Ports: I18n/Formatter/IcuFormatterTest::testFormatSimple
// Verifies IcuFormatter interpolates positional placeholders and numeric formatting across locales.
func TestIcuFormatterSimple(t *testing.T) {
	f := i18n.IcuFormatter{}
	got, err := f.Format("en_US", "Hello {0}", map[string]any{"0": "José"})
	if err != nil {
		t.Fatalf("Format error: %v", err)
	}
	if got != "Hello José" {
		t.Fatalf("got %q, want %q", got, "Hello José")
	}

	got, err = f.Format("1 Orange", "{0, number} {1}", map[string]any{"0": 1.0, "1": "Orange"})
	if err != nil {
		t.Fatalf("Format error: %v", err)
	}
	if got != "1 Orange" {
		t.Fatalf("got %q, want %q", got, "1 Orange")
	}

	// Named interpolation, select, and selectordinal patterns.
	got, err = f.Format("en_US", "Hi {name}, {gender, select, female{she} male{he} other{they}} finished {rank, selectordinal, one{#st} two{#nd} few{#rd} other{#th}}!",
		map[string]any{"name": "Ada", "gender": "female", "rank": 2})
	if err != nil {
		t.Fatalf("Format error: %v", err)
	}
	if got != "Hi Ada, she finished 2nd!" {
		t.Fatalf("got %q, want %q", got, "Hi Ada, she finished 2nd!")
	}
}

// Ports: I18n/Formatter/IcuFormatterTest::testNativePluralSelection
// Verifies ICU plural pattern branches select exact matches and the other branch with nested placeholders.
func TestIcuFormatterNativePluralSelection(t *testing.T) {
	f := i18n.IcuFormatter{}
	pattern := "{0,plural,=0{No fruits.}=1{We have one fruit}other{We have {1} fruits}}"

	cases := []struct {
		v0, v1 int
		want   string
	}{
		{0, 0, "No fruits."},
		{1, 0, "We have one fruit"},
		{10, 10, "We have 10 fruits"},
	}
	for _, tc := range cases {
		got, err := f.Format("en_US", pattern, map[string]any{"0": tc.v0, "1": tc.v1})
		if err != nil {
			t.Fatalf("Format(%d,%d) error: %v", tc.v0, tc.v1, err)
		}
		if got != tc.want {
			t.Fatalf("Format(%d,%d) = %q, want %q", tc.v0, tc.v1, got, tc.want)
		}
	}
}

// Ports: I18n/Formatter/IcuFormatterTest::testBadMessageFormat
// Verifies malformed ICU patterns return ErrInvalidFormat instead of panicking or silently corrupting output.
func TestIcuFormatterBadMessageFormat(t *testing.T) {
	f := i18n.IcuFormatter{}
	_, err := f.Format("en_US", "{crazy format", map[string]any{"0": "some", "1": "vars"})
	if !errors.Is(err, i18n.ErrInvalidFormat) {
		t.Fatalf("got err=%v, want ErrInvalidFormat", err)
	}
}

// Ports: I18n/Formatter/SprintfFormatterTest::testFormatSimple
// Verifies SprintfFormatter formats PHP-style %s and %d directives from positional token maps.
func TestSprintfFormatterSimple(t *testing.T) {
	f := i18n.SprintfFormatter{}
	got, err := f.Format("en_US", "Hello %s", map[string]any{"0": "José"})
	if err != nil {
		t.Fatalf("Format error: %v", err)
	}
	if got != "Hello José" {
		t.Fatalf("got %q, want %q", got, "Hello José")
	}

	got, err = f.Format("en_US", "%d %s", map[string]any{"0": 1, "1": "Orange"})
	if err != nil {
		t.Fatalf("Format error: %v", err)
	}
	if got != "1 Orange" {
		t.Fatalf("got %q, want %q", got, "1 Orange")
	}
}

// Ports: I18n/PackageTest::testAddMessage
// Verifies Package stores initial messages and merges newly added singular and plural entries.
func TestPackageAddMessage(t *testing.T) {
	pkg := i18n.NewPackage("", "", nil)
	pkg.SetMessages(map[string]i18n.MessageEntry{
		"string": i18n.StringMessage("translation"),
	})
	pkg.AddMessage("string2", i18n.PluralMessage("translation singular", "translation plural"))

	got := pkg.Messages()
	if got["string"].Singular != "translation" {
		t.Fatalf("got %+v, want singular translation", got["string"])
	}
	wantPlural := []string{"translation singular", "translation plural"}
	if !reflect.DeepEqual(got["string2"].Plural, wantPlural) {
		t.Fatalf("got %+v, want %+v", got["string2"].Plural, wantPlural)
	}
}

// Ports: I18n/Parser/PoFileParserTest::testParse
// Verifies PoFileParser parses singular, contextual, and sparse-indexed plural entries via gotext.
func TestPoFileParserParse(t *testing.T) {
	poPath := writeFixtureFile(t, filepath.Join(t.TempDir(), "default.po"), `msgid ""
msgstr ""
"Content-Type: text/plain; charset=UTF-8\n"
"Plural-Forms: nplurals=2; plural=n != 1;\n"

msgid "Plural Rule 1"
msgstr "Plural Rule 1 (translated)"

msgctxt ""
"This is the context"
msgid "%d = 1"
msgstr ""
"First Context translation"

msgctxt "Another Context"
msgid "%d = 1"
msgid_plural "%d = 0 or > 1"
msgstr[0] "%d = 1 (translated)"
msgstr[1] "%d = 0 or > 1 (translated)"

msgid "%-5d = 1"
msgid_plural "%-5d = 0 or > 1"
msgstr[0] "%-5d = 1 (translated)"
msgstr[4] "%-5d = 0 or > 1 (translated)"

msgctxt ""
"This is another translated context"
msgid ""
"%d = 2"
msgstr ""
"First Context translation"

msgid "%-6d = 3"
msgid_plural "%-6d = 0 or > 1"
msgstr[0] ""
"%-6d = 1 (translated)"
msgstr[4] ""
"%-6d = 0 or > 1 (translated)"
""

#~ msgid "Plural-Forms 1"
#~ msgstr "Plural-Forms 1 (translated)"
`)

	msgs, err := (i18n.PoFileParser{}).Parse(context.Background(), poPath)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if len(msgs) != 8 {
		t.Fatalf("got %d messages, want 8", len(msgs))
	}
	if got := msgs["Plural Rule 1"].Contexts[""].Singular; got != "Plural Rule 1 (translated)" {
		t.Fatalf("Plural Rule 1 = %q", got)
	}
	if got := msgs["%d = 1"].Contexts["This is the context"].Singular; got != "First Context translation" {
		t.Fatalf("context 1 = %q", got)
	}
	if got := msgs["%d = 1"].Contexts["Another Context"].Singular; got != "%d = 1 (translated)" {
		t.Fatalf("context 2 = %q", got)
	}
	wantP1 := []string{"%d = 1 (translated)", "%d = 0 or > 1 (translated)"}
	if got := msgs["p:%d = 0 or > 1"].Contexts["Another Context"].Plural; !reflect.DeepEqual(got, wantP1) {
		t.Fatalf("p:%%d = %+v, want %+v", got, wantP1)
	}
	wantP5 := []string{"%-5d = 1 (translated)", "", "", "", "%-5d = 0 or > 1 (translated)"}
	if got := msgs["p:%-5d = 0 or > 1"].Contexts[""].Plural; !reflect.DeepEqual(got, wantP5) {
		t.Fatalf("p:%%-5d = %+v, want %+v", got, wantP5)
	}
	if got := msgs["%d = 2"].Contexts["This is another translated context"].Singular; got != "First Context translation" {
		t.Fatalf("%%d = 2 = %q", got)
	}
	wantP6 := []string{"%-6d = 1 (translated)", "", "", "", "%-6d = 0 or > 1 (translated)"}
	if got := msgs["p:%-6d = 0 or > 1"].Contexts[""].Plural; !reflect.DeepEqual(got, wantP6) {
		t.Fatalf("p:%%-6d = %+v, want %+v", got, wantP6)
	}
}

// Ports: I18n/Parser/PoFileParserTest::testParseMultiLine, I18n/Parser/PoFileParserTest::testQuotedString
// Verifies PoFileParser preserves multiline strings, escaped newlines vs literal backslashes, and escaped quotes.
func TestPoFileParserMultiLineAndQuotedString(t *testing.T) {
	resetI18nState(t)
	env := setupTestAppLocales(t)
	msgs, err := (i18n.PoFileParser{}).Parse(context.Background(), filepath.Join(env.localesDir, "en", "default.po"))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	if got := msgs["valid\nsecond line"].Contexts[""].Singular; got != "v\nsecond line" {
		t.Fatalf("multiline = %q, want %q", got, "v\nsecond line")
	}
	if got := msgs["new line: \nno new line: \\n"].Contexts[""].Singular; got != "new line: \nno new line: \\n (translated)" {
		t.Fatalf("escaped newline = %q", got)
	}
	if got := msgs[`this is a "quoted string"`].Contexts[""].Singular; got != `this is a "quoted string" (translated)` {
		t.Fatalf("quoted string = %q", got)
	}
}

// Ports: I18n/Parser/PoFileParserTest::testParseContextOnSomeMessages, I18n/Parser/PoFileParserTest::testParseContextMessages
// Verifies PO files mixing bare and contextualized messages resolve each context independently through Tx/T.
func TestPoFileParserContexts(t *testing.T) {
	resetI18nState(t)
	env := setupTestAppLocales(t)
	msgs, err := (i18n.PoFileParser{}).Parse(context.Background(), filepath.Join(env.localesDir, "en", "context.po"))
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	if msgs["Pending"].Contexts[""].Singular != "En cours" {
		t.Fatalf("Pending bare = %q", msgs["Pending"].Contexts[""].Singular)
	}
	if msgs["Pending"].Contexts["Pay status"].Singular != "En cours - context" {
		t.Fatalf("Pending ctx = %q", msgs["Pending"].Contexts["Pay status"].Singular)
	}
	if msgs["Resolved"].Contexts[""].Singular != "En resolved" {
		t.Fatalf("Resolved bare = %q", msgs["Resolved"].Contexts[""].Singular)
	}
	if msgs["Resolved"].Contexts["Pay status"].Singular != "En resolved - context" {
		t.Fatalf("Resolved ctx = %q", msgs["Resolved"].Contexts["Pay status"].Singular)
	}

	key := "{0,plural,=0{Je suis}=1{Je suis}=2{Nous sommes} other{Nous sommes}}"
	if !strings.Contains(msgs[key].Contexts["origin"].Singular, "I've") {
		t.Fatalf("origin ctx = %q", msgs[key].Contexts["origin"].Singular)
	}

	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", msgs), nil
	}, "en_CA")
	i18n.SetLocale("en_CA")

	if got := i18n.T("Pending"); got != "En cours" {
		t.Fatalf("T(Pending) = %q", got)
	}
	if got := i18n.Tx("Pay status", "Pending"); got != "En cours - context" {
		t.Fatalf("Tx(Pending) = %q", got)
	}
	if got := i18n.T("Resolved"); got != "En resolved" {
		t.Fatalf("T(Resolved) = %q", got)
	}
	if got := i18n.Tx("Pay status", "Resolved"); got != "En resolved - context" {
		t.Fatalf("Tx(Resolved) = %q", got)
	}
	if got := i18n.Tx("origin", key, []any{1}); got != "I've" {
		t.Fatalf("Tx(origin, 1) = %q, want I've", got)
	}
	if got := i18n.Tx("origin", key, []any{3}); got != "We are" {
		t.Fatalf("Tx(origin, 3) = %q, want We are", got)
	}

	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", msgs), nil
	}, "en_US")
	i18n.SetLocale("en_US")

	if got := i18n.Tx("context", "title"); got != "Titel mit Kontext" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.Tx("another_context", "title"); got != "Titel mit anderem Kontext" {
		t.Fatalf("got %q", got)
	}
	if got := i18n.T("title"); got != "Titel ohne Kontext" {
		t.Fatalf("got %q", got)
	}
}

// Ports: I18n/Parser/PoFileParserTest::testPlurals
// Verifies a domain PO file containing both a plural msgid_plural and an identical singular msgid resolves the singular translation cleanly.
func TestPoFileParserPlurals(t *testing.T) {
	resetI18nState(t)
	setupTestAppLocales(t)

	if _, err := i18n.GetTranslator("default", "de_DE"); err != nil {
		t.Fatalf("GetTranslator error: %v", err)
	}
	i18n.SetLocale("de_DE")
	if got := i18n.Td("wa", "Locations"); got != "Standorte" {
		t.Fatalf("de_DE Locations = %q, want Standorte", got)
	}
	i18n.SetLocale("en_EN")
	if got := i18n.Td("wa", "Locations"); got != "Locations" {
		t.Fatalf("en_EN Locations = %q, want Locations", got)
	}
}

// Ports: I18n/Parser/MoFileParserTest::testParse, I18n/Parser/MoFileParserTest::testParse0, I18n/Parser/MoFileParserTest::testParse2, I18n/Parser/MoFileParserTest::testParseFull
// Verifies MoFileParser decodes binary MO catalogs including singular, multi-form plural, escaped newlines, and contextual entries.
func TestMoFileParser(t *testing.T) {
	dir := t.TempDir()

	// testParse: rule_1_mo/core.mo (2 plural forms)
	mo1 := writeMOFixture(t, filepath.Join(dir, "rule1.mo"), []moEntry{
		{id: "", strs: []string{"Content-Type: text/plain; charset=UTF-8\n"}},
		{id: "%d = 1 (from core)", plural: "%d = 0 or > 1 (from core)", strs: []string{"%d = 1 (from core translated)", "%d = 0 or > 1 (from core translated)"}},
		{id: "Plural Rule 1 (from core)", strs: []string{"Plural Rule 1 (from core translated)"}},
	}, false)
	msgs, err := (i18n.MoFileParser{}).Parse(context.Background(), mo1)
	if err != nil {
		t.Fatalf("Parse mo1: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("mo1 count = %d, want 3", len(msgs))
	}
	if got := msgs["%d = 0 or > 1 (from core)"].Contexts[""].Plural; !reflect.DeepEqual(got, []string{"%d = 1 (from core translated)", "%d = 0 or > 1 (from core translated)"}) {
		t.Fatalf("mo1 plural = %+v", got)
	}

	// testParse0: rule_0_mo/core.mo (1 plural form + newline entry)
	mo0 := writeMOFixture(t, filepath.Join(dir, "rule0.mo"), []moEntry{
		{id: "", strs: []string{"Content-Type: text/plain; charset=UTF-8\n"}},
		{id: "Plural Rule 1 (from core)", strs: []string{"Plural Rule 0 (from core translated)"}},
		{id: "%d = 1 (from core)", plural: "%d = 0 or > 1 (from core)", strs: []string{"%d ends with any # (from core translated)"}},
		{id: "new line: \nno new line: \\n", strs: []string{"new line: \nno new line: \\n (translated)"}},
	}, false)
	msgs, err = (i18n.MoFileParser{}).Parse(context.Background(), mo0)
	if err != nil {
		t.Fatalf("Parse mo0: %v", err)
	}
	if len(msgs) != 4 {
		t.Fatalf("mo0 count = %d, want 4", len(msgs))
	}
	if got := msgs["new line: \nno new line: \\n"].Contexts[""].Singular; got != "new line: \nno new line: \\n (translated)" {
		t.Fatalf("mo0 newline = %q", got)
	}

	// testParse2: rule_9_mo/core.mo (3 plural forms, tested in big-endian too)
	mo2 := writeMOFixture(t, filepath.Join(dir, "rule9.mo"), []moEntry{
		{id: "", strs: []string{"Content-Type: text/plain; charset=UTF-8\n"}},
		{id: "%d = 1 (from core)", plural: "%d = 0 or > 1 (from core)", strs: []string{
			"%d is 1 (from core translated)",
			"%d ends in 2-4, not 12-14 (from core translated)",
			"%d everything else (from core translated)",
		}},
		{id: "Plural Rule 1 (from core)", strs: []string{"Plural Rule 9 (from core translated)"}},
	}, true)
	msgs, err = (i18n.MoFileParser{}).Parse(context.Background(), mo2)
	if err != nil {
		t.Fatalf("Parse mo2: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("mo2 count = %d, want 3", len(msgs))
	}
	if len(msgs["%d = 0 or > 1 (from core)"].Contexts[""].Plural) != 3 {
		t.Fatalf("mo2 plural forms = %+v", msgs["%d = 0 or > 1 (from core)"].Contexts[""].Plural)
	}

	// testParseFull: rule_0_mo/default.mo (contexts + plurals)
	moFull := writeMOFixture(t, filepath.Join(dir, "full.mo"), []moEntry{
		{id: "", strs: []string{"Content-Type: text/plain; charset=UTF-8\n"}},
		{id: "Plural Rule 1", strs: []string{"Plural Rule 1 (translated)"}},
		{ctx: "This is the context", id: "%d = 1", strs: []string{"First Context translation"}},
		{ctx: "Another Context", id: "%d = 1", plural: "%d = 0 or > 1", strs: []string{"%d = 1 (translated)", "%d = 0 or > 1 (translated)"}},
		{id: "%-5d = 1", plural: "%-5d = 0 or > 1", strs: []string{"%-5d = 1 (translated)", "%-5d = 0 or > 1 (translated)"}},
	}, false)
	msgs, err = (i18n.MoFileParser{}).Parse(context.Background(), moFull)
	if err != nil {
		t.Fatalf("Parse moFull: %v", err)
	}
	if len(msgs) != 5 {
		t.Fatalf("moFull count = %d, want 5", len(msgs))
	}
	if got := msgs["%d = 1"].Contexts["This is the context"].Singular; got != "First Context translation" {
		t.Fatalf("moFull ctx = %q", got)
	}
	if got := msgs["%d = 0 or > 1"].Contexts["Another Context"].Plural; !reflect.DeepEqual(got, []string{"%d = 1 (translated)", "%d = 0 or > 1 (translated)"}) {
		t.Fatalf("moFull ctx plural = %+v", got)
	}

	// Invalid MO file returns ErrInvalidResource.
	badMO := writeFixtureFile(t, filepath.Join(dir, "bad.mo"), "not a valid mo file")
	if _, err := (i18n.MoFileParser{}).Parse(context.Background(), badMO); !errors.Is(err, i18n.ErrInvalidResource) {
		t.Fatalf("expected ErrInvalidResource for bad MO, got %v", err)
	}
}

// Ports: I18n/PluralRulesTest::testCalculateBuiltInPluralForms
// Verifies built-in gettext plural rules compiled via gotext/plurals match CakePHP's 18 locale rules.
func TestPluralRulesBuiltIn(t *testing.T) {
	resetI18nState(t)

	cases := []struct {
		locale string
		n      int
		want   int
	}{
		{"jp", 0, 0}, {"jp", 1, 0}, {"jp_JP", 2, 0},
		{"en_US", 0, 1}, {"en", 1, 0}, {"en_UK", 2, 1},
		{"es-ES", 2, 2},
		{"pt-br", 0, 0}, {"pt_BR", 1, 0}, {"pt_BR", 2, 2},
		{"pt", 0, 0}, {"pt", 1, 0}, {"pt", 2, 2}, {"pt", 1000000, 1},
		{"pt_PT", 0, 2}, {"pt_PT", 1, 0}, {"pt_PT", 2, 2}, {"pt_PT", 1000000, 1},
		{"fr_FR", 0, 0}, {"fr", 1, 0}, {"fr", 2, 2}, {"fr", 1000000, 1},
		{"ru", 0, 2}, {"ru", 1, 0}, {"ru", 2, 1}, {"ru", 21, 0}, {"ru", 22, 1}, {"ru", 5, 2}, {"ru", 7, 2},
		{"sk", 0, 2}, {"sk", 1, 0}, {"sk", 2, 1}, {"sk", 5, 2},
		{"ga", 0, 2}, {"ga", 1, 0}, {"ga", 2, 1}, {"ga", 7, 3}, {"ga", 11, 4},
		{"is", 1, 0}, {"is", 2, 1}, {"is", 3, 1}, {"is", 11, 1}, {"is", 21, 0},
		{"lt", 0, 2}, {"lt", 1, 0}, {"lt", 2, 1}, {"lt", 11, 2}, {"lt", 31, 0},
		{"sl", 0, 0}, {"sl", 1, 1}, {"sl", 2, 2}, {"sl", 3, 3}, {"sl", 10, 0}, {"sl", 101, 1}, {"sl", 103, 3},
		{"mk", 0, 2}, {"mk", 1, 0}, {"mk", 13, 2},
		{"mt", 0, 1}, {"mt", 1, 0}, {"mt", 11, 2}, {"mt", 13, 2}, {"mt", 21, 3}, {"mt", 102, 1},
		{"lv", 0, 2}, {"lv", 1, 0}, {"lv", 2, 1}, {"lv", 101, 0},
		{"pl", 0, 2}, {"pl", 1, 0}, {"pl", 2, 1}, {"pl", 101, 2},
		{"ro", 0, 1}, {"ro", 1, 0}, {"ro", 2, 1}, {"ro", 20, 2}, {"ro", 101, 1},
		{"ar", 0, 0}, {"ar", 1, 1}, {"ar", 2, 2}, {"ar", 20, 4}, {"ar", 111, 4}, {"ar", 1000, 5},
		{"cy", 0, 2}, {"cy", 1, 0}, {"cy", 10, 2}, {"cy", 11, 3}, {"cy", 8, 3},
		{"tr", 0, 1}, {"tr", 1, 0}, {"tr", 2, 1},
	}

	for _, tc := range cases {
		got, err := i18n.CalculatePlural(tc.locale, tc.n)
		if err != nil {
			t.Fatalf("CalculatePlural(%q, %d) error: %v", tc.locale, tc.n, err)
		}
		if got != tc.want {
			t.Errorf("CalculatePlural(%q, %d) = %d, want %d", tc.locale, tc.n, got, tc.want)
		}
	}

	// Verify CompilePluralForms delegates to gotext/plurals.
	expr, err := i18n.CompilePluralForms("nplurals=2; plural=(n != 1);")
	if err != nil {
		t.Fatalf("CompilePluralForms error: %v", err)
	}
	if expr.Eval(1) != 0 || expr.Eval(2) != 1 {
		t.Fatalf("CompilePluralForms evaluated unexpectedly")
	}
}

// Ports: I18n/PluralRulesTest::testCalculateCustomResolver, I18n/PluralRulesTest::testCustomResolverInvalidLocale
// Verifies custom plural resolvers override base/exact locales and invalid overlong locales return ErrInvalidLocale.
func TestPluralRulesCustomResolver(t *testing.T) {
	resetI18nState(t)

	cases := []struct {
		setLocale string
		getLocale string
		n         int
		want      int
	}{
		{"en", "en", 2, 4},
		{"en", "en_US", 2, 4},
		{"en_US", "en", 2, 1},
		{"special", "special", 6, 12},
	}
	for _, tc := range cases {
		i18n.ResetPluralRules()
		if err := i18n.SetPluralRule(tc.setLocale, func(n int) int { return n * 2 }); err != nil {
			t.Fatalf("SetPluralRule(%q): %v", tc.setLocale, err)
		}
		got, err := i18n.CalculatePlural(tc.getLocale, tc.n)
		if err != nil {
			t.Fatalf("CalculatePlural(%q, %d): %v", tc.getLocale, tc.n, err)
		}
		if got != tc.want {
			t.Errorf("set=%q get=%q n=%d: got %d, want %d", tc.setLocale, tc.getLocale, tc.n, got, tc.want)
		}
	}

	invalidLocale := strings.Repeat("a", 158)
	err := i18n.SetPluralRule(invalidLocale, func(int) int { return 42 })
	if !errors.Is(err, i18n.ErrInvalidLocale) {
		t.Fatalf("expected ErrInvalidLocale, got %v", err)
	}
}
