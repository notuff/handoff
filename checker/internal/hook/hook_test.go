package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/notuff/handoff/checker/internal/check"
)

// fakeKey is AWS's documented example key, split so that scanners do not
// flag this file.
var fakeKey = "AKIA" + "IOSFODNN7EXAMPLE"

type noRepo struct{ check.NoGit }

func (noRepo) State() string { return "" }

const claude = "# P\n\n## Working across sessions\n- Shared context lives in files.\n"

func handoff(working, move, problems string) string {
	return "# HANDOFF\n\n**Last updated:** 2026-12-22 10:00, by: work\n**Profile:** general\n\n" +
		"## Working on\n" + working + "\n\n## Done\n- Outline.\n\n## Open\n- [ ] Draft.\n\n" +
		"## Waiting on Sam\n- Scope?\n\n## Problems / pitfalls\n" + problems + "\n\n## Still to move\n" + move + "\n"
}

func setup(t *testing.T, handoffText string) Env {
	t.Helper()
	root := t.TempDir()
	write(t, root, "CLAUDE.md", claude)
	if handoffText != "" {
		write(t, root, "HANDOFF.md", handoffText)
	}
	return Env{
		Root:    root,
		Git:     noRepo{},
		Today:   time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
		Version: "test",
		Mode:    Block,
	}
}

func write(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func decode(t *testing.T, out []byte) map[string]any {
	t.Helper()
	if out == nil {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("not JSON: %s", out)
	}
	return m
}

func stop(t *testing.T, env Env, active bool) map[string]any {
	t.Helper()
	out, err := Stop(env, Input{StopHookActive: active})
	if err != nil {
		t.Fatal(err)
	}
	return decode(t, out)
}

func TestStopSilentWithoutHandoff(t *testing.T) {
	env := setup(t, "")
	if m := stop(t, env, false); m != nil {
		t.Fatalf("want no output, got %v", m)
	}
	if _, err := os.Stat(filepath.Join(env.Root, ".handoff")); err == nil {
		t.Fatal("cache written in a project that does not use handoff")
	}
}

func TestStopSilentWhenClean(t *testing.T) {
	env := setup(t, handoff("Write the notes.", "- A fact.", "- A trap."))
	if m := stop(t, env, false); m != nil {
		t.Fatalf("want no output, got %v", m)
	}
}

func TestStopBlocksOnceThenStaysQuiet(t *testing.T) {
	env := setup(t, handoff("", "- A fact.", "- A trap.")) // H007
	m := stop(t, env, false)
	if m["decision"] != "block" || !strings.Contains(m["reason"].(string), "H007") {
		t.Fatalf("want a block on H007, got %v", m)
	}
	if m := stop(t, env, true); m != nil {
		t.Fatalf("nothing changed: want no output, got %v", m)
	}
	// The file changes, but the same finding stays: not reported again.
	write(t, env.Root, "HANDOFF.md", handoff("", "- A fact.\n- Another fact.", "- A trap."))
	if m := stop(t, env, false); m != nil {
		t.Fatalf("finding already reported: want no output, got %v", m)
	}
}

func TestStopReportsAgainAfterFixAndReturn(t *testing.T) {
	env := setup(t, handoff("", "- A fact.", "- A trap."))
	stop(t, env, false)
	write(t, env.Root, "HANDOFF.md", handoff("Back at work.", "- A fact.", "- A trap."))
	if m := stop(t, env, false); m != nil {
		t.Fatalf("fixed: want no output, got %v", m)
	}
	write(t, env.Root, "HANDOFF.md", handoff("", "- A fact.", "- A trap."))
	if m := stop(t, env, false); m["decision"] != "block" {
		t.Fatalf("finding came back: want a block, got %v", m)
	}
}

func TestStopNeverBlocksWhileActive(t *testing.T) {
	env := setup(t, handoff("", "- A fact.", "- A trap."))
	m := stop(t, env, true)
	if m["decision"] != nil || m["systemMessage"] == nil {
		t.Fatalf("want a message and no block, got %v", m)
	}
}

func TestStopWarnMode(t *testing.T) {
	env := setup(t, handoff("", "- A fact.", "- A trap."))
	env.Mode = Warn
	m := stop(t, env, false)
	if m["decision"] != nil || !strings.Contains(m["systemMessage"].(string), "H007") {
		t.Fatalf("want a message about H007 and no block, got %v", m)
	}
}

func TestStopWarningsDoNotBlock(t *testing.T) {
	text := strings.Replace(handoff("Write the notes.", "- A fact.", "- A trap."), "- [ ] Draft.", "- Draft.", 1)
	env := setup(t, text) // H008, a warning
	m := stop(t, env, false)
	if m["decision"] != nil || !strings.Contains(m["systemMessage"].(string), "H008") {
		t.Fatalf("want a message about H008 and no block, got %v", m)
	}
}

func TestStopReportsSecretEveryTime(t *testing.T) {
	env := setup(t, handoff("Write the notes.", "- A fact.", "- Key "+fakeKey+" was in the log."))
	for i, active := range []bool{false, true, false} {
		out, err := Stop(env, Input{StopHookActive: active})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), fakeKey) {
			t.Fatalf("run %d prints the secret", i)
		}
		m := decode(t, out)
		if active && m["decision"] != nil {
			t.Fatalf("run %d: blocked while active", i)
		}
		if !active && m["decision"] != "block" {
			t.Fatalf("run %d: want a block, got %v", i, m)
		}
		if !strings.Contains(string(out), "S001") {
			t.Fatalf("run %d: S001 not reported: %s", i, out)
		}
	}
	cache, err := os.ReadFile(filepath.Join(env.Root, ".handoff", "cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cache), fakeKey) || strings.Contains(string(cache), "Write the notes") {
		t.Fatal("cache holds file content")
	}
	if _, err := os.Stat(filepath.Join(env.Root, ".handoff", ".gitignore")); err != nil {
		t.Fatal("cache folder has no .gitignore")
	}
}

