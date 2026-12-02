package blackboard

import "github.com/koryei/atrui/internal/sandbox"

// firstRunnable picks the first todo ticket that is safe to start:
//  1. every ticket it depends on is done, and
//  2. its file scope does not overlap any ticket already in progress.
//
// The scope rule is what lets many agents work in parallel without ever
// editing the same files.
func firstRunnable(tickets []Ticket) (Ticket, bool) {
	done := map[string]bool{}
	var busyScopes [][]string
	for _, t := range tickets {
		switch t.Status {
		case StatusDone:
			done[t.ID] = true
		case StatusInProgress:
			busyScopes = append(busyScopes, t.FileScope)
		}
	}

	for _, t := range tickets {
		if t.Status == StatusTodo && allDone(t.DependsOn, done) && !overlapsAny(t.FileScope, busyScopes) {
			return t, true
		}
	}
	return Ticket{}, false
}

func allDone(ids []string, done map[string]bool) bool {
	for _, id := range ids {
		if !done[id] {
			return false
		}
	}
	return true
}

func overlapsAny(scope []string, others [][]string) bool {
	for _, other := range others {
		if sandbox.ScopesOverlap(scope, other) {
			return true
		}
	}
	return false
}
