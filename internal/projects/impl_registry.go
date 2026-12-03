package projects

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"gopkg.in/yaml.v3"
)

type fileRegistry struct {
	mu   sync.Mutex // one change at a time inside this program
	path string
}

type fileFormat struct {
	Projects []Project `yaml:"projects"`
}

func open(path string) (Registry, error) {
	if path == "" {
		var err error
		if path, err = defaultPath(); err != nil {
			return nil, err
		}
	}
	return &fileRegistry{path: path}, nil
}

// defaultPath is $ATRUI_HOME/projects.yaml, else ~/.atrui/projects.yaml.
func defaultPath() (string, error) {
	if home := os.Getenv("ATRUI_HOME"); home != "" {
		return filepath.Join(home, "projects.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find the home folder: %w", err)
	}
	return filepath.Join(home, ".atrui", "projects.yaml"), nil
}

func (r *fileRegistry) File() string { return r.path }

func (r *fileRegistry) load() ([]Project, error) {
	data, err := os.ReadFile(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f fileFormat
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("read %s: %w", r.path, err)
	}
	return f.Projects, nil
}

// save writes the list to a temporary file and renames it into place, so a
// crash can never leave half a file behind.
func (r *fileRegistry) save(list []Project) error {
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	data, err := yaml.Marshal(fileFormat{Projects: list})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}

func (r *fileRegistry) List() ([]Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, err := r.load()
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, err
}

func (r *fileRegistry) Add(p Project) (Project, error) {
	p, err := normalize(p)
	if err != nil {
		return Project{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	list, err := r.load()
	if err != nil {
		return Project{}, err
	}
	for _, existing := range list {
		if existing.Name == p.Name || existing.Path == p.Path {
			return Project{}, fmt.Errorf("%w: %q at %s", ErrExists, existing.Name, existing.Path)
		}
	}
	return p, r.save(append(list, p))
}

func (r *fileRegistry) Remove(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	list, err := r.load()
	if err != nil {
		return err
	}
	for i, p := range list {
		if p.Name == name {
			return r.save(append(list[:i], list[i+1:]...))
		}
	}
	return fmt.Errorf("%w: %q", ErrNotFound, name)
}

// normalize fills in defaults and rejects values that make no sense.
func normalize(p Project) (Project, error) {
	abs, err := filepath.Abs(p.Path)
	if err != nil || p.Path == "" {
		return p, fmt.Errorf("%w: a folder is required", ErrInvalid)
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return p, fmt.Errorf("%w: %s is not a folder", ErrInvalid, abs)
	}
	p.Path = abs
	if p.Name == "" {
		p.Name = filepath.Base(abs)
	}
	if p.Mode == "" {
		p.Mode = ModeStandard
	}
	if p.Mode != ModeStandard && p.Mode != ModeMoonshot {
		return p, fmt.Errorf("%w: mode must be standard or moonshot, not %q", ErrInvalid, p.Mode)
	}
	if p.Promote == "" {
		p.Promote = PromotePR
	}
	if p.Promote != PromotePR && p.Promote != PromoteMerge {
		return p, fmt.Errorf("%w: promote must be pr or merge, not %q", ErrInvalid, p.Promote)
	}
	if p.DailyBudgetUSD < 0 {
		return p, fmt.Errorf("%w: the daily budget cannot be negative", ErrInvalid)
	}
	return p, nil
}
