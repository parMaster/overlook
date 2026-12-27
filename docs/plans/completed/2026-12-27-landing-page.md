# A landing page with a live demo

**Goal:** a static landing page where visitors use the real overlook page on a copy of this repo, with a showcase and install steps below it.

**Kind of change:** feature

**Execution:** this session, because it has already read the page, the server and the Git code that the demo builds on. If you were handed this plan, implement your part yourself; don't hand it off again.

## Intent

Today the README and one screenshot are all a visitor sees. A video would go stale and can't be tried. Overlook is a web page that gets everything through a few `fetch()` calls, so the landing page can run the real one and answer those calls from replies recorded in advance.

The demo must show the whole loop, not only the browsing: open overlook over an agent, write a note, submit it, and see the line arrive at the agent's prompt.

```
build, on the VPS or a Mac
  tracked files ─▶ temp repo with staged, unstaged and untracked changes
                      └─▶ real Go code: tree, file, diff, folder, ignored ─▶ replies
  page.html + fake fetch() + replies ─▶ demo.html

in the browser
  index.html ─ fake terminal ─ iframe: demo.html
                    ▲                    │ close, submit
                    └──── postMessage ───┘
```

## Decisions

- **The real page, unchanged.** `demo.html` is the output of `page()` with a fake `fetch()` and the replies put in before the page's own script. A rebuilt mock-up was dropped because it would drift from the tool.
- **The real Go code makes the replies.** Nothing is written by hand, so a change in a reply's shape reaches the demo at the next build.
- **Replies are inside `demo.html`.** The demo then needs no network at all, and its policy can say so. The alternative, a JSON file beside it, adds a load state and gains little.
- **Only tracked files go in, and no Git data.** The build lists files with `git ls-files --cached` and writes them into a new temp repo. The clone's `.git` is never read for content, and neither `.git` is copied to the output. Ignored files in the demo are made up by the build.
- **The generator is a test, like `TestScreenshot`.** It can share the test helpers and the staged changes, and the installed binary gets no demo code. Every `go test` run builds the demo into a temp folder, so CI catches a broken one. `make landing` also keeps the result.
- **The demo's repo has every kind of change:** staged, unstaged, a file in both groups, a rename, an untracked file and a few ignored files. `agterm.go` keeps the marks that the screenshot uses.
- **A fake terminal sits behind the demo.** The demo starts open. `q` and `✕` hide it and show the terminal, with a button to open it again. Submit types `Address my code review notes in <file>` there without Return, as the real tool does. The visitor can then open the notes as the agent would read them.
- **The iframe is sandboxed with scripts allowed and no shared origin.** The two pages talk through `postMessage` only.
- **Showcase items drive the demo.** For example, "step through changes" opens a changed file in the demo above.
- **Plain HTML and CSS in `landing/`,** with no framework and no web font. It is dark, in the colors of the screenshot.
- **`make landing-deploy` runs on the VPS, in a clone.** `LANDING_DIR` names the folder to copy into. GitHub Pages, rsync from a Mac and a deploy from CI were dropped.

```
on the VPS:  git pull ─▶ LANDING_DIR=/path/to/served make landing-deploy ─▶ build ─▶ copy the built files
```

### What is on the page

1. One line on what overlook does, the install command, and a link to GitHub.
2. The demo.
3. The review loop: open, note, submit, and the agent gets it.
4. Features to try in the demo: changes and diffs, finding files, search, rendered markdown and images.
5. Details that build trust: notes follow their lines, the repo is never changed, the server is local, and it is one binary.
6. Install, with the key for agterm and the key for Ghostty, and what is needed.

The text is written for the page, not copied from the README.

## Constraints / out of scope

- New code and tests go into the existing file for the area. A new file is for a new unit (a type, a handler, a package), not for one more function or test case.
- `assets/page.html` and the other assets don't change for the demo.
- The build needs only Go and `git`, because the VPS has no Chrome or Node.
- The page loads nothing from other hosts: no analytics, no CDN.
- Setting up the web server, TLS and DNS on the VPS is not part of this.

## Traps

