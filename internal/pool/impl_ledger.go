package pool

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
)

// The ledger is the spending record. Every request an API account makes is one
// row: how many tokens went in and out and what that cost.
//
// Money is stored as whole millionths of a dollar ("micro-dollars"). A price of
// $1 per million tokens is exactly one micro-dollar per token, so the arithmetic
// is exact and sums never drift the way repeated floating-point additions do.
// Every conversion rounds UP: when in doubt the ledger over-counts, so the
// ceilings can only ever trigger early, never late.

const ledgerSchema = `
CREATE TABLE IF NOT EXISTS ledger (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	account_id        TEXT NOT NULL,
	ticket_id         TEXT NOT NULL,
	tier              TEXT NOT NULL,
	model             TEXT NOT NULL,
	day               TEXT NOT NULL,
	at                INTEGER NOT NULL,
	prompt_tokens     INTEGER NOT NULL DEFAULT 0,
	completion_tokens INTEGER NOT NULL DEFAULT 0,
	cached_tokens     INTEGER NOT NULL DEFAULT 0,
	cost_micro        INTEGER NOT NULL,
	settled           INTEGER NOT NULL DEFAULT 0,
	remote_ref        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS ledger_by_account_day ON ledger (account_id, day);
`

// dayOf names the budget day: the calendar date in UTC, so the daily budget
// resets at the same moment everywhere, whatever time zone the machine is in.
func dayOf(t time.Time) string { return t.UTC().Format("2006-01-02") }

