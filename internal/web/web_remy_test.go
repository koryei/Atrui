package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// dispatcher is Actions that can also say which goal a request became.
type dispatcher struct {
	recorder
	mu    sync.Mutex
	count int
	texts []string
}

func (d *dispatcher) DispatchGoal(_ context.Context, text, by string) (DispatchedGoal, error) {
	if strings.Contains(text, "refuse") {
		return DispatchedGoal{}, errors.New("no provider is connected yet")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.count++
	d.texts = append(d.texts, by+": "+text)
	return DispatchedGoal{ID: "g" + string(rune('0'+d.count)), Project: "demo", Title: "Add sign-in"}, nil
}

type threads []ThreadView

func (t threads) Status(context.Context) (Status, error) {
	return Status{GeneratedAt: time.Unix(1700000000, 0), Threads: t, Budget: BudgetView{SpentTodayUSD: 1.5, DailyBudgetUSD: 20}}, nil
}

func startRemy(t *testing.T, actions Actions, p StatusProvider) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServerWith(ctx, "127.0.0.1:0", p, Options{
		Access:  tokens{"view-token": "viewer", "collab-token": "collaborator"},
		Actions: actions,
	})
	if err != nil {
		t.Fatal(err)
	}
	return "http://" + srv.Addr()
}

func TestRemyCanDispatchAGoalWithACollaboratorInvite(t *testing.T) {
	d := &dispatcher{}
	base := startRemy(t, d, threads{})

	resp, body := do(t, "POST", base+"/api/v1/remy/dispatch", "collab-token", `{"text":"Add sign-in","project":"demo"}`, true, nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var got map[string]any
	json.Unmarshal([]byte(body), &got)
	if got["goal_id"] != "g1" || got["project"] != "demo" || got["status"] != "planning" {
		t.Errorf("answer = %v", got)
	}
	if len(d.texts) != 1 || d.texts[0] != "Collaborator: @demo Add sign-in" {
		t.Errorf("the dashboard was asked for %v", d.texts)
	}
}

func TestRemyRetriesWithTheSameRequestIdStartOnlyOneGoal(t *testing.T) {
	d := &dispatcher{}
	base := startRemy(t, d, threads{})
	body := `{"text":"Add sign-in","request_id":"utterance-42"}`
	_, first := do(t, "POST", base+"/api/v1/remy/dispatch", "collab-token", body, true, nil)
	_, second := do(t, "POST", base+"/api/v1/remy/dispatch", "collab-token", body, true, nil)
	if first != second || d.count != 1 {
		t.Errorf("goals started: %d; answers %q vs %q", d.count, first, second)
	}
	do(t, "POST", base+"/api/v1/remy/dispatch", "collab-token", `{"text":"Add sign-in","request_id":"utterance-43"}`, true, nil)
	if d.count != 2 {
		t.Errorf("a new request id should start a new goal, got %d", d.count)
	}
}

func TestRemyDispatchNeedsABearerCollaboratorAndJSON(t *testing.T) {
	d := &dispatcher{}
	base := startRemy(t, d, threads{})
	const body = `{"text":"Add sign-in"}`

	cases := []struct {
		name    string
		token   string
		extra   map[string]string
		path    string
		payload string
		want    int
	}{
		{"a look-only invite", "view-token", nil, "", body, http.StatusForbidden},
		{"no invite at all", "", nil, "", body, http.StatusUnauthorized},
		{"a token in the address", "", nil, "?token=collab-token", body, http.StatusUnauthorized},
		{"a cookie only", "", map[string]string{"Cookie": tokenCookie + "=collab-token"}, "", body, http.StatusUnauthorized},
		{"no goal text", "collab-token", nil, "", `{"text":" "}`, http.StatusBadRequest},
		{"a bad project name", "collab-token", nil, "", `{"text":"x","project":"../etc"}`, http.StatusBadRequest},
		{"a refusal", "collab-token", nil, "", `{"text":"refuse"}`, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		if resp, out := do(t, "POST", base+"/api/v1/remy/dispatch"+c.path, c.token, c.payload, true, c.extra); resp.StatusCode != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, resp.StatusCode, out, c.want)
		}
	}
	// Not JSON.
	req, _ := http.NewRequest("POST", base+"/api/v1/remy/dispatch", strings.NewReader("text=x"))
	req.Header.Set("Authorization", "Bearer collab-token")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("a form post got %d", resp.StatusCode)
	}
	if d.count != 0 {
		t.Errorf("%d goals started by refused requests", d.count)
	}
}

