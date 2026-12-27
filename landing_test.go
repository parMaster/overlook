package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// demoServer is the address the demo's page calls; nothing answers there, because demo.js replaces fetch().
const demoServer = "https://demo.invalid/"

const demoPolicy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; " +
	"connect-src 'none'; base-uri 'none'; form-action 'none'"

// demoBlame is the untracked file of the demo: something an agent could have just written, worth a note or two.
const demoBlame = `package main

import "strings"

// blameLine says who last changed a line.
type blameLine struct {
	Commit string ` + "`json:\"commit\"`" + `
	Author string ` + "`json:\"author\"`" + `
}

// blame returns the last commit and author of every line of a file.
func blame(root, path string) ([]blameLine, error) {
	_, out, err := git(root, 0, "blame", "--line-porcelain", "--", path)
	if err != nil {
		return nil, err
	}
	var lines []blameLine
	var now blameLine
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "author "):
			now.Author = line[7:]
		case strings.HasPrefix(line, "\t"):
			lines = append(lines, now)
		case len(line) > 40 && !strings.Contains(line[:40], " "):
			now.Commit = line[:7]
		}
	}
	return lines, nil
}
`

// swap replaces a part of a tracked file that the demo or the screenshot shows as a change.
func swap(t *testing.T, name, body, now, older string) string {
	t.Helper()
	if !strings.Contains(body, now) {
		t.Fatalf("%s has no %q any more: pick another line for the change that the demo and the screenshot show", name, now)
	}
	return strings.Replace(body, now, older, 1)
}

// olderAgterm returns agterm.go as it was "before", so that the file of today has a mark of each kind.
func olderAgterm(t *testing.T, body string) string {
	t.Helper()
	for _, c := range [][2]string{
		{"\tcmd.Stdout, cmd.Stderr = &stdout, &stderr\n\terr := cmd.Run()\n", ""},
		{"\t\tres.code, res.stderr = -1, err.Error()\n", "\t\tres.code = -1\n"},
		{"\treturn run(cmp.Or(os.Getenv(\"AGTERMCTL\")", "\t// the socket is set\n\treturn run(cmp.Or(os.Getenv(\"AGTERMCTL\")"},
	} {
		body = swap(t, "agterm.go", body, c[0], c[1])
	}
	return body
}

// demoRepo copies the tracked files of the repo at from, and only those, into a new repo with every kind of change.
func demoRepo(t *testing.T, from string) *repo {
	t.Helper()
	cmd := exec.Command("git", "ls-files", "-z", "--cached")
	cmd.Dir = from
	out, err := cmd.Output()
	check(t, err)
	now := map[string]string{}
	for _, name := range names(out) {
		info, err := os.Lstat(filepath.Join(from, name))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		body, err := os.ReadFile(filepath.Join(from, name))
		check(t, err)
		now[name] = string(body)
	}

	r := newRepo(t)
	named := filepath.Join(r.tmp, "overlook")
	check(t, os.Rename(r.root, named))
	r.root = named
	const quitKey, wrapKey = "| `q` | close and keep the notes |\n", "| `w` | wrap long lines of code or not; off at first |\n"
	readme := swap(t, "README.md", now["README.md"], quitKey, "")
	for name, body := range now {
		switch name {
		case "agterm.go":
			body = olderAgterm(t, body)
		case "git.go":
			body = swap(t, name, body, "\t// a folder that is gone or closed to us is shown empty\n\tentries, _ := os.ReadDir(full)\n",
				"\tentries, err := os.ReadDir(full)\n\tif err != nil {\n\t\treturn reply, err\n\t}\n")
		case "README.md":
			body = swap(t, name, readme, wrapKey, "")
		case "notes_test.go":
			name = "review_test.go"
		}
		r.write(name, body)
	}
	r.commit()

	r.write("git.go", now["git.go"])
	r.write("README.md", readme)
	r.git("mv", "review_test.go", "notes_test.go")
	r.git("add", "git.go", "README.md")
	r.write("README.md", now["README.md"])
	r.write("agterm.go", now["agterm.go"])
	r.write("git_blame.go", demoBlame)
	r.write("tmp/test.out", "ok  \tgithub.com/parMaster/overlook\t7.412s\n")
	return r
}

