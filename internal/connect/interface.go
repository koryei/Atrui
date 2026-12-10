// Package connect is how a person plugs an AI provider into Atrui without
// editing any file by hand. It knows which providers exist, checks that a key
// really works (and says so in plain English when it does not), and writes the
// result into the project's two config files:
//
//   - .env              holds the secret keys (private, never committed)
//   - swarm/seats.yaml  lists the accounts and seats Atrui may use
//
// The package does not ask any questions itself. The setup wizard in the
// command-line program asks, then calls Validate and Save from here.
//
// This file is the package's whole public surface. Start with Catalog.
package connect

import (
	"context"
	"errors"
)

// Kind names one way of connecting a provider.
type Kind string

// The providers a person can connect.
const (
	// AgentRun is AgentRun Cloud: one or more API keys, pay per run.
	AgentRun Kind = "agentrun"
	// OpenAIKey is an OpenAI API key (pay per use).
	OpenAIKey Kind = "openai-key"
	// OpenAISubscription is a ChatGPT plan used through the Codex program.
	OpenAISubscription Kind = "openai-subscription"
	// ClaudeKey is an Anthropic API key (pay per use).
	ClaudeKey Kind = "claude-key"
	// ClaudeSubscription is a Claude plan used through Claude Code.
	ClaudeSubscription Kind = "claude-subscription"
	// VibeSubscription is a Mistral Vibe plan used through the `vibe` CLI.
	VibeSubscription Kind = "vibe-subscription"
	// Gateway is any server that speaks the OpenAI chat protocol:
	// OpenRouter, DeepSeek, a local Ollama and so on.
	Gateway Kind = "gateway"
	// Bedrock is Amazon Bedrock, reached with an AWS credential (an access
	// key and secret) or a single Bedrock API key.
	Bedrock Kind = "bedrock"
)

// Provider describes one choice in the setup menu.
type Provider struct {
	Kind Kind
	// Name and Blurb are shown to the person, in plain words.
	Name  string
	Blurb string
	// UsesKey says whether the person pastes API keys. Subscriptions sign in
	// with the provider's own program instead.
	UsesKey bool
	// AsksAddress and AsksModel say whether the wizard must ask for them; for
	// the others the defaults below are used.
	AsksAddress bool
	AsksModel   bool
	// UsesSecret says the key comes in two parts (an AWS access key id and a
	// secret key), so the wizard asks for the second one too.
	UsesSecret bool
	// AsksRegion says the wizard asks for an AWS region instead of an address.
	AsksRegion bool
	// DefaultAddress and DefaultModel are filled in when not asked.
	DefaultAddress string
	DefaultModel   string
	// Program is the command-line program a subscription needs ("codex").
	Program string
}

// Catalog lists every provider, in the order the menu shows them.
func Catalog() []Provider { return catalog() }

// Lookup finds a provider by kind.
func Lookup(kind Kind) (Provider, bool) { return lookup(kind) }

// Connection is everything needed to connect one provider.
type Connection struct {
	Kind Kind
	// Keys are the pasted API keys. AgentRun takes several (one account each);
	// every other key-based provider takes exactly one.
	Keys []string
	// Secret and SessionToken are the rest of an AWS credential (Bedrock):
	// the secret access key and the optional session token. Secret may be
	// empty, for a single Bedrock API key.
	Secret       string
	SessionToken string
	// Region is the AWS region for Bedrock (default us-east-1); Address is
	// built from it.
	Region string
	// Address and Model override the provider's defaults.
	Address string
	Model   string
	// DailyBudgetUSD is the most this connection may spend per day. Zero means
	// the provider's default.
	DailyBudgetUSD float64
	// Seats is how many subscription seats to add (subscriptions only).
	Seats int
}

// Saved says what Save changed, so the wizard can show it.
type Saved struct {
	// Accounts and Seats are the ids that were added.
	Accounts []string
	Seats    []string
	// EnvFile is the file the keys were written to.
	EnvFile string
	// Notes are things the person should know, in plain words (for example
	// that prices are estimates they may want to correct).
	Notes []string
}

// Errors a caller may test for with errors.Is.
var (
	// ErrKeyRejected: the provider answered but did not accept the key.
	ErrKeyRejected = errors.New("the provider did not accept this key")
	// ErrUnreachable: the provider could not be reached at all.
	ErrUnreachable = errors.New("could not reach the provider")
)

// Validate checks one key against the provider and returns nil when it works.
// Every error is already written in plain English and names what to do next.
func Validate(ctx context.Context, kind Kind, address, key string) error {
	return validate(ctx, kind, address, key)
}

// ValidateConnection checks a whole connection, including the parts beyond the
// first key (an AWS secret key for Bedrock).
func ValidateConnection(ctx context.Context, c Connection) error { return validateConnection(ctx, c) }

// Save writes a connection into dir's .env and swarm/seats.yaml. It never
// removes or changes anything already there: existing accounts, comments and
// keys stay as they are, and a key already in .env is replaced only when the
// same variable is set again.
func Save(dir string, c Connection) (Saved, error) { return save(dir, c) }

// Configured reports whether dir already has at least one provider that can
// work: an account whose key is really filled in, or a seat that has signed in.
func Configured(dir string) bool { return configured(dir) }

// Found is a provider whose key is already in the project's .env, so it can
// be connected without asking the person anything.
type Found struct {
	Kind Kind
	// Name is the provider's name as the person knows it.
	Name string
	// Vars are the .env variables that hold the keys, in order.
	Vars []string
	// Keys are the keys themselves, in the same order. Never print them.
	Keys []string
	// Address and Model are the provider's usual values (see Provider).
	Address string
	Model   string
}

// Detect looks in dir's .env for keys of the well-known providers
// (AGENTRUN_KEY_1, OPENAI_API_KEY, ANTHROPIC_API_KEY, OPENROUTER_API_KEY,
// DEEPSEEK_API_KEY). Placeholder values such as REPLACE_WITH_... are ignored.
func Detect(dir string) []Found { return detect(dir) }

// Adopt connects a provider found by Detect. The keys stay in .env under the
// names they already have; only swarm/seats.yaml gains an account that points
// at them. Running it twice adds nothing the second time.
func Adopt(dir string, f Found) (Saved, error) { return adopt(dir, f) }
