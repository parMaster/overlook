package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxBytes   = 1024 * 1024
	imageBytes = 20 * 1024 * 1024
	sniffBytes = 8000
	// a folder like node_modules can hold any number of files, and the page searches the whole list on every key
	ignoredBytes = 4 * 1024 * 1024
)

var (
	hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)`)
	diffNotes  = []string{"old mode ", "new mode ", "new file mode ", "deleted file mode ", "rename from ", "rename to ", "* Unmerged"}
)

// errRefused answers a request for something outside the repo.
var errRefused = errors.New("this path leads outside the repo")

// git runs git without touching the index and returns its exit code and output. With a limit it stops reading just
// past it and kills git, so the exit code means something only when the output is within the limit.
func git(root string, limit int, args ...string) (int, []byte, error) {
	cmd := exec.Command("git", append([]string{"--literal-pathspecs"}, args...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, nil, err
	}
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	var from io.Reader = stdout
	if limit > 0 {
		from = io.LimitReader(stdout, int64(limit)+1)
	}
	out, err := io.ReadAll(from)
	if err != nil || limit > 0 && len(out) > limit {
		_ = cmd.Process.Kill()
	}
	// a failure of git itself is in the exit code
	_ = cmd.Wait()
	return cmd.ProcessState.ExitCode(), out, err
}

// text returns data as valid UTF-8, so that it equals what the page gets and sends back.
func text(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	return string([]rune(string(data)))
}

// names splits git's -z output.
func names(out []byte) []string {
	found := []string{}
	for name := range strings.SplitSeq(text(out), "\x00") {
		if name != "" {
			found = append(found, name)
		}
	}
	return found
}

// repoRoot returns the top folder of the repo that holds folder, or "" outside one.
func repoRoot(folder string) string {
	code, out, err := git(folder, 0, "rev-parse", "--show-toplevel")
	if err != nil || code != 0 || len(bytes.TrimSpace(out)) == 0 {
		return ""
	}
	root, err := filepath.EvalSymlinks(strings.TrimRight(string(out), "\n"))
	if err != nil {
		return ""
	}
	return root
}

// realpath follows every link in an absolute path whose last parts may not exist, which filepath.EvalSymlinks refuses.
func realpath(path string, links int) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	dir, base := filepath.Split(path)
	if links == 0 || base == "" {
		return path
	}
	path = filepath.Join(realpath(filepath.Clean(dir), links), base)
	target, err := os.Readlink(path)
	if err != nil {
		return path
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return realpath(target, links-1)
}

// resolve returns the absolute path of a repo file; it refuses what leads out of the repo or into .git.
func resolve(root, path string) (string, error) {
	if path == "" || strings.Contains(path, "\x00") || filepath.IsAbs(path) {
		return "", errRefused
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == ".." || strings.EqualFold(part, ".git") {
			return "", errRefused
		}
	}
	full := filepath.Join(root, path)
	rel, err := filepath.Rel(root, realpath(full, 40))
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", errRefused
	}
	return full, nil
}

// change is an entry of the change lists; Old is set for a rename.
type change struct {
	Path string `json:"path"`
	Mark string `json:"mark"`
	Old  string `json:"old,omitempty"`
}

type changes struct {
	Branch    string   `json:"branch"`
	Staged    []change `json:"staged"`
	Unstaged  []change `json:"unstaged"`
	Untracked []change `json:"untracked"`
}

func status(root string) (changes, error) {
	// the page needs lists, and a nil slice would reach it as null
	found := changes{Staged: []change{}, Unstaged: []change{}, Untracked: []change{}}
	_, out, err := git(root, 0, "-c", "status.renames=true", "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
	if err != nil {
		return found, err
	}
	oid := ""
	records := names(out)
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if id, ok := strings.CutPrefix(rec, "# branch.oid "); ok {
			oid = id
			continue
		}
		if head, ok := strings.CutPrefix(rec, "# branch.head "); ok {
			found.Branch = head
			if head == "(detached)" {
				found.Branch = oid[:min(7, len(oid))]
			}
			continue
		}
		switch rec[0] {
		case '?':
			found.Untracked = append(found.Untracked, change{Path: strings.TrimRight(rec[2:], "/"), Mark: "?"})
		case 'u':
			if parts := strings.SplitN(rec, " ", 11); len(parts) == 11 {
				found.Unstaged = append(found.Unstaged, change{Path: parts[10], Mark: "U"})
			}
		case '1', '2':
			size, old := 9, ""
			if rec[0] == '2' {
				size = 10
				// the old name is a record of its own
				if i++; i < len(records) {
					old = records[i]
				}
			}
			parts := strings.SplitN(rec, " ", size)
			if len(parts) != size || len(parts[1]) != 2 {
				continue
			}
			for at, group := range []*[]change{&found.Staged, &found.Unstaged} {
				mark := parts[1][at : at+1]
				if mark == "." {
					continue
				}
				entry := change{Path: parts[size-1], Mark: mark}
				if mark == "R" || mark == "C" {
					entry.Old = old
				}
				*group = append(*group, entry)
			}
		}
	}
	return found, nil
}

type treeReply struct {
	Root string `json:"root"`
	changes
	Files []string `json:"files"`
}

// tree returns every tracked and untracked file with the change lists; ignored files are left out.
func tree(root string) (treeReply, error) {
	found, err := status(root)
	if err != nil {
		return treeReply{}, err
	}
	_, out, err := git(root, 0, "ls-files", "-z")
	if err != nil {
		return treeReply{}, err
	}
	files := names(out)
	for _, e := range found.Untracked {
		files = append(files, e.Path)
	}
	slices.Sort(files)
	// an unmerged file has one index entry per side
	return treeReply{Root: filepath.Base(root), changes: found, Files: slices.Compact(files)}, nil
}

type folderEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

type folderReply struct {
	Entries []folderEntry `json:"entries"`
}

// folder lists one folder as it is on disk, ignored files included; the page asks for it only on demand.
func folder(root, path string) (folderReply, error) {
	reply := folderReply{Entries: []folderEntry{}}
	full := root
	if path != "" {
		var err error
		if full, err = resolve(root, path); err != nil {
			return reply, err
		}
	}
	// a folder that is gone or closed to us is shown empty
	entries, _ := os.ReadDir(full)
	for _, e := range entries {
		if !strings.EqualFold(e.Name(), ".git") {
			reply.Entries = append(reply.Entries, folderEntry{e.Name(), e.IsDir()})
		}
	}
	return reply, nil
}

type ignoredReply struct {
	Files []string `json:"files"`
	More  bool     `json:"more"`
}

// ignoredFiles returns the ignored files, and whether there were too many to list them all.
func ignoredFiles(root string, limit int) (ignoredReply, error) {
	_, out, err := git(root, limit, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return ignoredReply{}, err
	}
	more := len(out) > limit
	if more {
		// the last name may be cut in half
		out = out[:bytes.LastIndexByte(out, 0)+1]
	}
	return ignoredReply{names(out), more}, nil
}

// picture is an image as a data: address, the only kind of local image that the page's policy allows.
type picture struct {
	Src  string `json:"src"`
	Size string `json:"size"`
}

// fileReply holds the text of a file worth showing, an image, or a message saying why it is not shown.
type fileReply struct {
	Text    *string  `json:"text,omitempty"`
	Image   *picture `json:"image,omitempty"`
	Message string   `json:"message,omitempty"`
	Marks   []mark   `json:"marks,omitempty"`
}

// mark is a run of lines that differ from the last commit: "add", "mod", or "del" for lines that are gone after First.
type mark struct {
	Kind  string `json:"kind"`
	First int    `json:"first"`
	Last  int    `json:"last"`
}

// markedFile returns a file with marks on its uncommitted changes, staged or not; old is its name before a rename.
func markedFile(root, path, old string) (fileReply, error) {
	reply, err := fileText(root, path)
	if err != nil || reply.Text == nil {
		return reply, err
	}
	args := []string{"diff", "HEAD", "--no-ext-diff", "--no-textconv", "--no-color", "-M", "-U0", "--"}
	if old != "" {
		if _, err := resolve(root, old); err != nil {
			return fileReply{}, err
		}
		args = append(args, old)
	}
	// a rewritten file has all its old and new lines in the diff
	limit := 4 * maxBytes
	code, out, err := git(root, limit, append(args, path)...)
	if err != nil {
		return fileReply{}, err
	}
	if len(out) <= limit && code == 0 {
		reply.Marks = parseMarks(string(out))
	}
	return reply, nil
}

// parseMarks reads the marks from a diff of one file without context lines. A new file has none, as all of it is new.
func parseMarks(diff string) []mark {
	var marks []mark
	files := 0
	// a line of the file itself starts with a sign, so it can't look like a header
	for line := range strings.SplitSeq(diff, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			files++
		}
		if files > 1 || strings.HasPrefix(line, "new file mode ") {
			return nil
		}
		m := hunkHeader.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		first, removed, added := number(m[3]), count(m[2]), count(m[4])
		switch {
		case added == 0:
			marks = append(marks, mark{"del", first, first})
		case removed == 0:
			marks = append(marks, mark{"add", first, first + added - 1})
		default:
			marks = append(marks, mark{"mod", first, first + added - 1})
		}
	}
	return marks
}

func fileText(root, path string) (fileReply, error) {
	full, err := resolve(root, path)
	if err != nil {
		return fileReply{}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return unreadable(err), nil
	}
	if info.IsDir() {
		return fileReply{Message: "This is a folder or a submodule, not a file."}, nil
	}
	if !info.Mode().IsRegular() {
		return fileReply{Message: "Not a regular file."}, nil
	}
	f, err := os.Open(full)
	if err != nil {
		return unreadable(err), nil
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return unreadable(err), nil
	}
	if bytes.IndexByte(data[:min(len(data), sniffBytes)], 0) >= 0 {
		if imageType(data) != "" {
			rest, err := io.ReadAll(io.LimitReader(f, imageBytes))
			if err != nil {
				return unreadable(err), nil
			}
			data = append(data, rest...)
		}
		return binary(data, info.Size()), nil
	}
	if len(data) > maxBytes {
		return fileReply{Message: fmt.Sprintf("Too large to show: %s bytes, and the limit is %s.", commas(info.Size()), commas(maxBytes))}, nil
	}
	shown := text(data)
	return fileReply{Text: &shown}, nil
}

// imageType returns the type of an image, or "" for other data; the content tells it, since a name can be wrong.
func imageType(data []byte) string {
	if kind := http.DetectContentType(data); strings.HasPrefix(kind, "image/") {
		return kind
	}
	return ""
}

// binary returns the image in data, or a message when it is none; size is the full size, which data may fall short of.
func binary(data []byte, size int64) fileReply {
	shown := commas(size) + " bytes"
	kind := imageType(data)
	if kind == "" {
		return fileReply{Message: "Binary file, " + shown + "."}
	}
	if len(data) > imageBytes {
		return fileReply{Message: fmt.Sprintf("This image is too large to show: %s, and the limit is %s.", shown, commas(imageBytes))}
	}
	return fileReply{Image: &picture{"data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data), shown}}
}

// blob returns a binary file as git holds it under the first of names that exists, or nil.
func blob(root string, names ...string) (*fileReply, error) {
	for _, name := range names {
		code, out, err := git(root, 0, "cat-file", "-s", name)
		if err != nil {
			return nil, err
		}
		if code != 0 {
			continue
		}
		_, data, err := git(root, imageBytes, "cat-file", "blob", name)
		if err != nil {
			return nil, err
		}
		reply := binary(data, int64(number(strings.TrimSpace(string(out)))))
		return &reply, nil
	}
	return nil, nil
}

// images returns both sides of a changed image, nil for a side that doesn't exist; both are nil when neither is an image.
func images(root, path, old, group string) (before, after *fileReply, err error) {
	// during a conflict the index holds "ours" as stage 2 and no stage 0
	index := []string{":0:" + path, ":2:" + path}
	if group == "staged" {
		if old == "" {
			old = path
		}
		if before, err = blob(root, "HEAD:"+old); err != nil {
			return nil, nil, err
		}
		if after, err = blob(root, index...); err != nil {
			return nil, nil, err
		}
	} else {
		if old != "" {
			index = []string{":0:" + old}
		}
		if before, err = blob(root, index...); err != nil {
			return nil, nil, err
		}
		full, err := resolve(root, path)
		if err != nil {
			return nil, nil, err
		}
		if _, err := os.Stat(full); err == nil {
			disk, err := fileText(root, path)
			if err != nil {
				return nil, nil, err
			}
			after = &disk
		}
	}
	isImage := func(side *fileReply) bool { return side != nil && side.Image != nil }
	if !isImage(before) && !isImage(after) {
		return nil, nil, nil
	}
	return before, after, nil
}

func unreadable(err error) fileReply {
	if errors.Is(err, fs.ErrNotExist) {
		return fileReply{Message: "This file is not in the working tree. Its diff may show what it held."}
	}
	var at *fs.PathError
	if errors.As(err, &at) {
		err = at.Err
	}
	return fileReply{Message: fmt.Sprintf("Cannot read this file: %v.", err)}
}

// commas writes 1234567 as 1,234,567.
func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	for at := len(s) - 3; at > 0; at -= 3 {
		s = s[:at] + "," + s[at:]
	}
	return s
}

// row is a line of a diff; a line number is 0 on the side that doesn't have the line.
type row struct {
	sign     string
	old, new int
	text     string
}

// MarshalJSON writes the row as the page reads it: [sign, old line, new line, text].
func (r row) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{r.sign, r.old, r.new, r.text})
}

type hunk struct {
	Header string `json:"header"`
	Rows   []row  `json:"rows"`
}

// diffReply holds a diff, an untracked image, or a message saying why there is no diff. A changed image has its two
// sides in Before and After. omitzero leaves out a nil list but keeps an empty one.
type diffReply struct {
	Notes   []string   `json:"notes,omitzero"`
	Hunks   []hunk     `json:"hunks,omitzero"`
	Image   *picture   `json:"image,omitempty"`
	Before  *fileReply `json:"before,omitempty"`
	After   *fileReply `json:"after,omitempty"`
	Message string     `json:"message,omitempty"`
}

const binaryNote = "Binary file, no text to compare."

// parseDiff returns the header notes and the hunks of a unified diff.
func parseDiff(diff string) ([]string, []hunk) {
	notes, hunks := []string{}, []hunk{}
	add := func(r row) {
		last := &hunks[len(hunks)-1]
		last.Rows = append(last.Rows, r)
	}
	oldLine, newLine, oldLeft, newLeft := 0, 0, 0, 0
	for line := range strings.SplitSeq(diff, "\n") {
		// the counts of the hunk header, not the text, tell a removed "-- x" line from a file header
		if oldLeft > 0 || newLeft > 0 {
			sign, body := " ", ""
			if line != "" {
				sign, body = line[:1], line[1:]
			}
			if sign == `\` {
				add(row{`\`, 0, 0, strings.TrimPrefix(body, " ")})
				continue
			}
			r := row{sign: sign, text: body}
			if sign != "+" {
				r.old = oldLine
				oldLine, oldLeft = oldLine+1, oldLeft-1
			}
			if sign != "-" {
				r.new = newLine
				newLine, newLeft = newLine+1, newLeft-1
			}
			add(r)
			continue
		}
		if m := hunkHeader.FindStringSubmatch(line); m != nil {
			oldLine, oldLeft = number(m[1]), count(m[2])
			newLine, newLeft = number(m[3]), count(m[4])
			hunks = append(hunks, hunk{Header: line, Rows: []row{}})
			continue
		}
		isNote := func(start string) bool { return strings.HasPrefix(line, start) }
		switch {
		case strings.HasPrefix(line, `\`) && len(hunks) > 0:
			add(row{`\`, 0, 0, strings.TrimPrefix(line[1:], " ")})
		case slices.ContainsFunc(diffNotes, isNote):
			notes = append(notes, strings.TrimLeft(line, "* "))
		case strings.HasPrefix(line, "Binary files "):
			notes = append(notes, binaryNote)
		}
	}
	return notes, hunks
}

// number reads digits that a pattern has already matched.
func number(digits string) int {
	n, _ := strconv.Atoi(digits)
	return n
}

// count reads a line count of a hunk header, where a missing one means 1.
func count(digits string) int {
	if digits == "" {
		return 1
	}
	return number(digits)
}

// diff returns the diff of one entry of the change lists.
func diff(root, path, old, group string) (diffReply, error) {
	if _, err := resolve(root, path); err != nil {
		return diffReply{}, err
	}
	if group == "untracked" {
		shown, err := fileText(root, path)
		if err != nil || shown.Text == nil {
			return diffReply{Image: shown.Image, Message: shown.Message}, err
		}
		reply := diffReply{Notes: []string{"untracked file"}, Hunks: []hunk{}}
		if *shown.Text == "" {
			return reply, nil
		}
		rows := []row{}
		for line := range strings.SplitSeq(strings.TrimSuffix(*shown.Text, "\n"), "\n") {
			rows = append(rows, row{"+", 0, len(rows) + 1, line})
		}
		reply.Hunks = append(reply.Hunks, hunk{Rows: rows})
		return reply, nil
	}
	// --ours turns the three-way diff of a conflict into a plain one
	side := "--ours"
	if group == "staged" {
		side = "--cached"
	}
	// -M and -U3 win over the user's config
	args := []string{"diff", side, "--no-ext-diff", "--no-textconv", "--no-color", "--submodule=short", "-M", "-U3", "--"}
	if old != "" {
		if _, err := resolve(root, old); err != nil {
			return diffReply{}, err
		}
		args = append(args, old)
	}
	code, out, err := git(root, maxBytes, append(args, path)...)
	if err != nil {
		return diffReply{}, err
	}
	if len(out) > maxBytes {
		return diffReply{Message: fmt.Sprintf("This diff is too large to show: over %s bytes.", commas(maxBytes))}, nil
	}
	if code != 0 {
		return diffReply{Message: "git could not make this diff."}, nil
	}
	notes, hunks := parseDiff(text(out))
	if len(notes) == 0 && len(hunks) == 0 {
		return diffReply{Message: "No changes here any more."}, nil
	}
	reply := diffReply{Notes: notes, Hunks: hunks}
	if at := slices.Index(notes, binaryNote); at >= 0 {
		if reply.Before, reply.After, err = images(root, path, old, group); err != nil {
			return diffReply{}, err
		}
		if reply.Before != nil || reply.After != nil {
			reply.Notes = slices.Delete(notes, at, at+1)
		}
	}
	return reply, nil
}