func demoKey(name, path, old, group string) string {
	return strings.Join([]string{name, path, old, group}, "|")
}

// demoReplies answers every request that the page can make about the repo.
func demoReplies(t *testing.T, root string) map[string]any {
	t.Helper()
	replies := map[string]any{}
	found, err := tree(root)
	check(t, err)
	replies[demoKey("tree", "", "", "")] = found
	hidden, err := ignoredFiles(root, ignoredBytes)
	check(t, err)
	replies[demoKey("ignored", "", "", "")] = hidden
	for _, path := range slices.Concat(found.Files, hidden.Files) {
		replies[demoKey("file", path, "", "")], err = markedFile(root, path, "")
		check(t, err)
	}
	for group, entries := range map[string][]change{"staged": found.Staged, "unstaged": found.Unstaged, "untracked": found.Untracked} {
		for _, e := range entries {
			replies[demoKey("diff", e.Path, e.Old, group)], err = diff(root, e.Path, e.Old, group)
			check(t, err)
			replies[demoKey("file", e.Path, e.Old, "")], err = markedFile(root, e.Path, e.Old)
			check(t, err)
		}
	}
	check(t, filepath.WalkDir(root, func(full string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if d.Name() == ".git" {
			return filepath.SkipDir
		}
		path, err := filepath.Rel(root, full)
		if path == "." {
			path = ""
		}
		check(t, err)
		replies[demoKey("folder", path, "", "")], err = folder(root, path)
		return err
	}))
	return replies
}

// demoPage returns overlook's page with the replies and demo.js in place of its server.
func demoPage(t *testing.T, r *repo, replies map[string]any) string {
	t.Helper()
	t.Setenv("OVERLOOK_BACKGROUND", "#282828")
	t.Setenv("OVERLOOK_FOREGROUND", "#d8d8d8")
	s, err := newServer(r.root, "demo", newOverlay("demo", ""))
	check(t, err)
	defer s.stop()
	shown, err := page(s)
	check(t, err)
	// Marshal escapes "<", so a "</script>" in a file stays inert
	data, err := json.Marshal(map[string]any{"replies": replies, "reviewHead": fmt.Sprintf(reviewHead, "~/src/overlook")})
	check(t, err)
	script, err := os.ReadFile("landing/demo.js")
	check(t, err)
	const before = `<script type="application/json" id="page-data">`
	for _, c := range [][2]string{
		{fmt.Sprintf(pagePolicy, s.origin), demoPolicy},
		{`"server":"` + s.url + `"`, `"server":"` + demoServer + `"`},
		{before, `<script type="application/json" id="demo-replies">` + string(data) + "</script>\n<script>" + string(script) + "</script>\n" + before},
	} {
		if strings.Count(shown, c[0]) != 1 {
			t.Fatalf("the page does not have %q once", c[0])
		}
		shown = strings.Replace(shown, c[0], c[1], 1)
	}
	return shown
}

// TestLanding builds the demo of the landing page; `make landing` also keeps it, with the rest of the page.
func TestLanding(t *testing.T) {
	r := demoRepo(t, ".")
	demo := demoPage(t, r, demoReplies(t, r.root))
	index, err := os.ReadFile("landing/index.html")
	check(t, err)
	picture, err := os.ReadFile("docs/screenshot.png")
	check(t, err)
	// the demo opens at the line that demo.js puts the first note on
	opened, err := os.ReadFile("agterm.go")
	check(t, err)
	before, _, found := strings.Cut(string(opened), "!errors.As(err, &exit)")
	if !found || strings.Count(string(index), "__NOTED_LINE__") != 1 {
		t.Fatal("agterm.go has lost the line of the demo's first note, or landing/index.html no longer opens the demo at it")
	}
	index = []byte(strings.Replace(string(index), "__NOTED_LINE__", fmt.Sprint(strings.Count(before, "\n")+1), 1))
	target := os.Getenv("OVERLOOK_LANDING")
	if target == "" {
		return
	}
	check(t, os.MkdirAll(target, 0o755))
	for name, body := range map[string][]byte{"index.html": index, "demo.html": []byte(demo), "screenshot.png": picture} {
		check(t, os.WriteFile(filepath.Join(target, name), body, 0o644))
	}
}

