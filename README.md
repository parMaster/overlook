# overlook

Browse a Git repo beside your terminal agent, and leave review notes on its files and diffs. One key opens the repo over your [agterm](https://github.com/umputun/agterm) session, or in a window of its own in [Ghostty](https://ghostty.org) on macOS. Submitted notes go back to the agent in the pane you came from.

**[Try it in your browser](https://overlook.sqst.dev)**, with nothing to install. The demo is the real page, opened on a copy of this repo: step through the changes, write a note, submit it, and see what the agent gets.

[![Overlook shows the file tree on the left and a Go file on the right, with a review note under one line](docs/screenshot.png)](https://overlook.sqst.dev)

Needs agterm 0.48+ or Ghostty 1.3+, `git`, and Go 1.25+ to install it.

## Install

```
git clone https://github.com/parMaster/overlook.git
cd overlook
make install
```

This puts one binary, `overlook`, in `~/go/bin`, and it doesn't need the clone to run. `make update` installs the newest release and leaves the clone alone; overlook never checks for one by itself.

Without a clone, this line both installs and updates:

```
go install github.com/parMaster/overlook@latest
```

### Key in agterm

Add this line to `~/.config/agterm/keymap.conf`, change the chord to taste, then run `agtermctl keymap reload`:

```
command "Overlook" cmd+shift+e /bin/zsh -c 'exec "$0"' ~/go/bin/overlook
```

### Key in Ghostty

Run `overlook` in the terminal, with `~/go/bin` on your `PATH`. A Ghostty key can't run a program, but it can type the command for you. This line in Ghostty's config does that, and the `!` makes it work both in zsh and at Claude's prompt:

```
keybind = super+shift+e=text:! overlook\r
```

The key types into whatever has the focus, so don't press it in vim or with a half-written prompt. Press it while Claude is idle: a busy Claude gets the line as a message instead of running it. To open overlook at any time, use another tab or split, or bind the command in a launcher.

## Use

- **Files** is the tree of tracked and untracked files, with change marks. `vendor/` starts folded. In a repo with over 1000 files of its own, every folder does.
- **Changes** lists the staged, unstaged and untracked files. A partly staged file is in two groups, and each entry opens its own diff.
- Code is highlighted, and markdown opens rendered. PNG, JPEG, GIF, WebP, BMP and ICO images up to 20 MB are shown, also inside markdown, and the diff of one shows it before and after. An SVG opens as a picture too. A text file or diff over 1 MB, or any other binary file, shows a short message instead.
- An open file has marks beside its line numbers for everything that is not committed yet, staged or not. Green is a new line, striped blue is a changed one, and a red arrow shows where lines are gone. A file that is new as a whole has no marks.
- The page reads the repo again when it gets focus. The open file, the scroll position and the unfolded folders stay.
- **Notes** go on a line of code, a markdown block, a line of a diff or a whole file. Press `a` or click a line number. Closing the page keeps them, even a half-written one, until the system cleans its temp folder. Each session and repo has its own. In Ghostty each terminal counts as a session, so notes stay with the tab or split they were written from.
- A note follows its line when the file changes. When the line is gone, the note is marked outdated. A note on a staged diff shows only there, because the staged file can have other line numbers than the file on disk.
- **Submit** writes all notes to a file and types `Address my code review notes in <file>` into the pane or the Ghostty terminal you started from. It doesn't press Return, so you can add to the prompt first. Claude may ask once per session for permission to read that file, because it is outside the repo.

| Key | Action |
|-----|--------|
| `↑` / `↓` | move in the sidebar or the file |
| `←` / `→` | fold / unfold a folder or open a file; `Enter` opens too |
| `⇧↑` / `⇧↓`, `⇧PgUp` / `⇧PgDn` | scroll the file while the sidebar keeps the focus |
| `tab` | switch between the sidebar and the file |
| `⌘P` | find a file by name, also while you type a note; finds ignored files too while `i` shows them |
| `]` / `[` | next / previous change in the repo, on from one changed file to the next; among diffs when a diff is open |
| `/` | search the open file; `]` / `[` step through the matches until `esc` clears them |
| `c` | switch between Files and Changes |
| `d` | step through the file, its unstaged diff and its staged diff |
| `s` | markdown and SVG: rendered or source |
| `i` | show or hide ignored files |
| `w` | wrap long lines of code or not; off at first |
| `g` / `G`, `PgUp` / `PgDn` | top / bottom, page up / down |
| `a` or `Enter`, in the file | write or edit a note on the current line |
| `f` | note on the whole file |
| `n` / `p` | next / previous note, across files |
| `m` | list the notes and jump to one |
| `⌘↵` / `esc`, in a note | save / cancel |
| `⌘↵` twice | submit the notes |
| `r` | refresh |
| `q` | close and keep the notes |

The page uses the terminal's theme. To choose your own colors, set `OVERLOOK_BACKGROUND` and `OVERLOOK_FOREGROUND` to `#rrggbb` values in `~/.zshenv`. If Ghostty has a separate light and dark theme, the page always takes the light one, and these two change that. Code has the colors of VS Code instead, Dark+ or Light+ to suit the background.

## How it works

```
key ─▶ overlook ─┬─ server on 127.0.0.1, stops a few seconds after the page closes
                 └─ page file ─▶ overlay, or a window in Ghostty ─▶ fetch() to the server
```

The page opens as a local file, so it paints dark at once; a page loaded from the server flashed white first. The server answers only its own page: the address holds a random token. It refuses any path that leads outside the repo, and it never changes the repo or the index. Notes are kept in the system's temp folder.

In Ghostty the window is a script that macOS's `osascript` runs. The command returns once the window is up, and the server stops when it closes. A terminal and repo have one window at a time. macOS may ask once whether to allow control of Ghostty, which finds your terminal and types the submitted line.

## Develop

`make install` installs what is in the clone, and `go run .` tries it without installing. Tests: `go test ./...`. CI runs on Linux and skips the tests of the Ghostty window, so run them on a Mac before a release.

Go is highlighted by a bundle of [Shiki](https://shiki.style) with VS Code's Go grammar. `make shiki` builds it again from `tools/shiki`, which needs Node; the result is committed, so nothing else does.

`make screenshot` draws the picture at the top again, after a change in how the page looks. It needs macOS, Chrome and the JetBrains Mono font.

`make landing` builds the landing page in `landing/dist`. Its demo is the real page with recorded replies, made from the tracked files of the clone. On the web server, `LANDING_DIR=/path/to/served make landing-deploy` builds it and copies it there. It needs only Go and `git`. Never serve the clone itself, because it holds `.git`.

To release, add a section to `CHANGELOG.md`, push, and push a `vX.Y.Z` tag once CI is green. `make update` picks up the tag and ignores untagged commits.

## License

MIT. Bundled: [markdown-it](https://github.com/markdown-it/markdown-it) (MIT), [highlight.js](https://github.com/highlightjs/highlight.js) (BSD-3-Clause), [Shiki](https://github.com/shikijs/shiki) with VS Code's Go grammar and default themes (MIT), and the file icons of VS Code's default theme, [Seti](https://github.com/jesseweed/seti-ui) (MIT). Their licenses are in `assets/`.
