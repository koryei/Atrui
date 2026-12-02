package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fakeProvider struct {
	status Status
	err    error
}

func (f fakeProvider) Status(context.Context) (Status, error) { return f.status, f.err }

func startTestServer(t *testing.T, p StatusProvider) Server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := StartServer(ctx, "127.0.0.1:0", p)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestStatusEndpointReturnsSnapshot(t *testing.T) {
	srv := startTestServer(t, fakeProvider{status: Status{
		Seats:   []SeatView{{ID: "dev-01", State: "cooldown", CooldownUntil: time.Now().Add(time.Minute)}},
		Tickets: []TicketView{{ID: "T-1", Title: "x", Status: "todo"}},
	}})

	resp, body := get(t, "http://"+srv.Addr()+"/api/status")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var got Status
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("bad JSON %q: %v", body, err)
	}
	if len(got.Seats) != 1 || got.Seats[0].ID != "dev-01" || got.GeneratedAt.IsZero() {
		t.Errorf("snapshot = %+v", got)
	}
}

func TestIndexPageIsServed(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	resp, body := get(t, "http://"+srv.Addr()+"/")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Atrui") {
		t.Errorf("status %d, body %.60q", resp.StatusCode, body)
	}
}

func TestDashboardIsReadOnly(t *testing.T) {
	srv := startTestServer(t, fakeProvider{})
	for _, path := range []string{"/", "/api/status"} {
		resp, err := http.Post("http://"+srv.Addr()+path, "text/plain", strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 405", path, resp.StatusCode)
		}
	}
}

func TestProviderErrorDoesNotLeakDetails(t *testing.T) {
	srv := startTestServer(t, fakeProvider{err: errors.New("secret /home/path detail")})
	resp, body := get(t, "http://"+srv.Addr()+"/api/status")
	if resp.StatusCode != http.StatusInternalServerError || strings.Contains(body, "secret") {
		t.Errorf("status %d, body %q", resp.StatusCode, body)
	}
}

func TestStartServerValidatesAndStops(t *testing.T) {
	if _, err := StartServer(context.Background(), "127.0.0.1:0", nil); err == nil {
		t.Error("nil provider should be rejected")
	}

	srv := startTestServer(t, fakeProvider{})
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := http.Get("http://" + srv.Addr() + "/"); err == nil {
		t.Error("server still answering after Shutdown")
	}
}
