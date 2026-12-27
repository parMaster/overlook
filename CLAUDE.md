# overlook

## Screenshot

`docs/screenshot.png` is the first thing visitors see in the README, so it must show the page as it looks now.

After any change to how the page looks (colors, fonts, spacing, layout, icons, highlighting, buttons or key hints, mostly in `assets/`):

1. Run `make screenshot`. It needs macOS and Chrome.
2. Open `docs/screenshot.png` and check it: the code is highlighted, and the note sits under the `if err != nil` line of `run` in `agterm.go`. If that line moved, change the line number in `screenshot_test.go`.
3. Commit the picture together with the change.

## Landing page

The demo on the landing page is `assets/page.html` with `landing/demo.js` in place of the server. After a change in how the page looks, in what it asks the server for, or in its keys:

1. Run `make landing` and open `landing/dist/index.html`.
2. Try each button of the feature list, submit the note, and open the demo again.

The demo shows a few lines of `agterm.go`, `git.go` and `README.md` as changes. If one of them is edited, `TestLanding` fails and names it: pick another line in `landing_test.go`.
