package cakexml

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// within fails the test when f takes longer than limit: the parser must
// stay linear in hostile input, since an XML request body reaches it.
func within(t *testing.T, limit time.Duration, f func()) {
	t.Helper()
	start := time.Now()
	f()
	if d := time.Since(start); d > limit*slowdown {
		t.Errorf("took %v, want under %v", d, limit*slowdown)
	}
}

// One element with 200k attributes: checking each against the ones before
// it took minutes; a set of names seen makes it linear.
func TestManyAttributesLinear(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r")
	for i := range 200_000 {
		fmt.Fprintf(&b, ` a%d="v"`, i)
	}
	b.WriteString("/>")
	input := b.String()
	within(t, time.Second, func() {
		doc, err := Build(input, BuildOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(doc.Root().Attrs); n != 200_000 {
			t.Errorf("Build kept %d attributes", n)
		}
	})
	within(t, time.Second, func() {
		doc, err := LoadHTML("<html><body><p"+input[2:len(input)-2]+">x</p></body></html>", HTMLOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(doc.Root().Child("body").Child("p").Attrs); n != 200_000 {
			t.Errorf("LoadHTML kept %d attributes", n)
		}
	})
	// The duplicate check still holds.
	if _, err := Build(`<r a="1" b="2" a="3"/>`, BuildOptions{}); err == nil || !errors.Is(err, ErrXML) {
		t.Errorf("duplicate attribute: err = %v", err)
	}
}

// A root of 50k children each declaring its own prefix: ToArray walked
// every child once per namespace of the document.
func TestToArrayManyNamespacesLinear(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r>")
	for i := range 50_000 {
		fmt.Fprintf(&b, `<p%d:c xmlns:p%d="urn:%d" p%d:a="v">t</p%d:c>`, i, i, i, i, i)
	}
	b.WriteString("</r>")
	doc := mustBuild(t, b.String(), BuildOptions{})
	within(t, time.Second, func() {
		got, err := ToArray(doc.Root())
		if err != nil {
			t.Fatal(err)
		}
		r := got["r"].(map[string]any)
		if len(r) != 50_000 {
			t.Fatalf("got %d children", len(r))
		}
		want := map[string]any{"@p7:a": "v", "@": "t"}
		if c := r["p7:c"].(map[string]any); fmt.Sprint(c) != fmt.Sprint(want) {
			t.Errorf("p7:c = %v, want %v", c, want)
		}
	})
}

// A root declaring 50k prefixes and 50k children each declaring one more:
// binding copied the whole scope for every child.
func TestBindNamespacesLinear(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r")
	for i := range 50_000 {
		fmt.Fprintf(&b, ` xmlns:r%d="urn:r%d"`, i, i)
	}
	b.WriteString(">")
	for i := range 50_000 {
		fmt.Fprintf(&b, `<c%d:e xmlns:c%d="urn:c%d"><r%d:x/></c%d:e>`, i, i, i, i, i)
	}
	b.WriteString("</r>")
	input := b.String()
	within(t, time.Second, func() {
		doc := mustBuild(t, input, BuildOptions{})
		e := doc.Root().Elements()[49_999]
		if e.Prefix() != "c49999" || e.Elements()[0].Prefix() != "r49999" {
			t.Errorf("prefixes = %q, %q", e.Prefix(), e.Elements()[0].Prefix())
		}
	})
	// A child's declaration does not leak to its siblings, and an
	// undeclared prefix leaves the whole name as the local name.
	doc := mustBuild(t, `<r><a:x xmlns:a="urn:a"/><a:y/></r>`, BuildOptions{})
	if y := doc.Root().Elements()[1]; y.Prefix() != "" || y.LocalName() != "a:y" {
		t.Errorf("sibling bound to %q, local name %q", y.Prefix(), y.LocalName())
	}
}

// With LoadEntities, a 1 MB entity referenced 1000 times would expand to
// 1 GB of text; libxml stops at its amplification limit, and so does
// Build, before the text is built.
func TestEntityAmplificationCapped(t *testing.T) {
	big := strings.Repeat("x", 1_000_000)
	input := `<!DOCTYPE r [<!ENTITY e "` + big + `">]><r>` + strings.Repeat("&e;", 1000) + `</r>`
	within(t, 2*time.Second, func() {
		_, err := Build(input, BuildOptions{LoadEntities: true})
		if !errors.Is(err, ErrXML) || !errors.Is(err, errAmplification) {
			t.Errorf("err = %v, want the amplification error", err)
		}
	})
	// In an attribute too.
	attr := `<!DOCTYPE r [<!ENTITY e "` + big + `">]><r a="` + strings.Repeat("&e;", 1000) + `"/>`
	if _, err := Build(attr, BuildOptions{LoadEntities: true}); !errors.Is(err, errAmplification) {
		t.Errorf("attribute: err = %v", err)
	}
	// Under the limit it expands: a few references, and small entities
	// used often (5 bytes × 100k references stays within the 1 MB
	// allowance).
	few := `<!DOCTYPE r [<!ENTITY e "` + big + `">]><r>&e;&e;&e;</r>`
	if doc, err := Build(few, BuildOptions{LoadEntities: true}); err != nil || len(doc.Root().Text()) != 3_000_000 {
		t.Errorf("three references: err = %v", err)
	}
	small := `<!DOCTYPE r [<!ENTITY s "hello">]><r>` + strings.Repeat("&s;", 100_000) + `</r>`
	if _, err := Build(small, BuildOptions{LoadEntities: true}); err != nil {
		t.Errorf("small entities: err = %v", err)
	}
	// Without LoadEntities references read as nothing, so there is no cap.
	if _, err := Build(input, BuildOptions{}); err != nil {
		t.Errorf("without LoadEntities: err = %v", err)
	}
	// A document in another charset is counted on the decoded text.
	latin := `<?xml version="1.0" encoding="ISO-8859-1"?>` + input
	if _, err := Build(latin, BuildOptions{LoadEntities: true}); !errors.Is(err, errAmplification) {
		t.Errorf("ISO-8859-1: err = %v", err)
	}
}
