package contract

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const contractFile = "interface.go"

// entry is one parsed contract and the file facts it was read from.
type entry struct {
	path    string // file path relative to the project root, with forward slashes
	modTime time.Time
	size    int64
	text    string
}

type cache struct {
	root string

	mu      sync.Mutex
	entries map[string]*entry // key: package folder relative to root, e.g. "internal/pool"
}

// New returns a cache for the project at root. Contracts are found by looking
// for interface.go files anywhere under root (hidden folders, vendor and
// testdata are skipped) and are read the first time they are asked for.
func New(root string) (Cache, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("find the project folder: %w", err)
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", root)
	}
	c := &cache{root: abs, entries: map[string]*entry{}}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.scan(); err != nil {
		return nil, err
	}
	return c, nil
}

// scan finds every contract file. The caller holds c.mu.
func (c *cache) scan() error {
	found := map[string]*entry{}
	err := filepath.WalkDir(c.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // an unreadable folder is skipped, not fatal
		}
		if d.IsDir() {
			name := d.Name()
			if path != c.root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != contractFile {
			return nil
		}
		rel, _ := filepath.Rel(c.root, path)
		rel = filepath.ToSlash(rel)
		dir := strings.TrimSuffix(strings.TrimSuffix(rel, contractFile), "/")
		if old, ok := c.entries[dir]; ok {
			found[dir] = old
		} else {
			found[dir] = &entry{path: rel}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("look for contracts: %w", err)
	}
	c.entries = found
	return nil
}

func (c *cache) Get(pkg string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key, ok := c.resolve(pkg)
	if !ok {
		// A package may have been added since the last scan.
		if err := c.scan(); err != nil {
			return "", err
		}
		if key, ok = c.resolve(pkg); !ok {
			return "", fmt.Errorf("%w: %q", ErrNoContract, pkg)
		}
	}
	return c.fresh(c.entries[key])
}

// resolve turns "pool", "internal/pool" or "internal/pool/interface.go" into a
// cache key. The caller holds c.mu.
func (c *cache) resolve(pkg string) (string, bool) {
	name := filepath.ToSlash(strings.TrimSpace(pkg))
	name = strings.TrimPrefix(name, "./")
	name = strings.TrimSuffix(strings.TrimSuffix(name, contractFile), "/")
	if name == "" {
		return "", false
	}
	if _, ok := c.entries[name]; ok {
		return name, true
	}
	// A bare name matches the one package folder with that last element.
	var match string
	for key := range c.entries {
		if key == name || strings.HasSuffix(key, "/"+name) {
			if match != "" {
				return "", false // ambiguous: ask for the longer name
			}
			match = key
		}
	}
	return match, match != ""
}

// fresh returns the entry's text, reading the file again if it changed.
// The caller holds c.mu.
func (c *cache) fresh(e *entry) (string, error) {
	info, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(e.path)))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", e.path, err)
	}
	if e.text != "" && info.ModTime().Equal(e.modTime) && info.Size() == e.size {
		return e.text, nil
	}
	text, err := exportedDeclarations(filepath.Join(c.root, filepath.FromSlash(e.path)))
	if err != nil {
		return "", err
	}
	e.text, e.modTime, e.size = text, info.ModTime(), info.Size()
	return e.text, nil
}

func (c *cache) Packages() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scan()
	names := make([]string, 0, len(c.entries))
	for key := range c.entries {
		names = append(names, key)
	}
	sort.Strings(names)
	return names
}

func (c *cache) All() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scan()
	keys := make([]string, 0, len(c.entries))
	for key := range c.entries {
		keys = append(keys, key)
	}
	// Sorting by the file path's bytes keeps the order identical on every
	// machine, which matters when the text is used as a cached prompt prefix.
	sort.Slice(keys, func(i, j int) bool { return c.entries[keys[i]].path < c.entries[keys[j]].path })

	var b strings.Builder
	for _, key := range keys {
		text, err := c.fresh(c.entries[key])
		if err != nil {
			continue // a file that cannot be parsed is left out, not fatal
		}
		fmt.Fprintf(&b, "// %s\n%s\n", c.entries[key].path, text)
	}
	return b.String()
}

// exportedDeclarations parses one Go file and prints only what it exports,
// as bare declarations without comments or function bodies.
func exportedDeclarations(path string) (string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return "", fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	ast.FileExports(file) // drops unexported names, fields and methods

	var b bytes.Buffer
	fmt.Fprintf(&b, "package %s\n", file.Name.Name)
	for _, decl := range file.Decls {
		if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.IMPORT {
			continue
		}
		if fn, ok := decl.(*ast.FuncDecl); ok {
			fn.Body = nil // signatures only
		}
		b.WriteByte('\n')
		// Printing a single declaration (not the whole file) leaves comments out.
		if err := printer.Fprint(&b, fset, decl); err != nil {
			return "", fmt.Errorf("print %s: %w", filepath.Base(path), err)
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}
