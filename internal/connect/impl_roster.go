package connect

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"
)

// roster is seats.yaml read as a tree, so adding an account keeps every comment
// and every existing entry exactly as the person left it.
type roster struct {
	path string
	doc  *yaml.Node
	top  *yaml.Node // the mapping at the top of the document
}

func openRoster(path string) (*roster, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		doc := &yaml.Node{Kind: yaml.DocumentNode}
		top := &yaml.Node{Kind: yaml.MappingNode, HeadComment: "Written by `atrui connect`. Safe to edit by hand."}
		doc.Content = []*yaml.Node{top}
		return &roster{path: path, doc: doc, top: top}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s is not valid: %w. Fix it, or move it aside, and try again", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		// An empty file: start a fresh mapping.
		top := &yaml.Node{Kind: yaml.MappingNode}
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{top}}
	}
	top := doc.Content[0]
	if top.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s does not have the expected layout (a list of settings at the top)", path)
	}
	return &roster{path: path, doc: &doc, top: top}, nil
}

// list finds (or creates) a top-level list such as "accounts" or "seats".
func (r *roster) list(key string) *yaml.Node {
	for i := 0; i+1 < len(r.top.Content); i += 2 {
		if r.top.Content[i].Value == key {
			if seq := r.top.Content[i+1]; seq.Kind == yaml.SequenceNode {
				return seq
			}
			// "accounts:" with nothing under it parses as an empty value.
			r.top.Content[i+1] = &yaml.Node{Kind: yaml.SequenceNode}
			return r.top.Content[i+1]
		}
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode}
	r.top.Content = append(r.top.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, seq)
	return seq
}

// ids lists the ids already used by seats and accounts.
func (r *roster) ids() map[string]bool {
	used := map[string]bool{}
	for _, key := range []string{"seats", "accounts"} {
		for _, entry := range r.list(key).Content {
			for i := 0; i+1 < len(entry.Content); i += 2 {
				if entry.Content[i].Value == "id" {
					used[entry.Content[i+1].Value] = true
				}
			}
		}
	}
	return used
}

// add appends one entry to a list.
func (r *roster) add(key string, entry any) error {
	var node yaml.Node
	if err := node.Encode(entry); err != nil {
		return err
	}
	seq := r.list(key)
	seq.Content = append(seq.Content, &node)
	return nil
}

func (r *roster) save() error {
	data, err := yaml.Marshal(r.doc)
	if err != nil {
		return err
	}
	return writeFileAtomic(r.path, data, 0o644)
}
