package connect

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/koryei/atrui/internal/pool"
)

// singleKeys describes a provider that uses one well-known variable.
var singleKeys = []struct {
	Var, Name, Address, Model string
	Kind                      Kind
}{
	{"OPENAI_API_KEY", "OpenAI API key", "https://api.openai.com/v1", "gpt-4.1", OpenAIKey},
	{"ANTHROPIC_API_KEY", "Anthropic API key", "https://api.anthropic.com/v1", "claude-sonnet-4-6", ClaudeKey},
	{"OPENROUTER_API_KEY", "OpenRouter", "https://openrouter.ai/api/v1", "openai/gpt-4.1", Gateway},
	{"DEEPSEEK_API_KEY", "DeepSeek", "https://api.deepseek.com/v1", "deepseek-chat", Gateway},
	{"MISTRAL_API_KEY", "Mistral", "https://api.mistral.ai/v1", "mistral-large-latest", Gateway},
	{"SUBQ_API_KEY", "Subq", "https://api.subq.ai/v1", "subq-savant-1.4", Gateway},
}

var agentRunVar = regexp.MustCompile(`^AGENTRUN_KEY_(\d+)$`)

func detect(dir string) []Found {
	env, err := readEnv(filepath.Join(dir, envFile))
	if err != nil {
		return nil
	}
	var found []Found

	var slots []int
	for name, value := range env {
		if m := agentRunVar.FindStringSubmatch(name); m != nil && isReal(value) {
			n, _ := strconv.Atoi(m[1])
			slots = append(slots, n)
		}
	}
	if len(slots) > 0 {
		sort.Ints(slots)
		f := Found{Kind: AgentRun, Name: "AgentRun Cloud", Address: orDefault(env["AGENTRUN_BASE_URL"], "https://api.agentrun.ai/v2")}
		for _, n := range slots {
			name := fmt.Sprintf("AGENTRUN_KEY_%d", n)
			f.Vars, f.Keys = append(f.Vars, name), append(f.Keys, env[name])
		}
		found = append(found, f)
	}
	for _, s := range singleKeys {
		if isReal(env[s.Var]) {
			found = append(found, Found{Kind: s.Kind, Name: s.Name, Vars: []string{s.Var}, Keys: []string{env[s.Var]}, Address: s.Address, Model: s.Model})
		}
	}
	return found
}

func adopt(dir string, f Found) (Saved, error) {
	if len(f.Vars) == 0 {
		return Saved{}, fmt.Errorf("no key to connect for %s", f.Name)
	}
	r, err := openRoster(filepath.Join(dir, rosterFile))
	if err != nil {
		return Saved{}, err
	}
	if err := ensureIgnored(dir, ".env"); err != nil {
		return Saved{}, fmt.Errorf("keep .env out of git: %w", err)
	}
	var saved Saved
	used := r.ids()

	if f.Kind == AgentRun {
		for _, name := range f.Vars {
			m := agentRunVar.FindStringSubmatch(name)
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[1])
			id := fmt.Sprintf("agentrun_%d", n)
			if used[id] {
				continue
			}
			if err := r.add("accounts", agentRunAccount(id, n)); err != nil {
				return Saved{}, err
			}
			saved.Accounts = append(saved.Accounts, id)
		}
		// The address the accounts read from .env, in case it was never set.
		if env, _ := readEnv(filepath.Join(dir, envFile)); !isReal(env["AGENTRUN_BASE_URL"]) {
			if err := setEnv(filepath.Join(dir, envFile), map[string]string{"AGENTRUN_BASE_URL": f.Address}, []string{"AGENTRUN_BASE_URL"}); err != nil {
				return Saved{}, err
			}
		}
	} else {
		id := strings.ToLower(strings.TrimSuffix(f.Vars[0], "_API_KEY")) + "_1"
		if !used[id] {
			providerType := pool.ProviderOpenAICompatible
			if f.Kind == ClaudeKey {
				providerType = pool.ProviderAnthropic
			}
			tier := pool.TierModel{Model: f.Model, Prices: estimatedPrices[f.Kind]}
			err := r.add("accounts", account{
				ID: id, ProviderType: providerType, BaseURL: f.Address, APIKeyEnv: f.Vars[0],
				Tiers:    map[pool.Tier]pool.TierModel{pool.TierVolume: tier, pool.TierBrain: tier},
				Priority: 1, MaxConcurrent: 3, DailyBudget: defaultDailyUSD, TotalBudget: defaultDailyUSD * totalPerDaily,
			})
			if err != nil {
				return Saved{}, err
			}
			saved.Accounts = append(saved.Accounts, id)
			saved.Notes = append(saved.Notes, fmt.Sprintf(
				"Prices for %s are estimates (input $%.2f, output $%.2f per million tokens). Correct them in swarm/seats.yaml so the spending numbers are exact.",
				id, tier.Prices.InputPerMTok, tier.Prices.OutputPerMTok))
		}
	}
	if len(saved.Accounts) > 0 {
		if err := r.save(); err != nil {
			return Saved{}, fmt.Errorf("save %s: %w", rosterFile, err)
		}
	}
	return saved, nil
}
