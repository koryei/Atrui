package connect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/aws"
)

// checkTimeout bounds one key check, so a wrong address never hangs the wizard.
const checkTimeout = 15 * time.Second

// httpClient never follows redirects: a key must only ever be sent to the
// address the person typed.
var httpClient = &http.Client{
	Timeout:       checkTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func validate(ctx context.Context, kind Kind, address, key string) error {
	p, ok := lookup(kind)
	if !ok {
		return fmt.Errorf("unknown provider %q", kind)
	}
	if p.Program != "" {
		return checkProgram(p)
	}
	if address == "" {
		address = p.DefaultAddress
	}
	if address == "" {
		return errors.New("an address is needed, for example https://openrouter.ai/api/v1")
	}
	base, err := cleanAddress(address)
	if err != nil {
		return err
	}
	key = strings.TrimSpace(key)
	if key == "" && !(kind == Gateway && isLoopbackAddress(base)) {
		return errors.New("the key is empty: paste it again")
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return errors.New("the key contains spaces or line breaks: paste only the key itself")
	}
	req, err := probeRequest(ctx, kind, base, key)
	if err != nil {
		return err
	}
	return interpret(p, address, httpClient.Do, req)
}

// validateConnection checks a whole connection. Bedrock is checked here
// because its credential has more than one part; every other provider is
// checked from its first key alone.
func validateConnection(ctx context.Context, c Connection) error {
	if c.Kind != Bedrock {
		key := ""
		if len(c.Keys) > 0 {
			key = c.Keys[0]
		}
		return validate(ctx, c.Kind, c.Address, key)
	}
	return validateBedrock(ctx, c)
}

// awsRegionPattern keeps the region safe to put in an address.
var awsRegionPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// validateBedrock sends a signed (or bearer) request to the Bedrock runtime
// for a model that does not exist. A wrong credential is refused before the
// model is looked at, so "not found" or "invalid" means the credential works,
// while 401/403 means it does not. The request is free: it never reaches a model.
func validateBedrock(ctx context.Context, c Connection) error {
	if len(c.Keys) != 1 || strings.TrimSpace(c.Keys[0]) == "" {
		return errors.New("the AWS access key id (or Bedrock API key) is empty: paste it again")
	}
	access := strings.TrimSpace(c.Keys[0])
	secret := strings.TrimSpace(c.Secret)
	session := strings.TrimSpace(c.SessionToken)
	if strings.ContainsAny(access+secret+session, " \t\r\n") {
		return errors.New("the AWS credential contains spaces or line breaks: paste only the value itself")
	}
	region := strings.TrimSpace(c.Region)
	if region == "" {
		region = defaultRegion
	}
	if !awsRegionPattern.MatchString(region) {
		return fmt.Errorf("%q is not an AWS region name, for example us-east-1", region)
	}

	endpoint := "https://bedrock-runtime." + region + ".amazonaws.com"
	if c.Address != "" { // a test stand-in, or a private endpoint
		endpoint = strings.TrimRight(c.Address, "/")
	}
	body := []byte("{}")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/model/atrui-key-check/converse", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		aws.Sign(req, body, region, "bedrock", aws.Credential{AccessKeyID: access, SecretAccessKey: secret, SessionToken: session}, time.Now())
	} else {
		req.Header.Set("Authorization", "Bearer "+access)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w at %s: %v. Check your internet connection", ErrUnreachable, req.URL.Host, shortNetErr(err))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: Amazon Bedrock said %d. Check the access key, the secret key and the region", ErrKeyRejected, resp.StatusCode)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil // rate limited means the credential was recognised
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: Amazon Bedrock answered with an error (%d). Try again in a minute", ErrUnreachable, resp.StatusCode)
	case resp.StatusCode >= 400:
		return nil // a refused model or request: the credential itself was accepted
	}
	return nil
}

// checkProgram makes sure the sign-in program of a subscription is installed.
func checkProgram(p Provider) error {
	if _, err := exec.LookPath(p.Program); err != nil {
		return fmt.Errorf("the %q program is not installed (or not on your PATH), and %s needs it. Install it, then run this again", p.Program, p.Name)
	}
	return nil
}

// probeRequest builds a harmless read-only request that every valid key may
// make and an invalid key cannot.
func probeRequest(ctx context.Context, kind Kind, address, key string) (*http.Request, error) {
	base, err := cleanAddress(address)
	if err != nil {
		return nil, err
	}
	var target string
	switch kind {
	case AgentRun:
		// An agent that does not exist: a valid key gets "not found", a wrong
		// one gets "not allowed".
		target = withV2(base) + "/agents/atrui-key-check"
	default:
		target = base + "/models"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
		if kind == ClaudeKey {
			req.Header.Set("x-api-key", key)
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	}
	return req, nil
}

// cleanAddress checks that an address is a plain web address and drops any
// trailing slash.
func cleanAddress(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%q is not a web address: it should look like https://example.com/v1", raw)
	}
	if u.User != nil {
		return "", errors.New("the address must not contain a password: paste the key separately")
	}
	return raw, nil
}

// isLoopbackAddress reports whether raw points at localhost, 127.0.0.1, or ::1.
func isLoopbackAddress(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func withV2(base string) string {
	if strings.Contains(base, "/v2") {
		return base
	}
	return base + "/v2"
}

// interpret sends the request and turns the answer into plain English.
func interpret(p Provider, address string, do func(*http.Request) (*http.Response, error), req *http.Request) error {
	resp, err := do(req)
	if err != nil {
		return fmt.Errorf("%w at %s: %v. Check the address and your internet connection", ErrUnreachable, req.URL.Host, shortNetErr(err))
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s said %d. Copy the key again from its website; it may also have been deleted or have no access", ErrKeyRejected, p.Name, resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound && p.Kind != AgentRun:
		// A server that does not list models still counts as reachable; the
		// first real request will tell more.
		return nil
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return fmt.Errorf("%s redirected the request, so the address is probably wrong. Try the address from its documentation", req.URL.Host)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil // rate limited means the key was recognised
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: %s answered with an error (%d). Try again in a minute", ErrUnreachable, req.URL.Host, resp.StatusCode)
	case resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound:
		return fmt.Errorf("%s answered %d, which Atrui does not understand. Check the address", req.URL.Host, resp.StatusCode)
	}
	return nil
}

// shortNetErr trims a network error to its useful ending.
func shortNetErr(err error) string {
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 && i+2 < len(msg) {
		return msg[i+2:]
	}
	return msg
}
