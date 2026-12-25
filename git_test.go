package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (r *repo) tree() treeReply {
	r.t.Helper()
	got, err := tree(r.root)
	check(r.t, err)
	return got
}

func (r *repo) file(path string) fileReply {
	r.t.Helper()
	got, err := fileText(r.root, path)
	check(r.t, err)
	return got
}

func (r *repo) diff(path, old, group string) diffReply {
	r.t.Helper()
	got, err := diff(r.root, path, old, group)
	check(r.t, err)
	return got
}

func (r *repo) rows(path, group string) []row {
	r.t.Helper()
	return allRows(r.diff(path, "", group))
}

func allRows(d diffReply) []row {
	var rows []row
	for _, h := range d.Hunks {
		rows = append(rows, h.Rows...)
	}
	return rows
}

// openAll opens every entry of the change lists and returns what each showed, under "group mark path".
func (r *repo) openAll() map[string]diffReply {
	r.t.Helper()
	got := r.tree()
	shown := map[string]diffReply{}
	for group, list := range map[string][]change{"staged": got.Staged, "unstaged": got.Unstaged, "untracked": got.Untracked} {
		for _, e := range list {
			r.file(e.Path)
			shown[group+" "+e.Mark+" "+e.Path] = r.diff(e.Path, e.Old, group)
		}
	}
	return shown
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	body, err := json.Marshal(v)
	check(t, err)
	return string(body)
}

func TestTreeMarksChangesAndHidesIgnored(t *testing.T) {
	r := newRepo(t)
	r.commit(".gitignore", "*.log\nbuild/\n", "a b.txt", "one\n", "naïve.md", "one\n", "src/x.go", "one\n", "gone.txt", "one\n")
	r.write("a b.txt", "two\n")
	r.write("naïve.md", "two\n")
	r.git("add", "naïve.md")
	r.write("new ü.txt", "n\n")
	r.write("debug.log", "x")
	r.write("build/out.bin", "x")
	check(t, os.Remove(filepath.Join(r.root, "gone.txt")))

	got := r.tree()
	equal(t, got.Files, []string{".gitignore", "a b.txt", "gone.txt", "naïve.md", "new ü.txt", "src/x.go"})
	equal(t, got.Unstaged, []change{{Path: "a b.txt", Mark: "M"}, {Path: "gone.txt", Mark: "D"}})
	equal(t, got.Staged, []change{{Path: "naïve.md", Mark: "M"}})
	equal(t, got.Untracked, []change{{Path: "new ü.txt", Mark: "?"}})
	equal(t, []string{got.Branch, got.Root}, []string{"main", "repo"})

	// ignored files come only from the per-folder listing, and .git never does
	listed, err := folder(r.root, "")
	check(t, err)
	for _, want := range []folderEntry{{"debug.log", false}, {"build", true}} {
		if !slices.Contains(listed.Entries, want) {
			t.Errorf("no %v in %v", want, listed.Entries)
		}
	}
	if slices.Contains(listed.Entries, folderEntry{".git", true}) {
		t.Error(".git is listed")
	}
	listed, err = folder(r.root, "build")
	check(t, err)
	equal(t, listed.Entries, []folderEntry{{"out.bin", false}})
}

func TestIgnoredFilesAreListedOnDemand(t *testing.T) {
	r := newRepo(t)
	r.commit(".gitignore", "tmp/\n*.log\n", "a.txt", "one\n")
	for _, name := range []string{"tmp/x/é y.md", "b.log", "new.txt"} {
		r.write(name, "x")
	}
	got, err := ignoredFiles(r.root, ignoredBytes)
	check(t, err)
	equal(t, got, ignoredReply{[]string{"b.log", "tmp/x/é y.md"}, false})
	got, err = ignoredFiles(r.root, 10)
	check(t, err)
	equal(t, got, ignoredReply{[]string{"b.log"}, true})
}

func TestPartlyStagedFileHasTwoDiffs(t *testing.T) {
	r := newRepo(t)
	r.commit("a.txt", "one\n")
	r.write("a.txt", "one\ntwo\n")
	r.git("add", "a.txt")
	r.write("a.txt", "one\ntwo\nthree\n")
	got := r.tree()
	equal(t, got.Staged, []change{{Path: "a.txt", Mark: "M"}})
	equal(t, got.Unstaged, got.Staged)
	equal(t, r.rows("a.txt", "staged"), []row{{" ", 1, 1, "one"}, {"+", 0, 2, "two"}})
	equal(t, r.rows("a.txt", "unstaged"), []row{{" ", 1, 1, "one"}, {" ", 2, 2, "two"}, {"+", 0, 3, "three"}})
}

