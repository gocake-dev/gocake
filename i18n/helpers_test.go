package i18n_test

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/i18n"
	"github.com/leonelquinteros/gotext"
)

// resetI18nState restores all package-level i18n, core, and cache state before
// and after a test so tests stay isolated.
func resetI18nState(t *testing.T) {
	t.Helper()
	cleanup := func() {
		i18n.Clear()
		i18n.SetDefaultLocale(i18n.DefaultLocaleValue)
		i18n.SetLocale(i18n.DefaultLocaleValue)
		_ = i18n.SetCacheConfig(i18n.DefaultCacheConfig)
		i18n.ResetPluralRules()
		i18n.SetDefaultCurrency("")
		i18n.SetDefaultCurrencyFormat("")
		i18n.SetUseIECUnits(false)
		i18n.ResetNumberFormatters()
		i18n.SetDateTimeDefaultLocale("")
		i18n.EnableLenientParsing()
		i18n.SetTestNow(nil)
		i18n.SetDefaultTimezone(time.UTC)
		i18n.ResetDateTimeToStringFormat()
		i18n.ResetDateTimeJSONEncodeFormat()
		i18n.ResetDateToStringFormat()
		i18n.ResetDateJSONEncodeFormat()
		i18n.ResetTimeToStringFormat()
		i18n.ResetTimeJSONEncodeFormat()
		core.AppPlugins().Clear()
		_ = core.AppConfig().Delete("App.paths.locales")
		cache.Drop(i18n.DefaultCacheConfig)
		cache.Drop("_i18n_alt_")
	}
	cleanup()
	t.Cleanup(cleanup)
}

func writeFixtureFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

type moEntry struct {
	ctx    string
	id     string
	plural string
	strs   []string
}

