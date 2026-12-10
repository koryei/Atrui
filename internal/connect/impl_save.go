package connect

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/koryei/atrui/internal/pool"
)

const (
	rosterFile = "swarm/seats.yaml"
	envFile    = ".env"

	// Spending defaults for a new account, in dollars. They are deliberately
	// modest; the person can raise them in swarm/seats.yaml.
	defaultDailyUSD = 10.0
	totalPerDaily   = 20.0
)

// account is one entry of the roster's "accounts" list, in the order the
// fields read best.
type account struct {
	ID              string                       `yaml:"id"`
	ProviderType    pool.ProviderType            `yaml:"provider_type"`
	BaseURL         string                       `yaml:"base_url"`
	APIKeyEnv       string                       `yaml:"api_key_env"`
	SecretKeyEnv    string                       `yaml:"secret_key_env,omitempty"`
	SessionTokenEnv string                       `yaml:"session_token_env,omitempty"`
	Tiers           map[pool.Tier]pool.TierModel `yaml:"tiers"`
	Priority        int                          `yaml:"priority"`
	MaxConcurrent   int                          `yaml:"max_concurrent"`
	DailyBudget     float64                      `yaml:"daily_budget_usd"`
	TotalBudget     float64                      `yaml:"total_budget_usd"`
}

// seat is one entry of the roster's "seats" list.
type seat struct {
	ID       string        `yaml:"id"`
	Role     pool.Role     `yaml:"role"`
	Provider pool.Provider `yaml:"provider"`
	Home     string        `yaml:"home"`
}

func save(dir string, c Connection) (Saved, error) {
	p, ok := lookup(c.Kind)
	if !ok {
		return Saved{}, fmt.Errorf("unknown provider %q", c.Kind)
	}
	r, err := openRoster(filepath.Join(dir, rosterFile))
	if err != nil {
		return Saved{}, err
	}
	env, err := readEnv(filepath.Join(dir, envFile))
	if err != nil {
		return Saved{}, err
	}

	var (
		saved   Saved
		changes = map[string]string{}
		order   []string
	)
	set := func(name, value string) {
		if _, seen := changes[name]; !seen {
			order = append(order, name)
		}
		changes[name] = value
	}

	switch {
	case !p.UsesKey:
		err = addSeats(r, p, c, &saved)
	case c.Kind == AgentRun:
		err = addAgentRun(r, env, p, c, &saved, set)
	case c.Kind == Bedrock:
		err = addBedrock(r, p, c, &saved, set)
	default:
		err = addGateway(r, p, c, &saved, set)
	}
	if err != nil {
		return Saved{}, err
	}

	if len(changes) > 0 {
		if err := setEnv(filepath.Join(dir, envFile), changes, order); err != nil {
			return Saved{}, fmt.Errorf("save the keys: %w", err)
		}
		if err := ensureIgnored(dir, ".env"); err != nil {
			return Saved{}, fmt.Errorf("keep .env out of git: %w", err)
		}
		saved.EnvFile = filepath.Join(dir, envFile)
	}
	if err := r.save(); err != nil {
		return Saved{}, fmt.Errorf("save %s: %w", rosterFile, err)
	}
	return saved, nil
}

// addAgentRun gives each pasted key its own account, agentrun_1, agentrun_2 and
// so on. A slot that already holds a real key is left alone, so connecting again
// adds accounts instead of replacing the ones already working.
func addAgentRun(r *roster, env map[string]string, p Provider, c Connection, saved *Saved, set func(name, value string)) error {
	if len(c.Keys) == 0 {
		return errors.New("paste at least one AgentRun key")
	}
	address := orDefault(c.Address, p.DefaultAddress)
	set("AGENTRUN_BASE_URL", address)

	used := r.ids()
	slot := 0
	for _, key := range c.Keys {
		for {
			slot++
			if !isReal(env[fmt.Sprintf("AGENTRUN_KEY_%d", slot)]) {
				break
			}
		}
		id := fmt.Sprintf("agentrun_%d", slot)
		set(fmt.Sprintf("AGENTRUN_KEY_%d", slot), strings.TrimSpace(key))
		if used[id] {
			continue // the roster already has this account; only its key was missing
		}
		if err := r.add("accounts", agentRunAccount(id, slot)); err != nil {
			return err
		}
		saved.Accounts = append(saved.Accounts, id)
	}
	return nil
}

