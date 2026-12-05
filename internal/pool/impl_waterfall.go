package pool

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// The waterfall router decides which API account runs a ticket.
//
// A ticket needs a tier (see Route.Tier). Among the accounts that serve that
// tier and are healthy, the router takes the ones with the lowest priority
// number (the cheapest credits, burned first) and rotates between equals so
// the load spreads. An account is healthy when it is not cooling down after a
// 429, not out of budget, and not already running its maximum number of
// requests. When the best account becomes unhealthy, the next one takes over
// at once: everything below happens in memory under one lock.

// minUsefulMicro is the least money an account must have left (one cent) to be
// worth handing out. Below it the account counts as budget-paused.
const minUsefulMicro = 10_000

const accountStateSchema = `
CREATE TABLE IF NOT EXISTS account_state (
	id              TEXT PRIMARY KEY,
	cooldown_until  INTEGER NOT NULL DEFAULT 0,
	cooldown_reason TEXT NOT NULL DEFAULT ''
);
`

type accountState struct {
	account        Account // the static settings from seats.yaml
	inFlight       int
	cooldownUntil  time.Time
	cooldownReason string
	// pausedUntil is set per tier when a request on that tier was refused for
	// budget reasons, so the account is skipped for that tier until the budget
	// day rolls over. The other tier may still have money.
	pausedUntil map[Tier]time.Time
	lastUsed    time.Time
	lastPick    uint64 // order in which accounts were picked; the smallest goes next
}

// accountBook is the router and its bookkeeping.
type accountBook struct {
	mu     sync.Mutex
	now    func() time.Time
	db     *sql.DB
	ledger *ledger
	order  []string
	states map[string]*accountState
	leases map[string]ActiveRoute // by ticket ID
	picks  uint64
}

// attachAccounts switches on the API-account features for a registry. db is
// the pool's database; when nil (a pool without a database file) an in-memory
// database holds the ledger instead.
func (r *registry) attachAccounts(file roster, db *sql.DB) error {
	if len(file.Accounts) == 0 {
		return nil
	}
	if db == nil {
		mem, err := sql.Open("sqlite", ":memory:")
		if err != nil {
			return fmt.Errorf("open in-memory ledger: %w", err)
		}
		// One connection only: every new connection to ":memory:" would be a
		// separate, empty database.
		mem.SetMaxOpenConns(1)
		mem.SetMaxIdleConns(1)
		r.ownedDB = mem
		db = mem
	}
	if _, err := db.Exec(accountStateSchema); err != nil {
		return fmt.Errorf("prepare account state: %w", err)
	}
	spending, err := newLedger(db, r.now, file.Accounts, file.GlobalDailyUSD)
	if err != nil {
		return err
	}
	spending.setSleepFraction(file.GlobalSleepFraction)
	spending.expectedHeld = microOf(r.heldRunCostUSD)

	book := &accountBook{
		now: r.now, db: db, ledger: spending,
		states: map[string]*accountState{}, leases: map[string]ActiveRoute{},
	}
	for _, a := range file.Accounts {
		book.order = append(book.order, a.ID)
		book.states[a.ID] = &accountState{account: a, pausedUntil: map[Tier]time.Time{}}
	}
	if err := book.restoreCooldowns(); err != nil {
		return err
	}
	r.book = book
	return nil
}

// restoreCooldowns re-reads rest periods saved before a restart.
func (b *accountBook) restoreCooldowns() error {
	rows, err := b.db.Query(`SELECT id, cooldown_until, cooldown_reason FROM account_state`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var (
			id, reason string
			until      int64
		)
		if err := rows.Scan(&id, &until, &reason); err != nil {
			rows.Close()
			return err
		}
		if s, ok := b.states[id]; ok && until != 0 {
			s.cooldownUntil, s.cooldownReason = time.Unix(0, until), reason
		}
	}
	return errors.Join(rows.Err(), rows.Close())
}

// healthy says whether an account may take a new request on a tier right now.
func (s *accountState) healthy(tier Tier, now time.Time, spend spendSummary) bool {
	return s.state(now, spend) == StateReady && s.tierOpen(tier, now, spend)
}

