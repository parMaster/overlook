// Overlook browses a Git repo beside the terminal, and leaves review notes on its files and diffs.
//
// The page is a local file that asks a server on 127.0.0.1 for the repo; the server stops once the page is closed.
// The repo is never changed: notes are kept in a temp folder, and a submit types their path into the pane.
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
)

const usage = `Browse a Git repo beside the terminal, and leave review notes on its files and diffs.

Usage: overlook

In agterm it opens over the session, from a key or a shell. In Ghostty on macOS it opens a window of its own.`

// pagePolicy is sent in a meta tag because the page is a local file; %s is the one place it may call.
const pagePolicy = "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src https: data:; " +
	"connect-src %s; base-uri 'none'; form-action 'none'"

//go:embed assets
var assets embed.FS

// inlined maps a placeholder of the page to the file that replaces it.
var inlined = map[string]string{
	"/*__OVERLOOK_MARKDOWN_IT__*/": "markdown-it-14.1.0.min.js",
	"/*__OVERLOOK_HIGHLIGHT__*/":   "highlight-11.11.1.min.js",
	"/*__OVERLOOK_SHIKI__*/":       "shiki-go-4.8.2.min.js",
	"/*__OVERLOOK_SHARED_CSS__*/":  "shared.css",
	"/*__OVERLOOK_SHARED_JS__*/":   "shared.js",
}

// asset returns an embedded file; the name is always one of ours, so a missing one is a broken build.
func asset(name string) []byte {
	data, err := assets.ReadFile("assets/" + name)
	if err != nil {
		panic(err)
	}
	return data
}

// terminal shows the page and types into the pane it was opened from.
type terminal interface {
	open(pageFile string) error
	waitClosed()
	// typeLine types a line without Return
	typeLine(line string) error
	close()
	// say shows a short message to the user when there is no page
	say(message string)
}

// pageColor returns a #rrggbb color from the environment, or "" to keep the theme's.
func pageColor(name string) (string, error) {
	value := os.Getenv(name)
	if value != "" && !hexColor.MatchString(value) {
		return "", fmt.Errorf("%s=%q is not a #rrggbb color", name, value)
	}
	return value, nil
}

// page returns the page with the libraries, the shared assets and its data inlined.
func page(s *server) (string, error) {
	background, err := pageColor("OVERLOOK_BACKGROUND")
	if err != nil {
		return "", err
	}
	foreground, err := pageColor("OVERLOOK_FOREGROUND")
	if err != nil {
		return "", err
	}
	// Marshal escapes "<", so a "</script>" in the data stays inert
	data, err := json.Marshal(struct {
		Background string          `json:"background"`
		Foreground string          `json:"foreground"`
		Server     string          `json:"server"`
		Icons      json.RawMessage `json:"icons"`
		IconFont   []byte          `json:"iconFont"`
	}{background, foreground, s.url, asset("seti-icons-vscode-1.151.1.json"), asset("seti-icons-vscode-1.151.1.woff")})
	if err != nil {
		return "", err
	}
	parts := []string{
		"__OVERLOOK_CSP__", fmt.Sprintf(pagePolicy, s.origin),
		"__OVERLOOK_TITLE__", html.EscapeString(filepath.Base(s.root)),
		"__OVERLOOK_DATA__", string(data),
	}
	for placeholder, name := range inlined {
		parts = append(parts, placeholder, string(asset(name)))
	}
	return strings.NewReplacer(parts...).Replace(string(asset("page.html"))), nil
}

// explore shows the repo that holds the folder start, and returns the exit code once the page is closed.
func explore(term terminal, session, start string) int {
	complain := func(message string) int {
		// a HUD has room for a short text only
		short := []rune("Overlook: " + message)
		term.say(string(short[:min(len(short), 200)]))
		return 1
	}
	root := repoRoot(start)
	if root == "" {
		return complain("not a Git repo")
	}
	if w, ok := term.(*window); ok {
		if err := w.claim(root); err != nil {
			return complain(err.Error())
		}
		// a collected file is closed, which would give up the lock
		defer runtime.KeepAlive(w)
	}
	s, err := newServer(root, session, term)
	if err != nil {
		return complain(err.Error())
	}
	defer s.stop()
	shown, err := page(s)
	if err != nil {
		return complain(err.Error())
	}
	dir, err := workdir()
	if err != nil {
		return complain(err.Error())
	}
	// the file holds the server's token, so only the user may read it
	pageFile := filepath.Join(dir, "page-"+randomHex(8)+".html")
	defer func() { _ = removeFile(pageFile) }()
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	go func() {
		<-interrupted
		_ = removeFile(pageFile)
		os.Exit(130)
	}()
	if err := os.WriteFile(pageFile, []byte(shown), 0o600); err != nil {
		return complain(err.Error())
	}
	go s.serve()
	if err := term.open(pageFile); err != nil {
		return complain(err.Error())
	}
	term.waitClosed()
	return 0
}

func start(args []string) int {
	if len(args) == 2 && args[0] == windowCommand {
		return backgroundWindow(args[1])
	}
	if len(args) > 0 {
		fmt.Println(usage)
		if args[0] == "-h" || args[0] == "--help" {
			return 0
		}
		return 2
	}
	// an agterm key passes AGT_* names, while a session's shell and agtermctl() use AGTERM_*
	for key, shell := range map[string]string{"AGT_SESSION_ID": "AGTERM_SESSION_ID", "AGT_SOCKET": "AGTERM_SOCKET"} {
		if value := os.Getenv(key); value != "" {
			_ = os.Setenv(shell, value)
		}
	}
	if session := os.Getenv("AGTERM_SESSION_ID"); session != "" {
		dir := os.Getenv("AGT_SESSION_PWD")
		if dir == "" {
			dir, _ = os.Getwd()
		}
		return explore(newOverlay(session, os.Getenv("AGT_PANE")), session, dir)
	}
	if runtime.GOOS == "darwin" && os.Getenv("TERM_PROGRAM") == "ghostty" {
		return exploreDetached()
	}
	fmt.Fprintln(os.Stderr, "Overlook: this works in agterm (AGTERM_SESSION_ID is not set) and in Ghostty on macOS (TERM_PROGRAM is not ghostty)")
	return 1
}

func main() { os.Exit(start(os.Args[1:])) }
