package relay

import (
	"net/http"
	"testing"
)

// A header named in Connection is hop-by-hop too, and must not cross.
func TestConnectionListedHeadersAreNotForwarded(t *testing.T) {
	h := http.Header{}
	h.Set("Connection", "X-Accel-Buffering, keep-alive")
	h.Set("X-Accel-Buffering", "no")
	h.Set("Content-Type", "text/event-stream")

	stripHopByHop(h)

	if h.Get("X-Accel-Buffering") != "" || h.Get("Connection") != "" {
		t.Errorf("hop-by-hop headers survived: %v", h)
	}
	if h.Get("Content-Type") != "text/event-stream" {
		t.Errorf("an end-to-end header was dropped: %v", h)
	}
}
