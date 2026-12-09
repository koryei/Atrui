package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/harness"
	"github.com/koryei/atrui/internal/notify"
	"github.com/koryei/atrui/internal/pool"
	"github.com/koryei/atrui/internal/sandbox"
)

// heldRunCostUSD is what a run's set-aside money counts as against the daily
// limits. Real runs cost 5 to 15 cents while the provider holds a dollar each,
// so this is a little above the usual cost: sized by what runs cost, not by the
// hold. Settled money always counts in full.
const heldRunCostUSD = 0.15

// swarmDirName is the folder (inside the project) holding seats.yaml and TASKS.jsonl.
const swarmDirName = "swarm"

// stateDirName is the folder (inside the project, git-ignored) for run-time
// state: the seat database and the per-ticket worktrees.
const stateDirName = ".atrui"

// app is the wiring point: it owns one instance of each black-box package and
// is the only place that knows how they are connected. The packages themselves
// never import each other's internals, only their public contracts.
type app struct {
	dir      string
	pool     pool.Pool
	board    blackboard.Board
	env      sandbox.Environment
	harness  harness.Harness
	notifier notify.Notifier
	// skipped are the accounts left out because their key is a placeholder.
	skipped []pool.Account
}

// newApp builds every component for the project in dir.
//
// daemon is true only for `atrui start`, the one command that hands out seats
// and runs agents. It changes three things:
//   - seats left "busy" by a run that died are freed (a read-only command such
//     as `atrui seats` must not do that, or it would wipe the flags of a daemon
//     that is running right now);
//   - tickets are merged into the project's git repository, which therefore has
//     to exist;
//   - every ticket gets its own git worktree.
//
// Read-only commands get a plain folder provisioner instead, which never
// touches git.
//
// Notifications are configured from the environment so that secrets never have
// to be written into a file that could be committed:
//
//	ATRUI_NOTIFY_PROVIDER  console (default), discord or telegram
//	ATRUI_WEBHOOK_URL      the Discord webhook address
//	ATRUI_BOT_TOKEN        Telegram bot token (or a Discord bot token, to read replies)
//	ATRUI_CHAT_ID          the Telegram chat to message
func newApp(dir string, daemon bool) (*app, error) {
	var skipped []pool.Account
	seats, err := pool.Open(filepath.Join(dir, swarmDirName, "seats.yaml"), pool.OpenOptions{
		DBPath:    filepath.Join(dir, stateDirName, "pool.db"),
		ResetBusy: daemon,
		// Money only set aside for a run counts at what a run usually costs
		// against the daily limits (see pool.OpenOptions.HeldRunCostUSD).
		HeldRunCostUSD: heldRunCostUSD,
		// Only the daemon hands out accounts, so only it leaves any out.
		SkipAccount: func(a pool.Account) bool {
			if daemon && hasPlaceholderKey(a) {
				skipped = append(skipped, a)
				return true
			}
			return false
		},
	})
	if err != nil {
		return nil, withInitHint(err)
	}

	a := &app{dir: dir, pool: seats, skipped: skipped}
	if err := a.openProject(daemon); err != nil {
		seats.Close()
		return nil, err
	}
	return a, nil
}

// newSharedApp builds the parts of a second project (board, sandbox, notifier)
// around a pool that another project already opened, so every project spends
// from the same accounts and the same ledger. Do not Close it: the pool
// belongs to the first app.
func newSharedApp(dir string, shared pool.Pool) (*app, error) {
	a := &app{dir: dir, pool: shared}
	if err := a.openProject(true); err != nil {
		return nil, err
	}
	return a, nil
}

// openProject opens the ticket board, the sandbox and the notifier.
func (a *app) openProject(daemon bool) error {
	tasks := filepath.Join(a.dir, swarmDirName, "TASKS.jsonl")
	worktrees := filepath.Join(a.dir, stateDirName, "worktrees")

	var err error
	if daemon {
		if a.board, err = blackboard.OpenRepo(tasks, a.dir, ""); err != nil {
			return withInitHint(err)
		}
		if a.env, err = sandbox.NewWorktree(a.dir, worktrees); err != nil {
			return fmt.Errorf("%w\n  hint: `atrui start` runs each ticket in a git worktree, so the project must be a git repository on branch main", err)
		}
	} else {
		if a.board, err = blackboard.Open(tasks); err != nil {
			return withInitHint(err)
		}
		a.env = sandbox.New(worktrees)
	}

	a.harness = harness.New()
	a.notifier, err = notify.New(notify.Config{
		Provider:   notify.Provider(os.Getenv("ATRUI_NOTIFY_PROVIDER")),
		WebhookURL: os.Getenv("ATRUI_WEBHOOK_URL"),
		BotToken:   os.Getenv("ATRUI_BOT_TOKEN"),
		ChatID:     os.Getenv("ATRUI_CHAT_ID"),
		Out:        os.Stderr,
		// A reply to an alert is an instruction. A private chat with a bot has
		// only the owner in it, but a group or a shared server has bystanders,
		// so their IDs are listed here and anyone else's reply is ignored.
		AllowedUserIDs: allowedUsers(),
	})
	return err
}

// allowedUsers reads who may answer an alert from the environment: the Discord
// or Telegram user IDs, as those platforms print them, separated by commas.
//
//   - DISCORD_ALLOWED_USER_IDS, for a Discord notifier
//   - TELEGRAM_ALLOWED_USER_IDS, for a Telegram notifier
//
// Both are read together so one variable works whichever provider is set; the
// IDs are different on each platform, so listing both is harmless.
func allowedUsers() []string {
	var ids []string
	for _, name := range []string{"DISCORD_ALLOWED_USER_IDS", "TELEGRAM_ALLOWED_USER_IDS"} {
		for _, id := range strings.Split(os.Getenv(name), ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// Close releases what the app holds open (the seat database).
func (a *app) Close() error { return a.pool.Close() }

// withInitHint turns "file not found" into advice a newcomer can act on.
func withInitHint(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w\n  hint: run `atrui init` in this project first (or pass --dir)", err)
	}
	return err
}

// newFlagSet creates the flag set every command shares: --dir picks the
// project folder.
func newFlagSet(name string, stderr io.Writer) (*flag.FlagSet, *string) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", ".", "project folder that holds (or will hold) the swarm/ folder")
	return flags, dir
}

// usageError marks a mistake in the flags a person typed. The flag package has
// already printed an explanation, so the caller only needs the exit code.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// parseFlags parses args, flagging genuine mistakes as usageError while letting
// a plain -h pass through as flag.ErrHelp.
func parseFlags(flags *flag.FlagSet, args []string) error {
	err := flags.Parse(args)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	return usageError{err}
}
