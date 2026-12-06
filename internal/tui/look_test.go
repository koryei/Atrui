package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// rememberingSource is a Source that also remembers how the screen is drawn,
// which is what a real program does so the next run opens the same way.
type rememberingSource struct {
	fakeSource
	look, font string
	saved      int
	saveErr    error
}

func (r *rememberingSource) Preferences() (string, string) { return r.look, r.font }

func (r *rememberingSource) SavePreferences(look, font string) error {
	r.saved++
	r.look, r.font = look, font
	return r.saveErr
}

// runCommand types a whole command and presses enter, the way a person would.
// A command that takes an argument leaves its menu open while it is typed, so
// the first enter accepts the menu's row and the second runs the line.
func runCommand(t *testing.T, m tea.Model, line string) tea.Model {
	t.Helper()
	m = typeText(m, line)
	if state(m).pop.kind != popoverNone {
		m, _ = key(m, "enter")
	}
	m, cmd := key(m, "enter")
	return runCmd(t, m, cmd)
}

// /look changes how the mark is drawn, and the screen shows the new look
// straight away.
func TestLookChangesHowTheMarkIsDrawn(t *testing.T) {
	m := loaded(t, &fakeSource{})
	if got := state(m).look; got != defaultArtLook {
		t.Fatalf("the screen opened in %v", got)
	}
	m = runCommand(t, m, "/look classic")
	if got := state(m).look; got != lookClassic {
		t.Fatalf("look = %v, want classic", got)
	}
	// The classic look draws the mark from the ASCII ramp, so a character
	// from that ramp has to be on the screen.
	view := m.View()
	if !strings.ContainsAny(view, "#@%*+=-:.") {
		t.Errorf("the classic look drew nothing from its ramp:\n%s", view)
	}
}

// Every look the screen offers can be picked by name, because a name nobody
// can type is a look nobody can use.
func TestEveryLookCanBePickedByName(t *testing.T) {
	for _, name := range artLookNames {
		m := loaded(t, &fakeSource{})
		m = runCommand(t, m, "/look "+name)
		if got := state(m).look.String(); got != name {
			t.Errorf("/look %s left the screen in %s", name, got)
		}
	}
}

// With no argument /look lists what is on offer, because the names are the
// only way to find out what a look looks like.
func TestLookWithNoArgumentListsTheLooks(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/look")
	flash := state(m).flash
	for _, name := range artLookNames {
		if !strings.Contains(flash, name) {
			t.Errorf("the list %q lacks %q", flash, name)
		}
	}
	if state(m).look != defaultArtLook {
		t.Error("listing the looks changed the look")
	}
}

// A look nobody offers is refused, and the screen says what it does offer
// rather than leaving the person guessing.
func TestAnUnknownLookIsRefused(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/look watercolour")
	if state(m).look != defaultArtLook {
		t.Error("an unknown look was applied")
	}
	if state(m).flashOK {
		t.Error("an unknown look was reported as a success")
	}
	if !strings.Contains(state(m).flash, "braille") {
		t.Errorf("the refusal does not say what is on offer: %q", state(m).flash)
	}
}

// /font changes the lettering the name is set in.
func TestFontChangesTheLettering(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/font Slant")
	if got := state(m).font; got != "Slant" {
		t.Fatalf("font = %q, want Slant", got)
	}
	// The Slant banner is a different shape from the default one, so the
	// screen has to have changed.
	if strings.Contains(m.View(), "█████╗ ████████╗") {
		t.Error("the screen still shows the default banner")
	}
}

// A font name with a space in it is one name, not two arguments.
func TestAFontNameWithASpaceIsOneName(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/font Star Wars")
	if got := state(m).font; got != "Star Wars" {
		t.Fatalf("font = %q, want Star Wars", got)
	}
}

// A font name typed in the wrong case is still the name they meant.
func TestAFontNameIsMatchedWhateverTheCase(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/font ansi shadow")
	if got := state(m).font; got != "ANSI Shadow" {
		t.Fatalf("font = %q, want ANSI Shadow", got)
	}
}

// With no argument /font lists what is on offer.
func TestFontWithNoArgumentListsTheFonts(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/font")
	flash := state(m).flash
	for _, name := range figFontNames {
		if !strings.Contains(flash, name) {
			t.Errorf("the list %q lacks %q", flash, name)
		}
	}
}

