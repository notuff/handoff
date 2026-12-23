## Working across sessions

Sessions and accounts on this folder share no memory or chats: shared context lives in files.

- `CLAUDE.md` holds lasting context (layout, rules, decisions).
- `HANDOFF.md` holds the state of the work in progress. Read it at the start of a session. Update it when asked for a handoff, after a commit or other real progress, at the end of a work session, or when the usage limit is close: the handoff hooks remind you. Read it again first, because another session may have changed it. Overwrite what is out of date; don't grow a log. When it is up to date, `/clear` is safe: the next chat starts from this file.
- When a session makes a decision or learns something lasting, put it under "Still to move" in `HANDOFF.md` so it isn't lost when the file is overwritten.
- When a task is done, first move everything under "Still to move" into `CLAUDE.md`, only then reset `HANDOFF.md` to the empty template (`/handoff:done`).
- Items under "Waiting on" are not yours to decide: ask that person first.
- Never write secrets in either file: name the credential and who holds it, not its value.
- Never let two sessions work on the same files at the same time.
