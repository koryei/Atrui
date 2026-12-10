package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/koryei/atrui/internal/relay"
)

const (
	relayFile       = "relay.json"
	defaultRelayURL = "https://app.atrui.tech"
)

// relayConfig is what this project remembers about its relay: where it is, the
// private key to this computer's room, and the address people use. The key is
// as sensitive as a password, so the file is readable by its owner only (and
// the whole .atrui folder is kept out of git).
type relayConfig struct {
	URL     string `json:"url"`
	Secret  string `json:"secret"`
	Key     string `json:"key,omitempty"`     // the relay's registration key, if it asks for one
	Address string `json:"address,omitempty"` // where visitors reach this computer, as the relay last told us
}

func relayConfigPath(dir string) string { return filepath.Join(dir, stateDirName, relayFile) }

// loadRelayConfig reads the saved relay settings. ok is false when none exist.
func loadRelayConfig(dir string) (cfg relayConfig, ok bool) {
	data, err := os.ReadFile(relayConfigPath(dir))
	if err != nil || json.Unmarshal(data, &cfg) != nil || cfg.Secret == "" {
		return relayConfig{}, false
	}
	return cfg, true
}

func saveRelayConfig(dir string, cfg relayConfig) error {
	path := relayConfigPath(dir)
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	// The file holds the relay key. MkdirAll leaves an existing folder's mode
	// alone, and older Atrui versions made .atrui world-readable.
	if err := os.Chmod(folder, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	// Write beside the file and rename, so a crash never leaves half a key.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// relaySettings combines what was saved with what was typed. A new key is made
// the first time; a different --url keeps the key but forgets the old address.
func relaySettings(dir, url, key string) (relayConfig, error) {
	cfg, ok := loadRelayConfig(dir)
	if !ok {
		cfg = relayConfig{Secret: relay.NewSecret()}
	}
	if url == "" {
		url = ifEmptyString(cfg.URL, defaultRelayURL)
	}
	if url != cfg.URL {
		cfg.URL, cfg.Address = url, ""
	}
	if key != "" {
		cfg.Key = key
	}
	if cfg.Secret == "" {
		return cfg, errors.New("could not make a room key")
	}
	return cfg, saveRelayConfig(dir, cfg)
}

func ifEmptyString(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