// writeMOFixture writes a valid binary GNU gettext .mo file for testing MoFileParser
// and MessagesFileLoader without depending on external git-ignored fixtures.
func writeMOFixture(t *testing.T, path string, entries []moEntry, bigEndian bool) string {
	t.Helper()
	type pair struct {
		orig string
		tran string
	}
	pairs := make([]pair, 0, len(entries))
	for _, e := range entries {
		orig := e.id
		if e.plural != "" {
			orig = orig + "\x00" + e.plural
		}
		if e.ctx != "" {
			orig = e.ctx + "\x04" + orig
		}
		tran := ""
		for i, s := range e.strs {
			if i > 0 {
				tran += "\x00"
			}
			tran += s
		}
		pairs = append(pairs, pair{orig: orig, tran: tran})
	}
	slices.SortFunc(pairs, func(a, b pair) int {
		if a.orig < b.orig {
			return -1
		}
		if a.orig > b.orig {
			return 1
		}
		return 0
	})

	count := uint32(len(pairs))
	origTableOff := uint32(28)
	tranTableOff := origTableOff + count*8
	strOff := tranTableOff + count*8

	var order binary.ByteOrder = binary.LittleEndian
	magic := uint32(gotext.MoMagicLittleEndian)
	if bigEndian {
		order = binary.BigEndian
		magic = uint32(gotext.MoMagicLittleEndian) // Magic is 0x950412de written in big-endian bytes (0x95,0x04,0x12,0xde).
	}

	origOffs := make([]uint32, count)
	origLens := make([]uint32, count)
	tranOffs := make([]uint32, count)
	tranLens := make([]uint32, count)

	var strBuf []byte
	for i, p := range pairs {
		origOffs[i] = strOff + uint32(len(strBuf))
		origLens[i] = uint32(len(p.orig))
		strBuf = append(strBuf, p.orig...)
		strBuf = append(strBuf, 0)
	}
	for i, p := range pairs {
		tranOffs[i] = strOff + uint32(len(strBuf))
		tranLens[i] = uint32(len(p.tran))
		strBuf = append(strBuf, p.tran...)
		strBuf = append(strBuf, 0)
	}

	buf := make([]byte, int(strOff)+len(strBuf))
	order.PutUint32(buf[0:4], magic)
	order.PutUint32(buf[4:8], 0) // revision
	order.PutUint32(buf[8:12], count)
	order.PutUint32(buf[12:16], origTableOff)
	order.PutUint32(buf[16:20], tranTableOff)
	order.PutUint32(buf[20:24], 0)
	order.PutUint32(buf[24:28], 0)

	for i := uint32(0); i < count; i++ {
		off := origTableOff + i*8
		order.PutUint32(buf[off:off+4], origLens[i])
		order.PutUint32(buf[off+4:off+8], origOffs[i])

		toff := tranTableOff + i*8
		order.PutUint32(buf[toff:toff+4], tranLens[i])
		order.PutUint32(buf[toff+4:toff+8], tranOffs[i])
	}
	copy(buf[strOff:], strBuf)

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

type testAppEnv struct {
	root       string
	localesDir string
	customDir  string
	pluginsDir string
}

// setupTestAppLocales builds a temporary locale and plugin tree mirroring
// CakePHP's tests/test_app locale fixtures and configures App.paths.locales.
func setupTestAppLocales(t *testing.T) testAppEnv {
	t.Helper()
	root := t.TempDir()
	env := testAppEnv{
		root:       root,
		localesDir: filepath.Join(root, "resources", "locales"),
		customDir:  filepath.Join(root, "custom_locale"),
		pluginsDir: filepath.Join(root, "Plugin"),
	}

	// resources/locales/en/default.po
	writeFixtureFile(t, filepath.Join(env.localesDir, "en", "default.po"), `msgid ""
msgstr ""
"Content-Type: text/plain; charset=UTF-8\n"
"Plural-Forms: nplurals=3; plural=(n==1) ? 0 : (n>=2 && n<=4) ? 1 : 2;\n"

msgid "Plural Rule 1"
msgstr "Po (translated)"

msgid "%d = 1"
msgid_plural "%d = 0 or > 1"
msgstr[0] "%d is 1 (po translated)"
msgstr[1] "%d is 2-4 (po translated)"
msgstr[2] "%d everything else (po translated)"

msgid "No translation needed"
msgstr ""

msgid "test"
msgid_plural "tests"
msgstr[0] "test translated"
msgstr[1] "test translated"
msgstr[2] ""
msgstr[3] ""

msgid "valid\n"
"second line"
msgid_plural "valids\n"
"second line"
msgstr[0] "v\n"
"second line"
msgstr[1] "vs\n"
"second line"

msgid "this is a \"quoted string\""
msgstr "this is a \"quoted string\" (translated)"
""

msgid "new line: \n"
"no new line: \\n"
msgstr "new line: \n"
"no new line: \\n (translated)"
`)

	// resources/locales/en/special.po
	writeFixtureFile(t, filepath.Join(env.localesDir, "en", "special.po"), `msgid ""
msgstr ""
"Content-Type: text/plain; charset=UTF-8\n"

msgid "There is only one"
msgid_plural "There are {0} things"
msgstr[0] "There is only one"
msgstr[1] "There are {0} things"
`)

	// resources/locales/en/context.po
	writeFixtureFile(t, filepath.Join(env.localesDir, "en", "context.po"), `#: Bare message first
msgid "Pending"
msgstr "En cours"

msgctxt "Pay status"
msgid "Pending"
msgstr "En cours - context"

#: Context message first
msgctxt "Pay status"
msgid "Resolved"
msgstr "En resolved - context"

msgid "Resolved"
msgstr "En resolved"

#: No context
msgid "title"
msgstr "Titel ohne Kontext"

#: Has context
msgctxt "context"
msgid "title"
msgstr "Titel mit Kontext"

#: Another context
msgctxt "another_context"
msgid "title"
msgstr "Titel mit anderem Kontext"

#, fuzzy
msgctxt "being"
msgid "{0,plural,=0{Je suis}=1{Je suis}=2{Nous sommes} other{Nous sommes}}"
msgstr "{0,plural,=0{I'm}=1{I'm}=2{We are} other{We are}}"

#, fuzzy
msgctxt "origin"
msgid "{0,plural,=0{Je suis}=1{Je suis}=2{Nous sommes} other{Nous sommes}}"
msgstr "{0,plural,=0{I've}=1{I've}=2{We are} other{We are}}"
`)

	// resources/locales/en/test_theme.po
	writeFixtureFile(t, filepath.Join(env.localesDir, "en", "test_theme.po"), `msgid "A Message"
msgstr "translated"
`)

	// resources/locales/en/test_plugin_two.po (app override)
	writeFixtureFile(t, filepath.Join(env.localesDir, "en", "test_plugin_two.po"), `msgid "Test Message"
msgstr "Test Message (from app)"
`)

	// resources/locales/de/wa.po
	writeFixtureFile(t, filepath.Join(env.localesDir, "de", "wa.po"), `msgid ""
msgstr ""
"Language: de\n"
"Plural-Forms: nplurals=2; plural=(n != 1);\n"

msgid "Location"
msgid_plural "Locations"
msgstr[0] "Standort"
msgstr[1] "Standorte"

msgid "Locations"
msgstr "Standorte"
`)

	// resources/locales/ru/default.po
	writeFixtureFile(t, filepath.Join(env.localesDir, "ru", "default.po"), `msgid ""
msgstr ""
"Plural-Forms: nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);\n"

msgid "Plural Rule 1"
msgstr "Plural Rule 7 (translated)"

msgid "{0} month"
msgid_plural "{0} months"
msgstr[0] "{0} months ends in 1, not 11"
msgstr[1] "{0} months ends in 2-4, not 12-14"
msgstr[2] "{0} months everything else"
`)

	// resources/locales/fr/default.po
	writeFixtureFile(t, filepath.Join(env.localesDir, "fr", "default.po"), `msgid "{0} apple"
msgid_plural "{0} apples"
msgstr[0] "{0} pomme"
msgstr[1] "{0} de pommes"
msgstr[2] "{0} pommes"

msgid "{0} banana"
msgid_plural "{0} bananas"
msgstr[0] "{0} banana fr"
msgstr[1] "{0} bananas fr"
`)

	// resources/locales/es/default.mo and empty.mo
	writeMOFixture(t, filepath.Join(env.localesDir, "es", "default.mo"), []moEntry{
		{id: "", strs: []string{"Content-Type: text/plain; charset=UTF-8\n"}},
		{id: "Plural Rule 1", strs: []string{"Plural Rule 6 (translated)"}},
	}, false)
	writeMOFixture(t, filepath.Join(env.localesDir, "es", "empty.mo"), []moEntry{
		{id: "", strs: []string{"Content-Type: text/plain; charset=UTF-8\n"}},
	}, false)

	// custom_locale/en/default.po
	writeFixtureFile(t, filepath.Join(env.customDir, "en", "default.po"), `msgid "Plural Rule 1"
msgstr "Po (translated) from custom folder"
`)

	// Plugin fixtures
	writeFixtureFile(t, filepath.Join(env.pluginsDir, "TestPlugin", "resources", "locales", "en", "test_plugin.po"), `msgid "Plural Rule 1"
msgstr "Plural Rule 1 (from plugin)"
`)
	writeFixtureFile(t, filepath.Join(env.pluginsDir, "TestPluginTwo", "resources", "locales", "en", "test_plugin_two.po"), `msgid "Test Message"
msgstr "Test Message (from test plugin two)"
`)
	writeFixtureFile(t, filepath.Join(env.pluginsDir, "TestPluginTwo", "resources", "locales", "en", "custom.po"), `msgid "Test Custom"
msgstr "Test Custom (from test plugin two)"
`)
	writeFixtureFile(t, filepath.Join(env.pluginsDir, "Company", "TestPluginThree", "resources", "locales", "en", "company_test_plugin_three.po"), `msgid "String 1"
msgstr "String 1 (from plugin three)"
`)
	writeFixtureFile(t, filepath.Join(env.pluginsDir, "Company", "TestPluginThree", "resources", "locales", "en", "custom.po"), `msgid "String 2"
msgstr "String 2 (from plugin three)"
`)

	if err := core.AppConfig().Write("App.paths.locales", []string{env.localesDir}); err != nil {
		t.Fatalf("write App.paths.locales: %v", err)
	}
	return env
}

func loadTestPlugin(t *testing.T, name, path string) {
	t.Helper()
	p := core.NewBasePlugin(core.PluginOptions{
		Name: name,
		Path: path,
	})
	if err := core.AppPlugins().Add(p); err != nil {
		t.Fatalf("add plugin %s: %v", name, err)
	}
}
