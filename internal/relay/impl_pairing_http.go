package relay

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// The two pairing addresses on a relay:
//
//	POST /pair          a computer swaps an invite token for a code
//	                    (same room secret and registration key as /connect)
//	POST /pair/redeem   a visitor swaps the code for the dashboard's address
const (
	pairPath    = "/pair"
	redeemPath  = "/pair/redeem"
	maxPairBody = 4 << 10
)

var codePattern = regexp.MustCompile(`^[0-9]{6}$`)

type pairRequest struct {
	Token      string `json:"token"`
	TTLSeconds int    `json:"ttl_seconds,omitempty"`
}

type pairReply struct {
	Code      string `json:"code"`
	ExpiresIn int    `json:"expires_in"` // seconds
}

type redeemRequest struct {
	Code string `json:"code"`
}

type redeemReply struct {
	URL string `json:"url"`
}

// secretFrom checks the room secret and the registration key, the same way a
// computer is checked when it opens its room. It writes the refusal itself.
func (s *server) secretFrom(w http.ResponseWriter, r *http.Request) (string, bool) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(strings.TrimSpace(secret)) < 32 {
		http.Error(w, "a room secret is required", http.StatusUnauthorized)
		return "", false
	}
	if want := s.opts.RegisterKey; want != "" &&
		subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Atrui-Relay-Key")), []byte(want)) != 1 {
		http.Error(w, "this relay needs a registration key", http.StatusForbidden)
		return "", false
	}
	return strings.TrimSpace(secret), true
}

func (s *server) handlePair(w http.ResponseWriter, r *http.Request) {
	secret, ok := s.secretFrom(w, r)
	if !ok {
		return
	}
	var req pairRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairBody)).Decode(&req) != nil || req.Token == "" {
		http.Error(w, "send the invite token as JSON", http.StatusBadRequest)
		return
	}
	code, expiresIn, err := s.codes.create(RoomID(secret), req.Token, time.Duration(req.TTLSeconds)*time.Second)
	if err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	writeJSON(w, http.StatusOK, pairReply{Code: code, ExpiresIn: int(expiresIn.Seconds())})
}

func (s *server) handleRedeem(w http.ResponseWriter, r *http.Request) {
	var req redeemRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPairBody)).Decode(&req) != nil {
		http.Error(w, "send the code as JSON", http.StatusBadRequest)
		return
	}
	code := strings.NewReplacer(" ", "", "-", "").Replace(req.Code)
	if !codePattern.MatchString(code) {
		http.Error(w, errBadCode.Error(), http.StatusNotFound)
		return
	}
	room, token, err := s.codes.redeem(code, s.visitorOf(r))
	switch {
	case errors.Is(err, errTooManyTry):
		w.Header().Set("Retry-After", "60")
		http.Error(w, err.Error(), http.StatusTooManyRequests)
	case err != nil:
		http.Error(w, err.Error(), http.StatusNotFound)
	default:
		// The dashboard takes the token from ?token= and keeps it in a cookie.
		writeJSON(w, http.StatusOK, redeemReply{URL: s.publicAddress(r, room) + "?token=" + url.QueryEscape(token)})
	}
}

// visitorOf names who is asking, for the limit on wrong codes.
//
// X-Forwarded-For is only believed on a relay that was told it sits behind a
// proxy the owner controls: on a relay reached directly, that header is just
// something the caller typed, and honouring it would let one guesser appear as
// a new visitor for every try. Behind a real proxy the last entry is the one
// the proxy itself added.
func (s *server) visitorOf(r *http.Request) string {
	if s.opts.TrustProxy {
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			parts := strings.Split(fwd, ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
				return last
			}
		}
	}
	return hostOnly(r.RemoteAddr)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// pair is the computer's side: ask the relay for a code.
func pair(ctx context.Context, cfg Config, token string, ttl time.Duration) (Pairing, error) {
	base, err := url.Parse(cfg.URL)
	if err != nil || base.Host == "" {
		return Pairing{}, fmt.Errorf("relay: %q is not a web address (try https://app.atrui.tech)", cfg.URL)
	}
	if len(cfg.Secret) < 32 || token == "" {
		return Pairing{}, errors.New("relay: a room secret and an invite are needed to make a code")
	}
	body, _ := json.Marshal(pairRequest{Token: token, TTLSeconds: int(ttl.Seconds())})
	base.Path = strings.TrimRight(base.Path, "/") + pairPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), bytes.NewReader(body))
	if err != nil {
		return Pairing{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.Secret)
	if cfg.Key != "" {
		req.Header.Set("X-Atrui-Relay-Key", cfg.Key)
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return Pairing{}, fmt.Errorf("could not reach the relay: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxPairBody))

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return Pairing{}, errors.New("the relay refused the request: check the relay key (ATRUI_RELAY_KEY)")
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return Pairing{}, errors.New("this relay is too old to make codes: update it, or share the long link instead")
	default:
		return Pairing{}, fmt.Errorf("the relay could not make a code (%s): %s", resp.Status, strings.TrimSpace(string(data)))
	}
	var reply pairReply
	if json.Unmarshal(data, &reply) != nil || !codePattern.MatchString(reply.Code) {
		return Pairing{}, errors.New("the relay sent back something that is not a code")
	}
	return Pairing{Code: reply.Code, ExpiresIn: time.Duration(reply.ExpiresIn) * time.Second}, nil
}
