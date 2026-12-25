package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const chrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

// writeNote uses the page's own keys, so the picture shows what a user would get.
const writeNote = `<script>setTimeout(() => {
  const press = (key) => document.dispatchEvent(new KeyboardEvent('keydown', {key}));
  press('Tab');
  press('a');
  document.querySelector('.editor textarea').value = "Say here why an ExitError is fine: the exit code already tells the caller.";
  document.querySelector('.editor [data-act="save"]').click();
}, 1500);</script></body>`

// TestScreenshot draws the README's picture from a copy of this repo; `make screenshot` runs it.
func TestScreenshot(t *testing.T) {
	target := os.Getenv("OVERLOOK_SCREENSHOT")
	if target == "" {
		t.Skip("only make screenshot runs this")
	}
	target, err := filepath.Abs(target)
	check(t, err)
	r := newRepo(t)
	// the page shows the folder's name
	named := filepath.Join(r.tmp, "overlook")
	check(t, os.Rename(r.root, named))
	r.root = named
	files, err := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard").Output()
	check(t, err)
	for _, name := range strings.Fields(string(files)) {
		body, err := os.ReadFile(name)
		check(t, err)
		r.write(name, string(body))
	}
	// an older agterm.go is committed, so the open file has a mark of each kind
	now, err := os.ReadFile("agterm.go")
	check(t, err)
	older := string(now)
	for _, c := range [][2]string{
		{"\tcmd.Stdout, cmd.Stderr = &stdout, &stderr\n\terr := cmd.Run()\n", ""},
		{"\t\tres.code, res.stderr = -1, err.Error()\n", "\t\tres.code = -1\n"},
		{"\treturn run(cmp.Or(os.Getenv(\"AGTERMCTL\")", "\t// the socket is set\n\treturn run(cmp.Or(os.Getenv(\"AGTERMCTL\")"},
	} {
		if !strings.Contains(older, c[0]) {
			t.Fatalf("agterm.go has no %q any more", c[0])
		}
		older = strings.Replace(older, c[0], c[1], 1)
	}
	r.write("agterm.go", older)
	r.commit()
	r.write("agterm.go", string(now))
	// a few changes, so the sidebar has marks
	for _, name := range []string{"README.md", "git.go", "assets/shared.css"} {
		body, err := os.ReadFile(name)
		check(t, err)
		r.write(name, string(body)+"\n")
	}
	r.write("git_blame.go", "package main\n")

	t.Setenv("OVERLOOK_BACKGROUND", "#282828")
	t.Setenv("OVERLOOK_FOREGROUND", "#d8d8d8")
	s, err := newServer(r.root, "screenshot", newOverlay("screenshot", ""))
	check(t, err)
	defer s.stop()
	go s.serve()
	shown, err := page(s)
	check(t, err)
	file := filepath.Join(r.tmp, "page.html")
	check(t, os.WriteFile(file, []byte(strings.Replace(shown, "</body>", writeNote, 1)), 0o600))
	out, err := exec.Command(chrome, "--headless=new", "--user-data-dir="+filepath.Join(r.tmp, "chrome"), "--no-first-run", "--hide-scrollbars",
		"--force-device-scale-factor=2", "--window-size=1500,900", "--virtual-time-budget=6000", "--screenshot="+target,
		"file://"+file+"#file=agterm.go&line=40").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
