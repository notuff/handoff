# handoff

> Early stage: the format (`SPEC.md`) and the templates are ready, the plugin itself is not built yet. Feedback on the format is welcome.

A Claude Code plugin that keeps an agent's two memory files in good shape:

- `CLAUDE.md` holds lasting context: layout, rules, decisions.
- `HANDOFF.md` holds the state of the work in progress. It is overwritten, never grown into a log.

Hooks load and check the files at the right moments. A skill closes a task by moving the lasting notes into `CLAUDE.md` and resetting `HANDOFF.md`. Under the plugin sits a small checker, plain code rather than a prompt, so its rules give the same answer every time and also run in git hooks and CI.

## Planned for 0.0.1

- `/handoff:init`: create `HANDOFF.md` from the template and add the session section to `CLAUDE.md`.
- SessionStart hook: put `HANDOFF.md` in front of every new session.
- Stop hook: run the checker and report errors once.
- `handoff-check`: the checker with twelve core rules, including a secret scan that cannot be switched off.

## Install (once released)

```
/plugin marketplace add notuff/handoff
/plugin install handoff@handoff
```

## Contributing

Ideas, rule proposals and bug reports are welcome: see [CONTRIBUTING.md](.github/CONTRIBUTING.md). Report security problems privately, as described in [SECURITY.md](.github/SECURITY.md).

## Licence

MIT. See [LICENSE](LICENSE).
