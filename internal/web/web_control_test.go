package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// stubController is a Controller that records what it was asked, so the
// boundary can be pinned before any route exists.
type stubController struct {
	said      []string
	answered  []string
	steered   []string
	recovered []string
	budgets   []string
	// answerErr, when set, is what Answer returns instead of a message.
	answerErr error
	// sayResult, when set, is what Say returns.
	sayResult SayResult
}

func (c *stubController) Say(_ context.Context, project, text, by string) (SayResult, error) {
	c.said = append(c.said, project+"|"+text+"|"+by)
	if c.sayResult == (SayResult{}) {
		return SayResult{Answer: "ok", Handled: true}, nil
	}
	return c.sayResult, nil
}

func (c *stubController) Answer(_ context.Context, goalID, choice, by string) (string, error) {
	c.answered = append(c.answered, goalID+"|"+choice+"|"+by)
	if c.answerErr != nil {
		return "", c.answerErr
	}
	return "answered", nil
}

func (c *stubController) Steer(_ context.Context, project, action, task, by string) (string, error) {
	c.steered = append(c.steered, project+"|"+action+"|"+task+"|"+by)
	return "steered", nil
}

func (c *stubController) Recover(_ context.Context, goalID, choice, by string) (string, error) {
	c.recovered = append(c.recovered, goalID+"|"+choice+"|"+by)
	return "recovered", nil
}

func (c *stubController) SetBudget(_ context.Context, project string, usd float64, by string) (string, error) {
	c.budgets = append(c.budgets, project+"|"+strconv.FormatFloat(usd, 'f', -1, 64)+"|"+by)
	return "budget set", nil
}

type stubFeed struct{}

func (stubFeed) Watch() (<-chan struct{}, func()) { return make(chan struct{}), func() {} }

// The boundary types must be usable exactly as later tasks and the daemon
// declare them, so this file fails to compile if one drifts.
var (
	_ Controller = (*stubController)(nil)
	_ StatusFeed = stubFeed{}
)

func TestOptionsCarryTheControllerAndTheStream(t *testing.T) {
	c := &stubController{}
	opts := Options{Controller: c, Stream: stubFeed{}}
	if opts.Controller == nil || opts.Stream == nil {
		t.Fatal("Options dropped the controller or the stream")
	}
	if _, err := opts.Controller.Say(context.Background(), "shop", "add a cart", "Owner"); err != nil {
		t.Fatal(err)
	}
	if len(c.said) != 1 || c.said[0] != "shop|add a cart|Owner" {
		t.Errorf("Say got %v", c.said)
	}
}

func TestSayResultOmitsAnEmptyGoalID(t *testing.T) {
	plain, _ := json.Marshal(SayResult{Answer: "nothing started", Handled: true})
	if strings.Contains(string(plain), "goal_id") {
		t.Errorf("a question's answer carries a goal id: %s", plain)
	}
	started, _ := json.Marshal(SayResult{Answer: "planning", GoalID: "g-1"})
	if !strings.Contains(string(started), `"goal_id":"g-1"`) {
		t.Errorf("a started goal lost its id: %s", started)
	}
}

// startControlServer runs a dashboard with a controller, and optionally an
// invite book, so each action route can be exercised.
func startControlServer(t *testing.T, c Controller, extra Options) string {
	t.Helper()
	extra.Controller = c
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", fakeProvider{}, extra)
	if err != nil {
		t.Fatal(err)
	}
	return "http://" + srv.Addr()
}

func TestAnswerRejectsViewerAndCrossOrigin(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{Access: tokens{"view-token": "viewer"}})

	viewer, _ := do(t, "POST", base+"/api/goals/g-1/answer", "view-token", `{"choice":"retry"}`, true, nil)
	foreign, _ := do(t, "POST", base+"/api/goals/g-1/answer", "", `{"choice":"retry"}`, false, map[string]string{"Origin": "https://evil.example"})
	bare := startControlServer(t, nil, Options{})
	none, _ := do(t, "POST", bare+"/api/goals/g-1/answer", "", `{"choice":"retry"}`, false, nil)

	if viewer.StatusCode != http.StatusForbidden || foreign.StatusCode != http.StatusForbidden {
		t.Errorf("viewer %d, foreign origin %d, want both 403", viewer.StatusCode, foreign.StatusCode)
	}
	if none.StatusCode != http.StatusNotImplemented {
		t.Errorf("with no controller: %d, want 501", none.StatusCode)
	}
	if len(c.answered) != 0 {
		t.Errorf("a refused request reached the controller: %v", c.answered)
	}
}