// tierRemaining is how much the account may still spend today on a tier: the
// tier's own daily cap if it has one, and never more than what is left of the
// account's daily budget.
func (s *accountState) tierRemaining(tier Tier, spend spendSummary) int64 {
	left := microOf(s.account.DailyBudgetUSD) - spend.todayMicro
	if cap := s.account.Tiers[tier].DailyBudgetUSD; cap > 0 {
		left = min(left, microOf(cap)-spend.tierToday[tier])
	}
	return max(0, left)
}

// tierOpen says whether the tier has money left and has not been paused by a
// budget refusal today.
func (s *accountState) tierOpen(tier Tier, now time.Time, spend spendSummary) bool {
	return !now.Before(s.pausedUntil[tier]) && s.tierRemaining(tier, spend) >= minUsefulMicro
}

// allTiersPaused is true when a budget refusal has parked every tier the
// account serves.
func (s *accountState) allTiersPaused(now time.Time) bool {
	for tier := range s.account.Tiers {
		if !now.Before(s.pausedUntil[tier]) {
			return false
		}
	}
	return len(s.account.Tiers) > 0
}

// state works out what an account is doing. A spent budget wins over a rest
// period, because it lasts longer.
func (s *accountState) state(now time.Time, spend spendSummary) State {
	a := s.account
	outToday := microOf(a.DailyBudgetUSD)-spend.todayMicro < minUsefulMicro
	outTotal := microOf(a.TotalBudgetUSD)-spend.totalMicro < minUsefulMicro
	switch {
	case outToday || outTotal || s.allTiersPaused(now):
		return StateBudgetPaused
	case now.Before(s.cooldownUntil):
		return StateCooldown
	case s.inFlight >= a.MaxConcurrent:
		return StateBusy
	}
	return StateReady
}

// pick chooses the next account for a tier: the lowest priority number among
// healthy accounts, and among those the one picked least recently.
func (b *accountBook) pick(tier Tier, model string, now time.Time, spend map[string]spendSummary) *accountState {
	var best *accountState
	for _, id := range b.order {
		s := b.states[id]
		tm, serves := s.account.Tiers[tier]
		if !serves || !s.healthy(tier, now, spend[id]) {
			continue
		}
		if model != "" && !strings.Contains(tm.Model, model) {
			continue // the route asked for a particular model family
		}
		if best == nil || s.account.Priority < best.account.Priority ||
			(s.account.Priority == best.account.Priority && s.lastPick < best.lastPick) {
			best = s
		}
	}
	return best
}

// asleep says whether the accounts together have spent enough today to reach
// the global sleep threshold.
func (b *accountBook) asleep(spend map[string]spendSummary) bool {
	var all int64
	for _, s := range spend {
		all += s.todayMicro
	}
	return b.ledger.asleep(all)
}

// lease books one slot on the account for the route's ticket.
func (b *accountBook) lease(s *accountState, route Route, tier Tier, now time.Time) Lease {
	b.picks++
	s.lastPick, s.lastUsed = b.picks, now
	s.inFlight++
	model := s.account.Tiers[tier].Model
	b.leases[route.TicketID] = ActiveRoute{TicketID: route.TicketID, AccountID: s.account.ID, Tier: tier, Model: model, Since: now}
	return Lease{Account: s.account, Tier: tier, Model: model, TicketID: route.TicketID}
}

