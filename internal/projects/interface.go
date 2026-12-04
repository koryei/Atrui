// Package projects keeps the list of projects one Atrui daemon looks after.
//
// The list lives in a small YAML file (by default ~/.atrui/projects.yaml, or
// $ATRUI_HOME/projects.yaml when that variable is set, which tests use to stay
// away from the real home folder). Each project has a folder, a daily money
// limit and a mode. The package only stores and checks this list; running the
// projects is the job of the program that wires everything together.
//
// This file is the package's whole public surface. Start with Open.
package projects

import "errors"

// Mode says how boldly a project spends its money.
type Mode string

const (
	// ModeStandard sends routine work to the everyday model and escalates
	// complex tickets only when spending is behind its daily target.
	ModeStandard Mode = "standard"
	// ModeMoonshot sends complex tickets to the strongest model always.
	ModeMoonshot Mode = "moonshot"
)

// Promotion says how finished work moves from the stage branch to main.
const (
	// PromotePR opens a pull request and leaves merging to a person.
	PromotePR = "pr"
	// PromoteMerge opens the pull request and merges it.
	PromoteMerge = "merge"
)

// Project is one registered project.
type Project struct {
	// Name is the short id used in events and in the money ledger. It comes
	// from the folder's name unless given.
	Name string `yaml:"name"`
	// Path is the project's folder (an absolute path).
	Path string `yaml:"path"`
	// DailyBudgetUSD is the most this project may spend per UTC day, inside
	// the global limit. Zero means "no project limit".
	DailyBudgetUSD float64 `yaml:"daily_budget_usd"`
	Mode           Mode    `yaml:"mode"`
	// Promote is "pr" (default) or "merge".
	Promote string `yaml:"promote,omitempty"`
	// RulesPath is a local file of rules put at the front of every prompt.
	RulesPath string `yaml:"rules_path,omitempty"`
	// PreviewCmd is a command that publishes a preview of finished work (for
	// example "vercel deploy --yes"). It runs in a fresh checkout of the
	// finished goal's code, and the last web address it prints becomes the
	// goal's preview link. Leave it empty to show no preview.
	PreviewCmd string `yaml:"preview_cmd,omitempty"`
	// PreviewURL is a fixed address to show on finished goals instead, for a
	// staging site that always shows the newest work. "{goal}" and "{commit}"
	// are replaced with the goal's id and its last commit. PreviewCmd wins
	// when both are set.
	PreviewURL string `yaml:"preview_url,omitempty"`
	// Groundbox switches QA routing to Groundbox sandboxes. It is accepted
	// but not used yet: Groundbox is not built, so it stays off.
	Groundbox bool `yaml:"groundbox,omitempty"`
}

// Registry reads and changes the project list. Every method re-reads the file,
// so several commands can use it at once; changes are written atomically.
type Registry interface {
	// Add registers a project. The name must be new, and the folder must exist.
	Add(p Project) (Project, error)
	// List returns every project, sorted by name.
	List() ([]Project, error)
	// Remove forgets a project (its folder is left alone).
	Remove(name string) error
	// File is the path of the YAML file.
	File() string
}

// Errors returned by this package.
var (
	ErrExists   = errors.New("a project with that name is already registered")
	ErrNotFound = errors.New("no project with that name")
	ErrInvalid  = errors.New("invalid project")
)

// Open returns the registry stored at path. An empty path means the default
// location. The file need not exist yet.
func Open(path string) (Registry, error) { return open(path) }