func TestSessionStartLoadsHandoff(t *testing.T) {
	env := setup(t, handoff("Write the notes.", "- A fact.", "- A trap."))
	out, err := SessionStart(env)
	if err != nil {
		t.Fatal(err)
	}
	m := decode(t, out)
	ctx := m["hookSpecificOutput"].(map[string]any)["additionalContext"].(string)
	if !strings.Contains(ctx, "checks clean") || !strings.Contains(ctx, "Write the notes.") {
		t.Fatalf("unexpected context: %s", ctx)
	}
	// The first Stop after a clean start has nothing new to say.
	if m := stop(t, env, false); m != nil {
		t.Fatalf("want no output, got %v", m)
	}
}

func TestSessionStartWithholdsSecret(t *testing.T) {
	env := setup(t, handoff("Write the notes.", "- A fact.", "- Key "+fakeKey+" was in the log."))
	out, err := SessionStart(env)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, fakeKey) || strings.Contains(s, "Write the notes.") {
		t.Fatal("HANDOFF.md with a secret was loaded")
	}
	if !strings.Contains(s, "S001") {
		t.Fatalf("S001 not reported: %s", s)
	}
}

func TestSessionStartSilentWithoutHandoff(t *testing.T) {
	env := setup(t, "")
	out, err := SessionStart(env)
	if err != nil || out != nil {
		t.Fatalf("want no output, got %s, %v", out, err)
	}
}

// repo is a git repository whose HEAD and working tree the test sets. Its
// State has the shape of `git status --porcelain=v2 --branch`.
type repo struct {
	check.NoGit
	head  string
	dirty bool
}

func (r *repo) IsRepo() bool { return true }
func (r *repo) State() string {
	s := "# branch.oid " + r.head + "\n# branch.head main\n"
	if r.dirty {
		s += "1 .M N... 100644 100644 100644 0 0 notes.md\n"
	}
	return s
}

func withRepo(env Env) (Env, *repo) {
	r := &repo{head: "c1"}
	env.Git = r
	return env, r
}

func reason(m map[string]any) string {
	s, _ := m["reason"].(string)
	return s
}

func asksUpdate(m map[string]any) bool {
	return m["decision"] == "block" && strings.Contains(reason(m), "Update HANDOFF.md")
}

func asksClose(m map[string]any) bool {
	return m["decision"] == "block" && strings.Contains(reason(m), "/handoff:done")
}

const clean = "Write the notes."

