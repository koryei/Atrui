// Package swarm carries the default swarm configuration files inside the
// atrui binary, so `atrui init` can write a ready-to-edit copy into any
// project without needing this repository checked out.
//
// seats.yaml is the single source of truth for the roster: edit it here and the
// next build picks the change up. The starter tickets come from
// TASKS.example.jsonl, NOT from TASKS.jsonl, which is Atrui's own work list.
package swarm

import "embed"

// Templates holds the default seats.yaml and the example tickets.
//
//go:embed seats.yaml TASKS.example.jsonl
var Templates embed.FS
