package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeCtl stands in for agtermctl: it keeps the calls and answers with a function that a test can replace.
type fakeCtl struct {
	mu     sync.Mutex
	calls  [][]string
	answer func(args []string) result
}

func (f *fakeCtl) run(args ...string) result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	return f.answer(args)
}

// reset forgets the calls so far and returns them.
func (f *fakeCtl) reset(answer func(args []string) result) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	calls := f.calls
	f.calls, f.answer = nil, answer
	return calls
}

type serverCase struct {
	*repo
	s    *server
	term *overlay
	ctl  *fakeCtl
}

func newServerCase(t *testing.T) *serverCase {
	r := newRepo(t)
	r.commit("a.txt", "one\n")
	check(t, os.WriteFile(filepath.Join(r.tmp, "secret"), []byte("secret"), 0o600))
	for link, target := range map[string]string{"out": filepath.Join(r.tmp, "secret"), "outdir": r.tmp, "in": "a.txt"} {
		check(t, os.Symlink(target, filepath.Join(r.root, link)))
	}
	ctl := &fakeCtl{answer: func([]string) result { return result{code: 1} }}
	term := newOverlay("S", "")
	term.ctl, term.pageID = ctl.run, "PAGE-1"
	s, err := newServer(r.root, "S", term)
	check(t, err)
	go s.serve()
	t.Cleanup(s.stop)
	return &serverCase{r, s, term, ctl}
}

type call struct {
	method string
	name   string
	query  url.Values
	// token replaces the right one, escaped as it is sent; "-" sends none
	token  string
	host   string
	origin string
	body   string
	// size replaces the real length of the body
	size int64
}

func (c *serverCase) ask(q call) (int, string, http.Header) {
	c.t.Helper()
	token := c.s.token
	if q.token != "" {
		token = strings.TrimPrefix(q.token, "-")
	}
	at := c.s.origin + "/" + token + "/" + q.name
	if q.query != nil {
		at += "?" + q.query.Encode()
	}
	if q.method == "" {
		q.method = http.MethodGet
	}
	req, err := http.NewRequest(q.method, at, strings.NewReader(q.body))
	check(c.t, err)
	if q.host != "" {
		req.Host = q.host
	}
	if q.origin != "" {
		req.Header.Set("Origin", q.origin)
	}
	if q.size != 0 {
		req.ContentLength = q.size
	}
	res, err := http.DefaultClient.Do(req)
	check(c.t, err)
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	check(c.t, err)
	return res.StatusCode, string(body), res.Header
}

