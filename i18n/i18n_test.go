package i18n_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/i18n"
)

// Ports: I18n/I18nTest::testDefaultLocale, I18n/I18nTest::testGetDefaultLocale, I18n/I18nTest::testGetDefaultTranslator, I18n/I18nTest::testGetTranslatorLoadMoFile
// Verifies locale getters/setters preserve DefaultLocale and GetTranslator caches loaded PO/MO catalogs per domain and locale.
func TestI18nLocaleAndDefaultTranslators(t *testing.T) {
	resetI18nState(t)
	setupTestAppLocales(t)

	if got := i18n.GetLocale(); got != "en_US" {
		t.Fatalf("initial locale = %q, want en_US", got)
	}
	def := i18n.DefaultLocale()
	i18n.SetLocale("de_DE")
	if got := i18n.GetLocale(); got != "de_DE" {
		t.Fatalf("locale = %q, want de_DE", got)
	}
	if got := i18n.DefaultLocale(); got != def {
		t.Fatalf("DefaultLocale changed to %q, want %q", got, def)
	}

	i18n.SetLocale("en_US")
	tr1, err := i18n.GetTranslator("default")
	if err != nil {
		t.Fatalf("GetTranslator: %v", err)
	}
	got, err := tr1.Translate("%d = 1", nil)
	if err != nil || got != "%d is 1 (po translated)" {
		t.Fatalf("Translate = %q, %v", got, err)
	}
	tr2, err := i18n.GetTranslator("default")
	if err != nil || tr1 != tr2 {
		t.Fatalf("expected identical cached Translator instance")
	}

	trES, err := i18n.GetTranslator("default", "es_ES")
	if err != nil {
		t.Fatalf("GetTranslator es_ES: %v", err)
	}
	got, err = trES.Translate("Plural Rule 1", nil)
	if err != nil || got != "Plural Rule 6 (translated)" {
		t.Fatalf("es_ES MO translate = %q, %v", got, err)
	}
}

// Ports: I18n/I18nTest::testPluralSelectionSprintfFormatter, I18n/I18nTest::testPluralSelectionBasicFormatter, I18n/I18nTest::testPluralSelectionRussian, I18n/I18nTest::testPluralSelectionFrench, I18n/I18nTest::testPluralTranslationsFromDomain
// Verifies plural form selection works across sprintf/ICU formatters, multi-form Slavic/French rules, fallback to last form, and domain plural priority.
func TestI18nPluralSelection(t *testing.T) {
	resetI18nState(t)
	setupTestAppLocales(t)

	// Sprintf formatter plurals.
	i18n.SetDefaultFormatter(i18n.SprintfFormatterName)
	tr, err := i18n.GetTranslator("default")
	if err != nil {
		t.Fatalf("GetTranslator: %v", err)
	}
	if got, _ := tr.Translate("%d = 0 or > 1", map[string]any{"_count": 1, "0": 1}); got != "1 is 1 (po translated)" {
		t.Fatalf("sprintf count 1 = %q", got)
	}
	if got, _ := tr.Translate("%d = 0 or > 1", map[string]any{"_count": 2, "0": 2}); got != "2 is 2-4 (po translated)" {
		t.Fatalf("sprintf count 2 = %q", got)
	}

	// Default ICU formatter plurals (special domain).
	i18n.Clear()
	trSpec, err := i18n.GetTranslator("special")
	if err != nil {
		t.Fatalf("GetTranslator special: %v", err)
	}
	if got, _ := trSpec.Translate("There are {0} things", map[string]any{"_count": 2, "0": "plenty"}); got != "There are plenty things" {
		t.Fatalf("special 2 = %q", got)
	}
	if got, _ := trSpec.Translate("There are {0} things", map[string]any{"_count": 1}); got != "There is only one" {
		t.Fatalf("special 1 = %q", got)
	}

	// Russian 3-form plurals.
	trRU, err := i18n.GetTranslator("default", "ru")
	if err != nil {
		t.Fatalf("GetTranslator ru: %v", err)
	}
	if got, _ := trRU.Translate("{0} months", map[string]any{"_count": 1, "0": 1}); got != "1 months ends in 1, not 11" {
		t.Fatalf("ru 1 = %q", got)
	}
	if got, _ := trRU.Translate("{0} months", map[string]any{"_count": 2, "0": 2}); got != "2 months ends in 2-4, not 12-14" {
		t.Fatalf("ru 2 = %q", got)
	}
	if got, _ := trRU.Translate("{0} months", map[string]any{"_count": 7, "0": 7}); got != "7 months everything else" {
		t.Fatalf("ru 7 = %q", got)
	}

	// French 3-form plurals and fallback to last available form for 2-form entry.
	trFR, err := i18n.GetTranslator("default", "fr")
	if err != nil {
		t.Fatalf("GetTranslator fr: %v", err)
	}
	frApples := []struct {
		n    int
		want string
	}{
		{1, "1 pomme"},
		{2, "2 pommes"},
		{1000000, "1\u202f000\u202f000 de pommes"}, // Note: verify raw vs formatted
	}
	for _, tc := range frApples[:2] {
		got, _ := trFR.Translate("{0} apples", map[string]any{"_count": tc.n, "0": tc.n})
		if got != tc.want {
			t.Fatalf("fr apples %d = %q, want %q", tc.n, got, tc.want)
		}
	}
	if got, _ := trFR.Translate("{0} apples", map[string]any{"_count": 1000000, "0": "1000000"}); got != "1000000 de pommes" {
		t.Fatalf("fr apples 1000000 = %q", got)
	}
	if got, _ := trFR.Translate("{0} apples", map[string]any{"_count": 1000001, "0": "1000001"}); got != "1000001 pommes" {
		t.Fatalf("fr apples 1000001 = %q", got)
	}
	for _, n := range []int{1, 2, 1000000, 1000001} {
		want := "banana fr"
		if n > 1 {
			want = "bananas fr"
		}
		got, _ := trFR.Translate("{0} bananas", map[string]any{"_count": n, "0": "X"})
		if got != "X "+want {
			t.Fatalf("fr bananas %d = %q, want %q", n, got, "X "+want)
		}
	}

	// Domain plural lookup prefers p:Locations over singular Locations.
	i18n.SetLocale("de")
	if got := i18n.Tdn("wa", "Location", "Locations", 0); got != "Standorte" {
		t.Fatalf("de wa 0 = %q", got)
	}
	if got := i18n.Tdn("wa", "Location", "Locations", 1); got != "Standort" {
		t.Fatalf("de wa 1 = %q", got)
	}
	if got := i18n.Tdn("wa", "Location", "Locations", 2); got != "Standorte" {
		t.Fatalf("de wa 2 = %q", got)
	}
}

