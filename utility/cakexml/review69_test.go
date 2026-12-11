package cakexml

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// REV-69: FromArray bounds recursion depth so cyclic or very deep Go maps
// return ErrXML instead of overflowing the stack.
func TestFromArrayCyclicAndDeepInputError(t *testing.T) {
	cyclic := map[string]any{}
	cyclic["child"] = cyclic
	if _, err := FromArray(map[string]any{"root": cyclic}, ArrayOptions{}); !errors.Is(err, ErrXML) {
		t.Fatalf("FromArray(cyclic) = %v, want ErrXML", err)
	}

	deep := map[string]any{"leaf": "v"}
	for range 300 {
		deep = map[string]any{"n": deep}
	}
	if _, err := FromArray(map[string]any{"root": deep}, ArrayOptions{}); !errors.Is(err, ErrXML) {
		t.Fatalf("FromArray(depth 300) = %v, want ErrXML", err)
	}
}

// REV-69: With LoadEntities, character references and entity references inside
// entity values (&#169;, &c;) are expanded as libxml does, while cyclic and
// amplifying entity definitions are rejected.
func TestLoadEntitiesExpandsNestedEntityReferences(t *testing.T) {
	input := `<!DOCTYPE doc [
  <!ENTITY c "&#169;">
  <!ENTITY notice "Copyright &c; 2026 &amp; Co">
]>
<doc>&notice;</doc>`
	doc, err := Build(input, BuildOptions{LoadEntities: true})
	if err != nil {
		t.Fatalf("Build(LoadEntities): %v", err)
	}
	want := "Copyright \u00a9 2026 & Co"
	if got := doc.Root().Text(); got != want {
		t.Errorf("Text() = %q, want %q", got, want)
	}

	// Self-referencing / cyclic entities must fail.
	cyclic := `<!DOCTYPE doc [
  <!ENTITY a "&b;">
  <!ENTITY b "&a;">
]><doc>&a;</doc>`
	if _, err := Build(cyclic, BuildOptions{LoadEntities: true}); !errors.Is(err, ErrXML) {
		t.Errorf("cyclic entity: err = %v, want ErrXML", err)
	}

	// Billion laughs inside entity definitions must hit the amplification limit.
	laughs := `<!DOCTYPE doc [
  <!ENTITY a "aaaaaaaaaa">
  <!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">
  <!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;">
  <!ENTITY d "&c;&c;&c;&c;&c;&c;&c;&c;&c;&c;">
  <!ENTITY e "&d;&d;&d;&d;&d;&d;&d;&d;&d;&d;">
  <!ENTITY f "&e;&e;&e;&e;&e;&e;&e;&e;&e;&e;">
]><doc>&f;</doc>`
	if _, err := Build(laughs, BuildOptions{LoadEntities: true}); !errors.Is(err, errAmplification) {
		t.Errorf("billion laughs: err = %v, want errAmplification", err)
	}
}

// REV-69: FromArray checks xmlns: keys (empty prefix, spaces, @xmlns:, extra
// colons) and returns ErrXML like DOMElement::setAttributeNS.
func TestFromArrayRejectsInvalidXmlnsKeys(t *testing.T) {
	cases := []struct {
		name string
		data map[string]any
	}{
		{"empty prefix via nil", map[string]any{"root": map[string]any{"xmlns:": nil}}},
		{"spaces in prefix", map[string]any{"root": map[string]any{"xmlns: bad": "urn:x"}}},
		{"space inside prefix", map[string]any{"root": map[string]any{"xmlns:a b": "urn:x"}}},
		{"at-prefixed xmlns:", map[string]any{"root": map[string]any{"@xmlns:": "urn:x"}}},
		{"at-prefixed xmlns:p", map[string]any{"root": map[string]any{"@xmlns:p": "urn:x"}}},
		{"double colon", map[string]any{"root": map[string]any{"xmlns:a:b": "urn:x"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := FromArray(tc.data, ArrayOptions{}); !errors.Is(err, ErrXML) {
				t.Errorf("FromArray(%s) = %v, want ErrXML", tc.name, err)
			}
		})
	}
}

// REV-69: Build with ReadFile of a directory or unreadable file returns a
// distinct error (ErrReadFile, "Cannot read file content of"), not ErrXML.
func TestBuildReadFileDistinctError(t *testing.T) {
	dir := t.TempDir()
	_, err := Build(dir, BuildOptions{ReadFile: true})
	if err == nil {
		t.Fatal("Build(dir) succeeded, want error")
	}
	if !errors.Is(err, ErrReadFile) {
		t.Errorf("Build(dir) err = %v, want ErrReadFile", err)
	}
	if errors.Is(err, ErrXML) {
		t.Errorf("Build(dir) err = %v, must NOT wrap ErrXML", err)
	}
	if !strings.Contains(err.Error(), "Cannot read file content of") {
		t.Errorf("Build(dir) err = %q, want 'Cannot read file content of'", err)
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		unreadable := filepath.Join(dir, "secret.xml")
		if err := os.WriteFile(unreadable, []byte("<r/>"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unreadable, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })
		_, err := Build(unreadable, BuildOptions{ReadFile: true})
		if !errors.Is(err, ErrReadFile) || errors.Is(err, ErrXML) {
			t.Errorf("Build(unreadable) err = %v, want ErrReadFile and not ErrXML", err)
		}
	}
}

// REV-69: float32 values are formatted with 32-bit precision (0.1, not 0.100000001490116).
func TestFromArrayFloat32Formatting(t *testing.T) {
	doc, err := FromArray(map[string]any{
		"item": map[string]any{
			"@weight": float32(0.1),
			"price":   float32(0.1),
		},
	}, ArrayOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := doc.Root().Attr("weight"); !ok || got != "0.1" {
		t.Errorf("@weight = (%q, %v), want (0.1, true)", got, ok)
	}
	if got := doc.Root().Child("price").Text(); got != "0.1" {
		t.Errorf("price = %q, want 0.1", got)
	}
}

// REV-69: XML() must not label output with an encoding it failed to encode to,
// and FormatXML() returns an error for an unsupported encoding.
func TestXMLDoesNotMislabelFailedEncoding(t *testing.T) {
	doc := &Document{
		Version:  "1.0",
		Encoding: "NO-SUCH-CHARSET",
		Children: []Node{&Element{Name: "r", Children: []Node{Text("café")}}},
	}
	if _, err := doc.FormatXML(); !errors.Is(err, ErrXML) {
		t.Fatalf("FormatXML() err = %v, want ErrXML", err)
	}
	out := doc.XML()
	if strings.Contains(out, "NO-SUCH-CHARSET") {
		t.Errorf("XML() mislabelled UTF-8 output with failed encoding: %q", out)
	}
	if !strings.Contains(out, `encoding="UTF-8"`) {
		t.Errorf("XML() fallback should declare UTF-8: %q", out)
	}
}