func TestRemyDispatchIsOffWhenTheActionsCannotSayWhichGoal(t *testing.T) {
	base := startRemy(t, &recorder{}, threads{})
	if resp, _ := do(t, "POST", base+"/api/v1/remy/dispatch", "collab-token", `{"text":"x"}`, true, nil); resp.StatusCode != http.StatusNotImplemented {
		t.Errorf("got %d", resp.StatusCode)
	}
}

func TestTheDigestReadsGoalsInPlainEnglishForAnyInvite(t *testing.T) {
	base := startRemy(t, &dispatcher{}, threads{
		{ID: "g1", Title: "Add sign-in", Project: "demo", State: "working", Author: "Sam", Tasks: []TaskView{
			{ID: "a", Title: "Form", State: "done", Commit: "abc1234"}, {ID: "b", Title: "API", State: "working"}, {ID: "c", Title: "Tests", State: "waiting"}}},
		{ID: "g0", Title: "Fix the footer", Project: "demo", State: "done", PreviewURL: "https://p.example/x", Tasks: []TaskView{{ID: "d", Title: "CSS", State: "done"}}},
	})

	resp, body := do(t, "GET", base+"/api/v1/remy/digest?goal=g1", "view-token", "", true, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var one DigestView
	json.Unmarshal([]byte(body), &one)
	if one.Goal == nil || one.Goal.Progress.Done != 1 || one.Goal.Progress.Working != 1 || one.Goal.Progress.Waiting != 1 || one.Goal.Progress.Total != 3 {
		t.Fatalf("goal = %+v", one.Goal)
	}
	if !strings.Contains(one.Summary, "“Add sign-in” is in progress: 1 of 3 tasks are done, 1 being worked on now, 1 waiting.") {
		t.Errorf("summary = %q", one.Summary)
	}
	if one.Speech != "Add sign-in is 1 of 3 tasks done." || len(one.Goal.Commits) != 1 {
		t.Errorf("speech = %q, commits = %v", one.Speech, one.Goal.Commits)
	}

	_, overview := do(t, "GET", base+"/api/v1/remy/digest", "view-token", "", true, nil)
	var all DigestView
	json.Unmarshal([]byte(overview), &all)
	if len(all.Goals) != 2 || !strings.Contains(all.Summary, "2 goals: 1 in progress, 1 finished. Spent $1.50 today of $20.00.") {
		t.Errorf("overview = %q (%d goals)", all.Summary, len(all.Goals))
	}
	if strings.Contains(all.Speech, "https://") {
		t.Errorf("speech must not carry links: %q", all.Speech)
	}
	_, finished := do(t, "GET", base+"/api/v1/remy/digest?goal=g0", "view-token", "", true, nil)
	if !strings.Contains(finished, "You can try it at https://p.example/x.") {
		t.Errorf("a finished goal should mention its preview: %s", finished)
	}
}

func TestTheDigestFiltersByProjectAndRefusesStrangersAndBadInput(t *testing.T) {
	base := startRemy(t, &dispatcher{}, threads{{ID: "g1", Title: "A", Project: "one", State: "done"}, {ID: "g2", Title: "B", Project: "two", State: "done"}})
	_, body := do(t, "GET", base+"/api/v1/remy/digest?project=two", "view-token", "", true, nil)
	var v DigestView
	json.Unmarshal([]byte(body), &v)
	if len(v.Goals) != 1 || v.Goals[0].ID != "g2" {
		t.Errorf("goals = %+v", v.Goals)
	}
	for url, want := range map[string]int{
		"/api/v1/remy/digest?goal=nope":       http.StatusNotFound,
		"/api/v1/remy/digest?project=../../x": http.StatusBadRequest,
	} {
		if resp, _ := do(t, "GET", base+url, "view-token", "", true, nil); resp.StatusCode != want {
			t.Errorf("%s: %d, want %d", url, resp.StatusCode, want)
		}
	}
	if resp, _ := do(t, "GET", base+"/api/v1/remy/digest", "", "", true, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a stranger got %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", base+"/api/v1/remy/digest?token=view-token", "", "", true, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("a token in the address got %d", resp.StatusCode)
	}
}

func TestTheOwnerOnThisComputerNeedsNoHeader(t *testing.T) {
	base := startRemy(t, &dispatcher{}, threads{})
	if resp, _ := do(t, "GET", base+"/api/v1/remy/digest", "", "", false, nil); resp.StatusCode != http.StatusOK {
		t.Errorf("the owner got %d", resp.StatusCode)
	}
}
