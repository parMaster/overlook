# Changelog

## 1.2.1 - 2026-12-30

- In agterm the page fills the whole session instead of floating with margins around it.

## 1.2.0 - 2026-12-25

- Go code looks as it does in VS Code: the same grammar, the same colors, and bracket pairs colored by depth.
- Code in other languages has VS Code's colors too. Code no longer follows the terminal's theme; the rest of the page does.
- A tab in code is 4 columns wide instead of 8, and lines of code are a little further apart.
- Long lines of code no longer wrap at first; `w` turns wrapping on.
- An open file has marks beside its line numbers where it differs from the last commit: new, changed and removed lines.
- `]` and `[` go through all changes of the repo, file by file, right from the start. In a diff they go through the diffs.
  During a search they still step through its matches.
- Images are shown, with their size, instead of a "Binary file" message. A diff shows a changed image before and after.
- Markdown shows the images of the repo that it links to.
- An SVG opens as a picture, and `s` switches to its source.

## 1.1.0 - 2026-12-24

- Overlook is a Go program now, one binary that needs no Python. The page, its keys and your unsent notes stay the same.
- `make install` and `make update` replace the `overlook update` command. An install of 1.0.0 can't update itself to this
  version: remove it and install again, as the README says.
- Messages have a space after `Overlook:`.
- Only you can read overlook's temp folder. This matters on Linux, where all users share one.

## 1.0.0 - 2026-12-24

- First release on its own. Until now this was the code explorer of the agterm plugin in
  [claude-dlc](https://github.com/parMaster/claude-dlc), and it works the same.
- `overlook` is a command now, and `overlook update` moves it to the newest release.
- The color settings are named `OVERLOOK_BACKGROUND` and `OVERLOOK_FOREGROUND`.
- Notes have a new temp folder, so unsent notes from the code explorer do not show up here.
