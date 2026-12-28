---
name: init
description: Set up HANDOFF.md and the "Working across sessions" section of CLAUDE.md in the current project. Detects the profile (coding or general), asks the user to confirm it, and keeps private files out of git through .git/info/exclude. Never overwrites a file. Use when the user asks to set up handoff, start a handoff file, or runs /handoff:init; also use it on your own when the handoff SessionStart hook says the project has no HANDOFF.md and you are about to start work that changes files.
---

# /handoff:init

Set up the two memory files for this project. `CLAUDE.md` holds lasting context; `HANDOFF.md` holds the state of the work in progress. The format is in `${CLAUDE_PLUGIN_ROOT}/SPEC.md`.

Templates are in `${CLAUDE_PLUGIN_ROOT}/templates/`. The checker is `"${CLAUDE_PLUGIN_ROOT}/libexec/handoff-check"`: it is not on PATH, so run it by that path wherever these steps say `handoff-check` (in PowerShell, `& "${CLAUDE_PLUGIN_ROOT}/libexec/handoff-check.exe"`).

## Hard rules

- **Never overwrite a file.** If `HANDOFF.md` exists, leave it as it is. `CLAUDE.md` may only be appended to, and only after the user says yes.
- **Never touch `.gitignore`.** Private files go in `.git/info/exclude`, which is local and never committed, so the public repo does not reveal them.
- **Ask before you write.** Show the user what you will create or change, then wait for a yes. The one exception is `HANDOFF.md` when a hook asked you to run this skill: see "When you run it on your own".
- **No secrets.** Never copy a token, key or password into either file.

## Steps

1. **Find the project root.** Use `git rev-parse --show-toplevel`; if the folder is not a git repo, use the current folder and remember that there is no `.git/info/exclude`.

2. **Look at what exists.** Check for `HANDOFF.md`, `CLAUDE.md` and `.handoff.toml` in the root.
   - `HANDOFF.md` exists: say so, do not write it, and skip to step 6 (CLAUDE.md) and step 8 (check).
   - `CLAUDE.md` exists and already has a heading that starts with `Working across`: leave it alone.

3. **Detect the profile.** Version 0.1.1 ships two profiles: `coding` and `general`.
   - `coding` when the root (or a direct subfolder) holds any of: `go.mod`, `package.json`, `pyproject.toml`, `setup.py`, `Cargo.toml`, `*.csproj`, `*.sln`, `pom.xml`, `build.gradle`, `Gemfile`, `composer.json`, `Makefile`, or a `src/` folder.
   - `general` when none of these match.
   - If the folder looks like another kind of project (mostly `.md` or `.docx` files, `.bib` files, notebooks and data files, Terraform or Kubernetes files), say that the docs, research, data and ops profiles come in a later version, and propose `general` for now.

4. **Ask the user**, in one message, and wait for the answers:
   - The profile: name the one you detected and why (the files you found), and offer the other.
   - The name for the `by:` part of "Last updated" (an account or person label, such as `work` or `home`; not an email address).
   - The name of the person in "Waiting on" (who makes the decisions agents may not make).
   - Whether the project is private: should `CLAUDE.md` and `HANDOFF.md` stay out of git? Recommend yes for a public or shared repo. Skip this question when the folder is not a git repo.
   - Optionally, the task being worked on now, in one to three sentences.

5. **Write `HANDOFF.md`** from `${CLAUDE_PLUGIN_ROOT}/templates/<profile>.md`:
   - Fill `**Last updated:**` with the current local date and time (`YYYY-MM-DD HH:MM`) and the `by:` name.
   - Replace `<person>` in the `## Waiting on <person>` heading with the name from step 4.
   - If the user gave a task, put it under `## Working on`; for `coding`, also fill the Branch line from `git branch --show-current`.
   - Leave the other `<...>` placeholders as they are: the checker treats a line that is only a placeholder as empty.
   - Create the file only if it does not exist (check again right before writing).

6. **Add the session section to `CLAUDE.md`** from `${CLAUDE_PLUGIN_ROOT}/templates/claude-section.md`:
   - `CLAUDE.md` missing: create it with a `# <project name>` title, one blank line, and the section.
   - `CLAUDE.md` present without a `Working across` heading: show the section and append it at the end after the user's yes. Change nothing else in the file.

7. **Keep private files out of git** (only when the user said the project is private and the folder is a git repo):
   - Run `git ls-files CLAUDE.md HANDOFF.md`. A file listed there is already committed: tell the user, and say that it stays in git until they run `git rm --cached <file>` themselves. Do not run it for them.
   - Append the lines below to `.git/info/exclude` (in a linked work tree, the file that `git rev-parse --git-path info/exclude` names), skipping any line that is already there. Create the file if it is missing.
     ```
     # handoff: local agent context, never committed
     /CLAUDE.md
     /HANDOFF.md
     /.handoff.toml
     ```
     The leading `/` ties each pattern to the root, so files with the same name deeper in the tree (test fixtures, for example) stay visible to git.
   - Create `.handoff.toml` (only if it does not exist) with:
     ```toml
     # handoff settings, see SPEC.md in the handoff plugin
     private = true
     ```
   - Never edit `.gitignore`.

   The checker keeps its cache in `.handoff/` and writes a `.gitignore` inside that folder itself, so there is nothing to exclude for it.

8. **Check the result.** Run the checker from the project root:
   ```
   handoff-check
   ```
   A fresh file may show warnings about placeholders being empty; errors mean something went wrong, so fix them or tell the user.

9. **Report** in a few lines: which files were created or changed, the profile, what went into `.git/info/exclude`, and that the SessionStart hook will now load `HANDOFF.md` in every new session.

## When you run it on your own

The SessionStart hook asks you to run this skill when a git project has `CLAUDE.md` but no `HANDOFF.md`. Do it only when you are about to change files in the project, not for a quick question. The user did not ask for it, so make one local file and leave everything else to them:

- **Create only `HANDOFF.md`**, without asking first (steps 1, 2, 3, 5 and 8). Use the detected profile, leave the `by:` name and the `<person>` in "Waiting on" as placeholders, and put the task you are starting under "Working on".
- **Keep it out of git:** append `/HANDOFF.md` (with the comment line) to `.git/info/exclude`, as in step 7.
- **Do not touch `CLAUDE.md`, and do not create `.handoff.toml`.** The checker will warn that `CLAUDE.md` has no "Working across" section (C001); that is expected.
- **Tell the user in two or three lines, then go on with their request:** that you created `HANDOFF.md` and what it is for; that `/handoff:init` sets up the rest, such as the section in `CLAUDE.md`; and that `auto = false` in `.handoff.toml` (or in `~/.config/handoff/config.toml` for every project) turns this off.