func TestEveryKindOfChangeOpens(t *testing.T) {
	r := newRepo(t)
	r.commit("del.txt", "bye\n", "old.txt", "1\n2\n3\n4\n5\n", "bin", "x")
	r.git("mv", "old.txt", "moved.txt")
	r.git("rm", "-q", "del.txt")
	r.write("new.txt", "hi\n")
	r.git("add", "new.txt")
	r.write("bin", "\x00\x01\x02")
	r.write("loose.txt", "a\nb\n")
	r.write("*.txt", "a name that is also a pattern\n")
	r.write("empty", "")
	got := r.openAll()
	equal(t, allRows(got["staged D del.txt"]), []row{{"-", 1, 0, "bye"}})
	equal(t, allRows(got["staged A new.txt"]), []row{{"+", 0, 1, "hi"}})
	equal(t, got["staged R moved.txt"], diffReply{Notes: []string{"rename from old.txt", "rename to moved.txt"}, Hunks: []hunk{}})
	equal(t, got["unstaged M bin"].Notes, []string{"Binary file, no text to compare."})
	equal(t, allRows(got["untracked ? loose.txt"]), []row{{"+", 0, 1, "a"}, {"+", 0, 2, "b"}})
	equal(t, len(allRows(got["untracked ? *.txt"])), 1)
	equal(t, got["untracked ? empty"], diffReply{Notes: []string{"untracked file"}, Hunks: []hunk{}})
	contains(t, r.file("del.txt").Message, "not in the working tree")
}

func TestRepoWithoutCommits(t *testing.T) {
	r := newRepo(t)
	equal(t, r.tree().Files, []string{})
	r.write("a.txt", "one\n")
	r.git("add", "a.txt")
	r.write("a.txt", "two\n")
	r.write("b.txt", "b\n")
	got := r.openAll()
	equal(t, allRows(got["staged A a.txt"]), []row{{"+", 0, 1, "one"}})
	equal(t, allRows(got["unstaged M a.txt"]), []row{{"-", 1, 0, "one"}, {"+", 0, 1, "two"}})
	equal(t, allRows(got["untracked ? b.txt"]), []row{{"+", 0, 1, "b"}})
	equal(t, r.tree().Branch, "main")
}

func TestConflictOpens(t *testing.T) {
	r := newRepo(t)
	r.commit("a.txt", "base\n")
	r.git("checkout", "-qb", "side")
	r.commit("a.txt", "side\n")
	r.git("checkout", "-q", "main")
	r.commit("a.txt", "main\n")
	if out, err := r.tryGit("merge", "side"); err == nil {
		t.Fatalf("the merge has no conflict: %s", out)
	}
	equal(t, r.tree().Files, []string{"a.txt"})
	if rows := allRows(r.openAll()["unstaged U a.txt"]); !slices.Contains(rows, row{"+", 0, 1, "<<<<<<< HEAD"}) {
		t.Errorf("no conflict marker in %v", rows)
	}
}

func TestDiffIgnoresUserConfig(t *testing.T) {
	r := newRepo(t)
	r.commit("a.txt", "one\n")
	r.write("a.txt", "two\n")
	r.git("config", "diff.external", "/usr/bin/false")
	r.git("config", "color.diff", "always")
	r.git("config", "diff.noprefix", "true")
	equal(t, r.rows("a.txt", "unstaged"), []row{{"-", 1, 0, "one"}, {"+", 0, 1, "two"}})
}

