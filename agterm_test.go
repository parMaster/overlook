package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// State lives in files next to the fake: "page" holds what tree reports, "busy" refuses an open, "log" keeps the calls.
const fakeAgtermctl = `#!/bin/bash
D="$(dirname "$0")"
echo "$*" >> "$D/log"
case "$*" in
  "session overlay open"*)
    if [ -e "$D/busy" ]; then echo '{"ok":false,"error":"overlay already open"}'; exit 1; fi
    echo '{"htmlOverlays":[{"id":"PAGE-1"}]}' > "$D/page"
    echo '{"ok":true,"result":{"pageID":"PAGE-1"}}';;
  "session overlay close"*) echo '{}' > "$D/page";;
  "session hud"*) [ ! -e "$D/busy" ];;
  "window list"*) echo '{"result":{"windows":[{"id":"W1","open":true},{"id":"W2","open":true},{"id":"W3","open":false}]}}';;
  *"--window W2"*) cat "$D/page";;
  "tree"*) if [ -e "$D/other-window" ]; then echo '{}'; else cat "$D/page"; fi;;
esac
`

type agtermCase struct {
	*repo
	bin string
}

func newAgtermCase(t *testing.T) *agtermCase {
	r := newRepo(t)
	c := &agtermCase{r, filepath.Join(r.tmp, "bin")}
	script(t, filepath.Join(c.bin, "agtermctl"), fakeAgtermctl)
	return c
}

// command is overlook as an agterm key starts it.
func (c *agtermCase) command(folder string) *exec.Cmd {
	return program("/", []string{"AGTERMCTL=" + filepath.Join(c.bin, "agtermctl"), "AGT_SESSION_ID=S", "AGT_SESSION_PWD=" + folder,
		"AGT_PANE=scratch", "AGT_SOCKET=/tmp/a b.sock"})
}

func (c *agtermCase) log() string {
	body, _ := os.ReadFile(filepath.Join(c.bin, "log"))
	return string(body)
}

func (c *agtermCase) set(name, body string) {
	c.t.Helper()
	check(c.t, os.WriteFile(filepath.Join(c.bin, name), []byte(body), 0o644))
}

func pageFiles(t *testing.T, tmp string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(tmp, "overlook", "page-*.html"))
	check(t, err)
	return found
}

func TestStopsAfterTheOverlayCloses(t *testing.T) {
	c := newAgtermCase(t)
	sub := filepath.Join(c.root, "sub")
	check(t, os.Mkdir(sub, 0o755))
	cmd := c.command(sub)
	check(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	eventually(t, "the first poll", func() bool { return strings.Contains(c.log(), "tree --json") })
	opened := regexp.MustCompile(`session overlay open --html \S+/overlook/page-[0-9a-f]{16}\.html --js --chromeless ` +
		`--size-percent 95 --target S --json --socket /tmp/a b\.sock`)
	if !opened.MatchString(c.log()) {
		t.Errorf("no overlay was opened: %s", c.log())
	}
	pages := pageFiles(t, c.tmp)
	equal(t, len(pages), 1)
	info, err := os.Stat(pages[0])
	check(t, err)
	equal(t, info.Mode().Perm(), os.FileMode(0o600))

	// hidden, then moved out of the frontmost window: the page still exists, so the server must stay
	c.set("page", `{"htmlOverlays":[{"id":"PAGE-1","hidden":true}]}`)
	c.set("other-window", "")
	eventually(t, "a look into the other window", func() bool { return strings.Contains(c.log(), "tree --json --window W2") })
	select {
	case err := <-done:
		t.Fatalf("stopped while the page was open: %v", err)
	case <-time.After(5 * testPoll):
	}
	if strings.Contains(c.log(), "--window W3") {
		t.Error("asked a closed window")
	}
	c.set("page", "{}")
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(6 * time.Second):
		t.Fatal("still running after the page closed")
	}
	equal(t, exists(pages[0]), false)
}

func TestInterruptRemovesThePageFile(t *testing.T) {
	c := newAgtermCase(t)
	cmd := c.command(c.root)
	check(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	eventually(t, "the first poll", func() bool { return strings.Contains(c.log(), "tree --json") })
	equal(t, len(pageFiles(t, c.tmp)), 1)
	check(t, cmd.Process.Signal(os.Interrupt))
	_ = cmd.Wait()
	equal(t, cmd.ProcessState.ExitCode(), 130)
	equal(t, len(pageFiles(t, c.tmp)), 0)
}

func TestStopsWhenAgtermIsGone(t *testing.T) {
	old := pollEvery
	pollEvery = 0
	t.Cleanup(func() { pollEvery = old })
	ctl := &fakeCtl{answer: func([]string) result { return result{code: 1, stderr: "cannot connect"} }}
	o := newOverlay("S", "")
	o.ctl, o.pageID = ctl.run, "PAGE-1"
	o.waitClosed()
	equal(t, len(ctl.reset(nil)), 2*maxFailedPolls)
}

func TestOutsideARepoShowsAMessage(t *testing.T) {
	c := newAgtermCase(t)
	for _, folder := range []string{c.tmp, filepath.Join(c.tmp, "missing")} {
		code, _ := finish(t, c.command(folder))
		equal(t, code, 1)
	}
	equal(t, strings.Count(c.log(), "session hud open Overlook: not a Git repo --hide-after 4 --target S"), 2)
	if strings.Contains(c.log(), "overlay open") {
		t.Error("an overlay was opened")
	}
}

func TestOpenOverlayShowsAMessage(t *testing.T) {
	c := newAgtermCase(t)
	c.set("busy", "")
	code, out := finish(t, c.command(c.root))
	equal(t, code, 1)
	contains(t, out, "Overlook: close the open overlay first")
	// the HUD is refused while an overlay holds its slot, so the message falls back to a dialog
	asked := regexp.MustCompile(`ask Overlook: close the open overlay first .* --button ok=OK --no-block --target S`)
	if !asked.MatchString(c.log()) {
		t.Errorf("no dialog: %s", c.log())
	}
	equal(t, len(pageFiles(t, c.tmp)), 0)
}

func TestMissingAgtermctlGivesAnError(t *testing.T) {
	r := newRepo(t)
	code, out := finish(t, program(r.root, []string{"AGTERMCTL=/nowhere/agtermctl", "AGTERM_SESSION_ID=S"}))
	equal(t, code, 1)
	contains(t, out, "Overlook: fork/exec /nowhere/agtermctl")
}

func TestCloseClosesOnlyItsOwnPage(t *testing.T) {
	c := newServerCase(t)
	for page, want := range map[string]int{"PAGE-1": 1, "OTHER": 0} {
		c.ctl.reset(func(args []string) result {
			if args[0] == "tree" {
				return result{stdout: `{"htmlOverlays":[{"id":"` + page + `"}]}`}
			}
			return result{stdout: `{"result":{"windows":[]}}`}
		})
		code, _, _ := c.ask(call{method: http.MethodPost, name: "close"})
		equal(t, code, 200)
		closes := 0
		// an own page takes two calls, the look and the close; another one takes two looks
		eventually(t, "the calls after close", func() bool {
			c.ctl.mu.Lock()
			defer c.ctl.mu.Unlock()
			closes = 0
			for _, args := range c.ctl.calls {
				if strings.HasPrefix(strings.Join(args, " "), "session overlay close") {
					closes++
				}
			}
			return len(c.ctl.calls) >= 2
		})
		equal(t, closes, want)
	}
}
