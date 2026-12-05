// Package profile works out, from a project's own folder, what the project is
// for and what it is made of, with no model call and no cost.
//
// The result is a short "brief" that Atrui puts at the front of every agent's
// instructions, so each agent knows what it is helping to build, and a small
// summary that `atrui projects` and the dashboards show.
//
// Where the facts come from, in order of trust:
//
//  1. .atrui/about.md, a few lines the owner may write. It always wins.
//  2. The first real paragraph of README.md.
//  3. The description in package.json, Cargo.toml or pyproject.toml.
//  4. The module name in go.mod.
//
// The profile never sends anything anywhere; it only reads files that are
// already in the project, and never reads .env files.
//
// This file is the package's whole public surface. Start with Read.
package profile

import "time"

// AboutFile is where the owner may describe the project in their own words,
// relative to the project's folder.
const AboutFile = ".atrui/about.md"

// StoredFile is where Refresh keeps the last profile, relative to the
// project's folder, so other programs can read it without deriving it again.
const StoredFile = ".atrui/profile.json"

// Profile is what Atrui knows about one project.
type Profile struct {
	// Name is the folder's name.
	Name string `json:"name"`
	// About is the owner's own description from .atrui/about.md, in full (it is
	// capped at MaxAboutBytes). Empty when there is no such file.
	About string `json:"about,omitempty"`
	// Purpose is one sentence on what the project is for, taken from the
	// project's own files. Empty when nothing says.
	Purpose string `json:"purpose,omitempty"`
	// PurposeFrom says which file Purpose came from.
	PurposeFrom string `json:"purpose_from,omitempty"`
	// Stack lists the languages and tools found, for example "Go" or "pnpm".
	Stack []string `json:"stack,omitempty"`
	// Files is how many files git tracks (0 when it is not a git folder).
	Files int `json:"files,omitempty"`
	// Head is the short id of the commit the profile was read at.
	Head string `json:"head,omitempty"`
	// ReadAt is when the profile was derived.
	ReadAt time.Time `json:"read_at"`
}

// MaxAboutBytes caps how much of .atrui/about.md is used.
const MaxAboutBytes = 2000

// Read derives the profile of the project in dir. A project with no README, no
// manifest and no about.md still has a profile (its name and stack); Read only
// fails when dir cannot be read at all.
func Read(dir string) (Profile, error) { return read(dir) }

// Refresh derives the profile and saves it in StoredFile when it changed. It
// returns the profile and whether the stored copy was updated.
func Refresh(dir string) (Profile, bool, error) { return refresh(dir) }

// Load returns the profile Refresh last saved, and false when there is none.
func Load(dir string) (Profile, bool) { return load(dir) }

// Brief is the text put at the front of every agent's instructions: what the
// project is, and what it is made of. It depends only on the project's own
// words and stack, never on the date or the commit, so it stays byte for byte
// the same until the project's description changes. That keeps the provider's
// prompt cache valid.
func (p Profile) Brief() string { return p.brief() }

// Summary is the one line shown in lists: the project's purpose in a few
// words, or a note that nothing describes it yet.
func (p Profile) Summary() string { return p.summary() }
