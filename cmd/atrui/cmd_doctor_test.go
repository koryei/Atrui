package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koryei/atrui/internal/connect"
)

// doctorProject is a folder with a connected AgentRun roster and one real key
// (agentrun_1), the way `atrui connect` leaves a project.
func doctorProject(t *testing.T, service *fakeAgentRunService) string {
	t.Helper()
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "swarm"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte(agentRunRoster()), 0o644))
	t.Setenv("AGENTRUN_BASE_URL", service.srv.URL+"/v2")
	t.Setenv("AGENTRUN_KEY_1", "key-1")
	// The other nine keys are still placeholders and must be left out.
	for n := 2; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), "REPLACE_WITH_YOUR_KEY")
	}
	withValidator(t, func(connect.Kind, string) error { return nil })
	return dir
}

// A healthy provider is reported as answering, with what it said and what it cost.
func TestDoctorReportsAProviderThatAnswers(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	dir := doctorProject(t, service)

	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir}, &out, &errs); err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out.String())
	}
	for _, want := range []string{"agentrun_1", "the provider accepted the key", `answered "Done."`, "cost $0.0123", "Everything answered"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

// When the provider refuses the key, doctor shows the provider's own words
// instead of the workspace's one-line "check your provider".
func TestDoctorShowsTheProvidersOwnErrorText(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	service.wrongKey = "key-1"
	dir := doctorProject(t, service)

	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir}, &out, &errs); err == nil {
		t.Fatalf("doctor should fail when the key is refused:\n%s", out.String())
	}
	for _, want := range []string{"FAIL", "Send an AgentRun API key as Authorization: Bearer"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}

// With nothing connected, doctor says how to connect instead of failing.
func TestDoctorWithNothingConnectedSaysHowToConnect(t *testing.T) {
	dir := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(dir, "swarm"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "swarm", "seats.yaml"), []byte("accounts: []\n"), 0o644))
	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir}, &out, &errs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "atrui connect") {
		t.Errorf("doctor did not point at atrui connect:\n%s", out.String())
	}
}

// A roster written before AgentRun's $1.00 run minimum has a Particle day of
// $1.00, which now fits one run. Doctor says so and says what to change.
func TestDoctorWarnsWhenADailyBudgetFitsOnlyOneRun(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	dir := doctorProject(t, service)

	var out, errs strings.Builder
	_ = runDoctor([]string{"--dir", dir}, &out, &errs)
	if !strings.Contains(out.String(), "Note: agentrun_1 tier1_particle has a daily budget of $1.00") ||
		!strings.Contains(out.String(), "daily_budget_usd") {
		t.Errorf("doctor did not warn about the small daily budget:\n%s", out.String())
	}
}

// Someone who commented out the first keys and filled in later slots must have
// those later accounts tested, not the ones with no key.
func TestDoctorTestsOnlyAccountsThatHaveAKey(t *testing.T) {
	service := newFakeAgentRunService(t, "", nil)
	dir := doctorProject(t, service)
	for n := 1; n <= 10; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), "")
	}
	for n := 4; n <= 6; n++ {
		t.Setenv(fmt.Sprintf("AGENTRUN_KEY_%d", n), fmt.Sprintf("key-%d", n))
	}

	var out, errs strings.Builder
	if err := runDoctor([]string{"--dir", dir, "--all"}, &out, &errs); err != nil {
		t.Fatalf("doctor failed: %v\n%s", err, out.String())
	}
	for _, want := range []string{"3 provider account(s)", "Testing agentrun_4", "Testing agentrun_5", "Testing agentrun_6"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("doctor output lacks %q:\n%s", want, out.String())
		}
	}
}
