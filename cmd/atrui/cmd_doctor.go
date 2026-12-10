package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/connect"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/pool"
)

// doctorWait is how long one test question may take. A hosted agent platform
// can need a minute, so this is generous.
const doctorWait = 3 * time.Minute

// doctorQuestion is deliberately tiny so a test costs a fraction of a cent.
const doctorQuestion = "Reply with the single word OK and nothing else."

// runDoctor checks that the connected providers really work, and says exactly
// what each one answered. The workspace shows a short, friendly sentence when
// planning fails; this is the place to see the real reason.
//
// It makes one small paid request per account tested (a few cents at most,
// capped by the same budget rules as real work). By default it tests one
// account; --all tests every account.
func runDoctor(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("doctor", stderr)
	all := flags.Bool("all", false, "test every connected account, not just one")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if _, warning, err := loadDotEnv(*dir); err != nil {
		return err
	} else if warning != "" {
		fmt.Fprintln(stderr, "Warning:", warning)
	}
	// Only the provider roster is needed, not the ticket board, so doctor works
	// in any folder `atrui connect` has been run in.
	roster := filepath.Join(*dir, swarmDirName, "seats.yaml")
	// Accounts with no usable key are left out of the pool itself, as `atrui
	// start` does. Filtering only the printed list would still let the test
	// question go to an account that has no key.
	accountsPool, err := pool.Open(roster, pool.OpenOptions{
		DBPath:      filepath.Join(*dir, stateDirName, "pool.db"),
		SkipAccount: hasPlaceholderKey,
	})
	if errors.Is(err, fs.ErrNotExist) || (err != nil && strings.Contains(err.Error(), "no seats or accounts listed")) {
		fmt.Fprintln(stdout, "No provider is connected here yet. Run: atrui connect")
		return nil
	}
	if err != nil {
		return err
	}
	defer accountsPool.Close()

	accounts := accountsPool.ListAccounts()
	if len(accounts) == 0 {
		fmt.Fprintln(stdout, "No provider is connected here yet. Run: atrui connect")
		return nil
	}
	fmt.Fprintf(stdout, "%d provider account(s) connected in %s\n\n", len(accounts), *dir)
	for _, note := range smallBudgetNotes(accounts) {
		fmt.Fprintln(stdout, "Note:", note)
	}

	ctx, cancel := context.WithTimeout(context.Background(), doctorWait)
	defer cancel()
	failed := doctorAccounts(ctx, stdout, accountsPool, accounts, *all)
	if failed > 0 {
		return fmt.Errorf("%d account(s) failed; the lines above say why", failed)
	}
	fmt.Fprintln(stdout, "\nEverything answered. If a goal still fails, run it again and look at the details with ctrl+d.")
	return nil
}

// doctorAccounts tests one account, or every account with all, and returns
// how many failed. Leases are held until the end so each question reaches a
// different account instead of the same one twice.
func doctorAccounts(ctx context.Context, w io.Writer, accounts pool.Pool, candidates []pool.Account, all bool) int {
	want := 1
	if all {
		want = len(candidates)
	}
	var leases []pool.Lease
	defer func() {
		for _, l := range leases {
			accounts.ReleaseAccount(l.Account.ID, l.TicketID)
		}
	}()

	failed := 0
	for i := 0; i < want; i++ {
		tier, model := doctorRouteFor(candidates[i])
		route := pool.Route{
			TicketID: fmt.Sprintf("doctor-%d-%d", time.Now().Unix(), i),
			Role:     pool.RoleOrchestrator,
			Force:    tier,
			Model:    model,
		}
		lease, err := accounts.AcquireAccount(route)
		if err != nil {
			fmt.Fprintf(w, "FAIL  could not take an account to test: %v\n", err)
			failed++
			break
		}
		leases = append(leases, lease)
		if !testAccount(ctx, w, accounts, lease) {
			failed++
		}
	}
	return failed
}

// doctorRouteFor picks a candidate account's preferred tier and configured model
// so doctor tests each account on what it actually serves.
func doctorRouteFor(a pool.Account) (pool.Tier, string) {
	for _, tier := range []pool.Tier{pool.TierVolume, pool.TierBrain, pool.TierAstra} {
		if tm, ok := a.Tiers[tier]; ok {
			return tier, tm.Model
		}
	}
	tiers := make([]string, 0, len(a.Tiers))
	for t := range a.Tiers {
		tiers = append(tiers, string(t))
	}
	sort.Strings(tiers)
	if len(tiers) > 0 {
		t := pool.Tier(tiers[0])
		return t, a.Tiers[t].Model
	}
	return pool.TierVolume, ""
}

