package lessons

import (
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// stores gives every caller that opens the same file the same lock, so the
// planner, the workers and the command line never write over each other.
var stores sync.Map

type fileStore struct {
	path string
	mu   sync.Mutex
}

func open(dir string) Store {
	path := filepath.Join(dir, filepath.FromSlash(FileName))
	shared, _ := stores.LoadOrStore(path, &fileStore{path: path})
	return shared.(*fileStore)
}

func idOf(signature string) string {
	return fmt.Sprintf("%x", sha1.Sum([]byte(signature)))[:8]
}

// read returns the lessons in the file. A missing file is no lessons; a line
// that cannot be read is skipped, so one bad line never loses the others.
func (s *fileStore) read() ([]Lesson, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Lesson
	for _, line := range strings.Split(string(data), "\n") {
		var l Lesson
		if strings.TrimSpace(line) != "" && json.Unmarshal([]byte(line), &l) == nil && l.Signature != "" {
			list = append(list, l)
		}
	}
	return list, nil
}

// write replaces the file in one step, so a crash leaves the old or the new
// lessons, never half of each.
func (s *fileStore) write(list []Lesson) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// MkdirAll leaves an existing folder's mode alone, and older Atrui versions
	// made .atrui world-readable, so tighten our own folder every time.
	if filepath.Base(dir) == ".atrui" {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	var b strings.Builder
	for _, l := range list {
		line, err := json.Marshal(l)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), "lessons-*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

func (s *fileStore) Record(l Lesson) error {
	if strings.TrimSpace(l.Signature) == "" || strings.TrimSpace(l.What) == "" {
		return errors.New("a lesson needs a signature and a sentence about what happened")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.read()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for i := range list {
		if list[i].Signature == l.Signature {
			list[i].Seen++
			list[i].CostUSD += l.CostUSD
			list[i].Last = now
			if l.Fix != "" {
				list[i].Fix = l.Fix
			}
			return s.write(list)
		}
	}
	l.ID, l.Seen, l.First, l.Last = idOf(l.Signature), 1, now, now
	list = append(list, l)
	return s.write(trim(list))
}

// trim keeps the lessons most worth having: ones with a known fix, then those
// seen often, then the newest.
func trim(list []Lesson) []Lesson {
	if len(list) <= MaxLessons {
		return list
	}
	sort.SliceStable(list, func(i, j int) bool { return worth(list[i]) > worth(list[j]) })
	return list[:MaxLessons]
}

func worth(l Lesson) int64 {
	score := int64(l.Seen) * 1_000_000_000_000
	if l.Fix != "" {
		score += 1_000_000_000_000_000
	}
	return score + l.Last.Unix()
}

func (s *fileStore) Resolve(signature, fix string) error {
	if strings.TrimSpace(fix) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.read()
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].Signature == signature {
			list[i].Fix = fix
			list[i].Last = time.Now().UTC()
			return s.write(list)
		}
	}
	return nil
}

func (s *fileStore) List() ([]Lesson, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.read()
	sort.SliceStable(list, func(i, j int) bool { return list[i].Last.After(list[j].Last) })
	return list, err
}

func (s *fileStore) Forget(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.read()
	if err != nil {
		return false, err
	}
	kept := list[:0]
	for _, l := range list {
		if l.ID != id {
			kept = append(kept, l)
		}
	}
	if len(kept) == len(list) {
		return false, nil
	}
	return true, s.write(kept)
}
