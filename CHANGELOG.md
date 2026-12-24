# Changelog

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
