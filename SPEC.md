# HANDOFF.md format

Version 0.1, draft. English headings only for now.

A handoff file is plain Markdown in the project root, next to `CLAUDE.md`. It holds the state of the current task and is overwritten, never grown into a log. Lasting knowledge belongs in `CLAUDE.md`.

## Structure

1. One H1 title.
2. A line `**Last updated:** YYYY-MM-DD[ HH:MM], by: <account or person>`.
3. A line `**Profile:** <coding | docs | research | data | ops | general>`. Missing means `general`.
4. The six core H2 sections below, in this order, plus the sections of the profile. Tools find sections by heading text; extra sections are allowed anywhere.

| Section | Heading starts with | Holds |
| --- | --- | --- |
| Current task | `Working on` | The task in one to three sentences; empty when no task is open |
| Finished work | `Done` | Bullets of what is finished in this task |
| Next steps | `Open` | Checkboxes: `- [ ]` open, `- [x]` done |
| Human decisions | `Waiting on` | Choices only a person makes; agents never decide these |
| Traps | `Problems` | Pitfalls the next session must know |
| Lasting notes | `Still to move` | Decisions and facts to move into `CLAUDE.md` when the task is done |

An optional `## Next step` section names the next concrete action.

A line that holds only template placeholders, such as `- [ ] <next step>`, counts as empty. So does a quote line (`> ...`), which templates use for guidance.

## Profiles

A profile fits the handoff to the kind of project. It adds sections; it never removes a core section. Templates are in [templates/](templates/).

| Profile | Extra sections | Extra lines |
| --- | --- | --- |
| `coding` | `Code state` (uncommitted changes, tests, build / CI), `Key files`, `How to run` | Under "Working on": `**Branch:** <name> · **PR:** <link or none> · **Base:** <main or commit>` |
| `docs` | `Draft status` (a table: part, state), `Audience and tone`, `Sources`, `Review comments` | |
| `research` | `Question`, `Findings so far` (each with a source link), `Sources` (checkboxes: read or to read), `Dead ends` | |
| `data` | `Datasets` (a table: name, location, version, notes), `Pipeline`, `Results so far`, `Reproduce` | |
| `ops` | `Environment`, `Changes applied` (a table: when, where, what, reversible), `Rollback`, `Access needed` | Never secrets: name a credential, not its value |
| `general` | none | |

In `coding`, the "Code state" lines start with `**Uncommitted changes:**`, `**Tests:**` and `**Build / CI:**` so tools can compare them with git.

## Lifecycle

- A session reads `CLAUDE.md` and `HANDOFF.md` before it starts work.
- During work, the session updates `HANDOFF.md` and puts anything lasting under "Still to move".
- When a task is done, every item under "Still to move" moves into `CLAUDE.md` first. Only then is `HANDOFF.md` reset to the empty template.

## Example

````markdown
# HANDOFF: state of the work in progress

**Last updated:** 2026-12-22 16:40, by: work
**Profile:** coding

## Working on
Stop hook that runs the checker and reports errors once.

**Branch:** feat/stop-hook · **PR:** none yet · **Base:** main

## Done
- Checker reports H004 and H007 (a1b2c3d).

## Open
- [ ] Stop the hook from repeating itself.
- [x] Fixtures for H004.

## Code state
- **Uncommitted changes:** hooks/hooks.json, new and not yet tested
- **Tests:** `go test ./...` gave 2 failures in rules/h007_test.go, run 2026-12-22
- **Build / CI:** not set up yet

## Key files
- `checker/rules/h007.go`: the rule the hook reports
- `hooks/hooks.json`: the Stop hook definition

## How to run
```
go test ./...
claude plugin validate .
```

## Waiting on <person>
- Should the Stop hook block or only warn?

## Problems / pitfalls
- The hook runs after every answer, not only at session end.

## Still to move to CLAUDE.md
- Hooks must stay silent when there are no errors.
````

## Secrets

A handoff never holds secrets, in any profile: no tokens, API keys, passwords, private keys or connection strings with a password. Name the credential and who holds it instead. Tools that check the format report a secret as rule S001, an error that cannot be switched off, and never print the value itself.
