// Package swarm carries the default swarm configuration files inside the
// atrui binary, so `atrui init` can write a ready-to-edit copy into any
// project without needing this repository checked out.
//
// The files next to this one (seats.yaml, TASKS.jsonl) are the single source
// of truth: edit them here and the next build picks the change up.
package swarm

import "embed"

// Templates holds the default seats.yaml and TASKS.jsonl.
//
//go:embed seats.yaml TASKS.jsonl
var Templates embed.FS
