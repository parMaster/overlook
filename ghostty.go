package main

import (
	"bufio"
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

//go:embed window.js
var windowScript string

// windowCommand is the argument that overlook starts itself with to show a window in the background.
const windowCommand = "background-window"

var (
	ghosttyColor = regexp.MustCompile(`(?m)^(background|foreground|palette) = (.+)$`)
	hexColor     = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// ghostty tells Ghostty to do something, with an error that a person can act on when it can't.
func ghostty(script string, args ...string) (string, error) {
	res := run("osascript", append([]string{"-e", "on run argv", "-e", `tell application "Ghostty" to ` + script, "-e", "end run"}, args...)...)
	if res.code == 0 {
		return strings.TrimSpace(res.stdout), nil
	}
	if strings.Contains(res.stderr, "(-1743)") {
		return "", errors.New("macOS blocks scripting of Ghostty; allow it in System Settings, Privacy & Security, Automation")
	}
	return "", errors.New(res.reason("osascript"))
}

// ghosttyColors returns Ghostty's colors under the names of agterm's css variables, none when Ghostty doesn't tell them.
func ghosttyColors() map[string]string {
	program := filepath.Join(cmp.Or(os.Getenv("GHOSTTY_BIN_DIR"), "/Applications/Ghostty.app/Contents/MacOS"), "ghostty")
	colors := map[string]string{}
	// the second call lists only what differs from the defaults
	for _, args := range [][]string{{"+show-config", "--default"}, {"+show-config"}} {
		for _, m := range ghosttyColor.FindAllStringSubmatch(run(program, args...).stdout, -1) {
			name, value := m[1], m[2]
			if at := strings.LastIndex(value, "="); at >= 0 {
				number, err := strconv.Atoi(value[:at])
				if err != nil || number >= 16 {
					continue
				}
				name, value = "color-"+strconv.Itoa(number), value[at+1:]
			}
			if hexColor.MatchString(value) {
				colors[name] = value
			}
		}
	}
	return colors
}

// window is a window of its own that shows the page, and the Ghostty terminal it was started from.
type window struct {
	session string
	// started is called with "" once the window is up, or with the reason why it is not
	started func(message string)
	mu      sync.Mutex
	proc    *exec.Cmd
	output  *bufio.Reader
	// an open file, whose lock is held until the process ends
	lock *os.File
}

func (w *window) open(pageFile string) error {
	colors := ghosttyColors()
	chosen, err := pageColor("OVERLOOK_BACKGROUND")
	if err != nil {
		return err
	}
	vars, err := json.Marshal(colors)
	if err != nil {
		return err
	}
	cmd := exec.Command("osascript", "-l", "JavaScript", "-e", windowScript, pageFile, string(vars),
		cmp.Or(chosen, colors["background"], "#1e1e1e"))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	w.mu.Lock()
	w.proc, w.output = cmd, bufio.NewReader(stdout)
	w.mu.Unlock()
	var noise []string
	for {
		line, err := w.output.ReadString('\n')
		line = strings.TrimSpace(line)
		if line == "ready" {
			w.started("")
			return nil
		}
		if line != "" {
			noise = append(noise, line)
		}
		if err != nil {
			_ = cmd.Wait()
			return errors.New(cmp.Or(strings.Join(noise, " "), "the window did not open"))
		}
	}
}

func (w *window) waitClosed() {
	// reads on, so a chatty web view never blocks on a full pipe
	_, _ = io.Copy(io.Discard, w.output)
	_ = w.proc.Wait()
}

// typeLine pastes a line into the terminal without Return.
func (w *window) typeLine(line string) error {
	_, err := ghostty("input text (item 1 of argv) to terminal id (item 2 of argv)", line, w.session)
	if err != nil && strings.Contains(err.Error(), "(-1728)") {
		return fmt.Errorf("the terminal that opened this window is closed. You can paste this into another one: %s", line)
	}
	return err
}

func (w *window) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.proc != nil {
		_ = w.proc.Process.Signal(syscall.SIGTERM)
	}
}

func (w *window) say(message string) { w.started(message) }

// claim makes this the only window for the terminal and repo; two would overwrite each other's notes.
func (w *window) claim(root string) error {
	path, err := draftPath(w.session, root)
	if err != nil {
		return err
	}
	w.lock, err = os.OpenFile(strings.TrimSuffix(path, ".json")+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	err = syscall.Flock(int(w.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errors.New("already open for this terminal and repo")
	}
	return err
}

// exploreDetached opens the window from a process of its own, so the terminal is free again once the window is up.
func exploreDetached() int {
	complain := func(err error) int {
		fmt.Fprintf(os.Stderr, "Overlook: %v\n", err)
		return 1
	}
	// asked first, before the window takes the focus
	session, err := ghostty("get id of focused terminal of selected tab of front window")
	if err != nil {
		return complain(err)
	}
	self, err := os.Executable()
	if err != nil {
		return complain(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return complain(err)
	}
	cmd := exec.Command(self, windowCommand, session)
	cmd.ExtraFiles = []*os.File{writer}
	// closing the terminal must not take the window and its notes along
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return complain(err)
	}
	_ = writer.Close()
	reply, _ := io.ReadAll(reader)
	if string(reply) == "ok" {
		return 0
	}
	fmt.Fprintln(os.Stderr, cmp.Or(string(reply), "Overlook: stopped before the window opened"))
	return 1
}

// backgroundWindow is the other end of exploreDetached: it reports on file 3 and stays until the window closes.
func backgroundWindow(session string) int {
	// the window's own process would keep the pipe open, and the terminal would wait for as long as the window is up
	syscall.CloseOnExec(3)
	report := os.NewFile(3, "report")
	dir, err := os.Getwd()
	if err != nil {
		_, _ = fmt.Fprintf(report, "Overlook: %v", err)
		return 1
	}
	return explore(&window{session: session, started: func(message string) {
		_, _ = report.WriteString(cmp.Or(message, "ok"))
		_ = report.Close()
	}}, session, dir)
}