func TestAnswerPassesTheChoiceThroughToTheController(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	resp, body := do(t, "POST", base+"/api/goals/g-1/answer", "", `{"choice":"retry"}`, false, nil)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d %q, want 200", resp.StatusCode, body)
	}
	if len(c.answered) != 1 || c.answered[0] != "g-1|retry|Owner" {
		t.Errorf("controller got %v, want g-1|retry|Owner", c.answered)
	}
	if !strings.Contains(body, "answered") {
		t.Errorf("body %q does not carry the controller's message", body)
	}
}

func TestAnswerRejectsAnUnknownChoice(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	resp, _ := do(t, "POST", base+"/api/goals/g-1/answer", "", `{"choice":"delete"}`, false, nil)

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status %d, want 400", resp.StatusCode)
	}
	if len(c.answered) != 0 {
		t.Errorf("an unknown choice reached the controller: %v", c.answered)
	}
}

func TestAnswerSaysSoWhenTheGoalHasMovedOn(t *testing.T) {
	c := &stubController{answerErr: ErrGoalMovedOn}
	base := startControlServer(t, c, Options{})

	resp, body := do(t, "POST", base+"/api/goals/g-1/answer", "", `{"choice":"skip"}`, false, nil)

	if resp.StatusCode != http.StatusConflict {
		t.Errorf("status %d %q, want 409", resp.StatusCode, body)
	}
	if !strings.Contains(body, "moved on") {
		t.Errorf("body %q does not say the goal moved on", body)
	}
}

func TestSteerAcceptsTheFiveActions(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	for _, action := range []string{"pause", "resume", "retry", "skip", "cancel"} {
		resp, body := do(t, "POST", base+"/api/goals/g-1/steer", "", `{"action":"`+action+`"}`, false, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d %q, want 200", action, resp.StatusCode, body)
		}
	}
	if len(c.steered) != 5 {
		t.Errorf("controller saw %d actions, want 5: %v", len(c.steered), c.steered)
	}
}

func TestSteerRejectsAnUnknownAction(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	resp, _ := do(t, "POST", base+"/api/goals/g-1/steer", "", `{"action":"explode"}`, false, nil)

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status %d, want 400", resp.StatusCode)
	}
	if len(c.steered) != 0 {
		t.Errorf("an unknown action reached the controller: %v", c.steered)
	}
}

func TestSteerPassesTheTaskAlong(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	do(t, "POST", base+"/api/goals/g-1/steer", "", `{"action":"retry","task":"T-003"}`, false, nil)

	if len(c.steered) != 1 || c.steered[0] != "g-1|retry|T-003|Owner" {
		t.Errorf("controller got %v, want g-1|retry|T-003|Owner", c.steered)
	}
}

func TestSteerRejectsViewerAndCrossOrigin(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{Access: tokens{"view-token": "viewer"}})

	viewer, _ := do(t, "POST", base+"/api/goals/g-1/steer", "view-token", `{"action":"pause"}`, true, nil)
	foreign, _ := do(t, "POST", base+"/api/goals/g-1/steer", "", `{"action":"pause"}`, false, map[string]string{"Origin": "https://evil.example"})

	if viewer.StatusCode != http.StatusForbidden || foreign.StatusCode != http.StatusForbidden {
		t.Errorf("viewer %d, foreign origin %d, want both 403", viewer.StatusCode, foreign.StatusCode)
	}
	if len(c.steered) != 0 {
		t.Errorf("a refused request reached the controller: %v", c.steered)
	}
}

func TestSayReturnsTheOrchestratorAnswer(t *testing.T) {
	c := &stubController{sayResult: SayResult{Answer: "Two tasks are running.", Handled: true}}
	base := startControlServer(t, c, Options{})

	resp, body := do(t, "POST", base+"/api/say", "", `{"text":"what is happening?","project":"shop"}`, false, nil)

	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Two tasks are running.") {
		t.Errorf("status %d body %q, want the orchestrator's answer", resp.StatusCode, body)
	}
	if len(c.said) != 1 || c.said[0] != "shop|what is happening?|Owner" {
		t.Errorf("controller got %v, want shop|what is happening?|Owner", c.said)
	}
}