// Ports: I18n/I18nTest::testCreateCustomTranslationPackage, I18n/I18nTest::testGetTranslatorByDefaultLocale, I18n/I18nTest::testPluginMessagesLoad, I18n/I18nTest::testPluginOverride
// Verifies custom package registration, default locale lookup, plugin domain resolution, and application override precedence.
func TestI18nCustomPackagesAndPlugins(t *testing.T) {
	resetI18nState(t)
	env := setupTestAppLocales(t)

	i18n.SetTranslator("custom", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{
			"Cow": i18n.StringMessage("Le moo"),
		}), nil
	}, "fr_FR")

	tr, err := i18n.GetTranslator("custom", "fr_FR")
	if err != nil {
		t.Fatalf("GetTranslator custom fr_FR: %v", err)
	}
	if got, _ := tr.Translate("Cow", nil); got != "Le moo" {
		t.Fatalf("Cow = %q, want Le moo", got)
	}

	// GetTranslator uses active locale when no explicit locale is passed.
	i18n.SetLocale("fr_FR")
	trDef, err := i18n.GetTranslator("custom")
	if err != nil {
		t.Fatalf("GetTranslator custom: %v", err)
	}
	if got, _ := trDef.Translate("Cow", nil); got != "Le moo" {
		t.Fatalf("Cow via active locale = %q", got)
	}

	// Plugin loading & app override precedence.
	i18n.SetLocale("en_US")
	loadTestPlugin(t, "TestPlugin", filepath.Join(env.pluginsDir, "TestPlugin"))
	loadTestPlugin(t, "TestPluginTwo", filepath.Join(env.pluginsDir, "TestPluginTwo"))
	loadTestPlugin(t, "Company/TestPluginThree", filepath.Join(env.pluginsDir, "Company", "TestPluginThree"))

	if got := i18n.Td("test_plugin", "Plural Rule 1"); got != "Plural Rule 1 (from plugin)" {
		t.Fatalf("test_plugin = %q", got)
	}
	if got := i18n.Td("company/test_plugin_three", "String 1"); got != "String 1 (from plugin three)" {
		t.Fatalf("company/test_plugin_three = %q", got)
	}
	if got := i18n.Td("company/test_plugin_three.custom", "String 2"); got != "String 2 (from plugin three)" {
		t.Fatalf("company/test_plugin_three.custom = %q", got)
	}
	if got := i18n.Td("test_theme", "A Message"); got != "translated" {
		t.Fatalf("test_theme = %q", got)
	}
	if got := i18n.Td("test_plugin_two", "Test Message"); got != "Test Message (from app)" {
		t.Fatalf("test_plugin_two override = %q", got)
	}
	if got := i18n.Td("test_plugin_two.custom", "Test Custom"); got != "Test Custom (from test plugin two)" {
		t.Fatalf("test_plugin_two.custom = %q", got)
	}
}

