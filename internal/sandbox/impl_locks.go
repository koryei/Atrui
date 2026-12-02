package sandbox

import (
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// ScopesOverlap reports whether any path in a overlaps any path in b. Two
// paths overlap when they are the same or one is a folder containing the
// other: "internal/pool" overlaps "internal/pool/seat.go" but not
// "internal/pooling". An empty path means "the whole repo" and overlaps
// everything. The blackboard package uses this too, so tickets and
// environments agree on what a collision is.
func ScopesOverlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if pathsOverlap(x, y) {
				return true
			}
		}
	}
	return false
}

func pathsOverlap(a, b string) bool {
	a, b = normalizeScopePath(a), normalizeScopePath(b)
	if a == "" || b == "" {
		return true
	}
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// normalizeScopePath makes "./internal/pool/" and "internal/pool" compare equal.
func normalizeScopePath(p string) string {
	p = path.Clean(filepath.ToSlash(strings.TrimSpace(p)))
	if p == "." || p == "/" {
		return ""
	}
	return strings.Trim(p, "/")
}

// lockTable remembers which environment claims which scope. It has no lock of
// its own: the owning environment manager guards it.
type lockTable struct {
	claims map[string][]string // environment ID -> claimed scope
}

func newLockTable() *lockTable { return &lockTable{claims: map[string][]string{}} }

// conflicts lists every requested path that overlaps an existing claim. The
// result is sorted so error messages are stable.
func (t *lockTable) conflicts(scope []string) []ScopeConflict {
	var found []ScopeConflict
	for _, holder := range slices.Sorted(maps.Keys(t.claims)) {
		for _, requested := range scope {
			if ScopesOverlap([]string{requested}, t.claims[holder]) {
				found = append(found, ScopeConflict{Path: requested, HeldBy: holder})
			}
		}
	}
	return found
}

func (t *lockTable) claim(envID string, scope []string) { t.claims[envID] = slices.Clone(scope) }

func (t *lockTable) release(envID string) { delete(t.claims, envID) }
