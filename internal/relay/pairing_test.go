package relay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/koryei/atrui/internal/relay"
)

// redeem is what the relay's home page does when someone types a code.
func redeem(t *testing.T, relayURL, code string) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code})
	resp, err := http.Post(relayURL+"/pair/redeem", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestACodeOpensTheDashboardWithTheInvite(t *testing.T) {
	var sawToken string
	rig := newRig(t, relay.Options{}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawToken = r.URL.Query().Get("token")
		io.WriteString(w, "dashboard")
	}))
	rig.connect("")
	cfg := relay.Config{URL: rig.relaySrv.URL, Secret: rig.secret}

	pairing, err := relay.Pair(context.Background(), cfg, "invite-token-xyz", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(pairing.Code) != 6 || pairing.ExpiresIn != relay.PairingTTL {
		t.Fatalf("got %+v", pairing)
	}

	// The visitor may type it with a space in the middle, the way it is shown.
	status, body := redeem(t, rig.relaySrv.URL, pairing.Code[:3]+" "+pairing.Code[3:])
	if status != 200 {
		t.Fatalf("redeem: %d %s", status, body)
	}
	var reply struct{ URL string }
	json.Unmarshal([]byte(body), &reply)
	room := relay.RoomID(rig.secret)
	if !strings.Contains(reply.URL, "/r/"+room+"/") || !strings.HasSuffix(reply.URL, "?token=invite-token-xyz") {
		t.Fatalf("url %q does not lead into the room with the invite", reply.URL)
	}

	// Following that address reaches the dashboard, carrying the invite.
	resp, err := http.Get(strings.Replace(reply.URL, rig.public[:strings.Index(rig.public, "/r/")], rig.relaySrv.URL, 1))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if sawToken != "invite-token-xyz" {
		t.Fatalf("the dashboard saw token %q", sawToken)
	}

	if status, _ := redeem(t, rig.relaySrv.URL, pairing.Code); status != http.StatusNotFound {
		t.Fatalf("a used code answered %d, want 404", status)
	}
}

func TestAWrongCodeSaysSoAndTooManyWrongOnesSlowTheVisitorDown(t *testing.T) {
	rig := newRig(t, relay.Options{}, http.NotFoundHandler())
	for i := range 5 {
		if status, _ := redeem(t, rig.relaySrv.URL, "123456"); status != http.StatusNotFound {
			t.Fatalf("try %d: status %d, want 404", i+1, status)
		}
	}
	if status, _ := redeem(t, rig.relaySrv.URL, "123456"); status != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429 after five wrong codes", status)
	}
	if status, _ := redeem(t, rig.relaySrv.URL, "12ab"); status != http.StatusNotFound {
		t.Fatalf("something that is not a code answered %d, want 404", status)
	}
}

func TestOnlyAComputerWithTheRoomSecretAndKeyCanMakeCodes(t *testing.T) {
	rig := newRig(t, relay.Options{RegisterKey: "let-me-in"}, http.NotFoundHandler())
	good := relay.Config{URL: rig.relaySrv.URL, Secret: rig.secret, Key: "let-me-in"}
	if _, err := relay.Pair(context.Background(), good, "t", time.Minute); err != nil {
		t.Fatalf("with the key: %v", err)
	}
	for name, cfg := range map[string]relay.Config{
		"no key":    {URL: rig.relaySrv.URL, Secret: rig.secret},
		"wrong key": {URL: rig.relaySrv.URL, Secret: rig.secret, Key: "nope"},
	} {
		if _, err := relay.Pair(context.Background(), cfg, "t", time.Minute); err == nil ||
			!strings.Contains(err.Error(), "relay key") {
			t.Errorf("%s: got %v, want a clear message about the relay key", name, err)
		}
	}
}