// nextDay is the moment the daily budget resets.
func nextDay(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

// microOf converts dollars to micro-dollars, rounding up.
func microOf(usd float64) int64 { return int64(math.Ceil(usd*1e6 - 1e-9)) }

func usdOf(micro int64) float64 { return float64(micro) / 1e6 }

// costMicro prices one request. Cached prompt tokens are billed at the (lower)
// cached rate and the rest of the prompt at the normal input rate.
func costMicro(p Prices, u Usage) int64 {
	fresh := u.PromptTokens - u.CachedTokens
	total := float64(fresh)*p.InputPerMTok + float64(u.CachedTokens)*p.CachedInputPerMTok +
		float64(u.CompletionTokens)*p.OutputPerMTok
	return int64(math.Ceil(total - 1e-9))
}

// budgetLimits is what the ledger enforces for one account.
type budgetLimits struct {
	daily, total int64 // micro-dollars
	tiers        map[Tier]TierModel
	// tierDaily holds the per-tier daily caps; a tier without one is absent.
	tierDaily map[Tier]int64
}

// ledger implements Ledger on top of the pool's SQLite database.
type ledger struct {
	db     *sql.DB
	now    func() time.Time
	limits map[string]budgetLimits
	// globalDaily caps all accounts together per day; zero means no cap.
	globalDaily int64
	// globalSleep is the daily total at which every account goes to sleep until
	// the next UTC day; zero means no sleep threshold. It is below globalDaily,
	// so a day that reaches it still has a margin before the hard cap.
	globalSleep int64
	// expectedHeld is what an unsettled booking counts as against the daily,
	// tier, project and global limits (see OpenOptions.HeldRunCostUSD). Zero
	// counts it in full.
	expectedHeld int64

	// projectDaily caps each project's spending per day (micro-dollars).
	projectMu    sync.Mutex
	projectDaily map[string]int64
}

// SetProjectDailyBudget implements Ledger.
func (l *ledger) SetProjectDailyBudget(project string, usd float64) {
	l.projectMu.Lock()
	defer l.projectMu.Unlock()
	if l.projectDaily == nil {
		l.projectDaily = map[string]int64{}
	}
	if project = strings.TrimSpace(project); project == "" {
		return
	}
	if usd <= 0 {
		delete(l.projectDaily, project)
		return
	}
	l.projectDaily[project] = microOf(usd)
}

// projectCap returns the project a ticket id belongs to and its daily cap.
func (l *ledger) projectCap(ticketID string) (string, int64, bool) {
	project, _, found := strings.Cut(ticketID, "/")
	if !found || project == "" {
		return "", 0, false
	}
	l.projectMu.Lock()
	defer l.projectMu.Unlock()
	cap, ok := l.projectDaily[project]
	return project, cap, ok
}

// setSleepFraction sets the sleep threshold as a share of the global daily cap.
// It does nothing when there is no global cap to take a share of.
func (l *ledger) setSleepFraction(fraction float64) {
	if l.globalDaily > 0 && fraction > 0 {
		l.globalSleep = int64(math.Round(float64(l.globalDaily) * fraction))
	}
}

// asleep says whether today's total spending has reached the sleep threshold.
func (l *ledger) asleep(todayAllAccounts int64) bool {
	return l.globalSleep > 0 && todayAllAccounts >= l.globalSleep
}

func newLedger(db *sql.DB, now func() time.Time, accounts []Account, globalDailyUSD float64) (*ledger, error) {
	if _, err := db.Exec(ledgerSchema); err != nil {
		return nil, fmt.Errorf("prepare spending ledger: %w", err)
	}
	// A ledger written before parked runs existed has no remote_ref column.
	if _, err := db.Exec(`ALTER TABLE ledger ADD COLUMN remote_ref TEXT NOT NULL DEFAULT ''`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column") {
		return nil, fmt.Errorf("prepare spending ledger: %w", err)
	}
	l := &ledger{db: db, now: now, limits: map[string]budgetLimits{}, globalDaily: microOf(globalDailyUSD)}
	for _, a := range accounts {
		limit := budgetLimits{daily: microOf(a.DailyBudgetUSD), total: microOf(a.TotalBudgetUSD), tiers: a.Tiers, tierDaily: map[Tier]int64{}}
		for tier, tm := range a.Tiers {
			if tm.DailyBudgetUSD > 0 {
				limit.tierDaily[tier] = microOf(tm.DailyBudgetUSD)
			}
		}
		l.limits[a.ID] = limit
	}
	return l, nil
}

// Reserve implements Ledger.
func (l *ledger) Reserve(accountID, ticketID string, tier Tier, promptTokens, maxCompletionTokens int) (Reservation, error) {
	limit, tm, err := l.lookup(accountID, tier)
	if err != nil {
		return nil, err
	}
	if promptTokens < 0 || maxCompletionTokens < 0 {
		return nil, errors.New("token counts cannot be negative")
	}
	// Worst case: the whole prompt at the full input price (no cache discount)
	// and a completely used output allowance.
	worst := costMicro(tm.Prices, Usage{PromptTokens: promptTokens, CompletionTokens: maxCompletionTokens})
	return l.reserve(accountID, ticketID, tier, limit, tm, worst, worst)
}

// ReserveRun implements Ledger.
func (l *ledger) ReserveRun(accountID, ticketID string, tier Tier, wantUSD, leastUSD float64) (Reservation, error) {
	limit, tm, err := l.lookup(accountID, tier)
	if err != nil {
		return nil, err
	}
	if !positive(wantUSD) || !positive(leastUSD) || leastUSD > wantUSD {
		return nil, errors.New("a run needs a spending cap above zero, and a smallest acceptable cap that is not more than it")
	}
	return l.reserve(accountID, ticketID, tier, limit, tm, microOf(wantUSD), microOf(leastUSD))
}

// lookup finds an account's limits and the model it uses for a tier.
func (l *ledger) lookup(accountID string, tier Tier) (budgetLimits, TierModel, error) {
	limit, ok := l.limits[accountID]
	if !ok {
		return budgetLimits{}, TierModel{}, fmt.Errorf("%w: %q", ErrUnknownAccount, accountID)
	}
	tm, ok := limit.tiers[tier]
	if !ok {
		return budgetLimits{}, TierModel{}, fmt.Errorf("account %s does not serve %s", accountID, tier)
	}
	return limit, tm, nil
}

// ceiling is one limit a reservation must fit under: its name (the Scope of
// the BudgetError when it is the one that stops a request) and how much room is
// left under it.
type ceiling struct {
	scope string
	room  int64
}

// reserve is the step every kind of reservation shares: check the ceilings and
// record the amount in one atomic step, so many concurrent workers can never
// overshoot a ceiling together.
//
// It sets aside up to want, or less when a ceiling has less room, but never
// less than least. A request of known size passes want == least, which makes it
// all or nothing. A whole hosted run passes a smaller least, so that it can
// still start on whatever room is left instead of waiting for the next day.
func (l *ledger) reserve(accountID, ticketID string, tier Tier, limit budgetLimits, tm TierModel, want, least int64) (Reservation, error) {
	want = max(want, 1)
	least = min(max(least, 1), want)

	now := l.now()
	day := dayOf(now)
	var (
		rowID int64
		grant int64
	)
	err := inTx(l.db, func(tx sqlTX) error {
		ceilings, err := l.ceilings(tx, accountID, ticketID, tier, limit, day)
		if err != nil {
			return err
		}
		grant = want
		for _, c := range ceilings {
			// The daily-style limits count this booking at its expected cost, not
			// its whole hold, so that is all the room it needs from them and they
			// never shrink the hold. Only the account's total balance does.
			need, shrinks := least, true
			if l.expectedHeld > 0 && c.scope != "total" && c.scope != "sleep" {
				need, shrinks = min(least, l.expectedHeld), false
			}
			if c.room < need {
				return &BudgetError{AccountID: accountID, Scope: c.scope}
			}
			if shrinks {
				grant = min(grant, c.room)
			}
		}
		res, err := tx.Exec(`INSERT INTO ledger (account_id, ticket_id, tier, model, day, at, cost_micro)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, accountID, ticketID, tier, tm.Model, day, now.UnixNano(), grant)
		if err != nil {
			return err
		}
		rowID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		var budget *BudgetError
		if errors.As(err, &budget) {
			return nil, err
		}
		return nil, fmt.Errorf("record spending: %w", err)
	}
	return &reservation{l: l, id: rowID, worst: grant, prices: tm.Prices}, nil
}

// counted is the SQL for what a booking counts as against the daily-style
// limits: its own amount, except that an unsettled booking larger than the
// expected cost counts as the expected cost. The number comes from this
// program, never from outside, so it is written into the query text.
func (l *ledger) counted() string {
	if l.expectedHeld <= 0 {
		return "cost_micro"
	}
	return fmt.Sprintf("CASE WHEN settled = 0 AND cost_micro > %d THEN %d ELSE cost_micro END", l.expectedHeld, l.expectedHeld)
}

// ceilings lists, in the order they are reported, the room left under each
// limit that applies to this account and tier today. Money that is only
// reserved counts as spent, so the room can never be promised twice.
func (l *ledger) ceilings(tx sqlTX, accountID, ticketID string, tier Tier, limit budgetLimits, day string) ([]ceiling, error) {
	today, total, err := sums(tx, accountID, day, l.counted())
	if err != nil {
		return nil, err
	}
	out := []ceiling{{"total", limit.total - total}, {"daily", limit.daily - today}}

	if cap, capped := limit.tierDaily[tier]; capped {
		var onTier int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(`+l.counted()+`), 0) FROM ledger WHERE account_id = ? AND tier = ? AND day = ?`,
			accountID, tier, day).Scan(&onTier); err != nil {
			return nil, err
		}
		out = append(out, ceiling{"tier", cap - onTier})
	}
	if l.globalDaily > 0 {
		var all int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(`+l.counted()+`), 0) FROM ledger WHERE day = ?`, day).Scan(&all); err != nil {
			return nil, err
		}
		if l.asleep(all) {
			out = append(out, ceiling{"sleep", 0}) // nothing may start until the next UTC day
		}
		out = append(out, ceiling{"global", l.globalDaily - all})
	}
	if project, cap, capped := l.projectCap(ticketID); capped {
		var spent int64
		prefix := project + "/"
		if err := tx.QueryRow(`SELECT COALESCE(SUM(`+l.counted()+`), 0) FROM ledger WHERE day = ? AND substr(ticket_id, 1, ?) = ?`,
			day, len(prefix), prefix).Scan(&spent); err != nil {
			return nil, err
		}
		out = append(out, ceiling{"project", cap - spent})
	}
	return out, nil
}

// sums returns what an account has spent today and in total, counting money
// that is merely reserved at its worst-case value.
func sums(q interface {
	QueryRow(string, ...any) *sql.Row
}, accountID, day, counted string) (today, total int64, err error) {
	err = q.QueryRow(`SELECT
			COALESCE(SUM(CASE WHEN day = ? THEN `+counted+` ELSE 0 END), 0),
			COALESCE(SUM(cost_micro), 0)
		FROM ledger WHERE account_id = ?`, day, accountID).Scan(&today, &total)
	return today, total, err
}

// spendSummary is what the ledger knows about one account's spending.
type spendSummary struct {
	todayMicro, totalMicro int64
	// heldTodayMicro is today's booked money that is not final: reservations
	// in flight and parked runs waiting for their real charge.
	heldTodayMicro int64
	requestsToday  int
	firstDay       string // empty when nothing was ever recorded
	// tierToday is today's spending on each tier, in micro-dollars.
	tierToday map[Tier]int64
}

// spendByAccount reads every account's spending and tier breakdown in one read
// transaction so account totals and tier totals see the same snapshot.
func (l *ledger) spendByAccount() (map[string]spendSummary, error) {
	day := dayOf(l.now())
	tx, err := l.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT account_id,
			COALESCE(SUM(CASE WHEN day = ? THEN cost_micro ELSE 0 END), 0),
			COALESCE(SUM(cost_micro), 0),
			COALESCE(SUM(CASE WHEN day = ? THEN 1 ELSE 0 END), 0),
			MIN(day),
			COALESCE(SUM(CASE WHEN day = ? AND settled = 0 THEN cost_micro ELSE 0 END), 0)
		FROM ledger GROUP BY account_id`, day, day, day)
	if err != nil {
		return nil, err
	}
	out := map[string]spendSummary{}
	for rows.Next() {
		var (
			id string
			s  spendSummary
		)
		if err := rows.Scan(&id, &s.todayMicro, &s.totalMicro, &s.requestsToday, &s.firstDay, &s.heldTodayMicro); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = s
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	if err := l.addTierSpending(tx, out, day); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// addTierSpending fills in each account's spending on each tier today.
func (l *ledger) addTierSpending(tx *sql.Tx, out map[string]spendSummary, day string) error {
	rows, err := tx.Query(`SELECT account_id, tier, COALESCE(SUM(cost_micro), 0)
		FROM ledger WHERE day = ? GROUP BY account_id, tier`, day)
	if err != nil {
		return err
	}
	for rows.Next() {
		var (
			id, tier string
			micro    int64
		)
		if err := rows.Scan(&id, &tier, &micro); err != nil {
			rows.Close()
			return err
		}
		s := out[id]
		if s.tierToday == nil {
			s.tierToday = map[Tier]int64{}
		}
		s.tierToday[Tier(tier)] = micro
		out[id] = s
	}
	return errors.Join(rows.Err(), rows.Close())
}

// reservation is one open row in the ledger.
type reservation struct {
	l      *ledger
	id     int64
	worst  int64
	prices Prices

	mu   sync.Mutex
	done bool
}

func (r *reservation) MaxCostUSD() float64 { return usdOf(r.worst) }

func (r *reservation) finish() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return errors.New("reservation already settled or cancelled")
	}
	r.done = true
	return nil
}

// Settle implements Reservation.
func (r *reservation) Settle(u Usage) (float64, error) {
	if u.PromptTokens < 0 || u.CompletionTokens < 0 || u.CachedTokens < 0 || u.CachedTokens > u.PromptTokens {
		return 0, fmt.Errorf("impossible token counts: %+v", u)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return 0, errors.New("reservation already settled or cancelled")
	}
	cost := costMicro(r.prices, u)
	_, err := r.l.db.Exec(`UPDATE ledger SET prompt_tokens = ?, completion_tokens = ?, cached_tokens = ?,
		cost_micro = ?, settled = 1 WHERE id = ?`, u.PromptTokens, u.CompletionTokens, u.CachedTokens, cost, r.id)
	if err != nil {
		return 0, fmt.Errorf("record spending: %w", err)
	}
	r.done = true
	return usdOf(cost), nil
}

// SettleUSD implements Reservation.
func (r *reservation) SettleUSD(costUSD float64, u Usage) (float64, error) {
	if costUSD < 0 || math.IsNaN(costUSD) || math.IsInf(costUSD, 0) {
		return 0, fmt.Errorf("impossible cost: %v", costUSD)
	}
	if u.PromptTokens < 0 || u.CompletionTokens < 0 || u.CachedTokens < 0 || u.CachedTokens > u.PromptTokens {
		return 0, fmt.Errorf("impossible token counts: %+v", u)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return 0, errors.New("reservation already settled or cancelled")
	}
	cost := microOf(costUSD)
	_, err := r.l.db.Exec(`UPDATE ledger SET prompt_tokens = ?, completion_tokens = ?, cached_tokens = ?,
		cost_micro = ?, settled = 1 WHERE id = ?`, u.PromptTokens, u.CompletionTokens, u.CachedTokens, cost, r.id)
	if err != nil {
		return 0, fmt.Errorf("record spending: %w", err)
	}
	r.done = true
	return usdOf(cost), nil
}

// Park implements Reservation.
func (r *reservation) Park(ref string, u Usage) error {
	if ref == "" {
		return errors.New("a parked run needs the service's name for it")
	}
	if u.PromptTokens < 0 || u.CompletionTokens < 0 || u.CachedTokens < 0 || u.CachedTokens > u.PromptTokens {
		return fmt.Errorf("impossible token counts: %+v", u)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return errors.New("reservation already settled or cancelled")
	}
	// cost_micro keeps the worst case and settled stays 0: the row counts
	// against every ceiling until SettleParked replaces the figure.
	_, err := r.l.db.Exec(`UPDATE ledger SET prompt_tokens = ?, completion_tokens = ?, cached_tokens = ?,
		remote_ref = ? WHERE id = ? AND settled = 0`, u.PromptTokens, u.CompletionTokens, u.CachedTokens, ref, r.id)
	if err != nil {
		return fmt.Errorf("record the parked run: %w", err)
	}
	r.done = true
	return nil
}

// Parked implements Ledger.
func (l *ledger) Parked() ([]ParkedCharge, error) {
	rows, err := l.db.Query(`SELECT id, account_id, ticket_id, tier, remote_ref, cost_micro, at
		FROM ledger WHERE settled = 0 AND remote_ref != '' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list parked runs: %w", err)
	}
	defer rows.Close()
	var out []ParkedCharge
	for rows.Next() {
		var (
			p    ParkedCharge
			cost int64
			at   int64
		)
		if err := rows.Scan(&p.ID, &p.AccountID, &p.TicketID, &p.Tier, &p.Ref, &cost, &at); err != nil {
			return nil, err
		}
		p.CapUSD, p.At = usdOf(cost), time.Unix(0, at)
		out = append(out, p)
	}
	return out, rows.Err()
}

// SettleParked implements Ledger.
func (l *ledger) SettleParked(id int64, costUSD float64) error {
	if costUSD < 0 || math.IsNaN(costUSD) || math.IsInf(costUSD, 0) {
		return fmt.Errorf("impossible cost: %v", costUSD)
	}
	res, err := l.db.Exec(`UPDATE ledger SET cost_micro = ?, settled = 1
		WHERE id = ? AND settled = 0 AND remote_ref != ''`, microOf(costUSD), id)
	if err != nil {
		return fmt.Errorf("record spending: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("run %d is not waiting to be settled", id)
	}
	return nil
}

// Cancel implements Reservation.
func (r *reservation) Cancel() {
	if r.finish() != nil {
		return
	}
	// If this write fails the worst-case amount simply stays on the books,
	// which is the safe direction to be wrong in.
	r.l.db.Exec(`DELETE FROM ledger WHERE id = ? AND settled = 0`, r.id)
}

type sqlTX interface {
	Exec(query string, args ...any) (sql.Result, error)
	QueryRow(query string, args ...any) *sql.Row
}

type connTx struct {
	conn *sql.Conn
}

func (c connTx) Exec(query string, args ...any) (sql.Result, error) {
	return c.conn.ExecContext(context.Background(), query, args...)
}

func (c connTx) QueryRow(query string, args ...any) *sql.Row {
	return c.conn.QueryRowContext(context.Background(), query, args...)
}

// inTx runs fn in a BEGIN IMMEDIATE write transaction, committing only if it
// succeeds. Using BEGIN IMMEDIATE avoids SQLite deferred-lock upgrade deadlocks
// across concurrent handles.
func inTx(db *sql.DB, fn func(sqlTX) error) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()
	if err := fn(connTx{conn: conn}); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}
