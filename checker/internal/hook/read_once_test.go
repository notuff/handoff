package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// busyGit does something else while a rule asks git about a file.
type busyGit struct {
	*repo
	during func()
}

func (g *busyGit) Tracked(string) bool {
	if f := g.during; f != nil {
		g.during = nil
		f()
	}
	return false
}

// withAddress has the rules ask git whether CLAUDE.md is tracked.
const withAddress = claude + "- Ask sam@example.invalid.\n"

// The rules take a moment when they start git. What the hook prints must be
// what the rules saw.
func TestSecretWrittenDuringTheCheckIsNotShown(t *testing.T) {
	for name, run := range map[string]func(*session) string{
		"SessionStart": (*session).sessionStart,
		"PreCompact": func(s *session) string {
			out, err := PreCompact(s.env, s.in)
			if err != nil {
				s.Fatal(err)
			}
			return string(out)
		},
	} {
		s := newSession(t, open)
		s.put("CLAUDE.md", withAddress)
		s.env.Git = &busyGit{repo: s.repo, during: func() { s.handoff(withSecret) }}
		text := run(s)
		if !strings.Contains(text, task) {
			t.Fatalf("%s: want HANDOFF.md, got %q", name, text)
		}
		if strings.Contains(text, "Winter2027") {
			t.Errorf("%s shows a secret the check did not see", name)
		}
		if m := s.stop(); m["decision"] != "block" || !strings.Contains(m["reason"].(string), "S001") {
			t.Errorf("%s: want the next Stop to report the secret, got %v", name, m)
		}
	}
}

func TestStopDoesNotBlockOnAFileItCannotRead(t *testing.T) {
	for _, name := range []string{"HANDOFF.md", "CLAUDE.md", ".handoff.toml"} {
		s := newSession(t, open)
		s.stop()
		s.commit("notes.md")
		path := filepath.Join(s.root, name)
		good, _ := os.ReadFile(path)
		os.Remove(path)
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		m := s.stop()
		msg, _ := m["systemMessage"].(string)
		if m["decision"] != nil || !strings.Contains(msg, "cannot be read") || strings.Contains(msg, "init") {
			t.Errorf("%s: want only a message that it cannot be read, got %v", name, m)
		}
		text := s.sessionStart()
		if name == "HANDOFF.md" && (!strings.Contains(text, "could not be read") || strings.Contains(text, "/handoff:init")) {
			t.Errorf("SessionStart: want that the file could not be read, got %q", text)
		}
		os.Remove(path)
		if good != nil {
			s.put(name, string(good))
		}
		s.want(name+" can be read again: the commit is not forgotten", true, false)
	}
}