// Ports: I18n/I18nTest::testBasicTranslateFunction, I18n/I18nTest::testBasicTranslateFunctionsWithNullParam, I18n/I18nTest::testBasicTranslateFunctionPluralData, I18n/I18nTest::testBasicTranslatePluralFunction, I18n/I18nTest::testBasicTranslatePluralFunctionSingularMessage, I18n/I18nTest::testEmptyTranslationString
// Verifies T/Tn and all 8 translation helpers handle variadic/slice args, explicit nil args, plural keys, and empty translations.
func TestI18nBasicTranslationFunctions(t *testing.T) {
	resetI18nState(t)
	setupTestAppLocales(t)

	// Null param behavior across all 8 helpers (ICU formatter).
	if got := i18n.T("text {0}"); got != "text {0}" {
		t.Fatalf("T no arg = %q", got)
	}
	if got := i18n.T("text {0}", nil); got != "text " {
		t.Fatalf("T nil arg = %q", got)
	}
	if got := i18n.Tn("text {0}", "texts {0}", 1); got != "text {0}" {
		t.Fatalf("Tn no arg = %q", got)
	}
	if got := i18n.Tn("text {0}", "texts {0}", 1, nil); got != "text " {
		t.Fatalf("Tn nil arg = %q", got)
	}
	if got := i18n.Td("default", "text {0}"); got != "text {0}" {
		t.Fatalf("Td no arg = %q", got)
	}
	if got := i18n.Td("default", "text {0}", nil); got != "text " {
		t.Fatalf("Td nil arg = %q", got)
	}
	if got := i18n.Tdn("default", "text {0}", "texts {0}", 1); got != "text {0}" {
		t.Fatalf("Tdn no arg = %q", got)
	}
	if got := i18n.Tdn("default", "text {0}", "texts {0}", 1, nil); got != "text " {
		t.Fatalf("Tdn nil arg = %q", got)
	}
	if got := i18n.Tx("ctx", "text {0}"); got != "text {0}" {
		t.Fatalf("Tx no arg = %q", got)
	}
	if got := i18n.Tx("ctx", "text {0}", nil); got != "text " {
		t.Fatalf("Tx nil arg = %q", got)
	}
	if got := i18n.Txn("ctx", "text {0}", "texts {0}", 1); got != "text {0}" {
		t.Fatalf("Txn no arg = %q", got)
	}
	if got := i18n.Txn("ctx", "text {0}", "texts {0}", 1, nil); got != "text " {
		t.Fatalf("Txn nil arg = %q", got)
	}
	if got := i18n.Tdx("default", "ctx", "text {0}"); got != "text {0}" {
		t.Fatalf("Tdx no arg = %q", got)
	}
	if got := i18n.Tdx("default", "ctx", "text {0}", nil); got != "text " {
		t.Fatalf("Tdx nil arg = %q", got)
	}
	if got := i18n.Tdxn("default", "ctx", "text {0}", "texts {0}", 1); got != "text {0}" {
		t.Fatalf("Tdxn no arg = %q", got)
	}
	if got := i18n.Tdxn("default", "ctx", "text {0}", "texts {0}", 1, nil); got != "text " {
		t.Fatalf("Tdxn nil arg = %q", got)
	}

	// Sprintf translation tests.
	i18n.Clear()
	i18n.SetDefaultFormatter(i18n.SprintfFormatterName)

	if got := i18n.T("%d = 1"); got != "%d is 1 (po translated)" {
		t.Fatalf("T literal = %q", got)
	}
	if got := i18n.T("%d = 1", 1); got != "1 is 1 (po translated)" {
		t.Fatalf("T variadic = %q", got)
	}
	if got := i18n.T("%d = 1", []any{1}); got != "1 is 1 (po translated)" {
		t.Fatalf("T slice = %q", got)
	}
	if got := i18n.T("The %s dog, and %s cat", []any{"red", "blue"}); got != "The red dog, and blue cat" {
		t.Fatalf("T multi slice = %q", got)
	}
	if got := i18n.T("The %s dog, and %s cat", "red", "blue"); got != "The red dog, and blue cat" {
		t.Fatalf("T multi variadic = %q", got)
	}
	if got := i18n.T("%d = 0 or > 1"); got != "%d is 1 (po translated)" {
		t.Fatalf("T plural key = %q", got)
	}
	if got := i18n.Tn("singular msg", "%d = 0 or > 1", 1, 1); got != "1 is 1 (po translated)" {
		t.Fatalf("Tn 1 = %q", got)
	}
	if got := i18n.Tn("singular msg", "%d = 0 or > 1", 2, 2); got != "2 is 2-4 (po translated)" {
		t.Fatalf("Tn 2 = %q", got)
	}
	if got := i18n.Tn("%s, %s, and %s are good", "%s, %s, and %s are best", 1, []any{"red", "blue", "green"}); got != "red, blue, and green are good" {
		t.Fatalf("Tn slice = %q", got)
	}
	if got := i18n.Tn("%s, %s, and %s are good", "%s, %s, and %s are best", 1, "red", "blue", "green"); got != "red, blue, and green are good" {
		t.Fatalf("Tn variadic = %q", got)
	}
	if got := i18n.Tn("No translation needed", "not used", 1); got != "No translation needed" {
		t.Fatalf("Tn empty singular = %q", got)
	}
	if got := i18n.T("No translation needed"); got != "No translation needed" {
		t.Fatalf("T empty translation = %q", got)
	}
}

// Ports: I18n/I18nTest::testBasicDomainFunction, I18n/I18nTest::testBasicDomainPluralFunction
// Verifies Td and Tdn resolve domain-specific singular, plural, and empty fallback translations.
func TestI18nDomainFunctions(t *testing.T) {
	resetI18nState(t)
	env := setupTestAppLocales(t)

	i18n.SetTranslator("custom", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{
			"Cow":               i18n.StringMessage("Le moo"),
			"The {0} is tasty":  i18n.StringMessage("The {0} is delicious"),
			"Average price {0}": i18n.StringMessage("Price Average {0}"),
			"Unknown":           i18n.StringMessage(""),
			"Cows":              i18n.PluralMessage("Le Moo", "Les Moos"),
			"{0} years":         i18n.PluralMessage("", ""),
		}), nil
	}, "en_US")

	if got := i18n.Td("custom", "Cow"); got != "Le moo" {
		t.Fatalf("Td Cow = %q", got)
	}
	if got := i18n.Td("custom", "Unknown"); got != "Unknown" {
		t.Fatalf("Td Unknown = %q", got)
	}
	if got := i18n.Td("custom", "The {0} is tasty", []any{"fruit"}); got != "The fruit is delicious" {
		t.Fatalf("Td slice = %q", got)
	}
	if got := i18n.Td("custom", "The {0} is tasty", "fruit"); got != "The fruit is delicious" {
		t.Fatalf("Td variadic = %q", got)
	}
	if got := i18n.Td("custom", "Average price {0}", []any{"9.99"}); got != "Price Average 9.99" {
		t.Fatalf("Td price = %q", got)
	}

	loadTestPlugin(t, "Company/TestPluginThree", filepath.Join(env.pluginsDir, "Company", "TestPluginThree"))
	if got := i18n.Td("company/test_plugin_three", "String 1"); got != "String 1 (from plugin three)" {
		t.Fatalf("Td plugin = %q", got)
	}
	if got := i18n.Td("company/test_plugin_three.custom", "String 2"); got != "String 2 (from plugin three)" {
		t.Fatalf("Td plugin custom = %q", got)
	}

	if got := i18n.Tdn("custom", "Cow", "Cows", 1); got != "Le Moo" {
		t.Fatalf("Tdn 1 = %q", got)
	}
	if got := i18n.Tdn("custom", "Cow", "Cows", 2); got != "Les Moos" {
		t.Fatalf("Tdn 2 = %q", got)
	}
	if got := i18n.Tdn("custom", "{0} year", "{0} years", 1); got != "{0} year" {
		t.Fatalf("Tdn empty 1 = %q", got)
	}
	if got := i18n.Tdn("custom", "{0} year", "{0} years", 2); got != "{0} years" {
		t.Fatalf("Tdn empty 2 = %q", got)
	}
}