// agentRunAccount is the account a newly connected AgentRun key gets.
//
// AgentRun refuses any run capped below $1.00, and Atrui sets a run's whole
// cap aside from the day's budget until the real cost is known. A Particle
// day of only $1.00 would therefore fit one run and then stop, so it gets
// room for several at once. This is a ceiling on spending, not a price: a
// Particle run really costs a few cents.
func agentRunAccount(id string, slot int) account {
	price := pool.Prices{InputPerMTok: 2, CachedInputPerMTok: 0.1, OutputPerMTok: 10}
	return account{
		ID: id, ProviderType: pool.ProviderAgentRun, BaseURL: "${AGENTRUN_BASE_URL}",
		APIKeyEnv: fmt.Sprintf("AGENTRUN_KEY_%d", slot),
		Tiers: map[pool.Tier]pool.TierModel{
			pool.TierVolume: {Model: "particle/particle-1", DailyBudgetUSD: 3, RunCapUSD: 1,
				Prices: pool.Prices{InputPerMTok: 0.25, CachedInputPerMTok: 0.03, OutputPerMTok: 1}},
			pool.TierBrain: {Model: "openai/gpt-6.2-sol", DailyBudgetUSD: 5, RunCapUSD: 1, Prices: price},
		},
		Priority: 1, MaxConcurrent: 3, DailyBudget: 6, TotalBudget: 600,
	}
}

// estimatedPrices are rough dollar prices per million tokens, used only to
// estimate spending for providers that bill per token. They are labelled as
// estimates to the person.
var estimatedPrices = map[Kind]pool.Prices{
	OpenAIKey: {InputPerMTok: 2, CachedInputPerMTok: 0.5, OutputPerMTok: 8},
	ClaudeKey: {InputPerMTok: 3, CachedInputPerMTok: 0.3, OutputPerMTok: 15},
	Gateway:   {InputPerMTok: 1, CachedInputPerMTok: 0.25, OutputPerMTok: 4},
	Bedrock:   {InputPerMTok: 0.3, CachedInputPerMTok: 0.03, OutputPerMTok: 1.2},
}

// defaultRegion is where Bedrock is reached when no region was given.
const defaultRegion = "us-east-1"

// addBedrock connects Amazon Bedrock: an AWS access key (and secret), or one
// Bedrock API key. The credential parts go into their own environment
// variables, one set per account, so several can be connected side by side.
func addBedrock(r *roster, p Provider, c Connection, saved *Saved, set func(name, value string)) error {
	if len(c.Keys) != 1 || strings.TrimSpace(c.Keys[0]) == "" {
		return errors.New("an AWS access key id (or a Bedrock API key) is needed")
	}
	model := orDefault(c.Model, p.DefaultModel)
	if model == "" {
		return errors.New("a model id is needed, for example amazon.nova-lite-v1:0")
	}
	region := strings.TrimSpace(c.Region)
	if region == "" {
		region = defaultRegion
	}
	daily := c.DailyBudgetUSD
	if daily <= 0 {
		daily = defaultDailyUSD
	}

	used := r.ids()
	n := 1
	for used[fmt.Sprintf("bedrock_%d", n)] {
		n++
	}
	id := fmt.Sprintf("bedrock_%d", n)
	accessName := fmt.Sprintf("BEDROCK_%d_ACCESS_KEY_ID", n)
	regionName := fmt.Sprintf("BEDROCK_%d_REGION", n)
	set(accessName, strings.TrimSpace(c.Keys[0]))
	set(regionName, region)
	account := account{
		ID: id, ProviderType: pool.ProviderBedrock,
		BaseURL:   fmt.Sprintf("https://bedrock-runtime.${%s}.amazonaws.com", regionName),
		APIKeyEnv: accessName,
		Priority:  1, MaxConcurrent: 3, DailyBudget: daily, TotalBudget: daily * totalPerDaily,
	}
	if secret := strings.TrimSpace(c.Secret); secret != "" {
		account.SecretKeyEnv = fmt.Sprintf("BEDROCK_%d_SECRET_ACCESS_KEY", n)
		set(account.SecretKeyEnv, secret)
	}
	if token := strings.TrimSpace(c.SessionToken); token != "" {
		account.SessionTokenEnv = fmt.Sprintf("BEDROCK_%d_SESSION_TOKEN", n)
		set(account.SessionTokenEnv, token)
	}
	tier := pool.TierModel{Model: model, Prices: estimatedPrices[Bedrock]}
	account.Tiers = map[pool.Tier]pool.TierModel{pool.TierVolume: tier, pool.TierBrain: tier}
	if err := r.add("accounts", account); err != nil {
		return err
	}
	saved.Accounts = append(saved.Accounts, id)
	saved.Notes = append(saved.Notes, fmt.Sprintf(
		"Bedrock model ids and prices differ per model: check %q and correct the prices in swarm/seats.yaml so the spending numbers are exact.",
		model))
	return nil
}

