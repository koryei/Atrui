// Package contract keeps the public "contracts" of a project's packages in
// memory, so an agent can ask "what does package pool offer?" and get an answer
// at once, without reading whole files.
//
// A contract is what a package's interface.go file exports: its exported
// types, functions, constants and variables, printed as bare Go signatures
// with comments and private parts left out. Agents use this to code against
// another package without ever looking at its private implementation.
//
// Files are read once and kept. Before answering, the cache checks whether a
// file changed on disk (one cheap file-information call) and reads it again
// only if it did.
//
// This file is the package's whole public surface. Start with New.
package contract

import "errors"

// Cache answers contract questions for one project. It is safe for
// concurrent use.
type Cache interface {
	// Get returns the contract of one package. The name may be given as "pool",
	// "internal/pool" or "internal/pool/interface.go".
	Get(pkg string) (string, error)

	// Packages lists the package names that have a contract, sorted.
	Packages() []string

	// All returns every contract, ordered by file path, each headed by a line
	// naming its file. The result only changes when a contract file changes,
	// which makes it suitable for a fixed prompt prefix.
	All() string
}

// ErrNoContract means the package has no interface.go file.
var ErrNoContract = errors.New("no contract for that package")
