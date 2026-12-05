package main

import (
	"context"
	"sync"
	"time"

	"github.com/koryei/atrui/internal/update"
)

const (
	// checkEvery is how long a remembered answer is trusted. A day is often
	// enough to notice a release without asking GitHub on every start.
	checkEvery = 24 * time.Hour
	// checkWait is how long the background check may take. It must never hold
	// up the program, so it gives up quickly.
	checkWait = 5 * time.Second
)

// newestKnown is the newest version the background check has seen. The screen
// reads it on every redraw, so it is kept behind a mutex.
var newestKnown struct {
	sync.Mutex
	version string
}

// autoUpdateCheck asks GitHub for the newest release in the background and
// remembers the answer for the screen.
//
// It never blocks the program and never reports a problem: being offline is
// not an error, it only means the note stays as it was. A remembered answer
// younger than checkEvery is trusted, so the network is asked at most once a
// day.
func autoUpdateCheck(ctx context.Context) {
	path := updateCachePath()
	if path == "" {
		return
	}
	if c, err := update.ReadCache(path); err == nil {
		remember(c.Latest)
		if time.Since(c.CheckedAt) < checkEvery {
			return
		}
	}

	ctx, cancel := context.WithTimeout(ctx, checkWait)
	defer cancel()
	release, err := update.NewChecker(update.Repo).Latest(ctx)
	if err != nil {
		return
	}
	remember(release.Version)
	update.WriteCache(path, update.Cache{CheckedAt: time.Now(), Latest: release.Version})
}

// remember keeps the newest version for the screen, ignoring anything that is
// not actually newer than this program.
func remember(version string) {
	newestKnown.Lock()
	defer newestKnown.Unlock()
	if update.Newer(version, update.Version) {
		newestKnown.version = version
	}
}

// updateAvailable is the newest version when it is newer than this program,
// and "" when there is nothing to offer. The screen shows a quiet note when it
// is set.
func updateAvailable() string {
	newestKnown.Lock()
	defer newestKnown.Unlock()
	return newestKnown.version
}

// forgetUpdate clears the note once an update has been installed.
func forgetUpdate() {
	newestKnown.Lock()
	defer newestKnown.Unlock()
	newestKnown.version = ""
}
