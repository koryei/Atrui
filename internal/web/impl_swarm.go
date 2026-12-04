package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	// swarmCoalesce merges a burst of changes into one push, so a busy swarm
	// does not flood the browser.
	swarmCoalesce = 150 * time.Millisecond
	// swarmHeartbeat keeps an idle connection open through proxies. The page
	// also uses it to refresh elapsed times.
	swarmHeartbeat = 10 * time.Second
)

// serveSwarm streams the swarm to the browser as server-sent events: the whole
// view once on connecting, then again after every change. Sending the whole
// view each time keeps the page simple and means a dropped message is harmless
// (the browser reconnects by itself and gets the current picture).
//
// Viewers and collaborators may watch, as on the rest of the page. stop ends
// the stream when the server shuts down, which a plain request would not.
func serveSwarm(w http.ResponseWriter, r *http.Request, feed SwarmFeed, stop <-chan struct{}) {
	if feed == nil {
		http.Error(w, "the live swarm is not available", http.StatusNotFound)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported here", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // do not let a proxy hold the stream back

	changes, unwatch := feed.Watch()
	defer unwatch()

	send := func() bool {
		data, err := json.Marshal(feed.Swarm())
		if err != nil {
			return false
		}
		_, err = fmt.Fprintf(w, "event: swarm\ndata: %s\n\n", data)
		flusher.Flush()
		return err == nil
	}
	if !send() {
		return
	}

	heartbeat := time.NewTicker(swarmHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-stop:
			return
		case <-changes:
			// Wait a moment for more changes to arrive, then send once.
			select {
			case <-time.After(swarmCoalesce):
			case <-r.Context().Done():
				return
			case <-stop:
				return
			}
			if !send() {
				return
			}
		case <-heartbeat.C:
			if !send() { // also refreshes the elapsed times on the page
				return
			}
		}
	}
}
