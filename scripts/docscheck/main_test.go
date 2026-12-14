package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateLLMsFromRepo(t *testing.T) {
	t.Chdir("../..")
	outDir := filepath.Join(t.TempDir(), "public")

	report, err := generateLLMs(defaultLLMsOptions(outDir))
	if err != nil {
		t.Fatalf("generateLLMs() error = %v", err)
	}
	if report.FilesWritten != 8 {
		t.Fatalf("FilesWritten = %d, want 8", report.FilesWritten)
	}
	if report.IndexChars > maxLLMsTxtChars {
		t.Fatalf("llms.txt chars = %d, want <= %d", report.IndexChars, maxLLMsTxtChars)
	}
	if report.IndexTokens >= maxLLMsTxtTokens {
		t.Fatalf("llms.txt tokens = %d, want < %d", report.IndexTokens, maxLLMsTxtTokens)
	}

	expected := map[string][]string{
		"llms.txt":          {"# GoCake", "## Topic Slices", "## Core Guides", "## Agent Skill", "/llms-full.txt", "/llms-scaffold.txt", "/llms-orm.txt", "/llms-auth.txt", "/llms-jobs.txt", "/llms-realtime.txt", "/llms-deploy.txt", "skills/gocake/SKILL.md"},
		"llms-full.txt":     {"SetupAndProcessJobs", "NewPostgresHub", "CheckProductionConfig", "NewAppAuthProvider", "NewTicketsAPI", "CreateNotes"},
		"llms-scaffold.txt": {"NewTicketsAPI", "NewCategoriesController"},
		"llms-orm.txt":      {"CreateNotes", "DescribeNotes"},
		"llms-auth.txt":     {"NewAppAuthProvider", "SetupAccountFlows", "NewDefaultUnauthorizedMiddleware"},
		"llms-jobs.txt":     {"SetupAndProcessJobs", "SetupCronScheduler", "SendViaResend", "DeliverMailerLater"},
		"llms-realtime.txt": {"NewInMemoryHub", "StreamArticleComments", "ServeRoomWebSocket", "NewPostgresHub", "NewDBPollHub"},
		"llms-deploy.txt":   {"CheckProductionConfig", "GenerateDeploymentFiles", "ProductionServerAndHealth", "DevCSRFMiddleware"},
	}

	for name, snippets := range expected {
		path := filepath.Join(outDir, name)
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatalf("read %s: %v", name, rerr)
		}
		text := string(data)
		if strings.TrimSpace(text) == "" {
			t.Fatalf("%s is empty", name)
		}
		if strings.Contains(text, "{{<") || strings.Contains(text, "{{%") {
			t.Fatalf("%s contains unresolved Hugo shortcode", name)
		}
		for _, want := range snippets {
			if !strings.Contains(text, want) {
				t.Errorf("%s missing expected compiled snippet %q", name, want)
			}
		}
	}
}

