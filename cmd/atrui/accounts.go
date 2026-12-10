package main

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// This file connects API accounts (the pool package) to the agents that use
// them (the harness package): the built-in gateway for OpenAI-compatible
// servers, and the AgentRun adapter for AgentRun Cloud. The two packages do not
// know each other; everything that links them lives here.

var placeholder = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv fills ${NAME} placeholders from the environment. It fails, naming
// the variable, when one is not set, so a missing address is found at once
// rather than turning into a confusing network error.
func expandEnv(raw string) (string, error) {
	var missing []string
	out := placeholder.ReplaceAllStringFunc(raw, func(match string) string {
		name := placeholder.FindStringSubmatch(match)[1]
		value := os.Getenv(name)
		if value == "" {
			missing = append(missing, name)
		}
		return value
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("environment variable %s is not set", strings.Join(missing, ", "))
	}
	return out, nil
}

// agentForProvider returns the harness adapter matching a pool provider type.
func agentForProvider(provider pool.ProviderType) harness.Agent {
	switch provider {
	case pool.ProviderAgentRun:
		return harness.AgentAgentRun
	case pool.ProviderAnthropic:
		return harness.AgentAnthropic
	case pool.ProviderBedrock:
		return harness.AgentBedrock
	default:
		return harness.AgentGateway
	}
}

// attachQuestionMeter configures the adapter and meter for a single-question call.
func attachQuestionMeter(q *harness.Question, account pool.Account, ticketID string, tier pool.Tier, ledger pool.Ledger) {
	q.Agent = agentForProvider(account.ProviderType)
	if account.ProviderType == pool.ProviderAgentRun {
		q.RunMeter = ledgerRunMeter{ledger: ledger, accountID: account.ID, ticketID: ticketID, tier: tier}
		return
	}
	q.Meter = ledgerMeter{ledger: ledger, accountID: account.ID, ticketID: ticketID, tier: tier}
}

// accountCredentials is what a run needs to reach an account, whichever kind
// it is (an OpenAI-compatible server, Amazon Bedrock or AgentRun Cloud).
type accountCredentials struct {
	Endpoint string
	Model    string
	APIKey   string
	// SecretKey and SessionToken are the rest of an AWS credential (Bedrock);
	// both are empty for every other provider.
	SecretKey    string
	SessionToken string
}

// credentialsFor resolves an account's address, model and key from the
// environment for one tier.
func credentialsFor(account pool.Account, tier pool.Tier) (accountCredentials, error) {
	model, ok := account.Tiers[tier]
	if !ok {
		return accountCredentials{}, fmt.Errorf("account %s does not serve %s", account.ID, tier)
	}
	endpoint, err := expandEnv(account.BaseURL)
	if err != nil {
		return accountCredentials{}, fmt.Errorf("account %s base_url: %w", account.ID, err)
	}
	name, err := expandEnv(model.Model)
	if err != nil {
		return accountCredentials{}, fmt.Errorf("account %s model: %w", account.ID, err)
	}
	var key string
	if !isKeylessLoopback(account, endpoint) {
		key = os.Getenv(account.APIKeyEnv)
		if key == "" {
			return accountCredentials{}, fmt.Errorf("account %s: environment variable %s is not set", account.ID, account.APIKeyEnv)
		}
	}
	creds := accountCredentials{Endpoint: endpoint, Model: name, APIKey: key}
	if account.SecretKeyEnv != "" {
		creds.SecretKey = os.Getenv(account.SecretKeyEnv)
	}
	if account.SessionTokenEnv != "" {
		creds.SessionToken = os.Getenv(account.SessionTokenEnv)
	}
	return creds, nil
}

func isKeylessLoopback(a pool.Account, endpoint string) bool {
	if a.ProviderType != pool.ProviderOpenAICompatible || strings.TrimSpace(a.APIKeyEnv) != "" {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(endpoint))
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

// checkAccountsReady makes sure every account can be reached before work
// starts, and reports every problem at once instead of one per attempt.
func checkAccountsReady(accounts []pool.Account) error {
	var problems []string
	for _, account := range accounts {
		for tier := range account.Tiers {
			if _, err := credentialsFor(account, tier); err != nil {
				problems = append(problems, err.Error())
				break // one problem per account is enough
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("API accounts are not ready (copy .env.example to .env and fill it in):\n  - %s", strings.Join(problems, "\n  - "))
}

// hasPlaceholderKey is true for an account that has no usable key yet: its
// variable is missing from .env, empty, or still the "REPLACE_WITH_..." text
// copied from .env.example. Such an account cannot work, so `atrui start`
// leaves it out instead of refusing to start. This lets someone with two keys
// run on two accounts while the shipped roster lists ten.
func hasPlaceholderKey(a pool.Account) bool {
	endpoint := a.BaseURL
	if expanded, err := expandEnv(a.BaseURL); err == nil {
		endpoint = expanded
	}
	if isKeylessLoopback(a, endpoint) {
		return false
	}
	key := strings.TrimSpace(os.Getenv(a.APIKeyEnv))
	return key == "" || strings.HasPrefix(key, "REPLACE_WITH")
}

// placeholderWarnings explains why each left-out account is not being used.
func placeholderWarnings(skipped []pool.Account) []string {
	var out []string
	for _, a := range skipped {
		why := "is still the placeholder in .env"
		if strings.TrimSpace(os.Getenv(a.APIKeyEnv)) == "" {
			why = "is not set in .env"
		}
		out = append(out, fmt.Sprintf("%s %s, so %s is left out until you add a real key", a.APIKeyEnv, why, a.ID))
	}
	sort.Strings(out)
	return out
}

// errNoAccountKeys is the one message shown when the roster lists accounts
// but none of them has a key, so there is nothing to run on.
func errNoAccountKeys(skipped []pool.Account) error {
	return fmt.Errorf("no account has an API key yet. Put at least one real key in .env (for example AGENTRUN_KEY_1=...), then run atrui again.\n  - %s",
		strings.Join(placeholderWarnings(skipped), "\n  - "))
}

// defaultMaxWorkers is the most tickets run at once by default: a "burst wave"
// across the accounts. Tests are limited separately (see testGate), so more
// workers than test places is fine: workers mostly wait for the AI service.
const defaultMaxWorkers = 24

// autoWorkers is how many tickets to run at once when --workers is not given:
// one per request slot across all API accounts, but never more than
// defaultMaxWorkers, or 2 for command-line seats.
func autoWorkers(accounts []pool.Account) int {
	slots := 0
	for _, a := range accounts {
		slots += a.MaxConcurrent
	}
	if slots == 0 {
		return 2
	}
	return min(slots, defaultMaxWorkers)
}

// ledgerMeter is the harness.Meter for one account's run. It pays for each
// request through the pool's ledger, which is where the ceilings are enforced.
type ledgerMeter struct {
	ledger    pool.Ledger
	accountID string
	ticketID  string
	tier      pool.Tier
}

func (m ledgerMeter) Reserve(promptTokens, maxCompletionTokens int) (harness.Reservation, error) {
	reservation, err := m.ledger.Reserve(m.accountID, m.ticketID, m.tier, promptTokens, maxCompletionTokens)
	if errors.Is(err, pool.ErrBudgetExhausted) {
		return nil, harness.ErrBudgetExhausted
	}
	if err != nil {
		return nil, err
	}
	return meterReservation{reservation}, nil
}

// meterReservation translates between the two packages' usage types.
type meterReservation struct{ pool.Reservation }

func (r meterReservation) Settle(u harness.Usage) (float64, error) {
	return r.Reservation.Settle(pool.Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CachedTokens: u.CachedTokens})
}

// ledgerRunMeter is the harness.RunMeter for one account's AgentRun run. A
// whole run is paid for in one step: the ledger sets aside the run's spending
// cap (up to what was asked, or whatever room is left), and the real cost is
// booked when the run ends.
type ledgerRunMeter struct {
	ledger    pool.Ledger
	accountID string
	ticketID  string
	tier      pool.Tier
}

func (m ledgerRunMeter) ReserveRun(wantUSD, leastUSD float64) (harness.RunReservation, error) {
	reservation, err := m.ledger.ReserveRun(m.accountID, m.ticketID, m.tier, wantUSD, leastUSD)
	if errors.Is(err, pool.ErrBudgetExhausted) {
		return nil, harness.ErrBudgetExhausted
	}
	if err != nil {
		return nil, err
	}
	return runReservation{reservation}, nil
}

// runReservation translates between the two packages' reservation types.
type runReservation struct{ pool.Reservation }

func (r runReservation) Park(ref string, u harness.Usage) error {
	return r.Reservation.Park(ref, pool.Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CachedTokens: u.CachedTokens})
}

func (r runReservation) SettleRun(costUSD float64, u harness.Usage) (float64, error) {
	return r.Reservation.SettleUSD(costUSD, pool.Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CachedTokens: u.CachedTokens})
}