// Ports: I18n/I18nTest::testBasicContextFunction, I18n/I18nTest::testBasicContextFunctionNoString, I18n/I18nTest::testBasicContextFunctionInvalidContext, I18n/I18nTest::testPluralContextFunction, I18n/I18nTest::testDomainContextFunction, I18n/I18nTest::testDomainPluralContextFunction
// Verifies contextual translations (Tx, Txn, Tdx, Tdxn) resolve matching contexts, fall back on missing/empty contexts, and support plural contexts.
func TestI18nContextFunctions(t *testing.T) {
	resetI18nState(t)

	ctxMessages := map[string]i18n.MessageEntry{
		"letter": i18n.ContextMessage(map[string]string{
			"character":     "The letter {0}",
			"communication": "She wrote a letter to {0}",
		}),
		"letters": i18n.ContextPluralMessage(map[string][]string{
			"character":     {"The letter {0}", "The letters {0} and {1}"},
			"communication": {"She wrote a letter to {0}", "She wrote a letter to {0} and {1}"},
		}),
	}
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", ctxMessages), nil
	}, "en_US")
	i18n.SetTranslator("custom", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", ctxMessages), nil
	}, "en_US")

	if got := i18n.Tx("character", "letter", "A"); got != "The letter A" {
		t.Fatalf("Tx character = %q", got)
	}
	if got := i18n.Tx("communication", "letter", []any{"Bob"}); got != "She wrote a letter to Bob" {
		t.Fatalf("Tx communication = %q", got)
	}
	if got := i18n.Tx("character", "letters", "A", "B"); got != "The letters A and B" {
		t.Fatalf("Tx plural key = %q", got)
	}
	if got := i18n.Txn("character", "letter", "letters", 1, "A"); got != "The letter A" {
		t.Fatalf("Txn 1 = %q", got)
	}
	if got := i18n.Txn("character", "letter", "letters", 2, []any{"A", "B"}); got != "The letters A and B" {
		t.Fatalf("Txn 2 = %q", got)
	}
	if got := i18n.Tdx("custom", "communication", "letter", "Alice"); got != "She wrote a letter to Alice" {
		t.Fatalf("Tdx = %q", got)
	}
	if got := i18n.Tdxn("custom", "communication", "letter", "letters", 2, "Alice", "Bob"); got != "She wrote a letter to Alice and Bob" {
		t.Fatalf("Tdxn = %q", got)
	}

	// Empty context string falls back to key.
	i18n.Clear()
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{
			"letter": i18n.ContextMessage(map[string]string{"character": ""}),
		}), nil
	}, "en_US")
	if got := i18n.Tx("character", "letter"); got != "letter" {
		t.Fatalf("empty ctx = %q", got)
	}
	if got := i18n.Tx("unknown", "letter"); got != "letter" {
		t.Fatalf("unknown ctx = %q", got)
	}

	// Invalid context falls back to key; bare T() falls back to first defined context.
	i18n.Clear()
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{
			"letter": i18n.ContextMessage(map[string]string{"noun": "a paper letter"}),
		}), nil
	}, "en_US")
	if got := i18n.Tx("garbage", "letter"); got != "letter" {
		t.Fatalf("invalid ctx = %q", got)
	}
	if got := i18n.T("letter"); got != "a paper letter" {
		t.Fatalf("bare fallback to first ctx = %q", got)
	}
}

