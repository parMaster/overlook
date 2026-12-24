package main

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// versions are what a note can be about: the file on disk, the staged file, or a line that the unstaged or the staged diff removes.
var versions = []string{"disk", "staged", "old-unstaged", "old-staged"}

const reviewHead = `Review notes on the repo %s

Answer a note that asks a question in chat and change nothing for it. Treat every other note as a change to make.
Each note names a file and a line, and quotes the line. (+) is an added line, (-) a removed line under its old number, ` +
	`and "staged" means the staged version of the file. "outdated" means the line is gone since the note was written.
`

// lineBreak is everything that some program may show as a new line, not only \n.
var lineBreak = regexp.MustCompile(`\r\n|[\n\v\f\r\x1c-\x1e\x{85}\x{2028}\x{2029}]`)

// note is a review note.
type note struct {
	ID string `json:"id"`
	// Path is the file the note is about, and Open the file the page shows it in, which differs after a rename
	Path    string `json:"path"`
	Open    string `json:"open"`
	Version string `json:"version"`
	Sign    string `json:"sign"`
	// source lines, both 0 for a note on the whole file
	First int    `json:"first"`
	Last  int    `json:"last"`
	Text  string `json:"text"`
	// the noted lines and their neighbors, nil where the page did not show one
	Quote  string  `json:"quote"`
	Before *string `json:"before"`
	After  *string `json:"after"`
	Stale  bool    `json:"stale"`
}

// UnmarshalJSON refuses a note with an unknown, missing or impossible field, which the decoder would let through.
func (n *note) UnmarshalJSON(data []byte) error {
	var have map[string]json.RawMessage
	if err := json.Unmarshal(data, &have); err != nil {
		return errors.New("not a note")
	}
	for _, name := range []string{"id", "path", "open", "version", "sign", "first", "last", "text"} {
		if value, ok := have[name]; !ok || string(value) == "null" {
			return fmt.Errorf("a note misses the field %q", name)
		}
	}
	type plain note
	var got plain
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		return fmt.Errorf("a note has a bad field: %w", err)
	}
	if !slices.Contains(versions, got.Version) || !slices.Contains([]string{" ", "+", "-"}, got.Sign) {
		return errors.New("a note has a bad field")
	}
	if got.First < 0 || got.Last < got.First {
		return errors.New("a note has a bad line")
	}
	*n = note(got)
	return nil
}

// draft holds the notes not submitted yet, and the one whose editor is open.
type draft struct {
	Notes   []*note `json:"notes"`
	Editing *note   `json:"editing"`
}

func parseDraft(body []byte) (draft, error) {
	var d draft
	if err := json.Unmarshal(body, &d); err != nil {
		return draft{}, err
	}
	// a null in the list skips the check that every note gets
	if d.Notes == nil || slices.Contains(d.Notes, nil) {
		return draft{}, errors.New("notes must be a list of notes")
	}
	return d, nil
}

// workdir returns overlook's own temp folder, which only the user can read.
func workdir() (string, error) {
	dir := filepath.Join(os.TempDir(), "overlook")
	return dir, os.MkdirAll(dir, 0o700)
}

// draftPath returns where the notes of a session and repo are kept.
func draftPath(session, root string) (string, error) {
	dir, err := workdir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(session + "\x00" + root))
	dir = filepath.Join(dir, "drafts")
	return filepath.Join(dir, hex.EncodeToString(sum[:])[:16]+".json"), os.MkdirAll(dir, 0o700)
}

// loadDraft returns an empty draft when there is none, or when it can't be understood.
func loadDraft(path string) (draft, error) {
	empty := draft{Notes: []*note{}}
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	d, err := parseDraft(body)
	if err != nil {
		return empty, nil
	}
	return d, nil
}