func TestSayReportsTheGoalItStarted(t *testing.T) {
	c := &stubController{sayResult: SayResult{Answer: "Planning your goal.", GoalID: "g-9"}}
	base := startControlServer(t, c, Options{})

	_, body := do(t, "POST", base+"/api/say", "", `{"text":"add a retry to the uploader"}`, false, nil)

	if !strings.Contains(body, `"goal_id":"g-9"`) {
		t.Errorf("body %q does not report the goal that started", body)
	}
}

func TestSayRejectsEmptyAndOversizeText(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	empty, _ := do(t, "POST", base+"/api/say", "", `{"text":"   "}`, false, nil)
	long, _ := do(t, "POST", base+"/api/say", "", `{"text":"`+strings.Repeat("a", 4001)+`"}`, false, nil)

	if empty.StatusCode != http.StatusBadRequest || long.StatusCode != http.StatusBadRequest {
		t.Errorf("empty %d, long %d, want both 400", empty.StatusCode, long.StatusCode)
	}
	if len(c.said) != 0 {
		t.Errorf("a rejected line reached the controller: %v", c.said)
	}
}

func TestRecoverTakesTheTwoChoices(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	for _, choice := range []string{"fix", "build"} {
		resp, body := do(t, "POST", base+"/api/goals/g-1/recover", "", `{"choice":"`+choice+`"}`, false, nil)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d %q, want 200", choice, resp.StatusCode, body)
		}
	}
	bad, _ := do(t, "POST", base+"/api/goals/g-1/recover", "", `{"choice":"ignore"}`, false, nil)
	if bad.StatusCode != http.StatusBadRequest {
		t.Errorf("an unknown choice: %d, want 400", bad.StatusCode)
	}
	if len(c.recovered) != 2 || c.recovered[0] != "g-1|fix|Owner" || c.recovered[1] != "g-1|build|Owner" {
		t.Errorf("controller got %v", c.recovered)
	}
}

func TestBudgetRejectsNegativeAndNonNumeric(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	negative, _ := do(t, "POST", base+"/api/budget", "", `{"project":"shop","usd":-1}`, false, nil)
	nonNumeric, _ := do(t, "POST", base+"/api/budget", "", `{"project":"shop","usd":"a lot"}`, false, nil)
	noProject, _ := do(t, "POST", base+"/api/budget", "", `{"usd":5}`, false, nil)

	if negative.StatusCode != http.StatusBadRequest || nonNumeric.StatusCode != http.StatusBadRequest || noProject.StatusCode != http.StatusBadRequest {
		t.Errorf("negative %d, non-numeric %d, no project %d, want all 400", negative.StatusCode, nonNumeric.StatusCode, noProject.StatusCode)
	}
	if len(c.budgets) != 0 {
		t.Errorf("a rejected budget reached the controller: %v", c.budgets)
	}
}

func TestBudgetPassesTheValueThrough(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	resp, body := do(t, "POST", base+"/api/budget", "", `{"project":"shop","usd":18.5}`, false, nil)

	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "budget set") {
		t.Errorf("status %d body %q", resp.StatusCode, body)
	}
	if len(c.budgets) != 1 || c.budgets[0] != "shop|18.5|Owner" {
		t.Errorf("controller got %v, want shop|18.5|Owner", c.budgets)
	}
}

// fileActions is an Actions that can also list a project's files.
type fileActions struct{ *recorder }

func (fileActions) ProjectFiles(_ context.Context, project string) ([]string, error) {
	return []string{project + "/main.go", project + "/README.md"}, nil
}

func TestFilesAreListedForThePromptBarsAtCompletion(t *testing.T) {
	base := startControlServer(t, &stubController{}, Options{Actions: fileActions{&recorder{}}})

	resp, body := do(t, "GET", base+"/api/files?project=shop", "", "", false, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "shop/main.go") {
		t.Errorf("files: %d %q", resp.StatusCode, body)
	}
	// Without an actions value that can list files, the route says so plainly.
	bare := startControlServer(t, &stubController{}, Options{})
	none, _ := do(t, "GET", bare+"/api/files?project=shop", "", "", false, nil)
	if none.StatusCode != http.StatusNotImplemented {
		t.Errorf("with no file list: %d, want 501", none.StatusCode)
	}
}

