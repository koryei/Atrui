package web

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
)

const (
	// streamCoalesce merges a burst of changes into one frame, so a busy
	// daemon does not push a status per event.
	streamCoalesce = 250 * time.Millisecond
	// streamHeartbeat keeps an idle connection open through proxies that
	// close a quiet one.
	streamHeartbeat = 20 * time.Second
)

// serveStream pushes the whole status to the browser as server-sent events:
// one frame on connecting, then one after each change. Sending the whole
// picture every time (never a delta) is what makes a reconnect self-healing:
// whatever was missed, the next frame is complete.
//
// Anyone who may look at the dashboard may watch. stop ends the stream when
// the server shuts down, which a plain request would not.
func serveStream(w http.ResponseWriter, r *http.Request, provider StatusProvider, feed StatusFeed, stop <-chan struct{}) {
	if feed == nil {
		http.Error(w, "the live stream is not available", http.StatusNotFound)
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
		status, err := provider.Status(r.Context())
		if err != nil {
			log.Printf("dashboard stream status failed: %v", err)
			return false
		}
		if status.GeneratedAt.IsZero() {
			status.GeneratedAt = time.Now()
		}
		data, err := json.Marshal(status)
		if err != nil {
			// A stream that closes for no visible reason is the worst kind of
			// bug to chase; say why in the log before giving up.
			log.Printf("dashboard stream could not encode the status: %v", err)
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !send() {
		return
	}

	heartbeat := time.NewTicker(streamHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-stop:
			return
		case _, ok := <-changes:
			if !ok {
				// The feed closed its channel: nothing more will ever come.
				return
			}
			// Wait out a short window and swallow every change inside it, so a
			// burst of events is one frame rather than one frame each.
			timer := time.NewTimer(streamCoalesce)
			waiting := true
			for waiting {
				select {
				case _, ok := <-changes: // another change in the same window
					if !ok {
						timer.Stop()
						return
					}
				case <-timer.C:
					waiting = false
				case <-r.Context().Done():
					timer.Stop()
					return
				case <-stop:
					timer.Stop()
					return
				}
			}
			if !send() {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
