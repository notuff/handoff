# Changelog

All notable changes to this project are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- The hooks ask Claude to use the plugin by itself (`auto = true`, the default). The Stop hook asks once per new commit, or after changed files in a coding project, to update `HANDOFF.md` when it does not cover the work yet. When every item under "Open" is ticked, it asks Claude to run `/handoff:done`, which still waits for your yes. In a git project with a `CLAUDE.md` but no `HANDOFF.md`, SessionStart asks Claude to run `/handoff:init` before it changes files.
- `auto = false` in `.handoff.toml` or `~/.config/handoff/config.toml` turns this off.

### Changed

- `/handoff:init` has a mode for when Claude runs it by itself: it uses the detected profile, appends the session section to `CLAUDE.md`, keeps only `HANDOFF.md` out of git, and reports what it did instead of asking first.
- The "Working across sessions" section now asks for an update after a commit or other real progress.

### Fixed

- The marketplace installs the plugin over https instead of SSH, so installing works on networks that block SSH to GitHub.

## [0.0.1] - 2026-12-22

First release. The format in `SPEC.md` may still change.

### Added

- `/handoff:init` creates `HANDOFF.md` from a template, adds the session section to `CLAUDE.md`, and can keep both files out of git through `.git/info/exclude`. It never overwrites a file.
- `/handoff:done` moves the notes under "Still to move" into `CLAUDE.md` after you approve the change, then resets `HANDOFF.md`.
- A SessionStart hook that puts `HANDOFF.md` in front of every new session, with the check result on top. It withholds the file when it holds a secret.
- A Stop hook that checks both files when Claude finishes an answer: silent when nothing changed, each finding reported once, blocking at most once in a row.
- `handoff-check`, the checker behind the hooks, with twelve core rules (S001, H001–H008, C001, P001, P002) and five for the coding profile (K001–K005). The secret scan S001 cannot be switched off.
- Optional configuration in `.handoff.toml` and `~/.config/handoff/config.toml`.
- Templates for six profiles (coding, docs, research, data, ops, general); `/handoff:init` uses `coding` or `general`.
- Prebuilt checker binaries for Windows, macOS and Linux (amd64 and arm64), so no runtime is needed.

[Unreleased]: https://github.com/notuff/handoff/compare/v0.0.1...HEAD
[0.0.1]: https://github.com/notuff/handoff/releases/tag/v0.0.1
