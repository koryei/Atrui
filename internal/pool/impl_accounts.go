package pool

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

// accountEntry mirrors one item of the `accounts:` list in seats.yaml.
//
// An account that serves a single tier can be written in the short form
// (tier, model, prices). One that serves both tiers, with different models and
// prices for each, uses the long form (tiers:). Both are turned into the same
// Account.Tiers map.
type accountEntry struct {
	ID              string             `yaml:"id"`
	ProviderType    ProviderType       `yaml:"provider_type"`
	BaseURL         string             `yaml:"base_url"`
	APIKeyEnv       string             `yaml:"api_key_env"`
	SecretKeyEnv    string             `yaml:"secret_key_env"`
	SessionTokenEnv string             `yaml:"session_token_env"`
	Tier            Tier               `yaml:"tier"`
	Model           string             `yaml:"model"`
	Prices          *Prices            `yaml:"prices"`
	Tiers           map[Tier]TierModel `yaml:"tiers"`
	Priority        int                `yaml:"priority"`
	MaxConcurrent   int                `yaml:"max_concurrent"`
	DailyBudget     float64            `yaml:"daily_budget_usd"`
	TotalBudget     float64            `yaml:"total_budget_usd"`
}

var (
	envNamePattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	placeholderPattern = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
	// Model names may contain ${NAME} placeholders too, so the real model can
	// be chosen from the environment without editing the roster.
	modelPattern = regexp.MustCompile(`^[A-Za-z0-9._:/${}-]+$`)
)

// validateAccount checks one account and turns it into an Account. The checks
// are strict on purpose: a typo in a budget or a price would otherwise turn
// into real money spent, or a ceiling that does not protect anything.
func validateAccount(e accountEntry) (Account, error) {
	id := strings.TrimSpace(e.ID)
	switch {
	case id == "":
		return Account{}, errors.New("missing id")
	case e.ProviderType != ProviderOpenAICompatible && e.ProviderType != ProviderAgentRun && e.ProviderType != ProviderBedrock && e.ProviderType != ProviderAnthropic:
		return Account{}, fmt.Errorf("%q has unknown provider_type %q (use %q, %q, %q or %q)", id, e.ProviderType, ProviderAgentRun, ProviderOpenAICompatible, ProviderAnthropic, ProviderBedrock)
	case e.APIKeyEnv == "" && e.ProviderType == ProviderOpenAICompatible && isLoopbackURL(e.BaseURL):
		// Local keyless gateways (such as Ollama on localhost) do not need an API key.
	case !envNamePattern.MatchString(e.APIKeyEnv):
		return Account{}, fmt.Errorf("%q needs api_key_env: the NAME of the environment variable holding the key, not the key itself", id)
	}
	for name, value := range map[string]string{"secret_key_env": e.SecretKeyEnv, "session_token_env": e.SessionTokenEnv} {
		if value != "" && !envNamePattern.MatchString(value) {
			return Account{}, fmt.Errorf("%q: %s must be the NAME of an environment variable, not the value itself", id, name)
		}
	}
	if (e.SecretKeyEnv != "" || e.SessionTokenEnv != "") && e.ProviderType != ProviderBedrock {
		return Account{}, fmt.Errorf("%q: secret_key_env and session_token_env are only for %q accounts", id, ProviderBedrock)
	}
	if err := validateBaseURL(e.BaseURL); err != nil {
		return Account{}, fmt.Errorf("%q: %w", id, err)
	}
	tiers, err := accountTiers(e)
	if err != nil {
		return Account{}, fmt.Errorf("%q: %w", id, err)
	}
	if !positive(e.DailyBudget) || !positive(e.TotalBudget) {
		return Account{}, fmt.Errorf("%q needs daily_budget_usd and total_budget_usd greater than zero", id)
	}
	if e.DailyBudget > e.TotalBudget {
		return Account{}, fmt.Errorf("%q: daily_budget_usd (%.2f) is more than total_budget_usd (%.2f)", id, e.DailyBudget, e.TotalBudget)
	}
	if e.MaxConcurrent < 0 {
		return Account{}, fmt.Errorf("%q: max_concurrent cannot be negative", id)
	}
	slots := e.MaxConcurrent
	if slots == 0 {
		slots = 1
	}
	return Account{
		ID: id, ProviderType: e.ProviderType, BaseURL: e.BaseURL, APIKeyEnv: e.APIKeyEnv,
		SecretKeyEnv: e.SecretKeyEnv, SessionTokenEnv: e.SessionTokenEnv,
		Tiers: tiers, Priority: e.Priority, MaxConcurrent: slots,
		DailyBudgetUSD: e.DailyBudget, TotalBudgetUSD: e.TotalBudget,
	}, nil
}

