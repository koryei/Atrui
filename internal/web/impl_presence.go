package web

import (
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Presence: who has the dashboard open right now, and which goal each person
// is looking at. Everything lives in memory and fades after a short silence,
// so nothing about a person is kept.
const (
	// presenceTTL is how long a person stays "online" after their last beat.
	presenceTTL = 20 * time.Second
	// maxPeople bounds the table; a flood of made-up visitors cannot grow it.
	maxPeople   = 64
	maxNameRune = 40
)

type person struct {
	name, role, focus string
	seen              time.Time
}

type presence struct {
	now    func() time.Time
	mu     sync.Mutex
	people map[string]person
}

func newPresence(now func() time.Time) *presence {
	return &presence{now: now, people: map[string]person{}}
}

// beat records that a person is here and what they are looking at.
func (p *presence) beat(id, name, role, focus string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked()
	if _, known := p.people[id]; !known && len(p.people) >= maxPeople {
		return
	}
	p.people[id] = person{name: name, role: role, focus: focus, seen: p.now()}
}

func (p *presence) pruneLocked() {
	for id, who := range p.people {
		if p.now().Sub(who.seen) > presenceTTL {
			delete(p.people, id)
		}
	}
}

// online lists everyone who is here, the asker marked, in a steady order
// (the owner first, then by name).
func (p *presence) online(you string) PresenceView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneLocked()
	view := PresenceView{People: []PersonView{}}
	for id, who := range p.people {
		view.People = append(view.People, PersonView{ID: id, Name: who.name, Role: who.role, Focus: who.focus, You: id == you})
	}
	sort.Slice(view.People, func(i, j int) bool {
		a, b := view.People[i], view.People[j]
		if (a.Role == string(roleOwner)) != (b.Role == string(roleOwner)) {
			return a.Role == string(roleOwner)
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	return view
}

// focusID is what a goal id looks like; anything else is dropped.
var focusID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// cleanName keeps a shown name short and free of control characters.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > maxNameRune {
		s = string([]rune(s)[:maxNameRune])
	}
	return s
}

// servePresence answers a heartbeat (POST, with the goal being looked at) and
// a plain look (GET) with who is online.
func servePresence(w http.ResponseWriter, r *http.Request, book *presence) {
	who := identityOf(r.Context())
	if r.Method == http.MethodPost {
		if !sameOriginJSON(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "this request did not come from the dashboard"})
			return
		}
		var body struct {
			Focus string `json:"focus"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "send {\"focus\": \"a goal id\"}"})
			return
		}
		focus := ""
		if focusID.MatchString(body.Focus) {
			focus = body.Focus
		}
		book.beat(who.ID, who.Name, string(roleOf(r.Context())), focus)
	}
	writeJSON(w, http.StatusOK, book.online(who.ID))
}
