package main

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/koryei/atrui/internal/blackboard"
	"github.com/koryei/atrui/internal/pool"
)

// Some work deserves a stronger model than its size suggests: the maths of a
// physics engine, a shader, rendering code. Two ways to say so, both only ever
// raise the model, never lower it:
//
//   - for one goal, write `tier:astra` anywhere in it (also `tier:sol`);
//   - for a whole project, list words in .atrui/tiers, one rule per line:
//
//         astra: graphics, physics, shader, engine
//         sol: auth, payments
//
//     A task matches a rule when one of its words appears in its title, its
//     role or its file names. Boilerplate and wiring match nothing, so they keep
//     running on the cheap model.

// tiersFile is where a project keeps its rules, inside its .atrui folder.
const tiersFile = "tiers"

// tierNames are the ways a person may name a tier.
var tierNames = map[string]pool.Tier{
	"1": pool.TierVolume, "particle": pool.TierVolume, "tier1": pool.TierVolume, "tier1_particle": pool.TierVolume,
	"2": pool.TierBrain, "sol": pool.TierBrain, "brain": pool.TierBrain, "tier2": pool.TierBrain, "tier2_openai": pool.TierBrain,
	"3": pool.TierAstra, "astra": pool.TierAstra, "tier3": pool.TierAstra, "tier3_astra": pool.TierAstra,
}

// parseTier turns what a person wrote into a tier.
func parseTier(name string) (pool.Tier, bool) {
	tier, ok := tierNames[strings.ToLower(strings.TrimSpace(name))]
	return tier, ok
}

var goalTierToken = regexp.MustCompile(`(?i)(^|\s)tier[:=]([a-z0-9_]+)`)

// extractGoalTier takes a `tier:...` mark out of a goal's words and returns the
// words without it, and the tier. A mark that names no tier is left alone, so
// ordinary sentences are never changed by accident.
func extractGoalTier(text string) (string, pool.Tier) {
	var found pool.Tier
	cleaned := goalTierToken.ReplaceAllStringFunc(text, func(match string) string {
		name := match[strings.IndexAny(match, ":=")+1:]
		tier, ok := parseTier(name)
		if !ok || found != "" {
			return match
		}
		found = tier
		return match[:len(match)-len(strings.TrimLeft(match, " \t\r\n"))] // keep the space before it
	})
	if found == "" {
		return text, ""
	}
	return strings.Join(strings.Fields(cleaned), " "), found
}

// tierRule says that tasks about these words need at least this tier.
type tierRule struct {
	tier  pool.Tier
	words []string
}

// readTierRules reads the project's rules. Lines that cannot be understood are
// skipped: a typo must not stop the work.
func readTierRules(dir string) []tierRule {
	var rules []tierRule
	for _, line := range strings.Split(readSmallFile(filepath.Join(dir, stateDirName, tiersFile)), "\n") {
		line, _, _ = strings.Cut(line, "#")
		name, list, found := strings.Cut(line, ":")
		if !found {
			name, list, found = strings.Cut(line, "=")
		}
		tier, ok := parseTier(name)
		if !found || !ok {
			continue
		}
		rule := tierRule{tier: tier}
		for _, w := range strings.Split(list, ",") {
			if w = strings.ToLower(strings.TrimSpace(w)); w != "" {
				rule.words = append(rule.words, w)
			}
		}
		rules = append(rules, rule)
	}
	return rules
}

var wordSplit = regexp.MustCompile(`[^a-z0-9]+`)

// wordsOf lists the lower-case words in some text, and in file names (the
// folders and the name without its extension count as words).
func wordsOf(parts ...string) map[string]bool {
	words := map[string]bool{}
	for _, part := range parts {
		for _, w := range wordSplit.Split(strings.ToLower(part), -1) {
			if w != "" {
				words[w] = true
			}
		}
	}
	return words
}

// matches says whether a task mentions one of the rule's words. A plural also
// counts ("shaders" for "shader").
func (r tierRule) matches(words map[string]bool) bool {
	for _, w := range r.words {
		if words[w] || words[w+"s"] || words[w+"es"] {
			return true
		}
	}
	return false
}

// pinFor is the lowest tier a ticket may run on: the highest of the tier its
// goal asked for and what the project's rules say about its title and files.
func (o *orchestrator) pinFor(t blackboard.Ticket) pool.Tier {
	pin, _ := parseTier(t.Tier)
	words := wordsOf(append([]string{t.Title, t.Role}, t.FileScope...)...)
	for _, rule := range readTierRules(o.repo) {
		if rule.tier.Rank() > pin.Rank() && rule.matches(words) {
			pin = rule.tier
		}
	}
	return pin
}