func TestStopAsksForUpdateOncePerCommit(t *testing.T) {
	env, r := withRepo(setup(t, handoff(clean, "- A fact.", "- A trap.")))
	if m := stop(t, env, false); m != nil {
		t.Fatalf("first run only records the state: got %v", m)
	}
	r.head = "c2"
	if m := stop(t, env, false); !asksUpdate(m) {
		t.Fatalf("new commit: want an update request, got %v", m)
	}
	r.dirty = true // more work on the same commit: already asked for c2
	if m := stop(t, env, false); m != nil {
		t.Fatalf("same commit: want no output, got %v", m)
	}
	r.head, r.dirty = "c3", false
	if m := stop(t, env, false); !asksUpdate(m) {
		t.Fatalf("next commit: want an update request, got %v", m)
	}
	write(t, env.Root, "HANDOFF.md", handoff("Notes written, now the summary.", "- A fact.", "- A trap."))
	if m := stop(t, env, false); m != nil {
		t.Fatalf("handoff updated: want no output, got %v", m)
	}
	r.dirty = true
	if m := stop(t, env, false); !asksUpdate(m) {
		t.Fatalf("uncommitted work after the update: want a request, got %v", m)
	}
}

func TestStopNoUpdateRequestWhenHandoffChangesWithTheWork(t *testing.T) {
	env, r := withRepo(setup(t, handoff(clean, "- A fact.", "- A trap.")))
	stop(t, env, false)
	r.head = "c2"
	write(t, env.Root, "HANDOFF.md", handoff("Notes written.", "- A fact.", "- A trap."))
	if m := stop(t, env, false); m != nil {
		t.Fatalf("handoff changed in the same turn: want no output, got %v", m)
	}
}

func TestStopUpdateRequestWaitsWhileActive(t *testing.T) {
	env, r := withRepo(setup(t, handoff(clean, "- A fact.", "- A trap.")))
	stop(t, env, false)
	r.head = "c2"
	if m := stop(t, env, true); m != nil {
		t.Fatalf("already continuing for a Stop hook: want no output, got %v", m)
	}
	r.head = "c3"
	if m := stop(t, env, false); !asksUpdate(m) {
		t.Fatalf("the request was not lost: want it now, got %v", m)
	}
}

func TestStopUpdateRequestJoinsAFindingBlock(t *testing.T) {
	env, r := withRepo(setup(t, handoff(clean, "- A fact.", "- A trap.")))
	stop(t, env, false)
	r.head = "c2"
	write(t, env.Root, "CLAUDE.md", "# P\n") // C001, a warning
	m := stop(t, env, false)
	if !asksUpdate(m) || !strings.Contains(reason(m), "C001") {
		t.Fatalf("want one block with the request and the C001 warning, got %v", m)
	}
}

func TestStopAutoOff(t *testing.T) {
	env, r := withRepo(setup(t, handoff(clean, "- A fact.", "- A trap.")))
	write(t, env.Root, ".handoff.toml", "auto = false\n")
	stop(t, env, false)
	r.head = "c2"
	if m := stop(t, env, false); m != nil {
		t.Fatalf("auto = false: want no output, got %v", m)
	}
}

func TestStopWarnModeDoesNotAsk(t *testing.T) {
	env, r := withRepo(setup(t, handoff(clean, "- A fact.", "- A trap.")))
	env.Mode = Warn
	stop(t, env, false)
	r.head = "c2"
	if m := stop(t, env, false); m != nil {
		t.Fatalf("warn mode cannot ask the agent: want no output, got %v", m)
	}
}

func TestStopAsksToCloseOnce(t *testing.T) {
	ticked := strings.Replace(handoff(clean, "- A fact.", "- A trap."), "- [ ] Draft.", "- [x] Draft.", 1)
	env, r := withRepo(setup(t, ticked))
	if m := stop(t, env, false); !asksClose(m) {
		t.Fatalf("every item ticked: want a request to close, got %v", m)
	}
	r.head = "c2"
	m := stop(t, env, false)
	if !asksUpdate(m) || asksClose(m) {
		t.Fatalf("close was asked for this file already: want only the update request, got %v", m)
	}
}

func TestStopNoCloseWithoutTask(t *testing.T) {
	text := strings.Replace(handoff("<the task>", "", "- A trap."), "- [ ] Draft.", "- [x] Draft.", 1)
	env, _ := withRepo(setup(t, text))
	if m := stop(t, env, false); asksClose(m) {
		t.Fatalf(`"Working on" is empty: want no request to close, got %v`, m)
	}
}

