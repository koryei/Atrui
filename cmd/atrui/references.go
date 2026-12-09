package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// References are the files and links a person mentions while describing a
// goal: "build the login page like @DESIGN.md, see https://example.com/spec".
// Atrui reads them and hands their text to the planner and to every task, so
// nobody has to paste them in or edit a task list by hand.
//
// Files are read at once, so a typo is reported straight away. Links are read
// in the background while the goal is planned, because a web page can be slow.

const (
	maxFileBytes    = 20 << 10  // text taken from one file
	maxLinkBytes    = 12 << 10  // text taken from one web page
	maxPageDownload = 512 << 10 // the most downloaded from one link
	maxListedFiles  = 40        // entries shown when the reference is a folder
	linkWait        = 10 * time.Second
	maxRedirects    = 3
)

// reference is one attached file, folder or link, ready to hand to a model.
type reference struct {
	// Label is what the person wrote, for example "SPEC.md" or the web address.
	Label string
	// Body is the text taken from it. Empty when Problem is set.
	Body string
	// Problem says in plain words why it could not be read (links only; a
	// missing file stops the goal instead).
	Problem string
}

var (
	fileMention = regexp.MustCompile(`(?:^|\s)@(\S+)`)
	linkMention = regexp.MustCompile(`https?://[^\s<>"']+`)
	// secretShapes are text that looks like a key or private key. A file that
	// contains one is never attached, so a secret cannot reach a model by accident.
	secretShapes  = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----|\bsk-[A-Za-z0-9_-]{16,}|\bar_live_[A-Za-z0-9]{8,}|\bghp_[A-Za-z0-9]{20,}|\bAKIA[0-9A-Z]{16}\b`)
	scriptOrStyle = regexp.MustCompile(`(?is)<(script|style|noscript)\b.*?</(script|style|noscript)>`)
	anyTag        = regexp.MustCompile(`(?s)<[^>]*>`)
	blankRuns     = regexp.MustCompile(`\n{3,}|[ \t]{2,}`)
)

// referenceReader reads references for one project folder.
type referenceReader struct {
	dir    string
	client *http.Client
}

func newReferenceReader(dir string) *referenceReader {
	return &referenceReader{dir: dir, client: publicWebClient()}
}

// publicWebClient fetches only from public internet addresses. Anyone who can
// add a goal (a teammate with a link) could otherwise point Atrui at a
// machine on the owner's private network, so loopback, private and
// link-local addresses are refused at connection time, including after a
// redirect.
func publicWebClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: linkWait,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !isPublic(ip) {
				return errors.New("that address is on a private network")
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:   linkWait,
		Transport: &http.Transport{DialContext: dialer.DialContext, Proxy: nil},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

func isPublic(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsLoopback() || addr.IsMulticast() || addr.IsUnspecified() ||
		addr.IsInterfaceLocalMulticast() {
		return false
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

// files reads every @file or @folder in the text. A mention that does not
// exist, or is not allowed, stops the goal with one plain sentence.
func (r *referenceReader) files(text string) ([]reference, error) {
	var refs []reference
	seen := map[string]bool{}
	for _, m := range fileMention.FindAllStringSubmatch(text, -1) {
		name, ok := r.existingName(m[1])
		if !ok {
			return nil, fmt.Errorf("I could not find @%s in this project. Check the name, or remove the @.", strings.TrimRight(m[1], ".,;:!?)"))
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		ref, err := r.readFile(name)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

// existingName finds the path a mention means. Punctuation that ends a
// sentence ("see @SPEC.md.") is not part of the name unless the file really
// has it.
func (r *referenceReader) existingName(mention string) (string, bool) {
	for _, name := range []string{mention, strings.TrimRight(mention, ".,;:!?)")} {
		if name == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(r.dir, filepath.FromSlash(name))); err == nil {
			return name, true
		}
	}
	return "", false
}

func (r *referenceReader) readFile(name string) (reference, error) {
	clean := filepath.Clean(filepath.FromSlash(name))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return reference{}, fmt.Errorf("@%s is outside this project. Only files inside the project can be attached.", name)
	}
	full, relFull, err := r.insideProject(clean)
	if err != nil {
		return reference{}, fmt.Errorf("@%s is outside this project. Only files inside the project can be attached.", name)
	}
	if looksSecret(clean) || looksSecret(relFull) {
		return reference{}, fmt.Errorf("@%s looks like it holds secrets, so it cannot be attached.", name)
	}
	info, err := os.Stat(full)
	if err != nil {
		return reference{}, fmt.Errorf("I could not read @%s.", name)
	}
	if info.IsDir() {
		return r.listFolder(name, full)
	}
	f, err := os.Open(full)
	if err != nil {
		return reference{}, fmt.Errorf("I could not read @%s.", name)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return reference{}, fmt.Errorf("I could not read @%s.", name)
	}
	if strings.IndexByte(string(data), 0) >= 0 {
		return reference{}, fmt.Errorf("@%s is not a text file, so it cannot be attached.", name)
	}
	body := string(data)
	if secretShapes.MatchString(body) {
		return reference{}, fmt.Errorf("@%s contains something that looks like a password or key, so it cannot be attached.", name)
	}
	if len(data) > maxFileBytes {
		body = string(data[:maxFileBytes]) + "\n… (the rest of this file is not included)"
	}
	return reference{Label: name, Body: body}, nil
}

// insideProject resolves links and confirms the real location is still
// inside the project folder.
func (r *referenceReader) insideProject(clean string) (string, string, error) {
	root, err := filepath.EvalSymlinks(r.dir)
	if err != nil {
		return "", "", err
	}
	full, err := filepath.EvalSymlinks(filepath.Join(r.dir, clean))
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", errors.New("outside the project")
	}
	return full, rel, nil
}

func (r *referenceReader) listFolder(name, full string) (reference, error) {
	entries, err := os.ReadDir(full)
	if err != nil {
		return reference{}, fmt.Errorf("I could not read @%s.", name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Files in %s:\n", name)
	for i, e := range entries {
		if i == maxListedFiles {
			b.WriteString("- … and more\n")
			break
		}
		suffix := ""
		if e.IsDir() {
			suffix = "/"
		}
		fmt.Fprintf(&b, "- %s%s\n", e.Name(), suffix)
	}
	return reference{Label: name, Body: b.String()}, nil
}

// looksSecret is true for files that usually hold credentials or Atrui/git state.
func looksSecret(path string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(path), "/") {
		lower := strings.ToLower(seg)
		if lower == ".atrui" || lower == ".git" {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(path))
	switch {
	case strings.HasPrefix(base, ".env") && base != ".env.example":
		return true
	case strings.HasSuffix(base, ".pem"), strings.HasSuffix(base, ".key"), strings.HasSuffix(base, ".p12"):
		return true
	case base == "id_rsa", base == "id_ed25519", base == "credentials", base == "credentials.json", base == ".netrc":
		return true
	}
	return false
}

// links reads every web address in the text. A page that cannot be read does
// not stop the goal; the reference carries a plain note instead.
func (r *referenceReader) links(ctx context.Context, text string) []reference {
	var refs []reference
	seen := map[string]bool{}
	for _, raw := range linkMention.FindAllString(text, -1) {
		address := strings.TrimRight(raw, ".,;:!?)]}")
		if seen[address] {
			continue
		}
		seen[address] = true
		body, err := r.fetch(ctx, address)
		if err != nil {
			refs = append(refs, reference{Label: address, Problem: plainLinkProblem(err)})
			continue
		}
		refs = append(refs, reference{Label: address, Body: body})
	}
	return refs
}

func (r *referenceReader) fetch(ctx context.Context, address string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, linkWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/html, text/plain, text/markdown, application/json")
	req.Header.Set("User-Agent", "atrui")
	resp, err := r.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the page answered %d", resp.StatusCode)
	}
	kind := strings.ToLower(resp.Header.Get("Content-Type"))
	if !(strings.HasPrefix(kind, "text/") || strings.Contains(kind, "json") || strings.Contains(kind, "xml") || kind == "") {
		return "", errors.New("it is not a text page")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPageDownload))
	if err != nil {
		return "", err
	}
	text := string(data)
	if strings.Contains(kind, "html") || strings.Contains(strings.ToLower(text[:min(len(text), 512)]), "<html") {
		text = pageText(text)
	}
	if len(text) > maxLinkBytes {
		text = text[:maxLinkBytes] + "\n… (the rest of this page is not included)"
	}
	return strings.ToValidUTF8(text, ""), nil
}

// pageText strips a web page down to its readable words.
func pageText(page string) string {
	page = scriptOrStyle.ReplaceAllString(page, " ")
	page = anyTag.ReplaceAllString(page, "\n")
	page = html.UnescapeString(page)
	return strings.TrimSpace(blankRuns.ReplaceAllStringFunc(page, func(run string) string {
		if strings.Contains(run, "\n") {
			return "\n\n"
		}
		return " "
	}))
}

func plainLinkProblem(err error) string {
	switch msg := err.Error(); {
	case strings.Contains(msg, "private network"):
		return "it points at a private address, which Atrui does not open"
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline"):
		return "it took too long to answer"
	case strings.HasPrefix(msg, "the page answered"), msg == "it is not a text page", msg == "too many redirects":
		return msg
	}
	return "it could not be reached"
}

// minExcerptBytes is the least worth showing of a long reference. Below it a
// few lines would only mislead, so the reference is named as left out instead.
const minExcerptBytes = 512

// describeReferences writes the attached material as one block for a model,
// within limit bytes. A reference that could not be read is named, so the
// model knows it is missing rather than empty. A reference too long for the
// room left is cut and says so, rather than vanishing: a model that sees the
// opening of a long plan still knows what it is working towards.
func describeReferences(refs []reference, limit int) string {
	var b strings.Builder
	for _, ref := range refs {
		var part string
		if ref.Problem != "" {
			part = fmt.Sprintf("--- %s (could not be read: %s) ---\n", ref.Label, ref.Problem)
		} else {
			part = fmt.Sprintf("--- %s ---\n%s\n", ref.Label, strings.TrimSpace(ref.Body))
		}
		if b.Len()+len(part) <= limit {
			b.WriteString(part)
			continue
		}
		if excerpt := excerptWithin(ref, limit-b.Len()); excerpt != "" {
			b.WriteString(excerpt)
			continue
		}
		fmt.Fprintf(&b, "--- %s (left out: too much reference material) ---\n", ref.Label)
	}
	return b.String()
}

// excerptWithin returns the opening of a reference that fits in room bytes,
// ending on a whole line and marked with how much of it is shown. It returns
// "" when the reference cannot be read or the room is too small to be useful.
func excerptWithin(ref reference, room int) string {
	body := strings.TrimSpace(ref.Body)
	if ref.Problem != "" || body == "" {
		return ""
	}
	header := fmt.Sprintf("--- %s (first part only: about %d of %d bytes) ---\n", ref.Label, room, len(body))
	footer := "\n[...the rest of this reference was left out to keep the task short]\n"
	room -= len(header) + len(footer)
	if room < minExcerptBytes {
		return ""
	}
	cut := body[:room]
	// Never end in the middle of a character, and prefer the end of a line.
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	if nl := strings.LastIndex(cut, "\n"); nl > room/2 {
		cut = cut[:nl]
	}
	return fmt.Sprintf("--- %s (first part only: %d of %d bytes) ---\n%s%s", ref.Label, len(cut), len(body), cut, footer)
}
