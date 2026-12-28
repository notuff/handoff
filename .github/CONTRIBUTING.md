# Contributing

Thanks for helping. This project is at an early stage, so the most useful contributions right now are ideas, rule proposals and bug reports.

## Ways to help

- **Propose a rule.** Open an issue with the "Rule proposal" template: what the rule checks, why it matters, and an example of a handoff that breaks it.
- **Propose a profile.** Describe the kind of project, the sections it needs, and how to detect it from the files in a repo.
- **Report a bug.** Use the "Bug report" template and include the smallest handoff file that shows the problem.
- **Improve a template.** Small pull requests against `templates/` are welcome.

## Ground rules

- **No secrets and no personal data.** Never paste real tokens, passwords, email addresses or names into issues, examples or test fixtures. Use made-up values such as `ghp_EXAMPLE`.
- **English only** for code, comments, docs, commit messages and branch names.
- **One change per pull request**, with a short description of what and why.
- **Follow the format.** Changes to the handoff format start with an issue, because `SPEC.md` is shared by every tool that reads these files.

## Pull requests

1. Fork the repo and create a branch from `main`.
2. Make the change. Keep templates and `SPEC.md` in step with each other.
3. Open a pull request and fill in the template.

## Working on the checker

The checker, `handoff-check`, is written in Go with no outside dependencies. Its source is in `checker/`:

- `internal/check/`: the Markdown parser, the config reader, the rules and the reporter
- `internal/hook/`: the SessionStart, PreCompact and Stop hooks, and their cache
- `testdata/`: one folder per rule with passing and failing fixtures (see `checker/testdata/README.md`)

Test, then build the binary for your platform into `libexec/dist/`, where `libexec/handoff-check` looks for it:

```
cd checker
go test ./...
go build -o ../libexec/dist/handoff-check-<os>-<arch>[.exe] .
```

`<os>` is `windows`, `darwin` or `linux`; `<arch>` is `amd64` or `arm64`. On Windows, build it to `../libexec/handoff-check.exe` as well: Claude Code starts the hooks without a shell, so it cannot use the script there. Then check the plugin with `claude plugin validate .` from the repo root, and try it with `claude --plugin-dir .`.

A new rule needs a `pass` and a `fail` fixture; the tests fail without them. Keep the version in `.claude-plugin/plugin.json` and in `checker/main.go` the same: CI checks this.

## Releases

`main` holds no binaries. Before tagging, move the entries under "Unreleased" in `CHANGELOG.md` into a section for the new version, such as `## [0.0.2] - <date>`; CI uses that section as the release notes and fails the tag run without it. Pushing a version tag (`v0.0.1`) makes CI build the checker for every platform, create a GitHub release, and add a commit to the `release` branch with the tagged tree plus the binaries. The marketplace points the plugin at `release`, so that is what users install. Never commit to `release` by hand.

By contributing, you agree that your contribution is licensed under the [MIT License](../LICENSE).
