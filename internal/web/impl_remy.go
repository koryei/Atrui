package web

import (
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The two endpoints for Remy.plus (a voice assistant) and any similar helper:
//
//	POST /api/v1/remy/dispatch   start a goal and learn its id
//	GET  /api/v1/remy/digest     read the state of the work in plain English
//
// They use the same invites as the dashboard. A caller sends its invite as
// "Authorization: Bearer <token>"; a link token in the address or a cookie is
// not accepted here, so a browser can never be tricked into calling them. A
// look-only invite may read the digest; adding a goal needs a collaborator
// invite (or the owner, on this computer).

var projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// remyAllowed checks the caller's role and how it identified itself.
// needSubmit is true for dispatch.
func remyAllowed(w http.ResponseWriter, r *http.Request, needSubmit bool) bool {
	role := roleOf(r.Context())
	bearer := strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case !bearer && role != roleOwner:
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "send your invite as an Authorization: Bearer header"})
	case needSubmit && !role.canSubmit():
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this invite can look but not add goals; make one with: atrui share --collaborator"})
	default:
		return true
	}
	return false
}

func serveRemyDispatch(w http.ResponseWriter, r *http.Request, actions Actions, seen *dispatchMemory) {
	dispatcher, ok := actions.(Dispatcher)
	if !ok {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "this dashboard cannot take goals"})
		return
	}
	if !remyAllowed(w, r, true) {
		return
	}
	if !sameOriginJSON(r) {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "send JSON with Content-Type: application/json"})
		return
	}
	var body struct {
		Text      string `json:"text"`
		Project   string `json:"project"`
		RequestID string `json:"request_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*maxGoalBytes)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"text": "what you want built"}`})
		return
	}
	text := strings.TrimSpace(body.Text)
	switch {
	case text == "" || len(text) > maxGoalBytes:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "write what you want built, in up to 4000 characters"})
		return
	case body.Project != "" && !projectName.MatchString(body.Project):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that is not a project name"})
		return
	case len(body.RequestID) > 128:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id is too long"})
		return
	}
	if body.Project != "" {
		text = "@" + body.Project + " " + text
	}

	// A voice assistant may retry a request it never heard an answer to. The
	// same request_id from the same caller returns the first answer instead of
	// starting the goal twice.
	who := identityOf(r.Context())
	key := who.ID + "|" + body.RequestID
	if body.RequestID != "" {
		if answer, ok := seen.recall(key); ok {
			writeJSON(w, http.StatusAccepted, answer)
			return
		}
	}
	goal, err := dispatcher.DispatchGoal(r.Context(), text, byLine(r.Context()))
	if err != nil {
		log.Printf("remy dispatch refused: %v", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	answer := map[string]any{
		"ok": true, "goal_id": goal.ID, "project": goal.Project, "title": goal.Title, "status": "planning",
		"message": "Got it. Atrui is planning “" + goal.Title + "” now.",
	}
	if body.RequestID != "" {
		seen.remember(key, answer)
	}
	writeJSON(w, http.StatusAccepted, answer)
}

func serveRemyDigest(w http.ResponseWriter, r *http.Request, provider StatusProvider) {
	if !remyAllowed(w, r, false) {
		return
	}
	goal, project := r.URL.Query().Get("goal"), r.URL.Query().Get("project")
	if len(goal) > 64 || (project != "" && !projectName.MatchString(project)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "goal or project is not valid"})
		return
	}
	status, err := provider.Status(r.Context())
	if err != nil {
		log.Printf("remy digest failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "status unavailable"})
		return
	}
	if status.GeneratedAt.IsZero() {
		status.GeneratedAt = time.Now()
	}
	view, found := buildDigest(status, goal, project)
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "there is no such goal"})
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// dispatchMemory remembers recent dispatch answers by request id, for a while,
// and never more than a few hundred.
type dispatchMemory struct {
	mu   sync.Mutex
	list map[string]remembered
	now  func() time.Time
}

type remembered struct {
	until  time.Time
	answer map[string]any
}

const (
	dispatchMemoryFor = 10 * time.Minute
	dispatchMemoryMax = 500
)

func newDispatchMemory(now func() time.Time) *dispatchMemory {
	return &dispatchMemory{list: map[string]remembered{}, now: now}
}

func (m *dispatchMemory) recall(key string) (map[string]any, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.list[key]
	if !ok || m.now().After(r.until) {
		delete(m.list, key)
		return nil, false
	}
	return r.answer, true
}

func (m *dispatchMemory) remember(key string, answer map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.list) >= dispatchMemoryMax {
		for k, r := range m.list { // drop what has expired; if nothing has, start over
			if m.now().After(r.until) {
				delete(m.list, k)
			}
		}
		if len(m.list) >= dispatchMemoryMax {
			m.list = map[string]remembered{}
		}
	}
	m.list[key] = remembered{until: m.now().Add(dispatchMemoryFor), answer: answer}
}
