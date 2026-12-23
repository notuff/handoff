package hook

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The promise "never held back twice in a row" rests on the cache. These
// tests take the cache away in every way that can happen.

var withSecret = open + "- password: " + "Winter2027!x" + "\n"

// atOnce runs one Stop for each chat at the same time.
func (s *session) atOnce(chats int, active bool) []map[string]any {
	s.Helper()
	outs, errs := make([][]byte, chats), make([]error, chats)
	var wg sync.WaitGroup
	for i := range chats {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outs[i], errs[i] = Stop(s.env, Input{SessionID: string(rune('a' + i)), StopHookActive: active})
		}()
	}
	wg.Wait()
	ms := make([]map[string]any, chats)
	for i := range chats {
		if errs[i] != nil {
			s.Errorf("chat %d: %v", i, errs[i])
		}
		ms[i] = decode(s.T, outs[i])
	}
	return ms
}

func TestChatsThatStopAtOnceAreNotBlockedTwice(t *testing.T) {
	const chats = 8
	s := newSession(t, withSecret)
	for round := range 5 {
		for i, m := range s.atOnce(chats, false) {
			if m["decision"] != "block" {
				t.Fatalf("round %d, chat %d: want a block for the secret, got %v", round, i, m)
			}
		}
		for i, m := range s.atOnce(chats, true) {
			if m["decision"] == "block" {
				t.Fatalf("round %d, chat %d: blocked twice in a row", round, i)
			}
		}
	}
}

func TestCommitIsAskedAboutOnceByChatsThatStopAtOnce(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	for round := range 5 {
		s.commit("notes.md")
		asked := 0
		for _, m := range s.atOnce(8, false) {
			if request(m) != "" {
				asked++
			}
		}
		if asked != 1 {
			t.Fatalf("round %d: %d chats were asked about one commit", round, asked)
		}
	}
}

// Without a record the next Stop cannot know that this one held Claude back.
func TestOnlyWarnsWhenTheCacheCannotBeWritten(t *testing.T) {
	s := newSession(t, withSecret)
	s.put(".handoff", "a file where the folder should be")
	for _, active := range []bool{false, true, true} {
		out, _ := Stop(s.env, Input{SessionID: "a", StopHookActive: active})
		m := decode(t, out)
		msg, _ := m["systemMessage"].(string)
		if m["decision"] != nil || !strings.Contains(msg, "S001") {
			t.Fatalf("active=%v: want only a message about the secret, got %v", active, m)
		}
	}
}

func TestOnlyWarnsWhenItsTurnDoesNotCome(t *testing.T) {
	defer func(d time.Duration) { lockWait = d }(lockWait)
	lockWait = 30 * time.Millisecond
	s := newSession(t, withSecret)
	unlock, ok := lock(s.root)
	if !ok {
		t.Fatal("no lock")
	}
	m := s.stop()
	if msg, _ := m["systemMessage"].(string); m["decision"] != nil || !strings.Contains(msg, "S001") {
		t.Fatalf("want only a message about the secret, got %v", m)
	}
	if text := s.sessionStart(); !strings.Contains(text, "S001") {
		t.Fatalf("SessionStart must not depend on its turn, got %q", text)
	}
	unlock()
	if m := s.stop(); m["decision"] != "block" {
		t.Fatalf("its turn came: want a block, got %v", m)
	}
}

func TestLosingTheCacheDoesNotBlockTwice(t *testing.T) {
	for name, lose := range map[string]func(string) error{
		"deleted": os.Remove,
		"damaged": func(path string) error { return os.WriteFile(path, []byte("{{{"), 0o644) },
	} {
		s := newSession(t, withSecret)
		s.in.SessionID = "a"
		if m := s.stop(); m["decision"] != "block" {
			t.Fatalf("%s: want a block for the secret, got %v", name, m)
		}
		if err := lose(filepath.Join(s.root, cacheDir, cacheFile)); err != nil {
			t.Fatal(err)
		}
		s.in.StopHookActive = true
		if m := s.stop(); m["decision"] == "block" {
			t.Errorf("%s: blocked twice in a row", name)
		}
	}
}

// On Windows a file cannot be replaced while a virus scanner or an indexer
// has it open, which is only for a moment.
func TestCacheIsSavedWhileAnotherProgramReadsIt(t *testing.T) {
	root := t.TempDir()
	if err := saveCache(root, Cache{Version: cacheVersion}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(root, cacheDir, cacheFile))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { f.Close() })
	if err := saveCache(root, Cache{Version: cacheVersion, Secret: true}); err != nil {
		t.Fatal(err)
	}
	if !loadCache(root).Secret {
		t.Fatal("the cache was not replaced")
	}
}

// slowGit does something else while git status runs.
type slowGit struct {
	*repo
	during func()
}

func (g *slowGit) State() string {
	state := g.repo.State()
	if f := g.during; f != nil {
		g.during = nil
		f()
	}
	return state
}

// Starting git is the slow part of a Stop. With many chats in one folder,
// each would wait for the git of all others.
func TestGitDoesNotKeepOtherChatsWaiting(t *testing.T) {
	s := newSession(t, coding(open))
	s.stop()
	busy := false
	s.env.Git = &slowGit{repo: s.repo, during: func() {
		release, err := tryLock(filepath.Join(s.root, cacheDir, "lock"))
		if busy = err != nil; !busy {
			release()
		}
	}}
	s.stop()
	if busy {
		t.Fatal("git status runs during the turn of this chat")
	}
}

// Another chat can record a commit after this one looked at git.
func TestCommitRecordedByAnotherChatMeanwhile(t *testing.T) {
	s := newSession(t, coding(open))
	s.stop()
	var other map[string]any
	quick := s.env
	s.env.Git = &slowGit{repo: s.repo, during: func() {
		s.commit("notes.md")
		out, err := Stop(quick, Input{SessionID: "b"})
		if err != nil {
			t.Error(err)
		}
		other = decode(t, out)
	}}
	s.in.SessionID = "a"
	first, second := s.stop(), s.stop()
	if request(other) == "" || first != nil || second != nil {
		t.Fatalf("want one request, for the other chat; got %v, then %v and %v", other, first, second)
	}
}
