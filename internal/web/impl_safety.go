package web

import (
	"errors"
	"log"
	"net/http"
)

// serveSafety answers the one-tap controls: POST /api/goals/{id}/rollback and
// /ship. They change the project, so they are for people who may add goals
// (the owner and collaborators), and the browser must have sent them from the
// dashboard itself.
func serveSafety(w http.ResponseWriter, r *http.Request, safety Safety, ship bool) {
	switch {
	case safety == nil:
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "this dashboard has no safety controls"})
		return
	case !roleOf(r.Context()).canSubmit():
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "your invite lets you look, not change the project"})
		return
	case !sameOriginJSON(r):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this request did not come from the dashboard"})
		return
	}
	id, by := r.PathValue("id"), byLine(r.Context())
	do := safety.RollbackGoal
	if ship {
		do = safety.ShipGoal
	}
	message, err := do(r.Context(), id, by)
	switch {
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "there is no such goal"})
	case err != nil:
		log.Printf("dashboard safety control refused for goal %s: %v", id, err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": message})
	}
}
