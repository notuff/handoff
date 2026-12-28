package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/notuff/handoff/checker/internal/check"
)

// The settings of the person who runs the tests must not count.
func TestMain(m *testing.M) {
	os.Setenv("HANDOFF_CONFIG", "")
	os.Exit(m.Run())
}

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
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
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
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	in := strings.NewReader(`{"cwd": ` + jsonString(dir) + `, "hook_event_name": "Stop", "stop_hook_active": false}`)
	if code := run([]string{"hook", "stop"}, in, &out, &errOut); code != 0 || out.Len() != 0 {
		t.Fatalf("exit %d, output %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestExitCodeOnError(t *testing.T) {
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

// hookStop runs the Stop hook as Claude Code does and returns its output.
func hookStop(t *testing.T, dir string, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	in := strings.NewReader(`{"cwd":` + jsonString(dir) + `}`)
	if code := run(append([]string{"hook", "stop"}, args...), in, &out, &errOut); code != 0 || errOut.Len() > 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	return out.String()
}

func TestHookStopFollowsTheStopModeSetting(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "CLAUDE.md", claudeText)
	writeFile(t, root, "HANDOFF.md", strings.Replace(codingHandoff, "Add retries.", "", 1)) // H007
	writeFile(t, root, ".handoff.toml", "stop_mode = \"warn\"\n")
	if out := hookStop(t, root); strings.Contains(out, `"block"`) || !strings.Contains(out, "systemMessage") {
		t.Fatalf("stop_mode = warn: got %q", out)
	}
	writeFile(t, root, ".handoff.toml", "")
	os.RemoveAll(filepath.Join(root, ".handoff"))
	if out := hookStop(t, root); !strings.Contains(out, `"block"`) {
		t.Fatalf("default: got %q", out)
	}
}

// The hook tests use a made-up repository; this one checks what they assume
// about git's own files and output.
func TestHookStopSeesWorkInRealGit(t *testing.T) {
	t.Parallel()
	general := strings.Replace(codingHandoff, "**Profile:** coding", "**Profile:** general", 1)
	for name, text := range map[string]string{"general": general, "coding": codingHandoff} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			top := t.TempDir()
			root := filepath.Join(top, "sub dir") // the project is not the top of the repo
			git(t, top, "init", "-q")
			writeFile(t, root, "HANDOFF.md", text)
			writeFile(t, root, "CLAUDE.md", claudeText)
			writeFile(t, root, "src/client.go", "package src\n")
			commit := func(dir, msg string) {
				t.Helper()
				git(t, dir, "add", "-A")
				git(t, dir, "commit", "-q", "-m", msg)
			}
			writeFile(t, top, ".gitignore", ".handoff/\n")
			commit(top, "start")
			git(t, top, "branch", "-M", "feat/retries")
			hookStop(t, root) // reports the findings of this handoff, if any
			asks := func(dir, when string, want bool) {
				t.Helper()
				out := hookStop(t, dir)
				if strings.Contains(out, "Update HANDOFF.md") != want {
					t.Fatalf("%s: want a request: %v, got %q", when, want, out)
				}
			}
			asks(root, "nothing new", false)

			writeFile(t, root, "src/bé b.go", "package src\n")
			commit(top, "work")
			asks(root, "commit", true)
			asks(root, "nothing new after the request", false)

			writeFile(t, root, "HANDOFF.md", text+"\nMore.\n")
			asks(root, "handoff updated", false)
			commit(top, "handoff only")
			asks(root, "commit of only HANDOFF.md", false)

			git(t, top, "checkout", "-q", "-b", "other")
			asks(root, "new branch", false)
			writeFile(t, root, "src/other.go", "package src\n")
			commit(top, "other")
			asks(root, "commit on the other branch", true)
			git(t, top, "checkout", "-q", "feat/retries")
			asks(root, "back", false)
			git(t, top, "merge", "-q", "--no-ff", "-m", "merge", "other")
			asks(root, "merge", true)

			tree := filepath.Join(t.TempDir(), "tree")
			git(t, top, "worktree", "add", "-q", "-b", "wt", tree)
			linked := filepath.Join(tree, "sub dir")
			hookStop(t, linked)
			writeFile(t, linked, "src/linked.go", "package src\n")
			commit(tree, "linked")
			asks(linked, "commit in a linked work tree", true)
			asks(root, "that commit was not made here", false)

			// The branch has another HANDOFF.md, which knows nothing of the
			// commit that was made just before.
			writeFile(t, root, "src/last.go", "package src\n")
			commit(top, "last")
			git(t, top, "checkout", "-q", "HEAD~3")
			asks(root, "commit, then a checkout with another HANDOFF.md", true)
		})
	}
}