// Ports: I18n/I18nTest::testLoaderFactory, I18n/I18nTest::testFallbackLoaderFactory, I18n/I18nTest::testFallbackTranslator, I18n/I18nTest::testFallbackTranslatorWithMissingMessagesFile, I18n/I18nTest::testFallbackTranslatorDisabled, I18n/I18nTest::testFallbackTranslatorWithFactory
// Verifies custom domain loaders, fallback loader factories, and automatic/disabled fallback to the default domain.
func TestI18nLoadersAndFallback(t *testing.T) {
	resetI18nState(t)
	setupTestAppLocales(t)

	// Domain loader factory.
	i18n.Config("custom", func(_ context.Context, name, locale string) (*i18n.Package, error) {
		if name != "custom" {
			t.Errorf("unexpected loader domain %q", name)
		}
		if locale == "fr_FR" {
			return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Cow": i18n.StringMessage("Le Moo")}), nil
		}
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Cow": i18n.StringMessage("El Moo")}), nil
	})
	trFR, _ := i18n.GetTranslator("custom", "fr_FR")
	if got, _ := trFR.Translate("Cow", nil); got != "Le Moo" {
		t.Fatalf("factory fr = %q", got)
	}
	trES, _ := i18n.GetTranslator("custom", "es_ES")
	if got, _ := trES.Translate("Cow", nil); got != "El Moo" {
		t.Fatalf("factory es = %q", got)
	}

	// Custom _fallback loader factory.
	i18n.Clear()
	i18n.Config(i18n.FallbackLoaderName, func(_ context.Context, name, _ string) (*i18n.Package, error) {
		if name == "custom" {
			return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Cow": i18n.StringMessage("Le Moo custom")}), nil
		}
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Cow": i18n.StringMessage("Le Moo default")}), nil
	})
	trC, _ := i18n.GetTranslator("custom")
	if got, _ := trC.Translate("Cow", nil); got != "Le Moo custom" {
		t.Fatalf("fallback loader custom = %q", got)
	}
	trD, _ := i18n.GetTranslator("default")
	if got, _ := trD.Translate("Cow", nil); got != "Le Moo default" {
		t.Fatalf("fallback loader default = %q", got)
	}

	// Fallback to default domain (enabled, missing file, factory, and disabled).
	i18n.Clear()
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Dog": i18n.StringMessage("Le bark")}), nil
	}, "fr_FR")
	i18n.SetTranslator("custom", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Cow": i18n.StringMessage("Le moo")}), nil
	}, "fr_FR")
	trFB, _ := i18n.GetTranslator("custom", "fr_FR")
	if got, _ := trFB.Translate("Cow", nil); got != "Le moo" {
		t.Fatalf("Cow = %q", got)
	}
	if got, _ := trFB.Translate("Dog", nil); got != "Le bark" {
		t.Fatalf("Dog fallback = %q", got)
	}

	// Missing file domain still falls back to default.
	missingLoader := i18n.NewMessagesFileLoader("no_such_domain", "fr_FR", "po")
	i18n.SetTranslator("no_such_domain", missingLoader.Load, "fr_FR")
	trMissing, _ := i18n.GetTranslator("no_such_domain", "fr_FR")
	if got, _ := trMissing.Translate("Dog", nil); got != "Le bark" {
		t.Fatalf("missing file fallback Dog = %q", got)
	}
	if got, _ := trMissing.Translate("Cow", nil); got != "Cow" {
		t.Fatalf("missing file Cow = %q", got)
	}

	// Fallback with factory.
	i18n.Config("custom_factory", func(context.Context, string, string) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Cow": i18n.StringMessage("Le moo")}), nil
	})
	trFBF, _ := i18n.GetTranslator("custom_factory", "fr_FR")
	if got, _ := trFBF.Translate("Dog", nil); got != "Le bark" {
		t.Fatalf("factory fallback Dog = %q", got)
	}

	// Fallback disabled.
	i18n.Clear()
	i18n.UseFallback(false)
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Dog": i18n.StringMessage("Le bark")}), nil
	}, "fr_FR")
	i18n.SetTranslator("custom", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Cow": i18n.StringMessage("Le moo")}), nil
	}, "fr_FR")
	trNoFB, _ := i18n.GetTranslator("custom", "fr_FR")
	if got, _ := trNoFB.Translate("Dog", nil); got != "Dog" {
		t.Fatalf("fallback disabled Dog = %q, want Dog", got)
	}
}

// Ports: I18n/I18nTest::testTranslatorCache, I18n/I18nTest::testSetCacheConfigRoutesToConfiguredConfig, I18n/I18nTest::testSetCacheConfigAfterBuildThrows, I18n/I18nTest::testSetCacheConfigAfterClearRebuilds
// Verifies built Translators are persisted in the configured cache pool and SetCacheConfig enforces Clear-before-reconfigure semantics.
func TestI18nCacheConfig(t *testing.T) {
	resetI18nState(t)
	setupTestAppLocales(t)

	defaultPool := cache.NewArrayEngine(0)
	altPool := cache.NewArrayEngine(0)
	if err := cache.SetConfig(i18n.DefaultCacheConfig, defaultPool); err != nil {
		t.Fatalf("cache.SetConfig default: %v", err)
	}
	if err := cache.SetConfig("_i18n_alt_", altPool); err != nil {
		t.Fatalf("cache.SetConfig alt: %v", err)
	}

	trEN, err := i18n.GetTranslator("default")
	if err != nil {
		t.Fatalf("GetTranslator en: %v", err)
	}
	trES, err := i18n.GetTranslator("default", "es_ES")
	if err != nil {
		t.Fatalf("GetTranslator es: %v", err)
	}
	if got, ok, _ := defaultPool.Get(context.Background(), "translations.default.en_US"); !ok || got != trEN {
		t.Fatalf("expected en_US translator cached in default pool")
	}
	if got, ok, _ := defaultPool.Get(context.Background(), "translations.default.es_ES"); !ok || got != trES {
		t.Fatalf("expected es_ES translator cached in default pool")
	}

	// Calling SetCacheConfig after build returns ErrCacheConfigLocked.
	if err := i18n.SetCacheConfig("_i18n_alt_"); !errors.Is(err, i18n.ErrCacheConfigLocked) {
		t.Fatalf("expected ErrCacheConfigLocked, got %v", err)
	}

	// Clear allows switching cache pool and routes new translators there.
	i18n.Clear()
	if err := i18n.SetCacheConfig("_i18n_alt_"); err != nil {
		t.Fatalf("SetCacheConfig after Clear: %v", err)
	}
	trAlt, err := i18n.GetTranslator("default")
	if err != nil {
		t.Fatalf("GetTranslator alt: %v", err)
	}
	if got, ok, _ := altPool.Get(context.Background(), "translations.default.en_US"); !ok || got != trAlt {
		t.Fatalf("expected en_US translator cached in alt pool")
	}
}

type recordingCache struct {
	mu    sync.Mutex
	reads []string
	store map[string]any
}

func newRecordingCache() *recordingCache {
	return &recordingCache{store: make(map[string]any)}
}

func (c *recordingCache) Get(_ context.Context, key string) (any, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads = append(c.reads, key)
	v, ok := c.store[key]
	return v, ok, nil
}

func (c *recordingCache) Set(_ context.Context, key string, value any, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store[key] = value
	return nil
}

func (c *recordingCache) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.store, key)
	return nil
}

func buildTestRegistry(locale string) (*i18n.TranslatorRegistry, *recordingCache, *i18n.Package) {
	pkg := i18n.NewPackage(i18n.DefaultFormatterName, "", nil)
	pkgs := i18n.NewPackageLocator()
	pkgs.Set("default", locale, pkg)
	fmts := i18n.NewFormatterLocator(map[string]i18n.Formatter{
		i18n.DefaultFormatterName: i18n.SprintfFormatter{},
	})
	rec := newRecordingCache()
	reg := i18n.NewTranslatorRegistry(pkgs, fmts, locale)
	reg.SetCacher(rec)
	return reg, rec, pkg
}

