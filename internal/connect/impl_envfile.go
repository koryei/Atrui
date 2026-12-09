package connect

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const placeholderPrefix = "REPLACE_WITH"

// readEnv reads KEY=VALUE lines from a .env file. A missing file is empty.
func readEnv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		name, value, ok := parseLine(line)
		if ok {
			values[name] = value
		}
	}
	return values, nil
}

func parseLine(line string) (name, value string, ok bool) {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	name, value, found := strings.Cut(line, "=")
	if !found {
		return "", "", false
	}
	value = strings.TrimSpace(value)
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}
	return strings.TrimSpace(name), value, true
}

// isReal is true for a value that is filled in and is not the example text.
func isReal(value string) bool {
	return value != "" && !strings.HasPrefix(value, placeholderPrefix)
}

// validEnvName reports whether name is a setting a program can be given: a letter
// or an underscore first, then letters, digits and underscores.
func validEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// setEnv writes the given variables into a .env file, replacing a line that
// already sets the same name and adding the others at the end. Everything else
// in the file (comments, other keys, order) stays exactly as it was. The file is
// private to its owner because it holds keys.
//
// A value is one line, so a newline in one is refused rather than written: it
// would end the line early and turn the rest of the value into other settings,
// which could replace a key or point Atrui at another address.
func setEnv(path string, values map[string]string, order []string) error {
	for name, value := range values {
		if !validEnvName(name) {
			return fmt.Errorf("%q is not a setting name", name)
		}
		if strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("the value of %s must be one line, without a line break", name)
		}
	}
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	lines := strings.Split(strings.TrimRight(string(existing), "\n"), "\n")
	if len(existing) == 0 {
		lines = nil
	}
	written := map[string]bool{}
	for i, line := range lines {
		name, _, ok := parseLine(line)
		if v, wanted := values[name]; ok && wanted {
			lines[i] = name + "=" + v
			written[name] = true
		}
	}
	for _, name := range order {
		if !written[name] {
			lines = append(lines, name+"="+values[name])
		}
	}
	return writeFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// writeFileAtomic writes next to the target and renames, so a crash can never
// leave a half-written config file.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".atrui-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ensureIgnored adds a line to .gitignore when it is not there yet, so the
// file of keys can never be committed by accident.
func ensureIgnored(dir, pattern string) error {
	path := filepath.Join(dir, ".gitignore")
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(line) == pattern {
			return nil
		}
	}
	text := string(existing)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return os.WriteFile(path, []byte(text+pattern+"\n"), 0o644)
}