// validateBaseURL accepts an http(s) address, possibly with ${NAME}
// placeholders (or one that is entirely a placeholder), and refuses one with a password in it: secrets belong in the
// environment, not in a file that may be committed.
func validateBaseURL(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("missing base_url")
	}
	if strings.HasPrefix(raw, "${") {
		// The address comes from the environment, so there is nothing to check
		// yet. The gateway checks the real address before using it.
		return nil
	}
	parsed, err := url.Parse(placeholderPattern.ReplaceAllString(raw, "placeholder"))
	switch {
	case err != nil:
		return fmt.Errorf("base_url is not a valid address: %w", err)
	case parsed.Scheme != "http" && parsed.Scheme != "https":
		return fmt.Errorf("base_url must start with http:// or https://, got %q", raw)
	case parsed.Host == "":
		return fmt.Errorf("base_url %q has no host", raw)
	case parsed.User != nil:
		return errors.New("base_url must not contain a user name or password; put the key in the environment variable named by api_key_env")
	}
	return nil
}

// accountTiers merges the short and long forms into one map and validates it.
func accountTiers(e accountEntry) (map[Tier]TierModel, error) {
	tiers := map[Tier]TierModel{}
	short := e.Tier != "" || e.Model != "" || e.Prices != nil
	if short && len(e.Tiers) > 0 {
		return nil, errors.New("use either tier/model/prices or tiers, not both")
	}
	if short {
		if e.Prices == nil {
			return nil, errors.New("missing prices")
		}
		tiers[e.Tier] = TierModel{Model: e.Model, Prices: *e.Prices}
	}
	for tier, tm := range e.Tiers {
		tiers[tier] = tm
	}
	if len(tiers) == 0 {
		return nil, errors.New("serves no tier: set tier, model and prices, or a tiers map")
	}

	for tier, tm := range tiers {
		if tier != TierVolume && tier != TierBrain && tier != TierAstra {
			return nil, fmt.Errorf("unknown tier %q (use %q, %q or %q)", tier, TierVolume, TierBrain, TierAstra)
		}
		if !modelPattern.MatchString(tm.Model) {
			return nil, fmt.Errorf("tier %s has a missing or unsafe model name %q", tier, tm.Model)
		}
		prices, err := checkPrices(tm.Prices)
		if err != nil {
			return nil, fmt.Errorf("tier %s: %w", tier, err)
		}
		tm.Prices = prices
		if err := checkTierBudget(tm.DailyBudgetUSD, e.DailyBudget); err != nil {
			return nil, fmt.Errorf("tier %s: %w", tier, err)
		}
		if err := checkRunCap(tm.RunCapUSD, tm.DailyBudgetUSD, e.DailyBudget); err != nil {
			return nil, fmt.Errorf("tier %s: %w", tier, err)
		}
		tiers[tier] = tm
	}
	return tiers, nil
}

// checkTierBudget validates an optional per-tier daily cap. Zero means "no
// separate cap". A cap above the account's own daily budget could never apply,
// which is almost certainly a typo, so it is refused.
func checkTierBudget(tierDaily, accountDaily float64) error {
	if tierDaily == 0 {
		return nil
	}
	if !positive(tierDaily) {
		return errors.New("daily_budget_usd must be greater than zero (or left out)")
	}
	if tierDaily > accountDaily {
		return fmt.Errorf("daily_budget_usd (%.2f) is more than the account's daily_budget_usd (%.2f)", tierDaily, accountDaily)
	}
	return nil
}

// checkRunCap validates an optional per-run cap. Zero means "not set". A cap
// bigger than the tier's or the account's own day could never be granted, so
// every run would be refused: that is almost certainly a typo.
func checkRunCap(runCap, tierDaily, accountDaily float64) error {
	if runCap == 0 {
		return nil
	}
	if !positive(runCap) {
		return errors.New("run_cap_usd must be greater than zero (or left out)")
	}
	if tierDaily > 0 && runCap > tierDaily {
		return fmt.Errorf("run_cap_usd (%.2f) is more than the tier's daily_budget_usd (%.2f)", runCap, tierDaily)
	}
	if runCap > accountDaily {
		return fmt.Errorf("run_cap_usd (%.2f) is more than the account's daily_budget_usd (%.2f)", runCap, accountDaily)
	}
	return nil
}

// checkPrices requires real input and output prices: with a price of zero the
// spending ceilings could never trigger. A missing cached-input price means
// "no discount", which can only over-count and so is the safe default.
func checkPrices(p Prices) (Prices, error) {
	if !positive(p.InputPerMTok) || !positive(p.OutputPerMTok) {
		return p, errors.New("prices need input_per_mtok and output_per_mtok greater than zero (take them from the provider's price list)")
	}
	if p.CachedInputPerMTok == 0 {
		p.CachedInputPerMTok = p.InputPerMTok
	}
	if !positive(p.CachedInputPerMTok) || p.CachedInputPerMTok > p.InputPerMTok {
		return p, errors.New("cached_input_per_mtok must be above zero and not more than input_per_mtok")
	}
	return p, nil
}

// isLoopbackURL reports whether raw points at localhost, 127.0.0.1, or ::1.
func isLoopbackURL(raw string) bool {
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

// positive is true for finite numbers above zero (so NaN and Inf are refused).
func positive(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