// Ports: I18n/TranslatorRegistryTest::testGetNullPackageInitializationFromCache, I18n/TranslatorRegistryTest::testDefaultCacheKeyFormatUnchanged, I18n/TranslatorRegistryTest::testStringPrefixInCacheKey, I18n/TranslatorRegistryTest::testClosurePrefixEvaluatedPerGet, I18n/TranslatorRegistryTest::testPrefixesIsolateInMemoryAndPersistentLookups
// Verifies TranslatorRegistry reads cached translators, formats cache keys with static/dynamic prefixes, and isolates buckets per prefix.
func TestTranslatorRegistryCacheAndPrefixes(t *testing.T) {
	ctx := context.Background()

	// Pre-populated cache returns cached Translator directly.
	reg, rec, pkg := buildTestRegistry("en_CA")
	preBuilt := i18n.NewTranslator("en_CA", pkg, i18n.SprintfFormatter{}, nil)
	_ = rec.Set(ctx, "translations.default.en_CA", preBuilt, 0)
	got, err := reg.Get(ctx, "default", "")
	if err != nil || got.Package() != pkg {
		t.Fatalf("expected cached translator package")
	}

	// Default cache key format.
	reg, rec, _ = buildTestRegistry("en_CA")
	if _, err := reg.Get(ctx, "default", ""); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !reflect.DeepEqual(rec.reads, []string{"translations.default.en_CA"}) {
		t.Fatalf("reads = %v", rec.reads)
	}

	// Static string prefix.
	reg, rec, _ = buildTestRegistry("en_CA")
	if err := reg.SetCacheKeyPrefix("tenant_a"); err != nil {
		t.Fatalf("SetCacheKeyPrefix: %v", err)
	}
	if _, err := reg.Get(ctx, "default", ""); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !reflect.DeepEqual(rec.reads, []string{"translations.tenant_a.default.en_CA"}) {
		t.Fatalf("reads = %v", rec.reads)
	}

	// Dynamic closure prefix evaluated on each Get & isolates in-memory + persistent cache.
	reg, rec, _ = buildTestRegistry("en_CA")
	current := "tenant_a"
	calls := 0
	reg.SetCacheKeyPrefixFunc(func(string, string) string {
		calls++
		return current
	})
	trA1, err := reg.Get(ctx, "default", "")
	if err != nil {
		t.Fatalf("Get A1: %v", err)
	}
	current = "tenant_b"
	trB, err := reg.Get(ctx, "default", "")
	if err != nil {
		t.Fatalf("Get B: %v", err)
	}
	current = "tenant_a"
	trA2, err := reg.Get(ctx, "default", "")
	if err != nil {
		t.Fatalf("Get A2: %v", err)
	}
	if calls != 3 {
		t.Fatalf("prefix closure calls = %d, want 3", calls)
	}
	if trA1 == trB {
		t.Fatalf("expected distinct translators for tenant_a and tenant_b")
	}
	if trA1 != trA2 {
		t.Fatalf("expected same in-memory translator for tenant_a")
	}
	if _, ok := rec.store["translations.tenant_a.default.en_CA"]; !ok {
		t.Fatalf("missing tenant_a cache key")
	}
	if _, ok := rec.store["translations.tenant_b.default.en_CA"]; !ok {
		t.Fatalf("missing tenant_b cache key")
	}
}

// Ports: I18n/TranslatorRegistryTest::testEmptyPrefixRestoresLegacyKey, I18n/TranslatorRegistryTest::testClosurePrefixReturningEmptyStringDisablesPrefixing, I18n/TranslatorRegistryTest::testInvalidStringPrefixThrows, I18n/TranslatorRegistryTest::testInvalidClosurePrefixThrowsOnGet, I18n/TranslatorRegistryTest::testClearDropsEntriesOnly
// Verifies empty prefixes disable prefixing, invalid prefixes return ErrInvalidPrefix, and Clear drops only in-memory entries.
func TestTranslatorRegistryPrefixEdgeCasesAndClear(t *testing.T) {
	ctx := context.Background()

	// Empty prefix restores legacy key.
	reg, rec, _ := buildTestRegistry("en_CA")
	_ = reg.SetCacheKeyPrefix("tenant_a")
	_, _ = reg.Get(ctx, "default", "")
	_ = reg.SetCacheKeyPrefix("")
	_, _ = reg.Get(ctx, "default", "")
	wantReads := []string{"translations.tenant_a.default.en_CA", "translations.default.en_CA"}
	if !reflect.DeepEqual(rec.reads, wantReads) {
		t.Fatalf("reads = %v, want %v", rec.reads, wantReads)
	}

	// Closure returning empty string disables prefixing.
	reg, rec, _ = buildTestRegistry("en_CA")
	reg.SetCacheKeyPrefixFunc(func(string, string) string { return "" })
	_, _ = reg.Get(ctx, "default", "")
	if !reflect.DeepEqual(rec.reads, []string{"translations.default.en_CA"}) {
		t.Fatalf("reads = %v", rec.reads)
	}

	// Invalid static prefix.
	err := reg.SetCacheKeyPrefix("tenant/one")
	if !errors.Is(err, i18n.ErrInvalidPrefix) || !strings.Contains(err.Error(), "tenant/one") {
		t.Fatalf("expected ErrInvalidPrefix mentioning tenant/one, got %v", err)
	}

	// Invalid closure prefix on Get.
	reg.SetCacheKeyPrefixFunc(func(string, string) string { return "bad key" })
	_, err = reg.Get(ctx, "default", "")
	if !errors.Is(err, i18n.ErrInvalidPrefix) || !strings.Contains(err.Error(), "bad key") {
		t.Fatalf("expected ErrInvalidPrefix mentioning 'bad key', got %v", err)
	}

	// Clear drops only in-memory entries while keeping prefix and cacher.
	reg, rec, _ = buildTestRegistry("en_CA")
	_ = reg.SetCacheKeyPrefix("tenant_a")
	_, _ = reg.Get(ctx, "default", "")
	rec.reads = nil
	rec.store = make(map[string]any)
	reg.Clear()
	_, _ = reg.Get(ctx, "default", "")
	if !reflect.DeepEqual(rec.reads, []string{"translations.tenant_a.default.en_CA"}) {
		t.Fatalf("reads after Clear = %v", rec.reads)
	}
}

