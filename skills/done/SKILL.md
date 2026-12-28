---
name: done
description: Close the current task. Moves every item under "Still to move" in HANDOFF.md into the right place in CLAUDE.md, shows the change and applies it after the user's yes, then resets HANDOFF.md to the empty template and runs the checker. Use when the user says the task is done, asks to close or reset the handoff, or runs /handoff:done; also use it on your own when every item under "Open" is ticked and the work is finished, or when a handoff hook asks you to.
---

# /handoff:done

Close a task without losing what was learned. Lasting notes move from `HANDOFF.md` into `CLAUDE.md` first; only then is `HANDOFF.md` reset. The format is in `${CLAUDE_PLUGIN_ROOT}/SPEC.md`.

Templates are in `${CLAUDE_PLUGIN_ROOT}/templates/`. The checker is `"${CLAUDE_PLUGIN_ROOT}/libexec/handoff-check"`: it is not on PATH, so run it by that path wherever these steps say `handoff-check` (in PowerShell, `& "${CLAUDE_PLUGIN_ROOT}/libexec/handoff-check.exe"`).

## Hard rules

- **Move before reset.** Never reset `HANDOFF.md` while an item under "Still to move" has not been placed in `CLAUDE.md` or explicitly dropped by the user.
- **Show, then ask.** Show the full proposed change to `CLAUDE.md` and wait for the user's answer: yes, edit, or no. On "no", change nothing.
- **No secrets.** If the checker reports S001, stop: the value must be removed first, and it must never move into `CLAUDE.md`.
- **Do not commit.** Leave committing to the user.

## Steps

1. **Read both files** from the project root: the nearest folder, from the current one up to the top of the git repository, that holds `HANDOFF.md`. If `HANDOFF.md` is missing, say so and suggest `/handoff:init`.

2. **Run the checker** (`handoff-check`). On an S001 finding, stop and ask the user to remove the secret.

3. **Make sure the task is really done.** Look at the open checkboxes (`- [ ]`) under "Open" and the items under "Waiting on". If any are left, list them and ask whether to:
   - keep working instead (stop here),
   - carry them over: the task goes on, so its context stays too (step 7), or
   - drop them.
   Also look under "Problems": a trap that will matter again belongs in `CLAUDE.md` as well; offer it as an extra item.

4. **Place each item.** For every item under "Still to move" (and any extra item the user accepted), pick the heading in `CLAUDE.md` where it fits best, such as Rules, Decisions, Environment or Testing. Prefer an existing heading. If none fits, use the heading from `lasting_heading` in `.handoff.toml`, default `## Lasting notes`, and create it at the end. If a note repeats or updates a line already in `CLAUDE.md`, propose to change that line instead of adding a new one.

5. **Show the proposal** like this, then ask "Apply and reset HANDOFF.md? (yes / edit / no)":
   ```
   3 items under "Still to move". Proposed change to CLAUDE.md:
     ## Testing
     + Run `claude plugin validate .` before every commit
     ## Rules
     + Commit with the noreply address, never a personal email
     ~ Replaces: "Commit as notuff"
   ```
   On "edit", take the user's changes and show the proposal again.

6. **Apply the change** to `CLAUDE.md`. Change only the lines you showed.

7. **Reset `HANDOFF.md`** from `${CLAUDE_PLUGIN_ROOT}/templates/<profile>.md`, where `<profile>` is the `**Profile:**` line of the old file (`general` when missing):
   - Fill `**Last updated:**` with the current local date and time and the same `by:` name as before (or the current account, if the user names one).
   - Keep the person's name in the `## Waiting on <person>` heading.
   - If the user chose to carry items over in step 3, write the file for a new session that goes on with them and knows only `CLAUDE.md` and this file:
     - "Working on": what is left of the task, in one to three sentences, with what the user asked for that is not done yet. Keep its Branch line.
     - "Open" and "Waiting on": the items carried over.
     - Every section the items need, such as "Code state", "Key files", "How to run" and "Problems": keep what still holds. Name the uncommitted files.
     - "Done" only names what the open items build on.
   - Leave the other `<...>` placeholders as they are. With nothing carried over, that is all of them.

8. **Check again.** Run the checker. H007 ("Still to move" not empty while "Working on" is empty) must be gone. If items were carried over, compare the new file with the old one: every fact an open item needs is in it or in `CLAUDE.md`. Report any finding that is left.

9. **Report** in a few lines: how many items moved and under which headings, what was carried over, and that the handoff is reset. Remind the user that nothing was committed, and that `/clear` starts the next task with a small chat: what was worth keeping is in the files now.