// A font nobody offers is refused.
func TestAnUnknownFontIsRefused(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/font Comic Sans")
	if state(m).font != defaultFigFont {
		t.Error("an unknown font was applied")
	}
	if state(m).flashOK {
		t.Error("an unknown font was reported as a success")
	}
}

// A program that remembers the choice is told about it, so the next run opens
// the same way.
func TestTheChoiceIsRemembered(t *testing.T) {
	src := &rememberingSource{}
	m := loaded(t, src)
	m = runCommand(t, m, "/look dither")
	m = runCommand(t, m, "/font Doom")
	if src.saved != 2 {
		t.Errorf("the choice was saved %d times, want twice", src.saved)
	}
	if src.look != "dither" || src.font != "Doom" {
		t.Errorf("saved %q and %q", src.look, src.font)
	}
}

// A program that remembers the choice supplies it when the screen opens, so a
// person does not have to pick again every time.
func TestTheRememberedChoiceIsUsedWhenTheScreenOpens(t *testing.T) {
	m := loaded(t, &rememberingSource{look: "tiles", font: "Ghost"})
	if got := state(m).look; got != lookTiles {
		t.Errorf("look = %v, want tiles", got)
	}
	if got := state(m).font; got != "Ghost" {
		t.Errorf("font = %q, want Ghost", got)
	}
}

// A remembered choice that no longer exists is ignored rather than leaving the
// screen without a name, because a font can be removed between versions.
func TestAStaleRememberedChoiceIsIgnored(t *testing.T) {
	m := loaded(t, &rememberingSource{look: "watercolour", font: "Comic Sans"})
	if got := state(m).look; got != defaultArtLook {
		t.Errorf("look = %v, want the default", got)
	}
	if got := state(m).font; got != defaultFigFont {
		t.Errorf("font = %q, want the default", got)
	}
}

// A choice that cannot be saved is still used, and the screen says so rather
// than pretending it will come back.
func TestAChoiceThatCannotBeSavedIsStillUsed(t *testing.T) {
	src := &rememberingSource{saveErr: errors.New("the disk is full")}
	m := loaded(t, src)
	m = runCommand(t, m, "/look halftone")
	if got := state(m).look; got != lookHalftone {
		t.Fatalf("look = %v, want halftone", got)
	}
	if state(m).flashOK {
		t.Error("a failed save was reported as a success")
	}
	if !strings.Contains(state(m).flash, "could not be saved") {
		t.Errorf("the screen does not say the save failed: %q", state(m).flash)
	}
}

// A Source that cannot remember anything still gets the change; the choice
// just lasts the session.
func TestASourceThatCannotRememberStillChanges(t *testing.T) {
	m := loaded(t, &fakeSource{})
	m = runCommand(t, m, "/look tiles")
	if got := state(m).look; got != lookTiles {
		t.Fatalf("look = %v, want tiles", got)
	}
	if !state(m).flashOK {
		t.Error("the change was reported as a failure")
	}
}

// Both commands are in the menu, because a command nobody can find is a
// command nobody uses.
func TestLookAndFontAreInTheCommandMenu(t *testing.T) {
	names := map[string]bool{}
	for _, c := range commands {
		names[c.name] = true
	}
	for _, want := range []string{"look", "font"} {
		if !names[want] {
			t.Errorf("the menu does not offer /%s", want)
		}
	}
}

// Both commands take an argument, so their menu rows insert the command and
// wait for it rather than running it half-finished.
func TestTheMenuRowsWaitForTheirArgument(t *testing.T) {
	for _, name := range []string{"look", "font"} {
		var found bool
		for _, item := range commandItems(name) {
			if item.label != "/"+name {
				continue
			}
			found = true
			if item.run != nil {
				t.Errorf("/%s runs on enter but needs an argument", name)
			}
			if item.insert != "/"+name+" " {
				t.Errorf("/%s inserts %q, want the command and a space", name, item.insert)
			}
		}
		if !found {
			t.Errorf("the menu does not offer /%s", name)
		}
	}
}

// The screen still answers when the source is asked for a snapshot, which is
// what proves the new fields did not break the model's own plumbing.
func TestTheModelStillFetchesWithTheNewFields(t *testing.T) {
	src := &fakeSource{status: sample()}
	m := loaded(t, src)
	if _, err := src.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !state(m).loaded {
		t.Error("the screen never loaded")
	}
}
