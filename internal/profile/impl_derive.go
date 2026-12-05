package profile

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// maxPurposeRunes keeps the derived purpose to about a sentence.
const maxPurposeRunes = 280

func read(dir string) (Profile, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return Profile{}, err
	}
	if !info.IsDir() {
		return Profile{}, errors.New(dir + " is not a folder")
	}
	p := Profile{Name: filepath.Base(filepath.Clean(dir)), ReadAt: time.Now().UTC()}
	p.About = readAbout(dir)
	p.Purpose, p.PurposeFrom = derivePurpose(dir)
	p.Stack = deriveStack(dir)
	p.Files, p.Head = gitFacts(dir)
	return p, nil
}

// readAbout returns the owner's own description, trimmed and capped.
func readAbout(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(AboutFile)))
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if len(text) > MaxAboutBytes {
		text = strings.TrimSpace(text[:MaxAboutBytes])
	}
	return text
}

// derivePurpose looks for one sentence about what the project is for.
func derivePurpose(dir string) (purpose, from string) {
	if text := readmePurpose(dir); text != "" {
		return text, "README.md"
	}
	if text := jsonDescription(filepath.Join(dir, "package.json")); text != "" {
		return clip(text), "package.json"
	}
	for _, manifest := range []string{"Cargo.toml", "pyproject.toml"} {
		if text := tomlDescription(filepath.Join(dir, manifest)); text != "" {
			return clip(text), manifest
		}
	}
	return "", ""
}

var (
	markdownMarks = regexp.MustCompile("[*_`]+")
	markdownLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	htmlTag       = regexp.MustCompile(`<[^>]*>`)
)

// readmePurpose returns the first paragraph of the README that is real prose:
// not the title, a badge row, an image, a table of contents or a code block.
func readmePurpose(dir string) string {
	for _, name := range []string{"README.md", "Readme.md", "readme.md", "README"} {
		file, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		text := firstParagraph(file)
		file.Close()
		if text != "" {
			return text
		}
	}
	return ""
}

func firstParagraph(file *os.File) string {
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	var paragraph []string
	inCode := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "```"):
			inCode = !inCode
			continue
		case inCode:
			continue
		case line == "":
			if text := cleanParagraph(paragraph); text != "" {
				return text
			}
			paragraph = nil
			continue
		case skippable(line):
			continue
		}
		paragraph = append(paragraph, line)
	}
	return cleanParagraph(paragraph)
}

// skippable says a line is decoration rather than words about the project.
func skippable(line string) bool {
	switch {
	case strings.HasPrefix(line, "#"), strings.HasPrefix(line, "![") || strings.HasPrefix(line, "[!["),
		strings.HasPrefix(line, "<"), strings.HasPrefix(line, "---"), strings.HasPrefix(line, "==="),
		strings.HasPrefix(line, "|"), strings.HasPrefix(line, ">"):
		return true
	}
	return false
}

// cleanParagraph joins lines into one plain sentence or two, without markdown.
func cleanParagraph(lines []string) string {
	text := strings.Join(lines, " ")
	text = markdownLink.ReplaceAllString(text, "$1")
	text = htmlTag.ReplaceAllString(text, "")
	text = markdownMarks.ReplaceAllString(text, "")
	text = strings.Join(strings.Fields(text), " ")
	if len([]rune(text)) < 20 { // a lone word or a short label says nothing
		return ""
	}
	return clip(text)
}

func clip(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= maxPurposeRunes {
		return text
	}
	cut := string(runes[:maxPurposeRunes])
	if i := strings.LastIndexAny(cut, ".!? "); i > maxPurposeRunes/2 {
		cut = cut[:i]
	}
	return strings.TrimSpace(strings.TrimRight(cut, ",;:")) + "…"
}

func jsonDescription(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var manifest struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return ""
	}
	return strings.TrimSpace(manifest.Description)
}

var tomlDescriptionLine = regexp.MustCompile(`(?m)^\s*description\s*=\s*"([^"]+)"`)

func tomlDescription(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if m := tomlDescriptionLine.FindSubmatch(data); m != nil {
		return strings.TrimSpace(string(m[1]))
	}
	return ""
}

// wasmMark is what a Rust project's settings say when it is built for the
// browser as WebAssembly.
var wasmMark = regexp.MustCompile(`wasm32|wasm-bindgen|wasm-pack|wasm_bindgen`)

// readText reads a small settings file, or "" when it cannot be read.
func readText(file string) string {
	data, err := os.ReadFile(file)
	if err != nil || len(data) > 1<<20 {
		return ""
	}
	return string(data)
}

// deriveStack names the languages and tools a project's files show.
func deriveStack(dir string) []string {
	has := func(names ...string) bool {
		for _, n := range names {
			if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
				return true
			}
		}
		return false
	}
	var stack []string
	add := func(items ...string) { stack = append(stack, items...) }
	if has("go.mod") {
		add("Go")
	}
	if has("package.json") {
		switch {
		case has("pnpm-lock.yaml"):
			add("pnpm")
		case has("yarn.lock"):
			add("yarn")
		default:
			add("npm")
		}
		if has("tsconfig.json") {
			add("TypeScript")
		} else {
			add("JavaScript")
		}
	}
	if has("Cargo.toml") {
		add("Rust")
		manifest := readText(filepath.Join(dir, "Cargo.toml"))
		if strings.Contains(manifest, "[workspace") {
			add("Cargo workspace")
		}
		if wasmMark.MatchString(manifest) || wasmMark.MatchString(readText(filepath.Join(dir, ".cargo", "config.toml"))) {
			add("WebAssembly")
		}
	}
	if has("pyproject.toml", "requirements.txt", "setup.py") {
		add("Python")
	}
	if has("Gemfile") {
		add("Ruby")
	}
	if has("pom.xml", "build.gradle", "build.gradle.kts") {
		add("Java or Kotlin")
	}
	if has("Dockerfile") {
		add("Docker")
	}
	return stack
}

// gitFacts says how many files git tracks and the short id of HEAD, or zero
// and "" when dir is not a git folder.
func gitFacts(dir string) (files int, head string) {
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "--short", "HEAD").Output(); err == nil {
		head = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "-C", dir, "ls-files").Output(); err == nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			files = strings.Count(text, "\n") + 1
		}
	}
	return files, head
}
