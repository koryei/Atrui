package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/connect"
)

// scriptedWizard builds a wizard whose answers come from a script. Secrets are
// read from the same script, as they would be from a pipe.
func scriptedWizard(t *testing.T, script string) (*wizard, *bytes.Buffer, *[]connect.Connection) {
	t.Helper()
	var out bytes.Buffer
	var saved []connect.Connection
	w := newWizard(t.TempDir(), strings.NewReader(script), &out)
	w.save = func(_ string, c connect.Connection) (connect.Saved, error) {
		saved = append(saved, c)
		return connect.Saved{Accounts: []string{"agentrun_1"}, EnvFile: ".env"}, nil
	}
	return w, &out, &saved
}

func TestTheWizardRejectsABadKeyAndAcceptsTheNextOne(t *testing.T) {
	w, out, saved := scriptedWizard(t, "1\nbad-key\ngood-key\n\nn\n")
	w.validate = func(_ context.Context, c connect.Connection) error {
		if key := c.Keys[0]; key == "bad-key" {
			return fmt.Errorf("%w: copy it again", connect.ErrKeyRejected)
		}
		return nil
	}

	connected, err := w.run(context.Background())

	if err != nil || connected != 1 {
		t.Fatalf("connected = %d, err = %v", connected, err)
	}
	if len(*saved) != 1 || len((*saved)[0].Keys) != 1 || (*saved)[0].Keys[0] != "good-key" {
		t.Errorf("saved = %+v, want only the working key", *saved)
	}
	text := out.String()
	for _, want := range []string{"✗ ", "copy it again", "✓ That key works.", "Connected AgentRun Cloud"} {
		if !strings.Contains(text, want) {
			t.Errorf("the screen never said %q:\n%s", want, text)
		}
	}
}

func TestSeveralAgentRunKeysAreCollectedUntilAnEmptyLine(t *testing.T) {
	w, _, saved := scriptedWizard(t, "1\nkey-a\nkey-b\n\nn\n")
	w.validate = func(context.Context, connect.Connection) error { return nil }

	if _, err := w.run(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := (*saved)[0].Keys; len(got) != 2 || got[0] != "key-a" || got[1] != "key-b" {
		t.Errorf("keys = %v, want both", got)
	}
}

// providerChoice is the number the menu shows for a provider, so a test does
// not break every time the catalog gains an entry.
func providerChoice(t *testing.T, kind connect.Kind) string {
	t.Helper()
	for i, p := range connect.Catalog() {
		if p.Kind == kind {
			return strconv.Itoa(i + 1)
		}
	}
	t.Fatalf("%s is not in the catalog", kind)
	return ""
}

func TestAGatewayAsksForAddressKeyModelAndBudget(t *testing.T) {
	w, _, saved := scriptedWizard(t, providerChoice(t, connect.Gateway)+"\nhttps://openrouter.ai/api/v1\nsk-or\ndeepseek/deepseek-chat\n5\nn\n")
	w.validate = func(_ context.Context, c connect.Connection) error {
		if c.Address != "https://openrouter.ai/api/v1" {
			return errors.New("the key was checked against the wrong address: " + c.Address)
		}
		return nil
	}

	if _, err := w.run(context.Background()); err != nil {
		t.Fatal(err)
	}

	got := (*saved)[0]
	if got.Kind != connect.Gateway || got.Model != "deepseek/deepseek-chat" || got.DailyBudgetUSD != 5 || got.Address != "https://openrouter.ai/api/v1" {
		t.Errorf("connection = %+v", got)
	}
}

func TestStoppingWithoutAChoiceConnectsNothing(t *testing.T) {
	w, _, saved := scriptedWizard(t, "\n")

	connected, err := w.run(context.Background())

	if err != nil || connected != 0 || len(*saved) != 0 {
		t.Errorf("connected = %d, saved = %v, err = %v, want nothing", connected, *saved, err)
	}
}

func TestAMissingProgramIsExplainedAndNothingIsSaved(t *testing.T) {
	w, out, saved := scriptedWizard(t, "2\nn\n")
	w.validate = func(context.Context, connect.Connection) error {
		return errors.New(`the "codex" program is not installed`)
	}

	connected, _ := w.run(context.Background())

	if connected != 0 || len(*saved) != 0 || !strings.Contains(out.String(), "not installed") {
		t.Errorf("connected = %d, saved = %v, screen:\n%s", connected, *saved, out.String())
	}
}

func TestSeatsCanBeSignedInRightAfterConnecting(t *testing.T) {
	w, _, _ := scriptedWizard(t, "2\n1\ny\nn\n")
	w.validate = func(context.Context, connect.Connection) error { return nil }
	w.save = func(string, connect.Connection) (connect.Saved, error) {
		return connect.Saved{Seats: []string{"codex-1"}}, nil
	}
	var signedIn []string
	w.signIn = func(id string) error { signedIn = append(signedIn, id); return nil }

	if _, err := w.run(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(signedIn) != 1 || signedIn[0] != "codex-1" {
		t.Errorf("signed in = %v, want codex-1", signedIn)
	}
}

func TestAVibeSubscriptionAsksForSeatsAndSaves(t *testing.T) {
	w, _, saved := scriptedWizard(t, providerChoice(t, connect.VibeSubscription)+"\n1\nn\n")
	w.validate = func(context.Context, connect.Connection) error { return nil }

	if _, err := w.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := (*saved)[0]; got.Kind != connect.VibeSubscription || got.Seats != 1 {
		t.Errorf("connection = %+v, want one vibe seat", got)
	}
}
