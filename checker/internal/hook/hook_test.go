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

func (noRepo) CommitFiles(...string) ([]check.Commit, bool) { return nil, false }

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
		Now:     start,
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
	out, err := SessionStart(env, Input{})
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
	out, err := SessionStart(env, Input{})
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
	out, err := SessionStart(env, Input{})
	if err != nil || out != nil {
		t.Fatalf("want no output, got %s, %v", out, err)
	}
}