- Everything in `assets/` is embedded into the binary, so the landing page must live outside it (`main.go`, `assets`).
- `TestScreenshot` lists files with `--others`, which includes untracked ones. The demo must not copy that, or a private file in the clone would be published (`screenshot_test.go`).
- `TestScreenshot` is skipped in CI, but its staged edits fail when `agterm.go` loses the lines they replace. Once the demo shares them and runs everywhere, such an edit fails CI. That is wanted, and the message must say what to update.
- `page()` puts the server's random port and token into the page, and takes its colors from `OVERLOOK_BACKGROUND` and `OVERLOOK_FOREGROUND`. The demo needs a fixed address and must set both colors, or the build depends on the machine (`main.go`, `page`).
- A renamed file is asked for with its old name in the query, in `file` and in `diff`. A reply stored by path alone would lose its marks (`assets/page.html`, `load`).
- After a submit the page stays "done" for good, because the server normally closes it. Opening the demo again after a submit needs a fresh iframe; after `q`, hiding it is enough and keeps the notes (`assets/page.html`, `submit`).
- `window.close()` does nothing in an iframe. The `close` request follows about 200 ms later, and that is the signal to use (`assets/page.html`, `close`).
- The page calls `scrollIntoView` when it opens a line or a note. In an iframe of the same origin that also scrolls the landing page (`assets/page.html`, `setCur`).
- A web link in rendered markdown is left to the browser, so it would load inside the iframe. The demo must open it in a new tab (`assets/page.html`, click handler of `main`).
- The page keeps `Tab` for itself, so the keyboard can't leave the iframe that way. `q` must give the focus back to the landing page.
- `⌘P` needs the Meta key and has no button, so visitors on Windows and Linux can't reach the file finder. The demo must also take `Ctrl+P` (`assets/page.html`, `isFindFile`).
- The review file names the repo's full path, which would be the temp folder of the build (`notes.go`, `reviewText`).

## Definition of Done

- [x] The demo has a reply for every request the page can make about its repo: each file, each diff, each folder, ignored files too — proof: a Go test walks the demo repo's tree and looks up each request.
- [x] The demo shows each kind of change, and an open file has all three kinds of marks — proof: a Go test on the recorded replies.
- [x] No private data is in the output — proof: a Go test puts an untracked file and an ignored file with a marker text into the source clone, builds, and finds neither the marker, nor a `.git` path entry, nor the temp or home folder's path in the output.
- [x] The demo makes no network request — proof: a Go test finds `connect-src 'none'` in its policy, and the browser's network panel stays empty while using it.
- [x] Browsing, diffs, `]`/`[`, search, the finder, notes, `s`, `i` and `w` work in the demo — proof: try each in the browser, with no error in the console. ⚠️ Checked in Firefox only, from disk and over HTTP.
- [x] Submit closes the demo and types the line into the fake terminal, and the notes can be read there — proof: do it in the browser, then open the demo again and submit once more.
- [x] `q` hides the demo, gives the focus back, and keeps the notes for the next opening — proof: do it with the keyboard only.
- [x] Loading the page neither moves the focus into the demo nor scrolls the page, and using the demo never scrolls the landing page — proof: observe both in the browser.
- [x] Each showcase item that offers it opens its feature in the demo — proof: click each one.
- [x] On a narrow screen the screenshot is shown instead of the demo, and nothing scrolls sideways — proof: look at a 390 px wide window.
- [x] `make landing-deploy` copies only the built files into `LANDING_DIR`, and deletes nothing there — proof: run it into a temp folder that already holds another file, then list the folder.
- [x] `make landing-deploy` without `LANDING_DIR` stops with a message and copies nothing — proof: run it.
- [ ] The build works from a fresh clone with only Go and `git` — proof: the CI run on Linux builds the demo.
- [x] The installed binary holds nothing of the landing page — proof: a Go test finds no landing file in the embedded assets.
- [x] A link preview has a title, a text and the screenshot — proof: the meta tags name full addresses on the real subdomain.

## Wrap-up

- [x] full test suite passes: `go vet ./...` and `go test -race ./...`
- [x] linter passes: `golangci-lint run ./...`
- [x] no unnecessary new files: if a new file's code or tests fit an existing file, move them there
- [x] README.md links to the page and its Develop section names `make landing` and `make landing-deploy`; CLAUDE.md says to check the demo after a change in how the page looks or what it asks for
- [x] the built files are ignored by Git
- [x] move this plan to `docs/plans/completed/` (`mkdir -p docs/plans/completed && mv <plan> docs/plans/completed/`)
- [x] single commit: all changes + plan move

## Post-Completion

- Tell the implementer the subdomain, which the link preview needs.
- On the VPS: install Go 1.25+ and a `git` that can read a SHA-256 repo, then clone.
- Point the web server at `LANDING_DIR`, never at the clone, because the clone holds `.git`.
- Turn on compression for HTML, because `demo.html` holds the libraries and the replies and is over 1 MB.
- After each release: `git pull`, then `make landing-deploy`.
