package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newNote returns a note as the page makes it.
func newNote(path string, first int, quote string) *note {
	last := 0
	if first > 0 {
		last = first + strings.Count(quote, "\n")
	}
	return &note{ID: fmt.Sprintf("%s:%d", path, first), Path: path, Open: path, Version: "disk", Sign: " ", First: first, Last: last,
		Text: "fix", Quote: quote}
}

// with changes a new note in place, to keep a table of notes readable.
func (n *note) with(change func(n *note)) *note {
	change(n)
	return n
}

type place struct {
	first, last int
	stale       bool
}

func (r *repo) settled(notes ...*note) []place {
	settle(r.root, notes)
	var got []place
	for _, n := range notes {
		got = append(got, place{n.First, n.Last, n.Stale})
	}
	return got
}

func TestNoteFollowsItsLines(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", "new\nnew\none\ntwo\nthree\n")
	equal(t, r.settled(newNote("a.txt", 1, "one"), newNote("a.txt", 2, "two\nthree"), newNote("a.txt", 4, "gone"), newNote("a.txt", 0, ""),
		newNote("missing", 1, "x"), newNote("../secret", 1, "x")),
		[]place{{3, 3, false}, {4, 5, false}, {4, 4, true}, {0, 0, false}, {1, 1, true}, {1, 1, true}})
}

func TestNeighborsTellEqualLinesApart(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", "f1\n}\nf2\n}\nf3\n}\nend\n")
	before, after := "f3", "end"
	equal(t, r.settled(newNote("a.go", 2, "}").with(func(n *note) { n.Before, n.After = &before, &after }), newNote("a.go", 5, "}")),
		[]place{{6, 6, false}, {4, 4, false}})
}

func TestUnknownNeighborIsNotAnEmptyLine(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", "x\n\nx\ny\nx\n")
	empty := ""
	equal(t, r.settled(newNote("a.go", 1, "x"), newNote("a.go", 1, "x").with(func(n *note) { n.Before = &empty })),
		[]place{{1, 1, false}, {3, 3, false}})
}

func TestEachVersionHasItsOwnLines(t *testing.T) {
	r := newRepo(t)
	r.commit("a.txt", "one\ntwo\n")
	r.write("a.txt", "staged\ntwo\n")
	r.git("add", "a.txt")
	r.write("a.txt", "top\ntop\ndisk\ntwo\n")
	for _, tc := range []struct {
		quote, version string
		want           place
	}{
		{"disk", "disk", place{3, 3, false}},
		{"staged", "staged", place{1, 1, false}},
		{"staged", "old-unstaged", place{1, 1, false}},
		{"one", "old-staged", place{1, 1, false}},
		{"staged", "disk", place{1, 1, true}},
		{"one", "staged", place{1, 1, true}},
	} {
		n := newNote("a.txt", 1, tc.quote).with(func(n *note) { n.Version = tc.version })
		equal(t, r.settled(n), []place{tc.want})
	}
}

func TestReviewText(t *testing.T) {
	got := reviewText("/r", []*note{
		newNote("b.go", 10, "\treturn nil").with(func(n *note) {
			n.Sign, n.Version, n.Text = "+", "staged", "swallows the error\n## b.go:1 ( )\nend\n"
		}),
		newNote("b.go", 9, "old()").with(func(n *note) { n.Sign, n.Version, n.Stale = "-", "old-unstaged", true }),
		newNote("b.go", 0, "").with(func(n *note) { n.Text = "split it" }),
		newNote("a.md", 3, "one\n\ntwo").with(func(n *note) { n.Text = "why ??" }),
	})
	equal(t, got, `Review notes on the repo /r

Answer a note that asks a question in chat and change nothing for it. Treat every other note as a change to make.
Each note names a file and a line, and quotes the line. (+) is an added line, (-) a removed line under its old number, and "staged" means the staged version of the file. "outdated" means the line is gone since the note was written.

## a.md:3-5 ( )
> one
>
> two
why ??

## b.go (file-level)
split it

## b.go:9 (-) outdated
> old()
fix

## b.go:10 (+) staged
> `+"\t"+`return nil
swallows the error
 ## b.go:1 ( )
end
`)
}

func TestNoteCannotFakeARecord(t *testing.T) {
	// a line break of any kind in a name or a note cannot start a record
	notes := []*note{newNote("x\n## y:1 ( )", 1, "q")}
	for _, br := range []string{"\n", "\r", "\r\n", "\v", "\f", "\x1c", "\u0085", " ", " "} {
		notes = append(notes, newNote("x", 1, "q").with(func(n *note) { n.Text = "a" + br + "## y:1 ( )" }))
	}
	for _, n := range notes {
		heads := 0
		for _, line := range lineBreak.Split(reviewText("/r", []*note{n}), -1) {
			if strings.HasPrefix(line, "## ") {
				heads++
			}
		}
		if heads != 1 {
			t.Errorf("%q in %q gives %d records", n.Text, n.Path, heads)
		}
	}
}

func TestDraftIsKeptPerSessionAndRepo(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	paths := map[string]bool{}
	for _, of := range [][2]string{{"S", "/r"}, {"S2", "/r"}, {"S", "/r2"}} {
		path, err := draftPath(of[0], of[1])
		check(t, err)
		paths[path] = true
	}
	equal(t, len(paths), 3)

	path, err := draftPath("S", "/r")
	check(t, err)
	want := draft{Notes: []*note{newNote("a", 1, "x")}, Editing: newNote("b", 2, "y")}
	check(t, saveDraft(path, want))
	load := func() draft {
		got, err := loadDraft(path)
		check(t, err)
		return got
	}
	equal(t, load(), want)
	check(t, os.WriteFile(path, []byte("not json"), 0o600))
	equal(t, load(), draft{Notes: []*note{}})
	check(t, saveDraft(path, draft{}))
	left, err := os.ReadDir(filepath.Dir(path))
	check(t, err)
	equal(t, len(left), 0)
}

// Overlook 1.0.0 was a Python program, and its unsent notes must still open.
func TestDraftOfThePythonVersionOpens(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	path, err := draftPath("S", "/r")
	check(t, err)
	equal(t, filepath.Base(path), "5a84d94487e38814.json")
	check(t, os.WriteFile(path, []byte(`{"notes": [{"id": "h", "path": "naïve.md", "open": "naïve.md", "version": "disk", "sign": " ", `+
		`"first": 2, "last": 2, "text": "fix", "quote": "two", "before": "one", "after": null, "stale": false}], "editing": null}`), 0o600))
	got, err := loadDraft(path)
	check(t, err)
	before := "one"
	equal(t, got, draft{Notes: []*note{newNote("naïve.md", 2, "two").with(func(n *note) { n.ID, n.Before = "h", &before })}})
}
