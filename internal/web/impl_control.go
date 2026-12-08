package web

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
)

// The control API: the actions the app's buttons and prompt bar call. Every
// handler follows the same shape the goal form already uses, so a viewer, a
// foreign website and a bad body are refused the same way whichever button was
// pressed.

// guardAction is that shared preamble. It reports whether the request may go
// on, and has already written the answer when it may not.
func guardAction(w http.ResponseWriter, r *http.Request, has bool) bool {
	switch {
	case !has:
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "this dashboard cannot do that"})
		return false
	case !roleOf(r.Context()).canSubmit():
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your invite lets you look, not change the work"})
		return false
	case !sameOriginJSON(r):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this request did not come from the dashboard"})
		return false
	}
	return true
}

// answerChoices are the three ways out of a goal that is waiting for a person.
var answerChoices = map[string]bool{"retry": true, "skip": true, "cancel": true}

// answerGoal carries out POST /api/goals/{id}/answer.
func answerGoal(w http.ResponseWriter, r *http.Request, c Controller) {
	if !guardAction(w, r, c != nil) {
		return
	}
	var body struct {
		Choice string `json:"choice"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"choice": "retry", "skip" or "cancel"}`})
		return
	}
	choice := strings.TrimSpace(body.Choice)
	if !answerChoices[choice] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `"` + choice + `" is not a choice; use retry, skip or cancel`})
		return
	}
	message, err := c.Answer(r.Context(), r.PathValue("id"), choice, byLine(r.Context()))
	writeActionResult(w, message, err)
}

// writeActionResult turns what a controller did into an HTTP answer. A goal
// that moved on is a conflict (409), not a bad request: the request was fine,
// the world changed.
func writeActionResult(w http.ResponseWriter, message string, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "there is no such goal"})
	case errors.Is(err, ErrGoalMovedOn):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "that goal has already moved on; look at what it is doing now"})
	case err != nil:
		log.Printf("dashboard action refused: %v", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": message})
	}
}

// steerActions are the five things a person can do to work in progress.
var steerActions = map[string]bool{"pause": true, "resume": true, "retry": true, "skip": true, "cancel": true}

// steerGoal carries out POST /api/goals/{id}/steer. Task is optional: without
// it the daemon picks the task in the person's way.
func steerGoal(w http.ResponseWriter, r *http.Request, c Controller) {
	if !guardAction(w, r, c != nil) {
		return
	}
	var body struct {
		Action string `json:"action"`
		Task   string `json:"task"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"action": "pause|resume|retry|skip|cancel", "task": "optional"}`})
		return
	}
	action := strings.TrimSpace(body.Action)
	if !steerActions[action] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `"` + action + `" is not an action; use pause, resume, retry, skip or cancel`})
		return
	}
	message, err := c.Steer(r.Context(), r.PathValue("id"), action, strings.TrimSpace(body.Task), byLine(r.Context()))
	writeActionResult(w, message, err)
}

// sayToOrchestrator carries out POST /api/say: one typed line, answered by the
// same conversation the terminal has. The answer is passed through verbatim;
// internal/chat already writes it for a person.
func sayToOrchestrator(w http.ResponseWriter, r *http.Request, c Controller) {
	if !guardAction(w, r, c != nil) {
		return
	}
	var body struct {
		Text    string `json:"text"`
		Project string `json:"project"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*maxGoalBytes)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"text": "what you want to say"}`})
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" || len(text) > maxGoalBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "write something to say, in up to 4000 characters"})
		return
	}
	result, err := c.Say(r.Context(), strings.TrimSpace(body.Project), text, byLine(r.Context()))
	if err != nil {
		writeActionResult(w, "", err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// recoverChoices are the two ways out of a goal whose project already fails
// its own tests: fix them first, or use the quicker build check.
var recoverChoices = map[string]bool{"fix": true, "build": true}

// recoverGoal carries out POST /api/goals/{id}/recover.
func recoverGoal(w http.ResponseWriter, r *http.Request, c Controller) {
	if !guardAction(w, r, c != nil) {
		return
	}
	var body struct {
		Choice string `json:"choice"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"choice": "fix" or "build"}`})
		return
	}
	choice := strings.TrimSpace(body.Choice)
	if !recoverChoices[choice] {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `"` + choice + `" is not a choice; use fix or build`})
		return
	}
	message, err := c.Recover(r.Context(), r.PathValue("id"), choice, byLine(r.Context()))
	writeActionResult(w, message, err)
}

// setBudget carries out POST /api/budget: a project's daily limit, in dollars.
func setBudget(w http.ResponseWriter, r *http.Request, c Controller) {
	if !guardAction(w, r, c != nil) {
		return
	}
	var body struct {
		Project string   `json:"project"`
		USD     *float64 `json:"usd"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"project": "name", "usd": 18}`})
		return
	}
	project := strings.TrimSpace(body.Project)
	switch {
	case project == "":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name the project whose budget you mean"})
		return
	case body.USD == nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send a dollar amount in usd"})
		return
	case *body.USD < 0:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a daily budget cannot be negative"})
		return
	}
	message, err := c.SetBudget(r.Context(), project, *body.USD, byLine(r.Context()))
	writeActionResult(w, message, err)
}

// serveFiles answers GET /api/files?project=name with the files a prompt bar
// may complete. It is a read, so anyone who may look may list.
func serveFiles(w http.ResponseWriter, r *http.Request, actions Actions) {
	lister, canList := actions.(FileLister)
	if actions == nil || !canList {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "this dashboard cannot list files"})
		return
	}
	files, err := lister.ProjectFiles(r.Context(), r.URL.Query().Get("project"))
	if err != nil {
		// A look-only visitor may list, so the detail stays in the log.
		log.Printf("dashboard file listing failed: %v", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "the project's files could not be listed"})
		return
	}
	if files == nil {
		files = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}
