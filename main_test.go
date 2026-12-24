package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// asProgram makes the test binary run as overlook itself, also when overlook starts itself again.
const asProgram = "OVERLOOK_TEST_AS_PROGRAM"

const testPoll = 200 * time.Millisecond

func TestMain(m *testing.M) {
	if os.Getenv(asProgram) != "" {
		pollEvery = testPoll
		main()
	}
	os.Exit(m.Run())
}

// repo is a Git repo in a temp folder that also holds everything else a test writes.
type repo struct {
	t    *testing.T
	tmp  string
	root string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	check(t, err)
	t.Setenv("TMPDIR", tmp)
	r := &repo{t, tmp, filepath.Join(tmp, "repo")}
	check(t, os.Mkdir(r.root, 0o755))
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *repo) git(args ...string) {
	r.t.Helper()
	if out, err := r.tryGit(args...); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r *repo) tryGit(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = r.root
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *repo) write(name, body string) {
	r.t.Helper()
	path := filepath.Join(r.root, name)
	check(r.t, os.MkdirAll(filepath.Dir(path), 0o755))
	check(r.t, os.WriteFile(path, []byte(body), 0o644))
}

// commit writes files, given as name and body in turn, and commits everything.
func (r *repo) commit(files ...string) {
	r.t.Helper()
	for i := 0; i < len(files); i += 2 {
		r.write(files[i], files[i+1])
	}
	r.git("add", "-A")
	r.git("commit", "-qm", "x")
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
}

func contains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("no %q in %q", want, got)
	}
}

// eventually waits until something happens in another process.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long: %s", what)
		}
	}
}

func script(t *testing.T, path, body string) {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(path), 0o755))
	check(t, os.WriteFile(path, []byte(body), 0o755))
}

// program returns overlook as a command, without the settings of the terminal that runs the tests.
func program(dir string, env []string, args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Dir = dir
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(name, "AGTERM") && !strings.HasPrefix(name, "AGT_") && !strings.HasPrefix(name, "OVERLOOK_") && name != "TERM_PROGRAM" {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(append(cmd.Env, asProgram+"=1"), env...)
	return cmd
}

// finish runs a command to its end and returns its exit code with everything it printed.
func finish(t *testing.T, cmd *exec.Cmd) (int, string) {
	t.Helper()
	// output is a pipe here, so this also hangs if a background process keeps the terminal
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	check(t, cmd.Start())
	timer := time.AfterFunc(15*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	var exit *exec.ExitError
	if err := cmd.Wait(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), out.String()
}

func TestPageCallsOnlyItsServer(t *testing.T) {
	r := newRepo(t)
	s, err := newServer(r.root, "S", newOverlay("S", ""))
	check(t, err)
	defer s.stop()
	got, err := page(s)
	check(t, err)
	if strings.Contains(got, "__OVERLOOK_") {
		t.Error("a placeholder is left in the page")
	}
	contains(t, got, "connect-src "+s.origin+";")
	contains(t, got, `"server":"`+s.url+`"`)
}

func TestInlinedFilesDoNotEndTheirElement(t *testing.T) {
	for _, name := range inlined {
		lower := strings.ToLower(string(asset(name)))
		if strings.Contains(lower, "</script") || strings.Contains(lower, "</style") {
			t.Errorf("%s would end the element it is put into", name)
		}
	}
}

func TestEveryIconExists(t *testing.T) {
	var data struct {
		Names      map[string]string
		Extensions map[string]string
		Default    string
		Icons      map[string][]string
	}
	check(t, json.Unmarshal(asset("seti-icons-vscode-1.151.1.json"), &data))
	known := func(name, icon string) {
		if data.Icons[icon] == nil {
			t.Errorf("%q has the unknown icon %q", name, icon)
		}
		equal(t, name, strings.ToLower(name))
	}
	known("", data.Default)
	for name, icon := range data.Names {
		known(name, icon)
	}
	for name, icon := range data.Extensions {
		known(name, icon)
	}
	// these go into the page's html as they are
	color := regexp.MustCompile(`^(#[0-9a-f]{6})?$`)
	for name, icon := range data.Icons {
		glyph := []rune(icon[0])
		if len(glyph) != 1 || glyph[0] < 0xE000 || glyph[0] > 0xF8FF {
			t.Errorf("%s has the glyph %q", name, icon[0])
		}
		for _, c := range icon[1:] {
			if !color.MatchString(c) {
				t.Errorf("%s has the color %q", name, c)
			}
		}
	}
	for name, icon := range map[string]string{"makefile": "_makefile", "readme.md": "_info", "go.mod": "_go2"} {
		equal(t, data.Names[name], icon)
	}
	for name, icon := range map[string]string{"go": "_go2", "md": "_markdown", "dockerfile": "_docker", "sh": "_shell"} {
		equal(t, data.Extensions[name], icon)
	}
	equal(t, string(asset("seti-icons-vscode-1.151.1.woff")[:4]), "wOFF")
}

func TestArgumentsShowTheUsage(t *testing.T) {
	for arg, want := range map[string]int{"upgrade": 2, "--help": 0} {
		code, out := finish(t, program(t.TempDir(), nil, arg))
		equal(t, code, want)
		contains(t, out, "Usage: overlook")
	}
}

func TestOtherTerminalsGetAnError(t *testing.T) {
	code, out := finish(t, program(t.TempDir(), []string{"TERM_PROGRAM=Apple_Terminal"}))
	equal(t, code, 1)
	contains(t, out, "agterm")
	contains(t, out, "Ghostty")
}