func TestDemoAnswersEveryRequest(t *testing.T) {
	r := demoRepo(t, ".")
	replies := demoReplies(t, r.root)
	has := func(name, path, old, group string) {
		t.Helper()
		if replies[demoKey(name, path, old, group)] == nil {
			t.Errorf("no reply to %s of %q, old %q, group %q", name, path, old, group)
		}
	}
	found := replies[demoKey("tree", "", "", "")].(treeReply)
	for group, entries := range map[string][]change{"staged": found.Staged, "unstaged": found.Unstaged, "untracked": found.Untracked} {
		for _, e := range entries {
			has("diff", e.Path, e.Old, group)
			has("file", e.Path, e.Old, "")
		}
	}
	// everything that can be unfolded and opened in the sidebar while ignored files are shown
	seen := 0
	var walk func(path string)
	walk = func(path string) {
		has("folder", path, "", "")
		listed, _ := replies[demoKey("folder", path, "", "")].(folderReply)
		for _, e := range listed.Entries {
			if e.Dir {
				walk(filepath.Join(path, e.Name))
			} else {
				seen++
				has("file", filepath.Join(path, e.Name), "", "")
			}
		}
	}
	walk("")
	hidden := replies[demoKey("ignored", "", "", "")].(ignoredReply)
	equal(t, hidden.Files, []string{"tmp/test.out"})
	equal(t, seen, len(found.Files)+len(hidden.Files))

	equal(t, found.Staged, []change{{Path: "README.md", Mark: "M"}, {Path: "git.go", Mark: "M"}, {Path: "notes_test.go", Mark: "R", Old: "review_test.go"}})
	equal(t, found.Unstaged, []change{{Path: "README.md", Mark: "M"}, {Path: "agterm.go", Mark: "M"}})
	equal(t, found.Untracked, []change{{Path: "git_blame.go", Mark: "?"}})
	var kinds []string
	for _, m := range replies[demoKey("file", "agterm.go", "", "")].(fileReply).Marks {
		kinds = append(kinds, m.Kind)
	}
	equal(t, kinds, []string{"add", "mod", "del"})
}

func TestDemoHoldsNothingPrivate(t *testing.T) {
	// this file is in the demo too, so the marker must not be written out here
	marker := "private-" + randomHex(8)
	clone := newRepo(t)
	out, err := exec.Command("git", "ls-files", "-z", "--cached").Output()
	check(t, err)
	for _, name := range names(out) {
		if body, err := os.ReadFile(name); err == nil {
			clone.write(name, string(body))
		}
	}
	clone.commit()
	clone.write(marker+".txt", marker)
	clone.write("tmp/ignored.txt", marker)
	clone.git("config", "remote.origin.url", "https://"+marker+"@example.com/")

	r := demoRepo(t, clone.root)
	replies := demoReplies(t, r.root)
	demo := demoPage(t, r, replies)
	home, err := os.UserHomeDir()
	check(t, err)
	for _, private := range []string{marker, clone.tmp, r.tmp, home + "/"} {
		if strings.Contains(demo, private) {
			t.Errorf("the demo holds %q", private)
		}
	}
	inGit := regexp.MustCompile(`(^|[|/])\.git([|/]|$)`)
	for key, reply := range replies {
		if inGit.MatchString(key) {
			t.Errorf("the demo answers %q", key)
		}
		if listed, ok := reply.(folderReply); ok && slices.Contains(listed.Entries, folderEntry{".git", true}) {
			t.Errorf("%q lists .git", key)
		}
	}
	contains(t, demo, "connect-src 'none'")
}

func TestLandingStaysOutOfTheBinary(t *testing.T) {
	check(t, fs.WalkDir(assets, ".", func(path string, _ fs.DirEntry, err error) error {
		if strings.Contains(path, "landing") || strings.Contains(path, "demo") {
			t.Errorf("%s is embedded", path)
		}
		return err
	}))
}
