# HANDOFF: state of the work in progress

**Last updated:** 2026-12-22 10:00, by: work
**Profile:** coding

## Working on
Add retries to the HTTP client.

**Branch:** feat/retries · **PR:** none · **Base:** main

## Done
- Timeout settings for the client (a1b2c3d).

## Open
- [ ] Back off between retries.

## Code state
- **Uncommitted changes:** src/client.go, retry loop half done
- **Tests:** `go test ./...` passed, run 2026-12-22
- **Build / CI:** not set up yet

## Key files
- `src/client.go`: the client that gets the retries

## How to run
```
go test ./...
```

## Waiting on Sam
- How many retries by default?

## Problems / pitfalls
- The test server needs a free port.

## Still to move
- Retries never apply to POST requests.
