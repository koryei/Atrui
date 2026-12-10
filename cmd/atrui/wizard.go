package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/koryei/atrui/internal/connect"
)

// wizard is the guided setup: it asks which provider to connect, checks each
// key straight away, and writes the config. It talks through in and out only,
// and every outside effect is a field, so tests can run a whole session from a
// script of typed answers.
type wizard struct {
	dir string
	in  *bufio.Reader
	out io.Writer

	// secret reads a value the person pastes. On a terminal it is hidden.
	secret   func() (string, error)
	validate func(ctx context.Context, c connect.Connection) error
	save     func(dir string, c connect.Connection) (connect.Saved, error)
	// signIn runs a seat's own sign-in program (Codex or Claude Code).
	signIn func(seatID string) error
	color  bool
}

func newWizard(dir string, in io.Reader, out io.Writer) *wizard {
	reader := bufio.NewReader(in)
	w := &wizard{
		dir: dir, in: reader, out: out,
		validate: connect.ValidateConnection, save: connect.Save, color: isTerminal(out),
	}
	w.secret = func() (string, error) { return readSecret(reader, in, out) }
	w.signIn = func(id string) error {
		return runSeatsLogin([]string{"--dir", dir, id}, out, out)
	}
	return w
}

func (w *wizard) paint(code, text string) string {
	if !w.color {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (w *wizard) good(format string, args ...any) {
	fmt.Fprintln(w.out, w.paint("32", "  ✓ ")+fmt.Sprintf(format, args...))
}

func (w *wizard) bad(format string, args ...any) {
	fmt.Fprintln(w.out, w.paint("31", "  ✗ ")+fmt.Sprintf(format, args...))
}

// ask prints a question and returns the trimmed answer, or the default when the
// person just presses Enter.
func (w *wizard) ask(question, fallback string) (string, error) {
	if fallback != "" {
		fmt.Fprintf(w.out, "  %s [%s] ", question, fallback)
	} else {
		fmt.Fprintf(w.out, "  %s ", question)
	}
	line, err := w.in.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", err
	}
	if answer := strings.TrimSpace(line); answer != "" {
		return answer, nil
	}
	return fallback, nil
}

// run is the whole conversation. It returns when the person is done, having
// connected at least one provider or chosen to stop.
func (w *wizard) run(ctx context.Context) (connected int, err error) {
	fmt.Fprintln(w.out, "\nWelcome to Atrui. Let's connect the AI that will do the work.")
	for {
		provider, ok, err := w.chooseProvider(connected)
		if err != nil || !ok {
			return connected, err
		}
		done, err := w.connectOne(ctx, provider)
		if err != nil {
			return connected, err
		}
		if done {
			connected++
		}
		again, err := w.ask("Connect another provider? (y/N)", "n")
		if err != nil || !strings.HasPrefix(strings.ToLower(again), "y") {
			return connected, err
		}
	}
}

func (w *wizard) chooseProvider(connected int) (connect.Provider, bool, error) {
	catalog := connect.Catalog()
	fmt.Fprintln(w.out, "\nWhat do you want to connect?")
	for i, p := range catalog {
		fmt.Fprintf(w.out, "  %d. %s\n     %s\n", i+1, p.Name, w.paint("2", p.Blurb))
	}
	choice, err := w.ask(fmt.Sprintf("Type a number (1-%d), or press Enter to stop:", len(catalog)), "")
	if err != nil || choice == "" {
		return connect.Provider{}, false, err
	}
	n, convErr := strconv.Atoi(choice)
	if convErr != nil || n < 1 || n > len(catalog) {
		w.bad("%q is not one of the numbers above.", choice)
		return w.chooseProvider(connected)
	}
	return catalog[n-1], true, nil
}

// connectOne collects what one provider needs, checks it and saves it. It
// reports false when the person gave up on this provider.
func (w *wizard) connectOne(ctx context.Context, p connect.Provider) (bool, error) {
	fmt.Fprintf(w.out, "\n%s\n", w.paint("1", p.Name))
	conn := connect.Connection{Kind: p.Kind}

	switch {
	case !p.UsesKey:
		if err := w.validate(ctx, conn); err != nil {
			w.bad("%v", err)
			return false, nil
		}
		w.good("%s is installed.", p.Program)
		seats, err := w.askNumber("How many seats (logins) do you want to use?", 1)
		if err != nil {
			return false, err
		}
		conn.Seats = seats
	default:
		switch {
		case p.AsksRegion:
			region, err := w.ask("AWS region:", "us-east-1")
			if err != nil {
				return false, err
			}
			conn.Region = region
		case p.AsksAddress:
			address, err := w.ask("Address of the service (for example https://openrouter.ai/api/v1):", "")
			if err != nil {
				return false, err
			}
			conn.Address = address
		}
		if p.UsesSecret {
			if err := w.collectAWS(ctx, &conn); err != nil {
				return false, err
			}
			if len(conn.Keys) == 0 {
				return false, nil
			}
		} else {
			keys, err := w.collectKeys(ctx, p, conn.Address)
			if err != nil || len(keys) == 0 {
				return false, err
			}
			conn.Keys = keys
		}
		if p.AsksModel {
			model, err := w.ask("Which model should it use?", p.DefaultModel)
			if err != nil {
				return false, err
			}
			conn.Model = model
		}
		if p.Kind != connect.AgentRun {
			daily, err := w.askNumber("Most you want to spend per day, in dollars:", 10)
			if err != nil {
				return false, err
			}
			conn.DailyBudgetUSD = float64(daily)
		}
	}

	saved, err := w.save(w.dir, conn)
	if err != nil {
		w.bad("Could not save: %v", err)
		return false, nil
	}
	w.report(p, saved)
	return true, w.offerSignIn(saved)
}

// collectKeys asks for keys until one is accepted (or, for AgentRun, until the
// person has added all they have).
func (w *wizard) collectKeys(ctx context.Context, p connect.Provider, address string) ([]string, error) {
	var keys []string
	for {
		prompt := "Paste your key (it will not be shown), or press Enter to skip:"
		if p.Kind == connect.AgentRun && len(keys) > 0 {
			prompt = "Paste another key, or press Enter if that is all:"
		}
		fmt.Fprintf(w.out, "  %s ", prompt)
		key, err := w.secret()
		if err != nil {
			return keys, err
		}
		if key = strings.TrimSpace(key); key == "" {
			return keys, nil
		}
		fmt.Fprintln(w.out)
		checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err = w.validate(checkCtx, connect.Connection{Kind: p.Kind, Address: address, Keys: []string{key}})
		cancel()
		if err != nil {
			w.bad("%v", err)
			continue
		}
		w.good("That key works.")
		keys = append(keys, key)
		if p.Kind != connect.AgentRun {
			return keys, nil
		}
	}
}

// collectAWS asks for the parts of an AWS credential and checks them together.
// The secret is optional: a Bedrock API key is one bearer token.
func (w *wizard) collectAWS(ctx context.Context, conn *connect.Connection) error {
	fmt.Fprintf(w.out, "  AWS access key id (or a Bedrock API key): ")
	key, err := w.secret()
	if err != nil || key == "" {
		return err
	}
	conn.Keys = []string{key}
	fmt.Fprintf(w.out, "  AWS secret access key (press Enter if you only have a Bedrock API key): ")
	secret, err := w.secret()
	if err != nil {
		return err
	}
	conn.Secret = secret
	if secret != "" {
		fmt.Fprintf(w.out, "  Session token, if the credential is temporary (press Enter otherwise): ")
		token, err := w.secret()
		if err != nil {
			return err
		}
		conn.SessionToken = token
	}
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := w.validate(checkCtx, *conn); err != nil {
		w.bad("%v", err)
		conn.Keys = nil // let the person give up on this provider
		return nil
	}
	w.good("Those AWS credentials work.")
	return nil
}

func (w *wizard) askNumber(question string, fallback int) (int, error) {
	for {
		answer, err := w.ask(question, strconv.Itoa(fallback))
		if err != nil {
			return 0, err
		}
		if n, convErr := strconv.Atoi(answer); convErr == nil && n > 0 {
			return n, nil
		}
		w.bad("Please type a whole number above zero.")
	}
}

func (w *wizard) report(p connect.Provider, saved connect.Saved) {
	names := append(append([]string{}, saved.Accounts...), saved.Seats...)
	if len(names) > 0 {
		w.good("Connected %s: %s.", p.Name, strings.Join(names, ", "))
	} else {
		w.good("Connected %s: the keys were added to the accounts you already have.", p.Name)
	}
	if saved.EnvFile != "" {
		fmt.Fprintf(w.out, "    Your keys are saved privately in %s (never committed to git).\n", saved.EnvFile)
	}
	for _, note := range saved.Notes {
		fmt.Fprintf(w.out, "    Note: %s\n", note)
	}
}

// offerSignIn lets a person sign in their new seats right away.
func (w *wizard) offerSignIn(saved connect.Saved) error {
	for _, id := range saved.Seats {
		answer, err := w.ask(fmt.Sprintf("Sign in %s now? (Y/n)", id), "y")
		if err != nil {
			return err
		}
		if strings.HasPrefix(strings.ToLower(answer), "n") {
			fmt.Fprintf(w.out, "    Later: atrui seats login %s\n", id)
			continue
		}
		if err := w.signIn(id); err != nil {
			w.bad("%v", err)
			continue
		}
		w.good("%s is signed in.", id)
	}
	return nil
}

// readSecret reads one line. On a real terminal the typing is hidden; anywhere
// else (a pipe, a test) the line is read as it comes.
func readSecret(reader *bufio.Reader, in io.Reader, out io.Writer) (string, error) {
	file, isFile := in.(*os.File)
	hide := isFile && isTerminal(file) && runtime.GOOS != "windows"
	if hide {
		off := exec.Command("stty", "-echo")
		off.Stdin = file
		if off.Run() == nil {
			defer func() {
				on := exec.Command("stty", "echo")
				on.Stdin = file
				on.Run()
			}()
		}
	}
	line, err := reader.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// runConnect is `atrui connect`.
func runConnect(args []string, stdout, stderr io.Writer) error {
	flags, dir := newFlagSet("connect", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	connected, err := newWizard(*dir, os.Stdin, stdout).run(context.Background())
	if err != nil {
		return err
	}
	if connected > 0 {
		fmt.Fprintln(stdout, "\nAll set. Run `atrui` to start working.")
	}
	return nil
}
