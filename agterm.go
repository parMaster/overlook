package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// maxFailedPolls stops the server: agterm not answering once is not proof that the page closed, but a run of failures is.
const maxFailedPolls = 5

// pollEvery is a variable so that tests need not wait.
var pollEvery = 1500 * time.Millisecond

// result is what a finished command left behind.
type result struct {
	code           int
	stdout, stderr string
}

// reason says in the command's own words why it failed.
func (r result) reason(name string) string {
	return cmp.Or(strings.TrimSpace(cmp.Or(r.stderr, r.stdout)), fmt.Sprintf("%s exited %d", name, r.code))
}

// run runs a command to its end; one that can't start counts as failed.
func run(name string, args ...string) result {
	var stdout, stderr strings.Builder
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	res := result{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		res.code, res.stderr = -1, err.Error()
	}
	return res
}

// agtermctl runs the agterm CLI; it never reads AGTERM_SOCKET, so a session on a custom socket is passed one.
func agtermctl(args ...string) result {
	if socket := os.Getenv("AGTERM_SOCKET"); socket != "" {
		args = append(args, "--socket", socket)
	}
	return run(cmp.Or(os.Getenv("AGTERMCTL"), "agtermctl"), args...)
}

// overlay is the agterm overlay that shows the page, and the pane its key was pressed in.
type overlay struct {
	session string
	pane    string
	ctl     func(args ...string) result
	mu      sync.Mutex
	pageID  string
}

func newOverlay(session, pane string) *overlay {
	return &overlay{session: session, pane: pane, ctl: agtermctl}
}

func (o *overlay) open(pageFile string) error {
	// a local file paints at once; a URL showed the web view's white until the first response was drawn
	res := o.ctl("session", "overlay", "open", "--html", pageFile, "--js", "--chromeless", "--size-percent", "95",
		"--target", o.session, "--json")
	var reply struct {
		OK     bool
		Error  string
		Result struct{ PageID string }
	}
	if err := json.Unmarshal([]byte(res.stdout), &reply); err != nil {
		return errors.New(res.reason("agtermctl"))
	}
	if reply.OK && reply.Result.PageID != "" {
		o.mu.Lock()
		o.pageID = reply.Result.PageID
		o.mu.Unlock()
		return nil
	}
	if strings.Contains(reply.Error, "already open") {
		return errors.New("close the open overlay first (Shift-Cmd-J shows a hidden one)")
	}
	return errors.New(cmp.Or(reply.Error, "agterm refused the overlay"))
}

type pageState int

const (
	pageUnknown pageState = iota
	pageOpen
	pageClosed
)

// state tells whether the page still exists. A page missing from one window's tree may sit in another window.
func (o *overlay) state() pageState {
	if res := o.ctl("tree", "--json"); res.code == 0 && strings.Contains(res.stdout, o.pageID) {
		return pageOpen
	}
	var reply struct {
		Result struct {
			Windows []struct {
				ID   string
				Open bool
			}
		}
	}
	res := o.ctl("window", "list", "--json")
	if err := json.Unmarshal([]byte(res.stdout), &reply); err != nil || reply.Result.Windows == nil {
		return pageUnknown
	}
	state := pageClosed
	for _, window := range reply.Result.Windows {
		if !window.Open {
			continue
		}
		res := o.ctl("tree", "--json", "--window", window.ID)
		if res.code != 0 {
			state = pageUnknown
		} else if strings.Contains(res.stdout, o.pageID) {
			return pageOpen
		}
	}
	return state
}

func (o *overlay) waitClosed() {
	for failed := 0; failed < maxFailedPolls; {
		time.Sleep(pollEvery)
		switch o.state() {
		case pageClosed:
			return
		case pageOpen:
			failed = 0
		case pageUnknown:
			failed++
		}
	}
}

func (o *overlay) typeLine(line string) error {
	args := []string{"session", "type", line, "--target", o.session}
	if o.pane != "" {
		args = append(args, "--pane", o.pane)
	}
	if res := o.ctl(args...); res.code != 0 {
		return errors.New(res.reason("agtermctl"))
	}
	return nil
}

func (o *overlay) close() {
	// the page may already be gone, and then the slot can hold someone else's overlay
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.pageID != "" && o.state() == pageOpen {
		o.ctl("session", "overlay", "close", "--target", o.session)
	}
}

// say shows a short message over the session. A HUD needs the overlay slot, so a taken slot gets a dialog instead.
func (o *overlay) say(message string) {
	fmt.Fprintln(os.Stderr, message)
	if o.ctl("session", "hud", "open", message, "--hide-after", "4", "--target", o.session).code != 0 {
		o.ctl("ask", message, "--button", "ok=OK", "--no-block", "--target", o.session)
	}
}