func TestRenderDocPageResolvesSampleShortcode(t *testing.T) {
	tmp := t.TempDir()
	samplesDir := filepath.Join(tmp, "docs", "samples", "demo")
	contentDir := filepath.Join(tmp, "docs", "content")
	if err := os.MkdirAll(samplesDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(contentDir, 0o750); err != nil {
		t.Fatal(err)
	}

	sampleGo := `package demo

// DemoGreeting builds a greeting.
func DemoGreeting(name string) string {
	// region_demo:start
	msg := "hello, " + name
	// region_demo:end
	return msg
}
`
	samplePath := filepath.Join(samplesDir, "demo.go")
	if err := os.WriteFile(samplePath, []byte(sampleGo), 0o600); err != nil {
		t.Fatal(err)
	}

	md := `---
title: "Demo Guide"
description: "Sample shortcode resolution check."
---

## Symbol excerpt

{{< sample path="docs/samples/demo/demo.go" symbol="DemoGreeting" >}}

## Region excerpt

{{< sample file="demo.go" region="region_demo" >}}
`
	mdPath := filepath.Join(contentDir, "demo.md")
	if err := os.WriteFile(mdPath, []byte(md), 0o600); err != nil {
		t.Fatal(err)
	}

	sources := loadSampleSources(filepath.Join(tmp, "docs", "samples"))
	page, err := renderDocPage(contentDir, mdPath, sources, "")
	if err != nil {
		t.Fatalf("renderDocPage() error = %v", err)
	}
	if strings.Contains(page.Rendered, "{{<") || strings.Contains(page.Rendered, "{{%") {
		t.Fatalf("rendered page still contains shortcode: %s", page.Rendered)
	}
	if !strings.Contains(page.Rendered, "func DemoGreeting(name string) string") {
		t.Errorf("symbol shortcode not resolved in rendered output:\n%s", page.Rendered)
	}
	if !strings.Contains(page.Rendered, `msg := "hello, " + name`) {
		t.Errorf("region shortcode not resolved in rendered output:\n%s", page.Rendered)
	}
	if !strings.Contains(page.Rendered, "# Demo Guide") {
		t.Errorf("front matter title not converted to heading:\n%s", page.Rendered)
	}
}

func TestRenderDocPageRejectsUnknownShortcode(t *testing.T) {
	tmp := t.TempDir()
	contentDir := filepath.Join(tmp, "docs", "content")
	if err := os.MkdirAll(contentDir, 0o750); err != nil {
		t.Fatal(err)
	}
	mdPath := filepath.Join(contentDir, "bad.md")
	if err := os.WriteFile(mdPath, []byte("---\ntitle: \"Bad\"\n---\n\n{{< unknown >}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := renderDocPage(contentDir, mdPath, nil, ""); err == nil {
		t.Fatal("expected error for unknown shortcode, got nil")
	}
}

func TestValidateLLMsIndexBudgetAndLinks(t *testing.T) {
	tmp := t.TempDir()
	for _, name := range expectedLLMsFilenames() {
		if name == "llms.txt" {
			continue
		}
		if err := os.WriteFile(filepath.Join(tmp, name), []byte("ok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pages := map[string]docPage{"_index": {Slug: "_index", Title: "Introduction"}}
	valid := buildLLMsIndex(pages, "")
	if err := validateLLMsIndex(tmp, valid, "", pages); err != nil {
		t.Fatalf("valid index rejected: %v", err)
	}

	bloated := valid + strings.Repeat("word ", 2000)
	if err := validateLLMsIndex(tmp, bloated, "", pages); err == nil {
		t.Fatal("expected token/char budget error for bloated llms.txt, got nil")
	}

	missingSlice := strings.ReplaceAll(valid, "/llms-jobs.txt", "/other.txt")
	if err := validateLLMsIndex(tmp, missingSlice, "", pages); err == nil {
		t.Fatal("expected missing slice link error, got nil")
	}

	const hostedBase = "https://gocake-dev.github.io/gocake"
	hosted := buildLLMsIndex(pages, hostedBase)
	if !strings.Contains(hosted, "(https://gocake-dev.github.io/gocake/llms-scaffold.txt)") {
		t.Fatalf("expected absolute hosted slice link, got:\n%s", hosted)
	}
	if err := validateLLMsIndex(tmp, hosted, hostedBase, pages); err != nil {
		t.Fatalf("valid hosted index rejected: %v", err)
	}
}

func TestGenerateLLMsRootFreshnessCheck(t *testing.T) {
	t.Chdir("../..")
	outDir := filepath.Join(t.TempDir(), "public")
	rootCopy := filepath.Join(t.TempDir(), "llms.txt")

	// Missing root file should fail CheckRoot.
	opts := defaultLLMsOptions(outDir)
	opts.RootIndexPath = rootCopy
	opts.CheckRoot = true
	if _, err := generateLLMs(opts); err == nil {
		t.Fatal("expected error when root llms.txt is missing, got nil")
	}

	// WriteRoot + CheckRoot should succeed and stay byte-for-byte identical.
	opts.WriteRoot = true
	if _, err := generateLLMs(opts); err != nil {
		t.Fatalf("WriteRoot + CheckRoot failed: %v", err)
	}
	rootData, err := os.ReadFile(rootCopy)
	if err != nil {
		t.Fatal(err)
	}
	outData, err := os.ReadFile(filepath.Join(outDir, "llms.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(rootData) != string(outData) {
		t.Fatal("root llms.txt does not match generated outDir/llms.txt")
	}

	// Drifted root file must fail CheckRoot.
	if err := os.WriteFile(rootCopy, append(rootData, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.WriteRoot = false
	if _, err := generateLLMs(opts); err == nil {
		t.Fatal("expected freshness error when root llms.txt drifts, got nil")
	}

	// Committed repository root llms.txt must also match generated output.
	repoOpts := defaultLLMsOptions(filepath.Join(t.TempDir(), "public-repo"))
	repoOpts.CheckRoot = true
	if _, err := generateLLMs(repoOpts); err != nil {
		t.Fatalf("committed repo root llms.txt freshness check failed: %v", err)
	}
}

func TestParseLLMsArgs(t *testing.T) {
	opts, err := parseLLMsArgs([]string{"docs/public", "--check-root"})
	if err != nil {
		t.Fatalf("parseLLMsArgs() error = %v", err)
	}
	if opts.OutDir != "docs/public" || !opts.CheckRoot || opts.WriteRoot {
		t.Fatalf("unexpected opts: %+v", opts)
	}

	opts, err = parseLLMsArgs([]string{"--write-root"})
	if err != nil {
		t.Fatalf("parseLLMsArgs(--write-root) error = %v", err)
	}
	if opts.OutDir != defaultLLMsOutDir || !opts.WriteRoot {
		t.Fatalf("unexpected opts: %+v", opts)
	}

	opts, err = parseLLMsArgs([]string{"docs/public", "--check-root", "--base-url", "https://gocake-dev.github.io/gocake/"})
	if err != nil {
		t.Fatalf("parseLLMsArgs(--base-url) error = %v", err)
	}
	if opts.BaseURL != "https://gocake-dev.github.io/gocake" || !opts.CheckRoot {
		t.Fatalf("unexpected opts with --base-url: %+v", opts)
	}

	opts, err = parseLLMsArgs([]string{"--base-url=https://example.com/docs/"})
	if err != nil {
		t.Fatalf("parseLLMsArgs(--base-url=...) error = %v", err)
	}
	if opts.BaseURL != "https://example.com/docs" {
		t.Fatalf("unexpected opts with --base-url=: %+v", opts)
	}

	if _, err := parseLLMsArgs([]string{"--base-url"}); err == nil {
		t.Fatal("expected error for missing --base-url value")
	}

	if _, err := parseLLMsArgs([]string{"--bogus"}); err == nil {
		t.Fatal("expected error for unknown flag")
	}
}