func (r *registry) AcquireAccount(route Route) (Lease, error) {
	b := r.book
	if b == nil || route.TicketID == "" {
		if route.TicketID == "" {
			return Lease{}, errors.New("a route needs a ticket ID")
		}
		return Lease{}, ErrNoAccountAvailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if held, ok := b.leases[route.TicketID]; ok {
		return Lease{}, fmt.Errorf("ticket %s already holds account %s", route.TicketID, held.AccountID)
	}
	return b.acquireLocked(route)
}

// tierFor is the tier a route is served from. It is the route's own tier,
// except that a roster with no account for TierAstra serves that work from
// TierBrain, so a ticket is never left waiting for a tier that does not exist.
func (b *accountBook) tierFor(route Route) Tier {
	tier := route.Tier()
	if tier != TierAstra {
		return tier
	}
	for _, s := range b.states {
		if _, ok := s.account.Tiers[TierAstra]; ok {
			return TierAstra
		}
	}
	return TierBrain
}

func (b *accountBook) acquireLocked(route Route) (Lease, error) {
	now, tier := b.now(), b.tierFor(route)
	spend, err := b.ledger.spendByAccount()
	if err != nil {
		return Lease{}, fmt.Errorf("read spending: %w", err)
	}
	if b.asleep(spend) {
		return Lease{}, ErrNoAccountAvailable // the day's money is nearly gone; everything rests until midnight UTC
	}
	chosen := b.pick(tier, route.Model, now, spend)
	if chosen == nil {
		return Lease{}, ErrNoAccountAvailable
	}
	return b.lease(chosen, route, tier, now), nil
}

func (r *registry) ReleaseAccount(accountID, ticketID string) error {
	b := r.book
	if b == nil {
		return fmt.Errorf("%w: %q", ErrUnknownAccount, accountID)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.releaseLocked(accountID, ticketID)
}

func (b *accountBook) releaseLocked(accountID, ticketID string) error {
	s, ok := b.states[accountID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownAccount, accountID)
	}
	if held, ok := b.leases[ticketID]; ok && held.AccountID == accountID {
		delete(b.leases, ticketID)
		s.inFlight = max(0, s.inFlight-1)
	}
	return nil
}

func (r *registry) FailoverAccount(failedID string, route Route, until time.Time, reason string) (Lease, error) {
	b := r.book
	if b == nil {
		return Lease{}, fmt.Errorf("%w: %q", ErrUnknownAccount, failedID)
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	failed, ok := b.states[failedID]
	if !ok {
		return Lease{}, fmt.Errorf("%w: %q", ErrUnknownAccount, failedID)
	}
	now := b.now()
	if !until.IsZero() && !until.After(now) {
		return Lease{}, ErrInvalidCooldown
	}

	// Park the failed account first. A 429 rests it until `until`; a budget
	// refusal pauses it until the budget day rolls over.
	if until.IsZero() {
		failed.pausedUntil[b.tierFor(route)] = nextDay(now)
	} else if err := b.saveCooldown(failed, until, reason); err != nil {
		return Lease{}, err
	}
	if err := b.releaseLocked(failedID, route.TicketID); err != nil {
		return Lease{}, err
	}
	return b.acquireLocked(route)
}

// saveCooldown writes the rest period to the database before changing memory.
func (b *accountBook) saveCooldown(s *accountState, until time.Time, reason string) error {
	_, err := b.db.Exec(`INSERT INTO account_state (id, cooldown_until, cooldown_reason) VALUES (?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET cooldown_until = excluded.cooldown_until, cooldown_reason = excluded.cooldown_reason`,
		s.account.ID, until.UnixNano(), reason)
	if err != nil {
		return fmt.Errorf("save account state: %w", err)
	}
	s.cooldownUntil, s.cooldownReason = until, reason
	return nil
}

func (r *registry) ActiveRoutes() []ActiveRoute {
	b := r.book
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]ActiveRoute, 0, len(b.leases))
	for _, route := range b.leases {
		out = append(out, route)
	}
	sortRoutes(out)
	return out
}

func (r *registry) ListAccounts() []Account {
	b := r.book
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now()
	spend, _ := b.ledger.spendByAccount() // a failed read only blanks the display; Reserve still enforces the ceilings
	asleep := b.asleep(spend)
	out := make([]Account, 0, len(b.order))
	for _, id := range b.order {
		view := b.snapshot(b.states[id], now, spend[id])
		if asleep {
			view.State = StateBudgetPaused // all accounts rest together until the next UTC day
		}
		out = append(out, view)
	}
	return out
}

