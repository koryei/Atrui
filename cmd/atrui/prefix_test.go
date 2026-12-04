package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildPrefixIsStableAndBlockAligned(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "SPEC.md"), []byte("the spec"), 0o644)
	rules := filepath.Join(root, "rules.md")
	os.WriteFile(rules, []byte("be tidy"), 0o644)

	first, err := buildPrefix(root, rules, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := buildPrefix(root, rules, nil)
	if first != second {
		t.Fatal("the same inputs must give the same bytes")
	}
	if estimateTokens(first)%prefixBlockTokens != 0 {
		t.Fatalf("prefix is %d estimated tokens, want a multiple of %d", estimateTokens(first), prefixBlockTokens)
	}
	for _, want := range []string{"Worker CLI Contract", "be tidy", "the spec"} {
		if !strings.Contains(first, want) {
			t.Errorf("prefix is missing %q", want)
		}
	}
	if strings.Index(first, "be tidy") > strings.Index(first, "the spec") {
		t.Error("rules must come before SPEC.md")
	}
}

func TestBuildPrefixNeedsConfiguredRulesFile(t *testing.T) {
	if _, err := buildPrefix(t.TempDir(), "/nonexistent/rules.md", nil); err == nil {
		t.Fatal("a configured rules path that does not exist must be an error")
	}
}

// A project's BRAND_KIT.md is part of the frozen prefix, after the spec, so
// every gateway worker builds interfaces with the same tokens.
func TestBuildPrefixCarriesTheBrandKit(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "SPEC.md"), []byte("the spec"), 0o644)
	os.WriteFile(filepath.Join(root, "BRAND_KIT.md"), []byte("amber is the only accent"), 0o644)
	rules := filepath.Join(root, "rules.md")
	os.WriteFile(rules, []byte("be tidy"), 0o644)

	with, err := buildPrefix(root, rules, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(with, "amber is the only accent") || strings.Index(with, "the spec") > strings.Index(with, "amber is the only accent") {
		t.Error("BRAND_KIT.md must be in the prefix, after SPEC.md")
	}

	os.Remove(filepath.Join(root, "BRAND_KIT.md"))
	without, err := buildPrefix(root, rules, nil)
	if err != nil || strings.Contains(without, "amber is the only accent") {
		t.Errorf("a project with no BRAND_KIT.md must not get one (err %v)", err)
	}
}