// addGateway connects a provider reached through the OpenAI chat protocol:
// one key, one account that serves both kinds of work.
func addGateway(r *roster, p Provider, c Connection, saved *Saved, set func(name, value string)) error {
	address := orDefault(c.Address, p.DefaultAddress)
	base, err := cleanAddress(address)
	if err != nil {
		return err
	}
	keyless := c.Kind == Gateway && isLoopbackAddress(base) && (len(c.Keys) == 0 || (len(c.Keys) == 1 && strings.TrimSpace(c.Keys[0]) == ""))
	if !keyless && len(c.Keys) != 1 {
		return errors.New("this provider takes exactly one key")
	}
	model := orDefault(c.Model, p.DefaultModel)
	if model == "" {
		return errors.New("a model name is needed, for example deepseek-chat")
	}
	daily := c.DailyBudgetUSD
	if daily <= 0 {
		daily = defaultDailyUSD
	}

	prefix := strings.ReplaceAll(string(c.Kind), "-key", "")
	used := r.ids()
	n := 1
	for used[fmt.Sprintf("%s_%d", prefix, n)] {
		n++
	}
	id := fmt.Sprintf("%s_%d", prefix, n)
	var keyName string
	if !keyless {
		keyName = fmt.Sprintf("%s_KEY_%d", strings.ToUpper(prefix), n)
		set(keyName, strings.TrimSpace(c.Keys[0]))
	}

	providerType := pool.ProviderOpenAICompatible
	if c.Kind == ClaudeKey {
		providerType = pool.ProviderAnthropic
	}
	tier := pool.TierModel{Model: model, Prices: estimatedPrices[c.Kind]}
	err = r.add("accounts", account{
		ID: id, ProviderType: providerType, BaseURL: base, APIKeyEnv: keyName,
		Tiers:    map[pool.Tier]pool.TierModel{pool.TierVolume: tier, pool.TierBrain: tier},
		Priority: 1, MaxConcurrent: 3, DailyBudget: daily, TotalBudget: daily * totalPerDaily,
	})
	if err != nil {
		return err
	}
	saved.Accounts = append(saved.Accounts, id)
	saved.Notes = append(saved.Notes, fmt.Sprintf(
		"Prices for %s are estimates (input $%.2f, output $%.2f per million tokens). Correct them in swarm/seats.yaml so the spending numbers are exact.",
		id, tier.Prices.InputPerMTok, tier.Prices.OutputPerMTok))
	return nil
}

// addSeats adds subscription seats: logins of the provider's own program. They
// are "reserve" seats, which Atrui uses for every kind of work.
func addSeats(r *roster, p Provider, c Connection, saved *Saved) error {
	count := c.Seats
	if count <= 0 {
		count = 1
	}
	provider := pool.ProviderCodex
	prefix := "codex"
	switch c.Kind {
	case ClaudeSubscription:
		provider, prefix = pool.ProviderClaude, "claude"
	case VibeSubscription:
		provider, prefix = pool.ProviderVibe, "vibe"
	}
	used := r.ids()
	n := 0
	for added := 0; added < count; {
		n++
		id := fmt.Sprintf("%s-%d", prefix, n)
		if used[id] {
			continue
		}
		if err := r.add("seats", seat{ID: id, Role: pool.RoleReserve, Provider: provider, Home: "~/.atrui/seats/" + id}); err != nil {
			return err
		}
		saved.Seats = append(saved.Seats, id)
		added++
	}
	saved.Notes = append(saved.Notes,
		"Seats are used only while no pay-per-use account is connected. Sign each seat in with: atrui seats login <seat>")
	return nil
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}
	return fallback
}
