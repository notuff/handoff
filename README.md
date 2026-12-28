# handoff

> Early stage: version 0.1.1. The format (`SPEC.md`) may still change. Feedback is welcome.

A Claude Code plugin that keeps an agent's two memory files in good shape:

- `CLAUDE.md` holds lasting context: layout, rules, decisions.
- `HANDOFF.md` holds the state of the work in progress. It is overwritten, never grown into a log.

Hooks load and check the files at the right moments. A skill closes a task by moving the lasting notes into `CLAUDE.md` and resetting `HANDOFF.md`. With the state in files, the chat itself can stay small. Under the plugin sits a small checker, plain code rather than a prompt, so its rules give the same answer every time and also run in git hooks and CI.

## What it does

- `/handoff:init` creates `HANDOFF.md` from a template (profiles `coding` and `general`), adds the session section to `CLAUDE.md`, and can keep both files out of git through `.git/info/exclude`. It never overwrites a file.
- `/handoff:done` moves the notes under "Still to move" into the right place in `CLAUDE.md`, after you approve the change, then resets `HANDOFF.md`.
- The **SessionStart hook** puts `HANDOFF.md` in front of every new session, with the check result on top.
- The **PreCompact hook** keeps the summary short when a chat is compacted.
- The **Stop hook** checks both files when Claude finishes an answer. It is silent when nothing changed, reports each finding once, and never loops.
- `handoff-check` is the checker the hooks use. Run it yourself, in a git hook, or in CI.

```
$ handoff-check
handoff-check: 1 error, 1 warning
  HANDOFF.md:5   warn   H004 Last updated is 9 days old (2026-12-13), but "Working on" is still filled
  HANDOFF.md:31  error  H007 "Still to move" has 4 items, but "Working on" is empty: move them into CLAUDE.md (/handoff:done)
```

### Claude runs it for you

You don't have to remember the commands. With `auto` on (the default), the hooks ask Claude to do it for you:

- **Keep `HANDOFF.md` current:** the Stop hook asks Claude to update it after a new commit that it doesn't cover yet, once per commit. In a coding project it also asks after changed files that aren't committed, at most every 20 minutes. Switching branches, pulling, and commits of only the handoff files don't count.
- **Say when it is behind:** if a session stopped before it could update `HANDOFF.md`, for example at its usage limit, the next session is told that work happened since and to check git first.
- **Several chats in one folder:** when one chat changes `HANDOFF.md` without knowing of a commit that another chat made, the chat that made it is asked to add it, and the next session is told which commit is missing. To find out who made a commit and who changed the file, the hooks look up tool calls and their times in the transcripts that Claude Code keeps of this project on your own disk. They keep only commit ids, times and session ids, in `.handoff/`.
- **Close a finished task:** when every item under "Open" is ticked, Claude runs `/handoff:done`. It still shows you the change to `CLAUDE.md` and waits for your yes.
- **Set up new projects:** in a git project that has a `CLAUDE.md` but no `HANDOFF.md`, Claude creates `HANDOFF.md` before it starts changing files, keeps it out of git, and tells you. It doesn't touch `CLAUDE.md` or anything else: run `/handoff:init` yourself for the full setup.

### Small chats, state in files

Every message you send makes Claude process the whole chat again. That is cheap while the chat is in the prompt cache, and slow and expensive once it has gone cold. With the state of the work in `HANDOFF.md`, the chat itself can stay small:

- **Big chat:** at 150,000 tokens (`offload_at`), Claude is asked to move the state into `HANDOFF.md` and to tell you that `/clear` is safe. The next chat starts from the file. It asks again only after the chat grew by as much again.
- **Compacting:** when Claude Code compacts a chat, because it is full, because you typed `/compact`, or because you have been away for a while, the plugin has the summary leave out what `HANDOFF.md` already says. The file is loaded again right after it.
- **Reopening a cold chat:** if it is big, you see what it holds and that `/clear` carries on from `HANDOFF.md` instead.

A plugin cannot clear a chat, so `/clear` stays yours to type. To measure a chat, the Stop hook reads the token counts in the session's transcript on your own disk; it keeps only that number and the session id, in `.handoff/`.

### Turning it down

In `.handoff.toml`, or in `~/.config/handoff/config.toml` for every project:

- `auto = false`: the hooks ask Claude for nothing. They still load the handoff and report errors.
- `offload_at = 0`: only the part about small chats is off.
- `stop_mode = "warn"`: the Stop hook only shows you what it finds. It never keeps Claude going, so it asks for nothing either.

## Rules

`handoff-check rules` lists them. Errors mean context will be lost or leaked; warnings mean the file is drifting.

| Id | Rule | Severity |
| --- | --- | --- |
| S001 | No tokens, keys, passwords or private keys in `HANDOFF.md` or `CLAUDE.md`. Cannot be switched off; never prints the secret. | error |
| H001 | `HANDOFF.md` exists next to `CLAUDE.md` | error |
| H002 | The six core sections are present | error |
| H003 | "Last updated" has a valid date (YYYY-MM-DD) | error |
| H004 | "Last updated" is not older than `stale_days` (7) while "Working on" is filled | warn |
| H005 | The file stays under `max_lines` (120) | warn |
| H006 | No log of dated entries (three or more lines that start with a date) | warn |
| H007 | "Still to move" is empty when "Working on" is empty | error |
| H008 | Every item under "Open" is a checkbox | warn |
| C001 | `CLAUDE.md` holds the "Working across sessions" section | warn |
| C002 | Every line of the settings files can be read. A line that can't is skipped; the others still count | error |
| C003 | Every setting in the settings files exists (a misspelled one has no effect) | warn |
| P001 | No email addresses, phone numbers or denylisted names in a tracked `CLAUDE.md` or `HANDOFF.md` | error |
| P002 | `CLAUDE.md` and `HANDOFF.md` are ignored by git when `private = true` | error |
| K001–K005 | Coding profile: the branch exists and is checked out, "Uncommitted changes" agrees with `git status`, "Tests" names a command and a date, key files exist | warn |

## Configuration

None is needed. An optional `.handoff.toml` in the project changes the defaults. In a monorepo, one at the top of the repository also counts for the projects below it, and the nearest file wins:

```toml
private = true      # CLAUDE.md and HANDOFF.md stay out of git (rule P002)
auto = true         # the hooks ask Claude to set up, update and close the handoff
stop_mode = "block" # "warn": the Stop hook only shows findings
offload_at = 150000 # tokens at which a chat is written down in HANDOFF.md; 0 is never
stale_days = 7
max_lines = 120

[rules]
H006 = "off"        # "off", "warn" or "error"; S001 cannot be changed

[secrets]
allow = ["<SHA-256 of a false positive>"]   # never the value itself
```

Personal settings, such as names that must never reach a public repo, go in `~/.config/handoff/config.toml`:

```toml
[privacy]
denylist = ["my real name", "my employer"]
```

## Install

```
/plugin marketplace add notuff/handoff
/plugin install handoff@handoff
```

Then run `/handoff:init` in a project. The plugin needs Claude Code 2.1.163 or later, and nothing else: the checker is one small program that comes with it, for Windows, macOS and Linux.

## Contributing

Ideas, rule proposals and bug reports are welcome: see [CONTRIBUTING.md](.github/CONTRIBUTING.md). Report security problems privately, as described in [SECURITY.md](.github/SECURITY.md).

## Licence

MIT. See [LICENSE](LICENSE).
