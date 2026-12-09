package update

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// ReadCache reads the remembered answer of the last check. A missing or
// damaged file is not an error: it only costs one extra check, so it is
// reported as "never checked".
func ReadCache(path string) (Cache, error) { return readCache(path) }

// WriteCache remembers an answer for next time.
func WriteCache(path string, c Cache) error { return writeCache(path, c) }

// readCache reads the remembered answer of the last check. A missing or
// damaged file is not an error: it only costs one extra check, so it is
// reported as "never checked".
func readCache(path string) (Cache, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Cache{}, nil
	}
	if err != nil {
		return Cache{}, err
	}
	var c Cache
	if err := json.Unmarshal(data, &c); err != nil {
		return Cache{}, nil
	}
	return c, nil
}

// writeCache remembers an answer for next time. The folder is made first, so
// the very first check on a new computer works.
func writeCache(path string, c Cache) error {
	dir := filepath.Dir(path)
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
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}
