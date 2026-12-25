# overlook

## Screenshot

`docs/screenshot.png` is the first thing visitors see in the README, so it must show the page as it looks now.

After any change to how the page looks (colors, fonts, spacing, layout, icons, highlighting, buttons or key hints, mostly in `assets/`):

1. Run `make screenshot`. It needs macOS and Chrome.
2. Open `docs/screenshot.png` and check it: the code is highlighted, and the note sits under the `if err != nil` line of `run` in `agterm.go`. If that line moved, change the line number in `screenshot_test.go`.
3. Commit the picture together with the change.