func TestDiffLinesThatLookLikeHeaders(t *testing.T) {
	r := newRepo(t)
	r.commit("a.sql", "-- x\n@@ -1 +1 @@\nend")
	r.write("a.sql", "++ y\nend\n")
	equal(t, r.rows("a.sql", "unstaged"), []row{
		{"-", 1, 0, "-- x"}, {"-", 2, 0, "@@ -1 +1 @@"}, {"-", 3, 0, "end"}, {`\`, 0, 0, "No newline at end of file"},
		{"+", 0, 1, "++ y"}, {"+", 0, 2, "end"}})
}

func TestHugeAndBinaryFilesGiveAMessage(t *testing.T) {
	r := newRepo(t)
	r.commit("a.txt", "x\n")
	r.write("a.txt", strings.Repeat("line\n", 300_000))
	r.write("big.txt", strings.Repeat("line\n", 300_000))
	r.write("pic.png", "\x89PNG\x00\x00")
	contains(t, r.file("a.txt").Message, "Too large to show: 1,500,000 bytes, and the limit is 1,048,576.")
	contains(t, r.diff("a.txt", "", "unstaged").Message, "too large")
	contains(t, r.diff("big.txt", "", "untracked").Message, "Too large")
	contains(t, r.file("pic.png").Message, "Binary file, 6 bytes")
	contains(t, r.file(".").Message, "folder")
}

func TestImagesAreShown(t *testing.T) {
	r := newRepo(t)
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	// the content decides, not the name
	r.write("pic.txt", png)
	want := &picture{"data:image/png;base64,iVBORw0KGgoAAAANSUhEUg==", "16 bytes"}
	equal(t, r.file("pic.txt"), fileReply{Image: want})
	equal(t, r.diff("pic.txt", "", "untracked"), diffReply{Image: want})

	// larger than any text that is shown
	big := png + strings.Repeat("\x00", 2*maxBytes)
	r.write("big.png", big)
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.file("big.png").Image.Src, "data:image/png;base64,"))
	check(t, err)
	equal(t, string(data) == big, true)
	r.write("huge.png", png+strings.Repeat("\x00", imageBytes))
	contains(t, r.file("huge.png").Message, "too large")
}

func TestDiffOfAnImageHasBothSides(t *testing.T) {
	r := newRepo(t)
	image := func(end string) string { return "\x89PNG\r\n\x1a\n\x00\x00" + end }
	side := func(end string) *fileReply {
		reply := binary([]byte(image(end)), int64(len(image(end))))
		return &reply
	}
	r.commit("pic.png", image("1"), "gone.png", image("1"), "data.bin", "\x00a")
	r.write("pic.png", image("2"))
	r.write("new.png", image("1"))
	r.write("data.bin", "\x00b")
	r.git("add", "-A")
	r.write("pic.png", image("3"))
	check(t, os.Remove(filepath.Join(r.root, "gone.png")))

	equal(t, r.diff("pic.png", "", "staged"), diffReply{Notes: []string{}, Hunks: []hunk{}, Before: side("1"), After: side("2")})
	equal(t, r.diff("pic.png", "", "unstaged"), diffReply{Notes: []string{}, Hunks: []hunk{}, Before: side("2"), After: side("3")})
	added := r.diff("new.png", "", "staged")
	equal(t, added.Before == nil, true)
	equal(t, added.After, side("1"))
	gone := r.diff("gone.png", "", "unstaged")
	equal(t, gone.Before, side("1"))
	equal(t, gone.After == nil, true)
	equal(t, r.diff("data.bin", "", "staged"), diffReply{Notes: []string{binaryNote}, Hunks: []hunk{}})
}

func TestMarksShowUncommittedChanges(t *testing.T) {
	r := newRepo(t)
	marks := func(path, old string) []mark {
		t.Helper()
		got, err := markedFile(r.root, path, old)
		check(t, err)
		return got.Marks
	}
	r.write("a.txt", "one\n")
	// nothing is committed yet
	equal(t, marks("a.txt", ""), []mark(nil))

	lines := "1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	r.commit("a.txt", lines, "top.txt", lines, "old.txt", lines)
	equal(t, marks("a.txt", ""), []mark(nil))
	// a staged change counts as much as an unstaged one, and text that looks like a hunk header doesn't
	r.write("a.txt", "1\ntwo\n3\n4\n5\n6\n7\n8\n9\n")
	r.git("add", "a.txt")
	r.write("a.txt", "1\ntwo\n3\n@@ -1 +1 @@\nnew\n4\n5\n8\n9\n")
	equal(t, marks("a.txt", ""), []mark{{"mod", 2, 2}, {"add", 4, 5}, {"del", 7, 7}})
	r.write("top.txt", "2\n3\n4\n5\n6\n7\n8\n9\n")
	equal(t, marks("top.txt", ""), []mark{{"del", 0, 0}})

	r.git("mv", "old.txt", "new.txt")
	r.write("new.txt", lines+"10\n")
	equal(t, marks("new.txt", "old.txt"), []mark{{"add", 10, 10}})
	r.write("fresh.txt", "x\n")
	equal(t, marks("fresh.txt", ""), []mark(nil))
	r.git("add", "fresh.txt")
	equal(t, marks("fresh.txt", ""), []mark(nil))
	_, err := markedFile(r.root, "a.txt", "../x")
	equal(t, errors.Is(err, errRefused), true)
}

func TestBrowsingLeavesTheIndexAlone(t *testing.T) {
	r := newRepo(t)
	r.commit("a.txt", "one\n", "b.txt", "two\n")
	// a changed mtime with the same content is what makes a plain "git status" rewrite the index
	check(t, os.Chtimes(filepath.Join(r.root, "a.txt"), time.Unix(1, 0), time.Unix(1, 0)))
	r.write("b.txt", "three\n")
	index := filepath.Join(r.root, ".git", "index")
	read := func() (string, time.Time) {
		body, err := os.ReadFile(index)
		check(t, err)
		info, err := os.Stat(index)
		check(t, err)
		return string(body), info.ModTime()
	}
	body, at := read()
	r.openAll()
	_, err := folder(r.root, "")
	check(t, err)
	bodyNow, atNow := read()
	if bodyNow != body || !atNow.Equal(at) {
		t.Error("the index was written")
	}
}

// The page calls .map and .length on the lists, and tells replies apart by the keys they have.
func TestRepliesHaveTheShapeThePageReads(t *testing.T) {
	r := newRepo(t)
	equal(t, asJSON(t, r.tree()), `{"root":"repo","branch":"main","staged":[],"unstaged":[],"untracked":[],"files":[]}`)
	r.write("empty", "")
	r.write("a.txt", "one\n")
	equal(t, asJSON(t, r.file("empty")), `{"text":""}`)
	equal(t, asJSON(t, r.diff("empty", "", "untracked")), `{"notes":["untracked file"],"hunks":[]}`)
	equal(t, asJSON(t, r.diff("a.txt", "", "untracked")), `{"notes":["untracked file"],"hunks":[{"header":"","rows":[["+",0,1,"one"]]}]}`)
	equal(t, asJSON(t, r.diff("a.txt", "", "staged")), `{"message":"No changes here any more."}`)
	equal(t, asJSON(t, change{Path: "a", Mark: "M"}), `{"path":"a","mark":"M"}`)
	check(t, os.Mkdir(filepath.Join(r.root, "dir"), 0o755))
	for _, path := range []string{"dir", "missing"} {
		listed, err := folder(r.root, path)
		check(t, err)
		equal(t, asJSON(t, listed), `{"entries":[]}`)
	}
	ignored, err := ignoredFiles(r.root, ignoredBytes)
	check(t, err)
	equal(t, asJSON(t, ignored), `{"files":[],"more":false}`)
}

func TestInvalidUTF8IsReplaced(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "a\xffb\n")
	equal(t, *r.file("a.txt").Text, "a�b\n")
	equal(t, r.rows("a.txt", "untracked"), []row{{"+", 0, 1, "a�b"}})
	n := newNote("a.txt", 1, "a�b")
	settle(r.root, []*note{n})
	equal(t, n.Stale, false)
}

func TestResolveFollowsLinksOfMissingFiles(t *testing.T) {
	r := newRepo(t)
	check(t, os.Symlink(r.tmp, filepath.Join(r.root, "outdir")))
	check(t, os.Symlink("../gone", filepath.Join(r.root, "dangling")))
	check(t, os.Symlink("loop", filepath.Join(r.root, "loop")))
	check(t, os.Symlink("nowhere", filepath.Join(r.root, "inside")))
	for _, path := range []string{"outdir/missing", "outdir/a/b", "dangling", "dangling/x"} {
		if _, err := resolve(r.root, path); !errors.Is(err, errRefused) {
			t.Errorf("%s is not refused: %v", path, err)
		}
	}
	for _, path := range []string{"missing", "a/b/c", "inside", "loop"} {
		full, err := resolve(r.root, path)
		check(t, err)
		equal(t, full, filepath.Join(r.root, path))
	}
}