func saveDraft(path string, d draft) error {
	if len(d.Notes) == 0 && d.Editing == nil {
		return removeFile(path)
	}
	body, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tmp := path + "." + randomHex(4)
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// removeFile deletes a file that may be gone already.
func removeFile(path string) error {
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func randomHex(size int) string {
	b := make([]byte, size)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

// versionLines returns the lines of one version of a file, nil when it has none to show.
func versionLines(root, path, version string) []string {
	if _, err := resolve(root, path); err != nil {
		return nil
	}
	if version == "disk" {
		shown, err := fileText(root, path)
		if err != nil || shown.Text == nil {
			return nil
		}
		return splitLines(*shown.Text)
	}
	// during a conflict the index holds "ours" as stage 2 and no stage 0
	blobs := []string{":0:" + path, ":2:" + path}
	if version == "old-staged" {
		blobs = []string{"HEAD:" + path}
	}
	for _, blob := range blobs {
		if code, out, err := git(root, maxBytes, "cat-file", "blob", blob); err == nil && code == 0 && len(out) <= maxBytes {
			return splitLines(text(out))
		}
	}
	return nil
}

func splitLines(s string) []string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], "\r")
	}
	return lines
}

// settle moves each note to where its lines are now, and marks it stale when they are gone.
func settle(root string, notes []*note) {
	type key struct{ path, version string }
	known := map[key][]string{}
	for _, n := range notes {
		if n.First == 0 {
			continue
		}
		k := key{n.Path, n.Version}
		lines, ok := known[k]
		if !ok {
			lines = versionLines(root, n.Path, n.Version)
			known[k] = lines
		}
		quote := splitLines(n.Quote)
		neighbor := func(at int) *string {
			if at < 0 || at >= len(lines) {
				return nil
			}
			return &lines[at]
		}
		same := func(noted, now *string) int {
			if noted != nil && now != nil && strings.TrimRight(*noted, "\r") == *now {
				return 1
			}
			return 0
		}
		best, bestSame, bestAway := -1, 0, 0
		for at := 0; at+len(quote) <= len(lines); at++ {
			if !slices.Equal(lines[at:at+len(quote)], quote) {
				continue
			}
			// a line such as "}" is found many times, so its neighbors tell the copies apart, then the distance
			alike := same(n.Before, neighbor(at-1)) + same(n.After, neighbor(at+len(quote)))
			away := max(at+1-n.First, n.First-at-1)
			if best < 0 || alike > bestSame || alike == bestSame && away < bestAway {
				best, bestSame, bestAway = at, alike, away
			}
		}
		n.Stale = best < 0
		if best >= 0 {
			n.First, n.Last = best+1, best+len(quote)
			n.Before, n.After = neighbor(best-1), neighbor(best+len(quote))
		}
	}
}

// reviewText returns the notes as annotation records, sorted by file and line, under a word to the agent.
func reviewText(root string, notes []*note) string {
	sorted := slices.Clone(notes)
	slices.SortStableFunc(sorted, func(a, b *note) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.First, b.First), cmp.Compare(a.Last, b.Last),
			cmp.Compare(slices.Index(versions, a.Version), slices.Index(versions, b.Version)))
	})
	out := []string{fmt.Sprintf(reviewHead, root)}
	for _, n := range sorted {
		// a line break in a file name must not start a line of its own
		path := strings.ReplaceAll(n.Path, "\n", `\n`)
		record := []string{"## " + path + " (file-level)"}
		if n.First > 0 {
			lines := fmt.Sprint(n.First)
			if n.Last != n.First {
				lines = fmt.Sprintf("%d-%d", n.First, n.Last)
			}
			head := fmt.Sprintf("## %s:%s (%s)", path, lines, n.Sign)
			if n.Version == "staged" || n.Version == "old-staged" {
				head += " staged"
			}
			if n.Stale {
				head += " outdated"
			}
			record = []string{head}
			for q := range strings.SplitSeq(n.Quote, "\n") {
				record = append(record, trimEnd("> "+q))
			}
		}
		if body := trimEnd(n.Text); body != "" {
			for _, line := range lineBreak.Split(body, -1) {
				// a line of the note that looks like the head of a record is moved in, so it can't be taken for one
				if strings.HasPrefix(strings.TrimLeftFunc(line, unicode.IsSpace), "## ") {
					line = " " + line
				}
				record = append(record, line)
			}
		}
		out = append(out, strings.Join(record, "\n")+"\n")
	}
	return strings.Join(out, "\n")
}

func trimEnd(s string) string { return strings.TrimRightFunc(s, unicode.IsSpace) }
