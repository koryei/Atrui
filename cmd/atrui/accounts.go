package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// This file connects API accounts (the pool package) to the gateway agent (the
// harness package). The two packages do not know each other; everything that
// links them lives here.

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

// accountCredentials is what a gateway run needs to reach an account.
type accountCredentials struct {
	Endpoint string
	Model    string
	APIKey   string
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
	key := os.Getenv(account.APIKeyEnv)
	if key == "" {
		return accountCredentials{}, fmt.Errorf("account %s: environment variable %s is not set", account.ID, account.APIKeyEnv)
	}
	return accountCredentials{Endpoint: endpoint, Model: name, APIKey: key}, nil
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
