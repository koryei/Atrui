package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/koryei/atrui/internal/contract"
	"github.com/koryei/atrui/internal/profile"
)

// workerContract is the fixed opening of every worker's instructions. It is
// the same for every ticket on purpose: the provider keeps a copy of text it
// has seen before and charges far less for it, but only while the start of the
// prompt stays byte-for-byte identical.
const workerContract = `# Worker CLI Contract

You are a worker in an automated team. Nobody can answer questions while you work.

- Change only the files named in your ticket's file scope.
- Write no explanations and no prose. Use tools, then stop.
- Never stop early or leave stubs: zero TODO/FIXME markers, zero ellipsis (...) placeholders, zero "not implemented" errors, and 100% parity with every required spec endpoint or metric.
- Run the ticket's acceptance command before you finish, and fix every failure until it exits 0.
- When you are finished, your commit summary is at most 12 words.
- Atrui commands you may run: "atrui contract <package>" (a package's public
  interface), "atrui lock <path>" (is a file in use by another ticket),
  "atrui ping --ask <question>" (ask the orchestrator), "atrui done --msg <summary>".
`

// prefixBlockTokens is the size the prefix is rounded up to: providers cache
// prompts in blocks of 128 tokens, so a prefix that ends exactly on a block
// boundary wastes none of the cached space.
const prefixBlockTokens = 128

// estimateTokens guesses a text's length in tokens (about four characters
// each). It is only a guess; the provider reports the real figure.
func estimateTokens(text string) int { return (len(text) + 3) / 4 }

// buildPrefix assembles the frozen system prefix for one project: the worker
// contract, the project's rules file (rulesPath, a local file; skipped when
// empty), SPEC.md, BRAND_KIT.md, and every package's public interface sorted
// by path. Nothing is fetched from the network. Missing optional files are
// skipped, so the same inputs always give the same bytes.
func buildPrefix(root, rulesPath string, contracts contract.Cache) (string, error) {
	var b strings.Builder
	b.WriteString(workerContract)

	// What the project is for comes right after the contract. It only changes
	// when the project's own description does, so the prefix stays cacheable.
	if prof, err := profile.Read(root); err == nil {
		fmt.Fprintf(&b, "\n# About this project\n\n%s\n", prof.Brief())
	}
	if rulesPath != "" {
		if err := appendFile(&b, "Project rules", rulesPath, true); err != nil {
			return "", err
		}
	}
	for _, name := range []string{"SPEC.md", "BRAND_KIT.md"} {
		if err := appendFile(&b, name, filepath.Join(root, name), false); err != nil {
			return "", err
		}
	}
	if contracts != nil {
		if all := contracts.All(); all != "" {
			fmt.Fprintf(&b, "\n# Package contracts\n\n%s\n", all)
		}
	}
	return padToBlock(b.String()), nil
}

// appendFile adds a titled section from a file. A missing file is an error
// only when required (a rules path the person configured must exist).
func appendFile(b *strings.Builder, title, path string, required bool) error {
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		fmt.Fprintf(b, "\n# %s\n\n%s\n", title, strings.TrimSpace(string(data)))
		return nil
	case os.IsNotExist(err) && !required:
		return nil
	default:
		return fmt.Errorf("read %s: %w", title, err)
	}
}

// padToBlock adds line breaks until the estimated length is a whole number
// of blocks.
func padToBlock(text string) string {
	tokens := estimateTokens(text)
	missing := (prefixBlockTokens - tokens%prefixBlockTokens) % prefixBlockTokens
	return text + strings.Repeat("\n", missing*4)
}