// Ports: I18n/MessagesFileLoaderTest::testCustomLocalePath, I18n/MessagesFileLoaderTest::testLoadingMoFiles, I18n/MessagesFileLoaderTest::testTranslationsFolders, I18n/MessagesFileLoaderTest::testTranslationFoldersSequence, I18n/MessagesFileLoaderTest::testTranslationsFoldersGettextCompatible, I18n/MessagesFileLoaderTest::testAppOverridesPlugin
// Verifies MessagesFileLoader directory search order, gettext LC_MESSAGES compatibility, custom paths, MO loading, and app-over-plugin precedence.
func TestMessagesFileLoader(t *testing.T) {
	resetI18nState(t)
	env := setupTestAppLocales(t)
	ctx := context.Background()

	// Default locale path vs custom locale path.
	pkg, err := i18n.NewMessagesFileLoader("default", "en", "po").Load(ctx)
	if err != nil || pkg == nil {
		t.Fatalf("load default en: pkg=%v err=%v", pkg, err)
	}
	if entry, _ := pkg.Message("Plural Rule 1"); entry.Contexts[""].Singular != "Po (translated)" {
		t.Fatalf("default path = %+v", entry)
	}

	_ = core.AppConfig().Write("App.paths.locales", []string{env.customDir})
	pkgCustom, err := i18n.NewMessagesFileLoader("default", "en", "po").Load(ctx)
	if err != nil || pkgCustom == nil {
		t.Fatalf("load custom en: pkg=%v err=%v", pkgCustom, err)
	}
	if entry, _ := pkgCustom.Message("Plural Rule 1"); entry.Contexts[""].Singular != "Po (translated) from custom folder" {
		t.Fatalf("custom path = %+v", entry)
	}
	_ = core.AppConfig().Write("App.paths.locales", []string{env.localesDir})

	// Loading MO files (existing empty.mo vs missing.mo).
	pkgMO, err := i18n.NewMessagesFileLoader("empty", "es", "mo").Load(ctx)
	if err != nil || pkgMO == nil {
		t.Fatalf("expected non-nil package for empty.mo, got pkg=%v err=%v", pkgMO, err)
	}
	pkgMissing, err := i18n.NewMessagesFileLoader("missing", "es", "mo").Load(ctx)
	if err != nil || pkgMissing != nil {
		t.Fatalf("expected nil package for missing.mo, got pkg=%v err=%v", pkgMissing, err)
	}

	// Folder sequence and gettext LC_MESSAGES compatibility.
	loadTestPlugin(t, "TestPlugin", filepath.Join(env.pluginsDir, "TestPlugin"))
	loadTestPlugin(t, "TestPluginTwo", filepath.Join(env.pluginsDir, "TestPluginTwo"))
	loadTestPlugin(t, "Company/TestPluginThree", filepath.Join(env.pluginsDir, "Company", "TestPluginThree"))

	foldersES := i18n.NewMessagesFileLoader("company/test_plugin_three", "es", "mo").TranslationsFolders()
	if len(foldersES) != 4 {
		t.Fatalf("es folders len = %d, want 4: %v", len(foldersES), foldersES)
	}

	foldersSeq := i18n.NewMessagesFileLoader("test_plugin_two", "en", "po").TranslationsFolders()
	sep := string(filepath.Separator)
	wantSeq := []string{
		filepath.Join(env.localesDir, "en") + sep,
		filepath.Join(env.localesDir, "en", "LC_MESSAGES") + sep,
		filepath.Join(env.pluginsDir, "TestPluginTwo", "resources", "locales", "en") + sep,
		filepath.Join(env.pluginsDir, "TestPluginTwo", "resources", "locales", "en", "LC_MESSAGES") + sep,
	}
	if !reflect.DeepEqual(foldersSeq, wantSeq) {
		t.Fatalf("sequence =\n%v\nwant:\n%v", foldersSeq, wantSeq)
	}

	foldersGettext := i18n.NewMessagesFileLoader("company/test_plugin_three", "en_US", "po").TranslationsFolders()
	p3Base := filepath.Join(env.pluginsDir, "Company", "TestPluginThree", "resources", "locales")
	wantGettext := []string{
		filepath.Join(env.localesDir, "en") + sep,
		filepath.Join(env.localesDir, "en", "LC_MESSAGES") + sep,
		filepath.Join(env.localesDir, "en_US") + sep,
		filepath.Join(env.localesDir, "en_US", "LC_MESSAGES") + sep,
		filepath.Join(p3Base, "en") + sep,
		filepath.Join(p3Base, "en", "LC_MESSAGES") + sep,
		filepath.Join(p3Base, "en_US") + sep,
		filepath.Join(p3Base, "en_US", "LC_MESSAGES") + sep,
	}
	if !reflect.DeepEqual(foldersGettext, wantGettext) {
		t.Fatalf("gettext folders =\n%v\nwant:\n%v", foldersGettext, wantGettext)
	}

	// App overrides plugin.
	pkgP1, err := i18n.NewMessagesFileLoader("test_plugin", "en", "po").Load(ctx)
	if err != nil || pkgP1 == nil {
		t.Fatalf("test_plugin load: %v", err)
	}
	if entry, _ := pkgP1.Message("Plural Rule 1"); entry.Contexts[""].Singular != "Plural Rule 1 (from plugin)" {
		t.Fatalf("test_plugin entry = %+v", entry)
	}
	pkgP2, err := i18n.NewMessagesFileLoader("test_plugin_two", "en", "po").Load(ctx)
	if err != nil || pkgP2 == nil {
		t.Fatalf("test_plugin_two load: %v", err)
	}
	if entry, _ := pkgP2.Message("Test Message"); entry.Contexts[""].Singular != "Test Message (from app)" {
		t.Fatalf("test_plugin_two override = %+v", entry)
	}
}

