package projects

import (
	"errors"
	"path/filepath"
	"testing"
)

func newRegistry(t *testing.T) Registry {
	t.Helper()
	r, err := Open(filepath.Join(t.TempDir(), "projects.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAddListRemove(t *testing.T) {
	r := newRegistry(t)
	dir := t.TempDir()

	p, err := r.Add(Project{Path: dir, DailyBudgetUSD: 20})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != filepath.Base(dir) || p.Mode != ModeStandard || p.Promote != PromotePR {
		t.Fatalf("defaults not applied: %+v", p)
	}
	list, _ := r.List()
	if len(list) != 1 || list[0].DailyBudgetUSD != 20 {
		t.Fatalf("list = %+v", list)
	}
	if err := r.Remove(p.Name); err != nil {
		t.Fatal(err)
	}
	if list, _ := r.List(); len(list) != 0 {
		t.Fatalf("project still listed: %+v", list)
	}
	if err := r.Remove(p.Name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove = %v, want ErrNotFound", err)
	}
}

func TestAddRejectsBadInput(t *testing.T) {
	r := newRegistry(t)
	dir := t.TempDir()
	cases := map[string]Project{
		"no folder":    {},
		"missing dir":  {Path: filepath.Join(dir, "nope")},
		"bad mode":     {Path: dir, Mode: "wild"},
		"bad promote":  {Path: dir, Promote: "force"},
		"negative cap": {Path: dir, DailyBudgetUSD: -1},
	}
	for name, p := range cases {
		if _, err := r.Add(p); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestAddRejectsDuplicates(t *testing.T) {
	r := newRegistry(t)
	dir := t.TempDir()
	if _, err := r.Add(Project{Path: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Add(Project{Path: dir, Name: "other"}); !errors.Is(err, ErrExists) {
		t.Fatalf("same folder twice = %v, want ErrExists", err)
	}
}

func TestDefaultPathHonoursAtruiHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ATRUI_HOME", home)
	r, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	if r.File() != filepath.Join(home, "projects.yaml") {
		t.Fatalf("file = %s", r.File())
	}
}

func TestPreviewSettingsSurviveTheFile(t *testing.T) {
	r := newRegistry(t)
	if _, err := r.Add(Project{Path: t.TempDir(), PreviewCmd: "vercel deploy --yes", PreviewURL: "https://staging.example/{goal}"}); err != nil {
		t.Fatal(err)
	}
	list, _ := r.List()
	if len(list) != 1 || list[0].PreviewCmd != "vercel deploy --yes" || list[0].PreviewURL != "https://staging.example/{goal}" {
		t.Fatalf("preview settings lost: %+v", list)
	}
}