// snapshot builds the public view of an account, with live numbers.
func (b *accountBook) snapshot(s *accountState, now time.Time, spend spendSummary) Account {
	view := s.account
	view.State = s.state(now, spend)
	view.InFlight = s.inFlight
	view.LastUsedAt = s.lastUsed
	if view.State == StateCooldown {
		view.CooldownUntil, view.CooldownReason = s.cooldownUntil, s.cooldownReason
	}

	view.SpentTodayUSD, view.SpentTotalUSD = usdOf(spend.todayMicro), usdOf(spend.totalMicro)
	view.HeldTodayUSD = usdOf(min(spend.heldTodayMicro, spend.todayMicro))
	// Subtract in whole micro-dollars so the result is exact (0.05 - 0.02 is
	// 0.03, not 0.030000000000000002).
	view.RemainingTodayUSD = usdOf(max(0, microOf(view.DailyBudgetUSD)-spend.todayMicro))
	view.RemainingTotalUSD = usdOf(max(0, microOf(view.TotalBudgetUSD)-spend.totalMicro))
	view.RequestsToday = spend.requestsToday
	for tier, tm := range s.account.Tiers {
		if tm.DailyBudgetUSD > 0 {
			if view.TierRemainingTodayUSD == nil {
				view.TierRemainingTodayUSD = map[Tier]float64{}
			}
			view.TierRemainingTodayUSD[tier] = usdOf(s.tierRemaining(tier, spend))
		}
	}
	if days := daysSince(spend.firstDay, now); days > 0 {
		view.BurnPerDayUSD = view.SpentTotalUSD / days
		if view.BurnPerDayUSD > 0 {
			view.DaysLeftAtBurn = view.RemainingTotalUSD / view.BurnPerDayUSD
		}
	}
	return view
}

// daysSince counts the budget days from firstDay to now, both ends included,
// or zero when nothing has been recorded.
func daysSince(firstDay string, now time.Time) float64 {
	if firstDay == "" {
		return 0
	}
	first, err := time.Parse("2006-01-02", firstDay)
	if err != nil {
		return 0
	}
	today, _ := time.Parse("2006-01-02", dayOf(now))
	return today.Sub(first).Hours()/24 + 1
}

// sortRoutes lists the oldest running tickets first (and by ID when they
// started at the same moment), so the dashboard does not jump around.
func sortRoutes(routes []ActiveRoute) {
	slices.SortFunc(routes, func(a, b ActiveRoute) int {
		if c := a.Since.Compare(b.Since); c != 0 {
			return c
		}
		return cmp.Compare(a.TicketID, b.TicketID)
	})
}

// Reserve lets the registry act as the Ledger.
func (r *registry) Reserve(accountID, ticketID string, tier Tier, promptTokens, maxCompletionTokens int) (Reservation, error) {
	if r.book == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownAccount, accountID)
	}
	return r.book.ledger.Reserve(accountID, ticketID, tier, promptTokens, maxCompletionTokens)
}

// ReserveRun lets the registry act as the Ledger for whole-run reservations.
func (r *registry) ReserveRun(accountID, ticketID string, tier Tier, wantUSD, leastUSD float64) (Reservation, error) {
	if r.book == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownAccount, accountID)
	}
	return r.book.ledger.ReserveRun(accountID, ticketID, tier, wantUSD, leastUSD)
}

// Parked lets the registry act as the Ledger for runs awaiting settlement.
func (r *registry) Parked() ([]ParkedCharge, error) {
	if r.book == nil {
		return nil, nil
	}
	return r.book.ledger.Parked()
}

// SettleParked lets the registry act as the Ledger for runs awaiting settlement.
func (r *registry) SettleParked(id int64, costUSD float64) error {
	if r.book == nil {
		return fmt.Errorf("%w: no accounts", ErrUnknownAccount)
	}
	return r.book.ledger.SettleParked(id, costUSD)
}

// SetProjectDailyBudget lets the registry act as the Ledger for project caps.
// A pool without accounts spends nothing, so there is nothing to cap.
func (r *registry) SetProjectDailyBudget(project string, usd float64) {
	if r.book != nil {
		r.book.ledger.SetProjectDailyBudget(project, usd)
	}
}