func (c *serverCase) post(name string, notes ...*note) (int, string) {
	c.t.Helper()
	code, body, _ := c.ask(call{method: http.MethodPost, name: name, body: asJSON(c.t, draft{Notes: notes})})
	return code, body
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestAnswersTheLocalPageOnly(t *testing.T) {
	c := newServerCase(t)
	// the page is a local file, whose fetch() calls carry Origin: null
	for origin, allowed := range map[string]string{"null": "null", "": "", "https://evil.example": ""} {
		code, _, head := c.ask(call{name: "tree", origin: origin})
		equal(t, code, 200)
		equal(t, head.Get("Access-Control-Allow-Origin"), allowed)
		equal(t, head.Get("Content-Security-Policy"), replyPolicy)
	}
}

func TestServesData(t *testing.T) {
	c := newServerCase(t)
	// the page itself is not served: it opens from a file
	for _, q := range []call{{name: ""}, {name: "nope"}, {name: "diff", query: url.Values{"path": {"a.txt"}, "group": {"x"}}}} {
		code, _, _ := c.ask(q)
		equal(t, code, 404)
	}
	_, body, _ := c.ask(call{name: "tree"})
	var got treeReply
	check(t, json.Unmarshal([]byte(body), &got))
	equal(t, got.Untracked[0], change{Path: "in", Mark: "?"})
	for _, path := range []string{"a.txt", "in"} {
		code, body, _ := c.ask(call{name: "file", query: url.Values{"path": {path}}})
		equal(t, code, 200)
		equal(t, body, `{"text":"one\n"}`)
	}
}

func TestListensOnLoopbackOnly(t *testing.T) {
	c := newServerCase(t)
	contains(t, c.s.listen.Addr().String(), "127.0.0.1:")
}

func TestRefusesStrangers(t *testing.T) {
	c := newServerCase(t)
	_, port, _ := strings.Cut(c.s.host, ":")
	empty := `{"notes":[]}`
	// "../x" and "//" are what a ServeMux would answer with a redirect instead
	for _, name := range []string{"", "tree", "file", "../x", "/"} {
		for _, token := range []string{"-", "wrong", c.s.token[:len(c.s.token)-1], "%C3%A9"} {
			code, _, _ := c.ask(call{name: name, token: token})
			equal(t, code, 403)
		}
		for _, host := range []string{"evil.example", "localhost", "evil.example:" + port} {
			code, _, _ := c.ask(call{name: name, host: host})
			equal(t, code, 403)
		}
	}
	for _, name := range []string{"close", "notes", "settle", "submit"} {
		code, _, _ := c.ask(call{method: http.MethodPost, name: name, token: "wrong", body: empty})
		equal(t, code, 403)
		code, _, _ = c.ask(call{method: http.MethodPost, name: name, host: "evil.example", body: empty})
		equal(t, code, 403)
	}
	equal(t, len(c.ctl.reset(nil)), 0)
}

func TestRefusesPathsOutsideTheRepo(t *testing.T) {
	c := newServerCase(t)
	for _, path := range []string{"../secret", "x/../../secret", filepath.Join(c.tmp, "secret"), "out", "outdir/secret", "outdir", ".git/config",
		".GIT/config", "a\x00b", ""} {
		for _, q := range []call{
			{name: "file", query: url.Values{}}, {name: "diff", query: url.Values{"group": {"untracked"}}},
			{name: "diff", query: url.Values{"group": {"staged"}}}, {name: "folder", query: url.Values{}},
		} {
			if q.name == "folder" && path == "" {
				continue // the repo's own top folder
			}
			q.query.Set("path", path)
			code, body, _ := c.ask(q)
			if code != 403 || strings.Contains(body, "secret") {
				t.Errorf("%s %q: %d %s", q.name, path, code, body)
			}
		}
	}
	code, _, _ := c.ask(call{name: "diff", query: url.Values{"path": {"a.txt"}, "old": {"../secret"}, "group": {"staged"}}})
	equal(t, code, 403)
}

func TestNotesSurviveClosing(t *testing.T) {
	c := newServerCase(t)
	half := newNote("a.txt", 1, "one").with(func(n *note) { n.ID, n.Text = "h", "half" })
	code, _, _ := c.ask(call{method: http.MethodPost, name: "notes", body: asJSON(t, draft{[]*note{newNote("a.txt", 1, "one")}, half})})
	equal(t, code, 200)
	// another run finds them, at the line's new place
	c.write("a.txt", "top\none\n")
	again, err := newServer(c.root, "S", c.term)
	check(t, err)
	defer again.stop()
	got, err := again.saved()
	check(t, err)
	equal(t, []string{got.Notes[0].Text, got.Editing.Text}, []string{"fix", "half"})
	equal(t, []int{got.Notes[0].First, got.Editing.First}, []int{2, 2})
	_, body := c.post("settle", half)
	settled, err := parseDraft([]byte(body))
	check(t, err)
	equal(t, settled.Notes[0].First, 2)
}

func TestNoNotesIsAnEmptyList(t *testing.T) {
	c := newServerCase(t)
	_, body, _ := c.ask(call{name: "notes"})
	equal(t, body, `{"notes":[],"editing":null}`)
}

func TestRefusesBadNotes(t *testing.T) {
	c := newServerCase(t)
	bad := []string{"", "x", "[]", "{}", `{"notes":1}`, `{"notes":null}`, `{"notes":[1]}`, `{"notes":[null]}`, `{"notes":[{"id":"x"}]}`}
	for field, value := range map[string]any{"extra": 1, "first": "1", "last": 0, "version": "x", "sign": "x", "text": nil, "before": 5, "stale": 1} {
		var n map[string]any
		check(t, json.Unmarshal([]byte(asJSON(t, newNote("a.txt", 1, "one"))), &n))
		n[field] = value
		bad = append(bad, fmt.Sprintf(`{"notes":[%s]}`, asJSON(t, n)))
	}
	for _, body := range bad {
		code, reply, _ := c.ask(call{method: http.MethodPost, name: "notes", body: body})
		if code != 400 || !strings.Contains(reply, `"error"`) {
			t.Errorf("%s: %d %s", body, code, reply)
		}
	}
	// a negative length makes Go's client send the body in chunks, without a size
	code, _, _ := c.ask(call{method: http.MethodPost, name: "notes", body: "x", size: -1})
	equal(t, code, 411)
	code, _, _ = c.ask(call{method: http.MethodPost, name: "notes", body: strings.Repeat(" ", maxBytes+1)})
	equal(t, code, 413)
	code, _ = c.post("submit", []*note{}...)
	equal(t, code, 400)
	equal(t, exists(c.s.draft), false)
}

func TestSubmitTypesOneLineIntoThePane(t *testing.T) {
	c := newServerCase(t)
	reviews := func() []string {
		found, err := filepath.Glob(filepath.Join(c.tmp, "overlook", "review-*.md"))
		check(t, err)
		return found
	}
	for _, pane := range []string{"", "right", "scratch"} {
		c.term.pane = pane
		c.post("notes", newNote("a.txt", 1, "one"))
		c.ctl.reset(func([]string) result { return result{code: 1, stderr: "no such pane"} })
		code, reply := c.post("submit", newNote("a.txt", 1, "one"))
		equal(t, code, 500)
		contains(t, reply, "no such pane")
		equal(t, exists(c.s.draft), true)
		for _, f := range reviews() {
			check(t, os.Remove(f))
		}
		c.ctl.reset(func([]string) result { return result{stdout: `{"result":{"windows":[]}}`} })
		code, _ = c.post("submit", newNote("a.txt", 1, "one"))
		equal(t, code, 200)
		found := reviews()
		equal(t, len(found), 1)
		want := []string{"session", "type", "Address my code review notes in " + found[0], "--target", "S"}
		if pane != "" {
			want = append(want, "--pane", pane)
		}
		// typed before anything else, since the process ends once the overlay is closed
		equal(t, c.ctl.reset(nil)[0], want)
		body, err := os.ReadFile(found[0])
		check(t, err)
		contains(t, string(body), "## a.txt:1 ( )\n> one\nfix\n")
		equal(t, exists(c.s.draft), false)
		check(t, os.Remove(found[0]))
	}
}
