package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The screen's look and font survive a restart, because a person who picked
// one should not have to pick it again every time.
func TestTheLookAndFontAreRemembered(t *testing.T) {
	t.Setenv("ATRUI_HOME", t.TempDir())
	f := &fleet{}

	if look, font := f.Preferences(); look != "" || font != "" {
		t.Fatalf("a fresh install remembers %q and %q", look, font)
	}
	if err := f.SavePreferences("dither", "Doom"); err != nil {
		t.Fatal(err)
	}
	look, font := f.Preferences()
	if look != "dither" || font != "Doom" {
		t.Fatalf("remembered %q and %q", look, font)
	}
}

// The choice lives in Atrui's own settings folder, never in a project, so
// removing it can never touch someone's code.
func TestTheChoiceLivesInAtruisOwnFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	f := &fleet{}
	if err := f.SavePreferences("tiles", "Ghost"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "ui.json")); err != nil {
		t.Fatalf("the choice is not in %s: %v", home, err)
	}
	// The temporary file used to write it must not be left behind.
	if _, err := os.Stat(filepath.Join(home, "ui.json.tmp")); err == nil {
		t.Error("the temporary file was left behind")
	}
}

// A file that cannot be read is treated as no choice at all, because a
// preference is not worth failing a run over.
func TestABrokenChoiceFileIsIgnored(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "ui.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fleet{}
	if look, font := f.Preferences(); look != "" || font != "" {
		t.Fatalf("a broken file remembered %q and %q", look, font)
	}
}

// Saving over an existing choice replaces it rather than appending to it.
func TestSavingReplacesTheOldChoice(t *testing.T) {
	t.Setenv("ATRUI_HOME", t.TempDir())
	f := &fleet{}
	if err := f.SavePreferences("braille", "Standard"); err != nil {
		t.Fatal(err)
	}
	if err := f.SavePreferences("classic", "Slant"); err != nil {
		t.Fatal(err)
	}
	look, font := f.Preferences()
	if look != "classic" || font != "Slant" {
		t.Fatalf("remembered %q and %q", look, font)
	}
}

// The file is plain JSON a person can read and edit, because a preference
// nobody can inspect is a preference nobody can fix.
func TestTheChoiceFileIsReadable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	f := &fleet{}
	if err := f.SavePreferences("halftone", "Big"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, "ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"look": "halftone"`, `"font": "Big"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the file lacks %q:\n%s", want, data)
		}
	}
}