// modeController is a Controller that also takes the prompt bar's two modes.
type modeController struct {
	stubController
	talked []string
	built  []string
}

func (c *modeController) Talk(_ context.Context, project, text, by string) (SayResult, error) {
	c.talked = append(c.talked, project+"|"+text)
	return SayResult{Answer: "talked", Handled: true}, nil
}

func (c *modeController) Build(_ context.Context, project, text, by string) (SayResult, error) {
	c.built = append(c.built, project+"|"+text)
	return SayResult{Answer: "building", GoalID: "g-2"}, nil
}

// Each mode reaches its own method and nothing else: talk must never be the
// path that starts paid work.
func TestSayModesReachTheirOwnMethods(t *testing.T) {
	c := &modeController{}
	base := startControlServer(t, c, Options{})

	do(t, "POST", base+"/api/say", "", `{"text":"how is it going?","project":"shop","mode":"talk"}`, false, nil)
	_, body := do(t, "POST", base+"/api/say", "", `{"text":"add a cart","project":"shop","mode":"build"}`, false, nil)

	if len(c.talked) != 1 || c.talked[0] != "shop|how is it going?" {
		t.Errorf("talk got %v", c.talked)
	}
	if len(c.built) != 1 || c.built[0] != "shop|add a cart" || !strings.Contains(body, `"goal_id":"g-2"`) {
		t.Errorf("build got %v, body %q", c.built, body)
	}
	if len(c.said) != 0 {
		t.Errorf("a line with a mode reached Say: %v", c.said)
	}
}

// An unknown mode is refused, and a controller that cannot take modes refuses
// a moded line instead of guessing (a guess could start a goal).
func TestSayRefusesAModeItCannotHonour(t *testing.T) {
	plain := &stubController{}
	base := startControlServer(t, plain, Options{})
	resp, _ := do(t, "POST", base+"/api/say", "", `{"text":"hi","mode":"talk"}`, false, nil)
	if resp.StatusCode != http.StatusNotImplemented || len(plain.said) != 0 {
		t.Errorf("status %d said %v, want 501 and nothing said", resp.StatusCode, plain.said)
	}

	moded := &modeController{}
	base = startControlServer(t, moded, Options{})
	resp, _ = do(t, "POST", base+"/api/say", "", `{"text":"hi","mode":"shout"}`, false, nil)
	if resp.StatusCode != http.StatusBadRequest || len(moded.talked)+len(moded.built) != 0 {
		t.Errorf("status %d, want 400 and nothing done", resp.StatusCode)
	}
}

// A collaborator may add goals, but the owner's daily budget and the way out of
// a project that fails its own tests are the owner's decisions.
func TestACollaboratorCannotChangeTheBudgetOrRecover(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{Access: tokens{"collab-token": "collaborator"}})

	budget, _ := do(t, "POST", base+"/api/budget", "collab-token", `{"project":"shop","usd":18}`, true, nil)
	recover, _ := do(t, "POST", base+"/api/goals/g-1/recover", "collab-token", `{"choice":"fix"}`, true, nil)
	for name, resp := range map[string]*http.Response{"budget": budget, "recover": recover} {
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("a collaborator's %s got %d, want 403", name, resp.StatusCode)
		}
	}
	if len(c.budgets) != 0 || len(c.recovered) != 0 {
		t.Errorf("owner-only actions reached the controller: budgets %v, recovered %v", c.budgets, c.recovered)
	}
}

// A budget is a few tens of dollars a day. Anything past the cap is a slipped
// keystroke, and catching it here is cheaper than discovering it after a night
// of running.
func TestBudgetRefusesAnAmountThatMustBeATypo(t *testing.T) {
	c := &stubController{}
	base := startControlServer(t, c, Options{})

	resp, body := do(t, "POST", base+"/api/budget", "", `{"project":"shop","usd":5000}`, false, nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "typo") {
		t.Errorf("a $5000 budget: %d %q, want 400 naming the typo", resp.StatusCode, body)
	}
	if len(c.budgets) != 0 {
		t.Errorf("the rejected budget reached the controller: %v", c.budgets)
	}

	atCap, _ := do(t, "POST", base+"/api/budget", "", `{"project":"shop","usd":1000}`, false, nil)
	if atCap.StatusCode != http.StatusOK {
		t.Errorf("a budget at the cap: %d, want 200", atCap.StatusCode)
	}
}