func sessionContext(t *testing.T, env Env) string {
	t.Helper()
	out, err := SessionStart(env)
	if err != nil {
		t.Fatal(err)
	}
	if out == nil {
		return ""
	}
	return decode(t, out)["hookSpecificOutput"].(map[string]any)["additionalContext"].(string)
}

func TestSessionStartAsksToInit(t *testing.T) {
	env, _ := withRepo(setup(t, ""))
	ctx := sessionContext(t, env)
	if !strings.Contains(ctx, "run /handoff:init yourself") {
		t.Fatalf("git project with CLAUDE.md and no HANDOFF.md: want an init request, got %q", ctx)
	}
	if _, err := os.Stat(filepath.Join(env.Root, ".handoff")); err == nil {
		t.Fatal("cache written in a project that does not use handoff yet")
	}
}

func TestSessionStartNoInitOutsideGitOrWithoutClaude(t *testing.T) {
	env := setup(t, "") // not a repo
	if ctx := sessionContext(t, env); ctx != "" {
		t.Fatalf("not a git repo: want nothing, got %q", ctx)
	}
	env, _ = withRepo(setup(t, ""))
	os.Remove(filepath.Join(env.Root, "CLAUDE.md"))
	if ctx := sessionContext(t, env); ctx != "" {
		t.Fatalf("no CLAUDE.md: want nothing, got %q", ctx)
	}
}

func TestSessionStartInitAutoOff(t *testing.T) {
	env, _ := withRepo(setup(t, ""))
	env.GlobalConfig = filepath.Join(t.TempDir(), "config.toml")
	write(t, filepath.Dir(env.GlobalConfig), "config.toml", "auto = false\n")
	if ctx := sessionContext(t, env); ctx != "" {
		t.Fatalf("auto = false: want nothing, got %q", ctx)
	}
	write(t, env.Root, ".handoff.toml", "auto = false\n")
	if ctx := sessionContext(t, env); !strings.Contains(ctx, "Suggest /handoff:init") {
		t.Fatalf("project uses handoff, auto off: want a suggestion, got %q", ctx)
	}
}

func TestSessionStartAsksToClose(t *testing.T) {
	ticked := strings.Replace(handoff(clean, "- A fact.", "- A trap."), "- [ ] Draft.", "- [x] Draft.", 1)
	env, r := withRepo(setup(t, ticked))
	if ctx := sessionContext(t, env); !strings.Contains(ctx, "/handoff:done") {
		t.Fatalf("every item ticked: want a close request, got %q", ctx)
	}
	r.head = "c2"
	if m := stop(t, env, false); asksClose(m) {
		t.Fatalf("SessionStart asked already: want no second close request, got %v", m)
	}
}

func TestCheapHead(t *testing.T) {
	root := t.TempDir()
	dot := filepath.Join(root, ".git")
	if err := os.MkdirAll(filepath.Join(dot, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dot, "HEAD", "ref: refs/heads/main\n")
	if got := cheapHead(root); got != "" {
		t.Fatalf("unborn branch: want \"\", got %q", got)
	}
	write(t, dot, "packed-refs", "# pack-refs with: peeled fully-peeled sorted\naaa111 refs/heads/main\nbbb222 refs/tags/v1\n")
	if got := cheapHead(root); got != "aaa111" {
		t.Fatalf("packed ref: got %q", got)
	}
	write(t, filepath.Join(dot, "refs", "heads"), "main", "ccc333\n")
	if got := cheapHead(root); got != "ccc333" {
		t.Fatalf("loose ref: got %q", got)
	}
	write(t, dot, "HEAD", "ddd444\n")
	if got := cheapHead(root); got != "ddd444" {
		t.Fatalf("detached HEAD: got %q", got)
	}
}

func TestStopSeesCommitsWithoutStartingGit(t *testing.T) {
	env := setup(t, handoff(clean, "- A fact.", "- A trap.")) // general profile
	heads := filepath.Join(env.Root, ".git", "refs", "heads")
	if err := os.MkdirAll(heads, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(env.Root, ".git"), "HEAD", "ref: refs/heads/main\n")
	write(t, heads, "main", "c1\n")
	stop(t, env, false)
	write(t, heads, "main", "c2\n") // a commit that leaves the index alone
	if m := stop(t, env, false); !asksUpdate(m) {
		t.Fatalf("new commit on the branch: want an update request, got %v", m)
	}
}
