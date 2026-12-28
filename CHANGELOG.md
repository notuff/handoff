# Changelog

All notable changes to this project are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.2] - 2026-12-28

### Added

- A plugin icon: two terminal windows, one session handing over to the next.

### Changed

- The checker moved from `bin/` to `libexec/`, because claude.ai refuses plugins with files in `bin/`. The hooks and skills now run it by its path, so it is no longer on the Bash tool's PATH.

### Fixed

- The hooks said nothing, and so missed a secret in `HANDOFF.md`, when their input was over 1 MB, which a long last answer can make, or when one field had an unexpected form, such as `context_tokens` written as `150000.0`. They now read input of any size up to 64 MB and keep the other fields when one is odd.
- In a project without git, the hooks did nothing in a subfolder, so the Stop hook missed a secret in `HANDOFF.md` when Claude worked in `src/`. They now look up to the nearest folder with `HANDOFF.md` or `.handoff.toml`, but not above the home folder.
- In a project in a subfolder of a git repository, a `.handoff.toml` at the top of the repository had no effect. Settings files now count from the top of the work tree down to the project, and the nearest one wins.
- After merging a local branch whose commits were already asked about, with a fast-forward, the Stop hook asked about them again. A fast-forward to commits made in this repository no longer counts; one to fetched commits still does.
- With `status.showUntrackedFiles=no` in git's settings, new files did not count as changed files. The hooks now ask git for them anyway.

## [0.1.1] - 2026-12-24

### Changed

- When the hooks ask Claude to update `HANDOFF.md`, they now say to read it again first and to keep what it says about other work, because another session may have changed it. The "Working across sessions" section says the same.

### Fixed

- With two sessions in one folder, the Stop hook could hold the same session back twice in a row, and with a secret in the file again and again. Now each session is held back at most once in a row, also when sessions stop at the same moment or the cache is lost. When the hook cannot record that it held a session back, it only shows what it found.
- Sessions that stopped at the same moment were all asked about the same commit. Now one of them is.
- The secret scan missed secrets in a file saved as UTF-16, which is what `>` writes in Windows PowerShell 5, and SessionStart then loaded the file. `HANDOFF.md`, `CLAUDE.md` and the settings files are now read as UTF-16 when they are. So is UTF-16 that `>>` adds to a file in UTF-8.
- The secret scan missed common ways to write a password: in backticks, as `DB_PASSWORD=`, in a table, after `--password` or `curl -u`, as "the password is", and in an `Authorization` header. It no longer takes `process.env.API_TOKEN` and `your-api-token` for a secret.
- Messages of the rules K001, K002, K005, C002 and C003 could show a secret that stood in a branch name, a file name or a settings file. They now show `****`.
- A secret that was written to `HANDOFF.md` while SessionStart or PreCompact checked the file could still be loaded. They now load exactly what they checked.
- When another program had `HANDOFF.md` open on Windows, the Stop hook said that the file was missing and to run `/handoff:init`. Now the hooks wait a moment, and then say that it cannot be read.
- On Windows, the hooks sometimes could not save their cache while another program, such as a virus scanner, had it open. They now try again for half a second.
- With several chats in one folder, work of one chat was forgotten when another one changed `HANDOFF.md`. The chat that made a commit is now asked about it, also when the other chat stops first, and SessionStart names the commit. To see which chat made a commit and which one changed the file, the hooks look up tool calls and their times in the transcripts that Claude Code keeps of this project. Nothing changes when those don't tell.
- After a checkout or a pull that brought another `HANDOFF.md`, commits that this file knows nothing of were forgotten.
- Work in the first 20 minutes after `/handoff:done` or `/handoff:init`, before a task was filled in, was never asked about, and the next session was told "checks clean". Now the Stop hook asks after those 20 minutes, and SessionStart says that work happened. The commit that closes the old task still doesn't count.
- `/handoff:done` lost the context of a task when you carried its open items over. It now keeps what the next session needs to go on: the task, its branch, the state of the code, the key files, how to run it and the problems.
- In a new folder that git does not track yet, a big subfolder such as `node_modules` hid changes in the files next to it, so the Stop hook did not ask about them.
- In a linked work tree where git ignores `HANDOFF.md`, SessionStart asked for a second one. It now loads the one in the main work tree and says where it is.

## [0.1.0] - 2026-12-22

### Added

- The hooks ask Claude to use the plugin by itself (`auto = true`, the default). The Stop hook asks to update `HANDOFF.md` when it does not cover the work yet: once per new commit, and in a coding project at most every 20 minutes for uncommitted files. Switching branches, pulling, and commits of only the handoff files do not count. When every item under "Open" is ticked, it asks Claude to run `/handoff:done`, which still waits for your yes. In a git project with a `CLAUDE.md` but no `HANDOFF.md`, SessionStart asks Claude to create `HANDOFF.md` before it changes files.
- SessionStart says when commits were made or files were changed since `HANDOFF.md` last changed, instead of "checks clean".
- `auto = false` in `.handoff.toml` or `~/.config/handoff/config.toml` turns this off.
- Small chats, with the state in `HANDOFF.md`: at 150,000 tokens (`offload_at`) the Stop hook asks Claude to move the state of the chat into the file and to tell you that `/clear` is safe. A PreCompact hook has the summary of a compacted chat leave out what the file already says. When you reopen a big chat that is no longer cached, SessionStart says that `/clear` carries on from the file.
- `stop_mode = "warn"` makes the Stop hook only show what it finds.
- Rule C002 (error) reports a line in the settings files that cannot be read, and C003 (warning) a setting that does not exist.
- The secret scan knows Stripe, GitLab, npm, PyPI, Hugging Face and SendGrid tokens.

### Changed

- The plugin needs Claude Code 2.1.163 or later.
- `/handoff:init` has a mode for when Claude runs it by itself: it creates only `HANDOFF.md`, with the detected profile, keeps it out of git, and tells you. It does not touch `CLAUDE.md`.
- The "Working across sessions" section now asks for an update after a commit or other real progress.

### Fixed

- On Windows, the hooks no longer need Git Bash. Without it, they failed after every answer. They also start faster now, because Claude Code runs the checker without a shell.
- One line that could not be read made the checker ignore the whole `.handoff.toml`, including `private = true`. Now it skips and reports only that line.
- The secret scan showed the first four characters of a password. It now shows only the fixed prefix of a known token, such as `ghp_`.
- The secret scan no longer reports a path or URL that says where a secret is kept, such as `Secret: docs/ACCESS.md`.
- In a subfolder with its own `CLAUDE.md`, the checker and the hooks now find the project's `HANDOFF.md`.
- In a project in a subfolder of a git repository, `HANDOFF.md` itself and files outside the project no longer count as uncommitted changes (rule K003).
- The Stop hook keeps working while another hook, such as a `/goal`, keeps Claude going. It still never blocks twice in a row itself.
- In a coding project the Stop hook usually starts git once, instead of up to seven times.
- The Stop hook no longer starts git in folders that do not use handoff, which saves about 0.3 seconds per answer on a slow PC.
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

[Unreleased]: https://github.com/notuff/handoff/compare/v0.1.2...HEAD
[0.1.2]: https://github.com/notuff/handoff/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/notuff/handoff/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/notuff/handoff/compare/v0.0.1...v0.1.0
[0.0.1]: https://github.com/notuff/handoff/releases/tag/v0.0.1