// Git leaves a HANDOFF.md that it ignores out of a linked work tree. The chat
// there needs the one that exists, not a second one.
func TestSessionStartInALinkedWorkTree(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	git(t, top, "init", "-q")
	writeFile(t, top, ".gitignore", ".handoff/\n/HANDOFF.md\n")
	writeFile(t, top, "CLAUDE.md", claudeText)
	writeFile(t, top, "src/client.go", "package src\n")
	git(t, top, "add", "-A")
	git(t, top, "commit", "-q", "-m", "start")
	writeFile(t, top, "HANDOFF.md", codingHandoff)
	tree := filepath.Join(t.TempDir(), "tree")
	git(t, top, "worktree", "add", "-q", "-b", "wt", tree)

	cwd, _ := json.Marshal(filepath.Join(tree, "src"))
	var out, errOut bytes.Buffer
	run([]string{"hook", "session-start"}, strings.NewReader(`{"cwd":`+string(cwd)+`}`), &out, &errOut)
	var got struct {
		Out struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %q %q", err, out.String(), errOut.String())
	}
	text := got.Out.Context
	if !strings.Contains(text, "Add retries.") || !strings.Contains(text, "linked work tree") || !strings.Contains(text, filepath.Join(filepath.Base(top), "HANDOFF.md")) {
		t.Errorf("want the handoff of the main work tree and its path, got %q", text)
	}
	if strings.Contains(text, "/handoff:init") {
		t.Errorf("must not ask for a second HANDOFF.md: %q", text)
	}
	if _, err := os.Stat(filepath.Join(tree, ".handoff")); err == nil {
		t.Error("a cache was written in the linked work tree")
	}
}

// In a project in a subfolder, the handoff's own files and files elsewhere in
// the repository are not uncommitted changes of the project.
func TestUncommittedChangesInASubfolderProject(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	root := filepath.Join(top, "app")
	git(t, top, "init", "-q")
	writeFile(t, root, "HANDOFF.md", codingHandoff)
	writeFile(t, root, "CLAUDE.md", claudeText)
	writeFile(t, root, "src/client.go", "package src\n")
	writeFile(t, top, "other/x.txt", "x\n")
	git(t, top, "add", "-A")
	git(t, top, "commit", "-q", "-m", "start")
	git(t, top, "branch", "-M", "feat/retries")
	git(t, top, "config", "status.relativePaths", "false")

	writeFile(t, root, "HANDOFF.md", codingHandoff+"- More.\n")
	writeFile(t, top, "other/x.txt", "y\n")
	if r, _ := runJSON(t, root); rules(r) != "" {
		t.Fatalf("only HANDOFF.md and a file outside the project changed: got %s", rules(r))
	}
	writeFile(t, root, "src/client.go", "package src // changed\n")
	if r, _ := runJSON(t, root); rules(r) != "K003" {
		t.Fatalf("a project file changed: got %q", rules(r))
	}
}

// Starting git takes a third of a second on a slow PC, and the Stop hook runs
// after every answer.
func TestStopStartsGitOnlyForWhatItNeeds(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	writeFile(t, root, "HANDOFF.md", codingHandoff)
	writeFile(t, root, "CLAUDE.md", claudeText)
	writeFile(t, root, "src/client.go", "package src\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "start")
	git(t, root, "branch", "-M", "feat/retries")
	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE2_EVENT", trace)
	starts := func() int {
		data, _ := os.ReadFile(trace)
		os.Remove(trace)
		return strings.Count(string(data), `"event":"start"`)
	}
	hookStop(t, root)
	if n := starts(); n != 1 { // git status
		t.Errorf("first run: started git %d times, want 1", n)
	}
	hookStop(t, root)
	if n := starts(); n != 1 {
		t.Errorf("nothing changed: started git %d times, want 1", n)
	}
}

// The inputs follow the examples in Claude Code's hook reference
// (https://code.claude.com/docs/en/hooks), so that a renamed field shows up.
func TestHooksReadClaudeCodesInput(t *testing.T) {
	root := t.TempDir()
	general := strings.Replace(codingHandoff, "**Profile:** coding", "**Profile:** general", 1)
	writeFile(t, root, "HANDOFF.md", general)
	writeFile(t, root, "CLAUDE.md", claudeText)
	writeFile(t, root, "chat.jsonl", `{"type":"assistant","message":{"usage":{"input_tokens":2,"cache_read_input_tokens":180000,"output_tokens":40}}}`+"\n")
	common := `"session_id": "abc123", "transcript_path": ` + jsonString(filepath.Join(root, "chat.jsonl")) + `, "cwd": ` + jsonString(root)
	hook := func(name, in string) string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := run([]string{"hook", name}, strings.NewReader("{"+common+in+"}"), &out, &errOut); code != 0 || errOut.Len() > 0 {
			t.Fatalf("%s: exit %d, stderr %q", name, code, errOut.String())
		}
		return out.String()
	}

	var start struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	out := hook("session-start", `, "hook_event_name": "SessionStart", "source": "resume", "model": "claude-opus-5", "seconds_since_last_response": 5400, "context_tokens": 182340, "prompt_cache_likely_expired": true, "estimated_cache_write_usd": 1.1396`)
	if err := json.Unmarshal([]byte(out), &start); err != nil {
		t.Fatal(err)
	}
	if h := start.HookSpecificOutput; h.HookEventName != "SessionStart" || !strings.Contains(h.AdditionalContext, "Add retries.") {
		t.Errorf("session-start: got %q", out)
	}
	if !strings.Contains(start.SystemMessage, "182,000") {
		t.Errorf("session-start: no line about the cold chat: %q", out)
	}

	// Plain text, not JSON: Claude Code takes it as instructions.
	if out := hook("pre-compact", `, "hook_event_name": "PreCompact", "trigger": "auto", "custom_instructions": null`); !strings.HasPrefix(out, "HANDOFF.md") || !strings.Contains(out, "Add retries.") {
		t.Errorf("pre-compact: got %q", out)
	}

	var stop struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	out = hook("stop", `, "permission_mode": "default", "hook_event_name": "Stop", "stop_hook_active": false, "last_assistant_message": "Done.", "background_tasks": [], "session_crons": []`)
	if err := json.Unmarshal([]byte(out), &stop); err != nil {
		t.Fatal(err)
	}
	if h := stop.HookSpecificOutput; h.HookEventName != "Stop" || !strings.Contains(h.AdditionalContext, "180,000") {
		t.Errorf("stop: got %q", out)
	}
}