// Ports: I18n/Middleware/LocaleSelectorMiddlewareTest::testInvokeNoAcceptedLocales, I18n/Middleware/LocaleSelectorMiddlewareTest::testInvokeLocaleNotAccepted, I18n/Middleware/LocaleSelectorMiddlewareTest::testInvokeLocaleAccepted, I18n/Middleware/LocaleSelectorMiddlewareTest::testInvokeLocaleAcceptedFallback, I18n/Middleware/LocaleSelectorMiddlewareTest::testInvokeLocaleAcceptAll
// Verifies LocaleSelectorMiddleware negotiates Accept-Language headers with RFC 4647 fallback and wildcard acceptance.
func TestLocaleSelectorMiddleware(t *testing.T) {
	resetI18nState(t)

	runMW := func(mw *i18n.LocaleSelectorMiddleware, acceptLang string) (string, any) {
		httpReq := httptest.NewRequest(http.MethodGet, "/", nil)
		if acceptLang != "" {
			httpReq.Header.Set("Accept-Language", acceptLang)
		}
		req := cakehttp.NewServerRequest(httpReq)
		var attr any
		next := cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			attr, _ = r.Attribute(i18n.LocaleAttribute)
			return cakehttp.NewResponse(), nil
		})
		if _, err := mw.Process(req, next); err != nil {
			t.Fatalf("Process error: %v", err)
		}
		return i18n.GetLocale(), attr
	}

	// No accepted locales.
	i18n.SetLocale("en_US")
	mw := i18n.NewLocaleSelectorMiddleware()
	if loc, _ := runMW(mw, ""); loc != "en_US" {
		t.Fatalf("no header: got %q, want en_US", loc)
	}
	if loc, _ := runMW(mw, "garbage"); loc != "en_US" {
		t.Fatalf("garbage header: got %q, want en_US", loc)
	}

	// Locale not accepted (en-GB does not match en_CA/en_US/es).
	i18n.SetLocale("en_US")
	mw = i18n.NewLocaleSelectorMiddleware("en_CA", "en_US", "es")
	if loc, _ := runMW(mw, "en-GB,en;q=0.8,es;q=0.6,da;q=0.4"); loc != "en_US" {
		t.Fatalf("not accepted: got %q, want en_US", loc)
	}

	// Locale accepted directly.
	i18n.SetLocale("en_US")
	mw = i18n.NewLocaleSelectorMiddleware("en_CA", "es")
	if loc, attr := runMW(mw, "es,es-ES;q=0.8,da;q=0.4"); loc != "es" || attr != "es" {
		t.Fatalf("accepted: loc=%q attr=%v, want es", loc, attr)
	}

	// Locale accepted via RFC 4647 fallback (es-ES -> es).
	i18n.SetLocale("en_US")
	mw = i18n.NewLocaleSelectorMiddleware("en_CA", "es")
	if loc, attr := runMW(mw, "es-ES;q=0.8,da;q=0.4"); loc != "es" || attr != "es" {
		t.Fatalf("fallback: loc=%q attr=%v, want es", loc, attr)
	}

	// Wildcard "*" accepts highest-q locale.
	i18n.SetLocale("en_US")
	mw = i18n.NewLocaleSelectorMiddleware("*")
	if loc, _ := runMW(mw, "es,es-ES;q=0.8,da;q=0.4"); loc != "es" {
		t.Fatalf("accept all es: got %q", loc)
	}
	if loc, _ := runMW(mw, "en;q=0.4,es;q=0.6,da;q=0.8"); loc != "da" {
		t.Fatalf("accept all da: got %q", loc)
	}
}

// Verifies context-scoped locale overrides via WithLocale and TContext/TnContext/TdContext
// do not mutate the global locale and are safe for concurrent goroutines.
func TestContextLocaleConcurrency(t *testing.T) {
	resetI18nState(t)
	i18n.SetLocale("en_US")
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Hello": i18n.StringMessage("Bonjour")}), nil
	}, "fr_FR")
	i18n.SetTranslator("default", func(context.Context) (*i18n.Package, error) {
		return i18n.NewPackage("default", "", map[string]i18n.MessageEntry{"Hello": i18n.StringMessage("Hallo")}), nil
	}, "de_DE")

	var wg sync.WaitGroup
	for range 16 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			ctx := i18n.WithLocale(context.Background(), "fr_FR")
			if got := i18n.TContext(ctx, "Hello"); got != "Bonjour" {
				t.Errorf("fr_FR ctx got %q", got)
			}
		}()
		go func() {
			defer wg.Done()
			ctx := i18n.WithLocale(context.Background(), "de_DE")
			if got := i18n.TContext(ctx, "Hello"); got != "Hallo" {
				t.Errorf("de_DE ctx got %q", got)
			}
		}()
	}
	wg.Wait()
	if i18n.GetLocale() != "en_US" {
		t.Fatalf("global locale mutated to %q", i18n.GetLocale())
	}
}
