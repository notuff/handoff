package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	base := []string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "init.defaultBranch=main"}
	if out, err := exec.Command("git", append(base, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const codingHandoff = `# HANDOFF

**Last updated:** 2026-12-22 10:00, by: work
**Profile:** coding

## Working on
Add retries.

**Branch:** feat/retries · **PR:** none · **Base:** main

## Done
- Timeouts.

## Open
- [ ] Back off.

## Code state
- **Uncommitted changes:** none
- **Tests:** ` + "`go test ./...`" + ` passed, run 2026-12-22
- **Build / CI:** none

## Key files
- ` + "`src/client.go`" + `: the client

## Waiting on Sam
- Defaults?

## Problems / pitfalls
- Ports.

## Still to move
- No retries on POST.
`

const claudeText = "# P\n\n## Working across sessions\n- Files hold the context.\n"

type result struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Findings []struct {
		Rule string `json:"rule"`
	} `json:"findings"`
}

func runJSON(t *testing.T, dir string) (result, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run([]string{"--dir", dir, "--format", "json", "--today", "2026-12-22"}, nil, &out, &errOut)
	var r result
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("output is not JSON: %v\n%s\n%s", err, out.String(), errOut.String())
	}
	return r, code
}

func rules(r result) string {
	var ids []string
	for _, f := range r.Findings {
		ids = append(ids, f.Rule)
	}
	return strings.Join(ids, ",")
}

// TestRealGit runs the CLI on a real git repository, for the K rules.
func TestRealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HANDOFF_CONFIG", "")
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	writeFile(t, dir, "src/client.go", "package client\n")
	git(t, dir, "add", "src/client.go")
	git(t, dir, "commit", "-q", "-m", "init")
	git(t, dir, "branch", "feat/retries")
	writeFile(t, dir, "HANDOFF.md", codingHandoff)
	writeFile(t, dir, "CLAUDE.md", claudeText)

	// On main, the named branch exists but is not checked out.
	r, code := runJSON(t, dir)
	if rules(r) != "K002" || code != 0 {
		t.Fatalf("on main: got %q (exit %d), want K002 (exit 0)", rules(r), code)
	}

	git(t, dir, "checkout", "-q", "feat/retries")
	if r, _ := runJSON(t, dir); rules(r) != "" {
		t.Fatalf("on the branch: got %q, want no findings", rules(r))
	}

	// An uncommitted change that the handoff does not mention.
	writeFile(t, dir, "src/client.go", "package client // changed\n")
	if r, _ := runJSON(t, dir); rules(r) != "K003" {
		t.Fatalf("dirty tree: got %q, want K003", rules(r))
	}
}

func TestHookStopPrintsNothingOutsideHandoffProjects(t *testing.T) {
	t.Setenv("HANDOFF_CONFIG", "")
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	in := strings.NewReader(`{"cwd": ` + jsonString(dir) + `, "hook_event_name": "Stop", "stop_hook_active": false}`)
	if code := run([]string{"hook", "stop"}, in, &out, &errOut); code != 0 || out.Len() != 0 {
		t.Fatalf("exit %d, output %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestExitCodeOnError(t *testing.T) {
	t.Setenv("HANDOFF_CONFIG", "")
	dir := t.TempDir()
	writeFile(t, dir, "CLAUDE.md", claudeText) // HANDOFF.md missing: H001
	r, code := runJSON(t, dir)
	if code != 1 || r.Errors != 1 {
		t.Fatalf("exit %d, %d errors; want exit 1, 1 error", code, r.Errors)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
