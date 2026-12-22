# Checker fixtures

Each rule has its own folder, with at least one passing and one failing fixture:

```
testdata/<rule id>/pass*/     a project the rule accepts
testdata/<rule id>/fail*/     a project the rule rejects
```

A fixture folder is a small project: `HANDOFF.md`, `CLAUDE.md`, and any other files the rules look at (`.handoff.toml`, key files). Next to them, `fixture.json` sets up the run and says what to expect:

```json
{
  "today": "2026-12-22",
  "git": {
    "branches": ["main", "feat/retries"],
    "current": "feat/retries",
    "status": [" M src/client.go"],
    "tracked": ["HANDOFF.md"],
    "ignored": ["CLAUDE.md"]
  },
  "global_config": "global.toml",
  "forbid_output": ["text that must never be printed"],
  "description": "What this fixture shows.",
  "expect": ["K003"]
}
```

- `today`: the date the checker runs as, so date rules give the same answer every day.
- `git`: a fixed repository state; leave it out for a folder that is not a git repo. `status` holds `git status --porcelain=v1` lines.
- `global_config`: a personal config file inside the fixture, in place of the user's own.
- `forbid_output`: strings that must not appear in the text or JSON output, such as the secret in an S001 fixture.
- `expect`: the exact set of rule ids the run must report. A passing fixture expects `[]`.

The tests in `internal/check/fixtures_test.go` run every fixture and check that every rule has a `pass` fixture and a `fail` fixture that reports it. Never put a real secret, email address or name in a fixture: use made-up values such as AWS's documented example key.
