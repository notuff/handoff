package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two versions of the plugin can run in one folder: a chat keeps the version
// it started with. This is what 0.1.0 writes, with the one chat it blocked.
func (s *session) cacheOf010(blocked string) {
	s.Helper()
	path := filepath.Join(s.root, cacheDir, cacheFile)
	data, err := os.ReadFile(path)
	if err != nil {
		s.Fatal(err)
	}
	text := strings.Replace(string(data), `"version": 2`, `"version": 1`, 1)
	if i := strings.Index(text, `"held"`); i >= 0 {
		text = text[:i] + "\"blocked\": \"" + blocked + "\"\n}\n"
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		s.Fatal(err)
	}
}

func TestCacheOf010DoesNotBlockTwice(t *testing.T) {
	for name, blocked := range map[string]string{
		"blocked by 0.1.0, then the plugin was updated": "a",
		"another chat is still on 0.1.0":                "b",
	} {
		s := newSession(t, withSecret)
		s.in.SessionID = "a"
		if m := s.stop(); m["decision"] != "block" {
			t.Fatalf("%s: want a block for the secret, got %v", name, m)
		}
		s.cacheOf010(blocked)
		s.in.StopHookActive = true
		if m := s.stop(); m["decision"] == "block" {
			t.Errorf("%s: blocked twice in a row", name)
		}
	}
}

func TestWorkIsNotForgottenAtAnUpdate(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.cacheOf010("")
	s.commit("notes.md")
	s.want("commit just before the update", true, false)
}