// Claude Code starts the hooks without a shell (exec form), so that they also
// work on Windows without Git Bash. "command" must then be a file: the script
// libexec/handoff-check, and next to it handoff-check.exe on Windows.
func TestPluginHooksRun(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string
				Args    []string
			}
		}
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{"SessionStart", "PreCompact", "Stop"} {
		if len(file.Hooks[event]) != 1 || len(file.Hooks[event][0].Hooks) != 1 {
			t.Fatalf("%s: want one hook", event)
		}
		h := file.Hooks[event][0].Hooks[0]
		if h.Command != "${CLAUDE_PLUGIN_ROOT}/libexec/handoff-check" || len(h.Args) == 0 {
			t.Errorf("%s: not in exec form: %q %q", event, h.Command, h.Args)
			continue
		}
		var out, errOut bytes.Buffer
		if code := run(h.Args, strings.NewReader(`{"cwd":`+jsonString(t.TempDir())+`}`), &out, &errOut); code != 0 || errOut.Len() > 0 {
			t.Errorf("%s: exit %d, stderr %q", event, code, errOut.String())
		}
	}
}

// One odd field, or a long last answer, must not make the hook drop its input:
// a secret in HANDOFF.md would then go unreported.
func TestHooksReadOddInput(t *testing.T) {
	root := t.TempDir()
	general := strings.Replace(codingHandoff, "**Profile:** coding", "**Profile:** general", 1)
	writeFile(t, root, "HANDOFF.md", general+"\n- password: Zx9qT4mK8vB2nR7w\n")
	writeFile(t, root, "CLAUDE.md", claudeText)
	cwd := `"cwd": ` + jsonString(root)
	for name, in := range map[string]string{
		"context_tokens with a fraction": `{` + cwd + `, "session_id": "a", "context_tokens": 150000.0}`,
		"context_tokens as text":         `{` + cwd + `, "session_id": "a", "context_tokens": "150000"}`,
		"a 1.1 MB last answer":           `{` + cwd + `, "session_id": "a", "last_assistant_message": "` + strings.Repeat("x", 1100000) + `"}`,
	} {
		var out, errOut bytes.Buffer
		if code := run([]string{"hook", "stop"}, strings.NewReader(in), &out, &errOut); code != 0 || errOut.Len() > 0 {
			t.Errorf("%s: exit %d, stderr %q", name, code, errOut.String())
		}
		if !strings.Contains(out.String(), "S001") {
			t.Errorf("%s: the secret was not reported: %q", name, out.String())
		}
	}

	writeFile(t, root, "HANDOFF.md", general)
	var out, errOut bytes.Buffer
	in := `{` + cwd + `, "source": "resume", "context_tokens": 182340.0, "prompt_cache_likely_expired": true}`
	if code := run([]string{"hook", "session-start"}, strings.NewReader(in), &out, &errOut); code != 0 || !strings.Contains(out.String(), "182,000") {
		t.Errorf("session-start with 182340.0: exit %d, output %q, stderr %q", code, out.String(), errOut.String())
	}

	if _, err := readInput(strings.NewReader(`{"cwd": "x"`)); err == nil {
		t.Error("cut-off JSON: want an error")
	}
}

// New files count as work also when git is set to leave them out of status.
func TestRealGitListsNewFilesWithShowUntrackedNo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	git(t, root, "init", "-q")
	git(t, root, "config", "status.showUntrackedFiles", "no")
	writeFile(t, root, "a.txt", "a\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "start")
	writeFile(t, root, "new.go", "package x\n")
	if got := check.NewRealGit(root).Changed(); !slices.Contains(got, "new.go") {
		t.Fatalf("Changed() = %q, want new.go in it", got)
	}
}
