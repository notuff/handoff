# HANDOFF.md format

Version 0.1, draft. English headings only for now.

A handoff file is plain Markdown in the project root, next to `CLAUDE.md`. It holds the state of the current task and is overwritten, never grown into a log. Lasting knowledge belongs in `CLAUDE.md`.

## Structure

1. One H1 title.
2. A line `**Last updated:** YYYY-MM-DD[ HH:MM], by account: <name>`.
3. Six H2 sections, in this order. Tools find them by heading text; extra sections are allowed anywhere.

| Section | Heading starts with | Holds |
| --- | --- | --- |
| Current task | `Working on` | The task in one to three sentences; empty when no task is open |
| Finished work | `Done` | Bullets of what is finished in this task |
| Next steps | `Open` | Checkboxes: `- [ ]` open, `- [x]` done |
| Human decisions | `Waiting on` | Choices only a person makes; agents never decide these |
| Traps | `Problems` | Pitfalls the next session must know |
| Lasting notes | `Still to move` | Decisions and facts to move into `CLAUDE.md` when the task is done |

An optional `## Next step` section names the next concrete action.

## Lifecycle

- A session reads `CLAUDE.md` and `HANDOFF.md` before it starts work.
- During work, the session updates `HANDOFF.md` and puts anything lasting under "Still to move".
- When a task is done, every item under "Still to move" moves into `CLAUDE.md` first. Only then is `HANDOFF.md` reset to the empty template.

## Example

```markdown
# HANDOFF: state of the work in progress

**Last updated:** 2026-12-22, by account: work

## Working on
Add the Stop hook; branch feat/stop-hook.

## Done
- Checker reports H004 and H007.

## Open
- [ ] Stop the hook from repeating itself.
- [x] Fixtures for H004.

## Waiting on <person>
- Should the Stop hook block or only warn?

## Problems / pitfalls
- The hook runs after every answer, not only at session end.

## Still to move to CLAUDE.md
- Hooks must stay silent when there are no errors.
```