// testAccount runs the two checks for one account and prints both results.
// It returns true when the account answered.
func testAccount(ctx context.Context, w io.Writer, accounts pool.Pool, lease pool.Lease) bool {
	account := lease.Account
	creds, err := credentialsFor(account, lease.Tier)
	if err != nil {
		fmt.Fprintf(w, "FAIL  %s: %v\n", account.ID, err)
		return false
	}
	if account.APIKeyEnv == "" {
		fmt.Fprintf(w, "Testing %s  (%s, model %s, keyless)\n", account.ID, creds.Endpoint, creds.Model)
	} else {
		fmt.Fprintf(w, "Testing %s  (%s, model %s, key from %s)\n", account.ID, creds.Endpoint, creds.Model, account.APIKeyEnv)
	}

	// Step 1: does the provider accept the key at all? This is free.
	if kind, ok := connectKind(account); ok {
		var err error
		if kind == connect.Bedrock {
			err = validateBedrockKey(ctx, connect.Connection{
				Kind: kind, Address: creds.Endpoint, Keys: []string{creds.APIKey},
				Secret: creds.SecretKey, SessionToken: creds.SessionToken,
			})
		} else {
			err = validateKey(ctx, kind, creds.Endpoint, creds.APIKey)
		}
		if err != nil {
			fmt.Fprintf(w, "FAIL  the key check: %v\n", err)
			return false
		}
		if creds.APIKey == "" {
			fmt.Fprintln(w, "  ok    the local server answered")
		} else {
			fmt.Fprintln(w, "  ok    the provider accepted the key")
		}
	}

	// Step 2: ask one tiny question the same way the planner does.
	q := harness.Question{Text: doctorQuestion, Endpoint: creds.Endpoint, APIKey: creds.APIKey, Model: creds.Model, SecretKey: creds.SecretKey, SessionToken: creds.SessionToken}
	attachQuestionMeter(&q, account, lease.TicketID, lease.Tier, accounts)
	started := time.Now()
	ans, err := harness.New().Ask(ctx, q)
	took := time.Since(started).Round(100 * time.Millisecond)
	switch {
	case err != nil:
		fmt.Fprintf(w, "FAIL  the test question (%s): %v\n", took, err)
		return false
	case ans.RateLimited:
		fmt.Fprintf(w, "FAIL  the provider is rate limiting this account (%s). Wait a minute and run doctor again.\n", took)
		return false
	case ans.BudgetExhausted:
		fmt.Fprintf(w, "FAIL  the budget in seats.yaml for this account is used up (%s).\n", took)
		return false
	}
	if ans.ChargePending {
		// AgentRun settles the real charge a few minutes after a run ends.
		// Until then Atrui holds the run's whole cap; `atrui start` settles it.
		fmt.Fprintf(w, "  ok    answered %q in %s. AgentRun has not settled the charge yet: $%.2f is held until it does (a question like this really costs a few cents).\n", strings.TrimSpace(ans.Text), took, ans.CostUSD)
		return true
	}
	fmt.Fprintf(w, "  ok    answered %q in %s, cost $%.4f\n", strings.TrimSpace(ans.Text), took, ans.CostUSD)
	return true
}

// connectKind maps an account to the kind of provider the key check knows.
func connectKind(account pool.Account) (connect.Kind, bool) {
	switch account.ProviderType {
	case pool.ProviderAgentRun:
		return connect.AgentRun, true
	case pool.ProviderBedrock:
		return connect.Bedrock, true
	case pool.ProviderAnthropic:
		return connect.ClaudeKey, true
	case pool.ProviderOpenAICompatible:
		if u, err := url.Parse(strings.TrimSpace(account.BaseURL)); err == nil {
			host := strings.ToLower(u.Hostname())
			switch {
			case host == "api.openai.com" || strings.HasSuffix(host, ".openai.com"):
				return connect.OpenAIKey, true
			case host == "api.anthropic.com" || strings.HasSuffix(host, ".anthropic.com"):
				return connect.ClaudeKey, true
			}
		}
		return connect.Gateway, true
	default:
		return "", false
	}
}

// agentRunMinRunUSD is what AgentRun requires a run's spending cap to be at
// least. Atrui sets a run's whole cap aside from the day's budget until the
// real cost is known, so a day's budget must hold more than one cap.
const agentRunMinRunUSD = 1.00

// smallBudgetNotes warns about AgentRun tiers whose daily budget fits fewer
// than two runs. Older rosters were written when a cheap run could be capped
// at ten cents; today such a tier would stop after its first run of the day.
func smallBudgetNotes(accounts []pool.Account) []string {
	var notes []string
	for _, account := range accounts {
		if account.ProviderType != pool.ProviderAgentRun {
			continue
		}
		for tier, model := range account.Tiers {
			if model.DailyBudgetUSD > 0 && model.DailyBudgetUSD < 2*agentRunMinRunUSD {
				notes = append(notes, fmt.Sprintf(
					"%s %s has a daily budget of $%.2f. AgentRun needs $%.2f set aside per run, so it can only start about one run a day. Raise daily_budget_usd for it in swarm/seats.yaml (for example to 3.00); only what a run really costs is spent.",
					account.ID, tier, model.DailyBudgetUSD, agentRunMinRunUSD))
			}
		}
	}
	slices.Sort(notes)
	return notes
}
