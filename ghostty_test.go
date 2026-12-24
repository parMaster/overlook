package main

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// "window" exists while the window is open, "closed" makes Ghostty lose the terminal, "denied" is macOS refusing, and
// "broken" is a window that fails.
const fakeOsascript = `#!/bin/bash
D="$(dirname "$0")"
echo "$*" >> "$D/log"
[ -e "$D/denied" ] && { echo 'execution error: Not authorized to send Apple events to Ghostty. (-1743)' >&2; exit 1; }
case "$*" in
  "-l JavaScript"*)
    [ -e "$D/broken" ] && { echo 'no window server' >&2; exit 1; }
    echo "$5" > "$D/window"; echo 'some noise'; echo ready
    while [ -e "$D/window" ]; do sleep 0.05; done;;
  *"get id of focused"*) echo "T-1";;
  *"input text"*) [ -e "$D/closed" ] && { echo "Can't get terminal id. (-1728)" >&2; exit 1; }; exit 0;;
esac
`

const fakeGhostty = `#!/bin/bash
if [ "$2" = --default ]; then
  printf '%s\n' 'background = #000000' 'foreground = #ffffff' 'palette = 0=#1d1f21' 'palette = 4=#81a2be' 'palette = 16=#000000' 'cursor-color = #123456'
else
  printf '%s\n' 'background = #15191E' 'palette = 4=#aabbcc' 'foreground = cell-foreground'
fi
`

type ghosttyCase struct {
	*agtermCase
}

func newGhosttyCase(t *testing.T) *ghosttyCase {
	r := newRepo(t)
	c := &ghosttyCase{&agtermCase{r, filepath.Join(r.tmp, "bin")}}
	script(t, filepath.Join(c.bin, "osascript"), fakeOsascript)
	script(t, filepath.Join(c.bin, "ghostty"), fakeGhostty)
	t.Setenv("PATH", c.bin+":"+os.Getenv("PATH"))
	t.Setenv("GHOSTTY_BIN_DIR", c.bin)
	t.Cleanup(c.closeWindow)
	return c
}

func (c *ghosttyCase) closeWindow() {
	c.t.Helper()
	check(c.t, removeFile(filepath.Join(c.bin, "window")))
	eventually(c.t, "the page file goes", func() bool { return len(pageFiles(c.t, c.tmp)) == 0 })
}

func (c *ghosttyCase) start(folder string, env ...string) (int, string) {
	c.t.Helper()
	return finish(c.t, program(folder, append([]string{"TERM_PROGRAM=ghostty"}, env...)))
}

func onlyOnMac(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the window is for macOS")
	}
}

func TestWindowLeavesTheTerminalFree(t *testing.T) {
	onlyOnMac(t)
	c := newGhosttyCase(t)
	code, out := c.start(c.root)
	equal(t, out, "")
	equal(t, code, 0)
	pages := pageFiles(t, c.tmp)
	equal(t, len(pages), 1)
	shown, err := os.ReadFile(filepath.Join(c.bin, "window"))
	check(t, err)
	equal(t, strings.TrimSpace(string(shown)), pages[0])
	contains(t, c.log(), "#15191E")

	// the server is up for as long as the window is
	body, err := os.ReadFile(pages[0])
	check(t, err)
	at := regexp.MustCompile(`"server":"([^"]+)"`).FindStringSubmatch(string(body))
	res, err := http.Get(at[1] + "tree")
	check(t, err)
	check(t, res.Body.Close())
	equal(t, res.StatusCode, 200)

	code, out = c.start(c.root)
	equal(t, code, 1)
	equal(t, out, "Overlook: already open for this terminal and repo\n")
	equal(t, pageFiles(t, c.tmp), pages)

	c.closeWindow()
	// the lock goes with the process, a moment after the page file
	eventually(t, "a second window", func() bool {
		code, _ := c.start(c.root)
		return code == 0
	})
}

func TestErrorsReachTheTerminal(t *testing.T) {
	onlyOnMac(t)
	c := newGhosttyCase(t)
	code, out := c.start(c.tmp)
	equal(t, code, 1)
	equal(t, out, "Overlook: not a Git repo\n")
	code, out = c.start(c.root, "OVERLOOK_BACKGROUND=red")
	equal(t, code, 1)
	contains(t, out, "not a #rrggbb color")
	c.set("broken", "")
	code, out = c.start(c.root)
	equal(t, code, 1)
	equal(t, out, "Overlook: no window server\n")
	c.set("denied", "")
	code, out = c.start(c.root)
	equal(t, code, 1)
	contains(t, out, "Automation")
}

func TestTypesIntoTheTerminalItCameFrom(t *testing.T) {
	c := newGhosttyCase(t)
	w := &window{session: "T-1"}
	check(t, w.typeLine(`a "quoted" line`))
	contains(t, c.log(), `to input text (item 1 of argv) to terminal id (item 2 of argv) -e end run a "quoted" line T-1`+"\n")
	if strings.Contains(c.log(), "focused") {
		t.Error("asked for the focused terminal")
	}
	c.set("closed", "")
	if err := w.typeLine("the line"); err == nil || !strings.HasSuffix(err.Error(), "is closed. You can paste this into another one: the line") {
		t.Errorf("got %v", err)
	}
}

func TestClosingTheWindowEndsTheWait(t *testing.T) {
	c := newGhosttyCase(t)
	ready := ""
	w := &window{session: "T-1", started: func(message string) { ready += "up" + message }}
	check(t, w.open(filepath.Join(c.tmp, "page.html")))
	equal(t, ready, "up")
	done := make(chan struct{})
	go func() { w.waitClosed(); close(done) }()
	w.close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
}

func TestColorsAreTheDefaultsWithTheChangesOnTop(t *testing.T) {
	newGhosttyCase(t)
	equal(t, ghosttyColors(), map[string]string{"background": "#15191E", "foreground": "#ffffff", "color-0": "#1d1f21", "color-4": "#aabbcc"})
	t.Setenv("GHOSTTY_BIN_DIR", "/nowhere")
	equal(t, ghosttyColors(), map[string]string{})
}
