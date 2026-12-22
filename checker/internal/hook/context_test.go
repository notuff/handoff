package hook

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// answer is a transcript line of an answer whose request held n tokens.
func answer(n int) string {
	return fmt.Sprintf(`{"type":"assistant","isSidechain":false,"message":{"role":"assistant","usage":{"input_tokens":2,"cache_creation_input_tokens":8,"cache_read_input_tokens":%d,"output_tokens":10}}}`+"\n", n-20)
}

const compacted = `{"type":"system","subtype":"compact_boundary","compactMetadata":{"preTokens":300000,"postTokens":50000}}` + "\n"

func TestChatTokens(t *testing.T) {
	dir := t.TempDir()
	user := `{"type":"user","message":{"role":"user","content":"hi"}}` + "\n"
	for _, c := range []struct {
		name, text string
		want       int
	}{
		{"last answer counts", answer(1000) + user + answer(2000) + user, 2000},
		{"no answer yet", user, 0},
		{"empty", "", 0},
		{"half a line at the end", answer(1000) + answer(2000)[:60], 1000},
		{"an error message without tokens", answer(1000) + `{"type":"assistant","message":{"model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0}}}` + "\n", 1000},
		{"a subagent's answer", answer(1000) + strings.Replace(answer(9000), `"isSidechain":false`, `"isSidechain":true`, 1), 1000},
		{"compacted since", answer(300000) + compacted + user, 0},
		{"answer after compacting", answer(300000) + compacted + answer(60000), 60000},
		{"a lot of tool output after it", answer(1000) + `{"type":"user","x":"` + strings.Repeat("y", 2<<20) + `"}` + "\n", 1000},
		{"text that looks like it", answer(1000) + `{"type":"user","message":{"content":"\"usage\":{\"input_tokens\":5}"}}` + "\n", 1000},
	} {
		write(t, dir, "t.jsonl", c.text)
		if got := chatTokens(filepath.Join(dir, "t.jsonl")); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if got := chatTokens(filepath.Join(dir, "missing")); got != 0 {
		t.Errorf("missing file: got %d", got)
	}
	if got := chatTokens(""); got != 0 {
		t.Errorf("no path: got %d", got)
	}
}

// chat sets the size of the chat for the next hook runs.
func (s *session) chat(id string, tokens int) {
	s.T.Helper()
	write(s.T, s.env.Root, "chat-"+id+".jsonl", answer(tokens))
	s.in.SessionID, s.in.TranscriptPath = id, filepath.Join(s.env.Root, "chat-"+id+".jsonl")
}

// wantOffload runs a normal Stop and checks whether it asks to offload.
func (s *session) wantOffload(when string, want bool) string {
	s.T.Helper()
	m := s.stop()
	reason := request(m)
	if got := strings.Contains(reason, "/clear"); got != want {
		s.T.Fatalf("%s: want offload=%v, got %v", when, want, m)
	}
	return reason
}

func TestBigChatIsOffloadedOnce(t *testing.T) {
	s := newSession(t, open)
	s.chat("a", 149999)
	s.wantOffload("just below the limit", false)
	s.chat("a", 152345)
	if r := s.wantOffload("over the limit", true); !strings.Contains(r, "about 152,000 tokens") {
		t.Fatalf("the size is missing: %q", r)
	}
	s.chat("a", 200000)
	s.wantOffload("a bit more", false)
	s.chat("a", 302345)
	s.wantOffload("as much again", true)
	s.chat("a", 60000)
	s.wantOffload("compacted", false)
	s.chat("a", 200000)
	s.wantOffload("grown by less than the limit since", false)
	s.chat("a", 210000)
	s.wantOffload("grown by the limit since", true)
}

func TestTwoChatsInOneProjectAreAskedOnceEach(t *testing.T) {
	s := newSession(t, open)
	for _, want := range []bool{true, false, false} {
		for _, id := range []string{"a", "b"} {
			s.chat(id, 160000)
			s.wantOffload("chat "+id, want)
		}
	}
}

func TestOffloadRequestIsHeldBackWhileContinuing(t *testing.T) {
	s := newSession(t, open)
	s.chat("a", 1000)
	s.stop()
	s.commit("notes.md")
	s.want("commit", true, false)
	s.chat("a", 160000)
	s.in.StopHookActive = true
	s.wantOffload("continuing because of our own request", false)
	s.in.StopHookActive = false
	s.wantOffload("next normal stop", true)
}

func TestOffloadSettings(t *testing.T) {
	for config, want := range map[string]bool{
		"":                       true,
		"offload_at = 0\n":       false,
		"offload_at = 200_000\n": false,
		"offload_at = 100000\n":  true,
		"auto = false\n":         false,
		"stop_mode = \"warn\"\n": false,
	} {
		s := newSession(t, open)
		s.env.Mode = ""
		write(t, s.env.Root, ".handoff.toml", config)
		s.chat("a", 160000)
		s.wantOffload(config, want)
	}
}

func TestOffloadTakesThePlaceOfAnUpdateRequest(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	s.chat("a", 160000)
	if r := s.wantOffload("commit in a big chat", true); strings.Contains(r, "Update HANDOFF.md now") {
		t.Fatalf("asked for the same thing twice: %q", r)
	}
	s.want("both are done", silent, silent)
}

func TestNoOffloadWithoutAHandoff(t *testing.T) {
	s := newSession(t, "")
	s.chat("a", 160000)
	if m := s.stop(); m != nil {
		t.Fatalf("project without HANDOFF.md: got %v", m)
	}
}

// startMessage runs SessionStart and returns the line for the user.
func (s *session) startMessage() string {
	s.T.Helper()
	out, err := SessionStart(s.env, s.in)
	if err != nil {
		s.T.Fatal(err)
	}
	m, _ := decode(s.T, out)["systemMessage"].(string)
	return m
}

func TestResumingAColdBigChat(t *testing.T) {
	cold := Input{Source: "resume", ContextTokens: 182340, CacheExpired: true}
	for _, c := range []struct {
		name string
		in   Input
		want bool
	}{
		{"cold and big", cold, true},
		{"warm", Input{Source: "resume", ContextTokens: 182340}, false},
		{"small", Input{Source: "resume", ContextTokens: 90000, CacheExpired: true}, false},
		{"new session", Input{Source: "startup"}, false},
	} {
		s := newSession(t, open)
		s.in = c.in
		m := s.startMessage()
		if got := strings.Contains(m, "/clear"); got != c.want {
			t.Errorf("%s: got %q", c.name, m)
		}
		if c.want && (!strings.Contains(m, "about 182,000 tokens") || strings.Contains(m, "behind")) {
			t.Errorf("%s: got %q", c.name, m)
		}
	}

	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	s.in = cold
	if m := s.startMessage(); !strings.Contains(m, "may be behind: new commits were made") {
		t.Errorf("behind: got %q", m)
	}
	s = newSession(t, empty)
	s.in = cold
	if m := s.startMessage(); strings.Contains(m, "carries on from HANDOFF.md") {
		t.Errorf("the handoff holds no task to carry on: got %q", m)
	}
	s = newSession(t, open)
	s.in = cold
	write(t, s.env.Root, ".handoff.toml", "offload_at = 0\n")
	if m := s.startMessage(); m != "" {
		t.Errorf("offload_at = 0: got %q", m)
	}
	s = newSession(t, open+"- password: "+"Winter2027!x"+"\n")
	s.in = cold
	if m := s.startMessage(); m != "" {
		t.Errorf("a handoff with a secret is not loaded: got %q", m)
	}
}

func (s *session) preCompact() string {
	s.T.Helper()
	out, err := PreCompact(s.env, s.in)
	if err != nil {
		s.T.Fatal(err)
	}
	return string(out)
}

func TestPreCompactKeepsTheSummaryToWhatTheHandoffLacks(t *testing.T) {
	s := newSession(t, open)
	got := s.preCompact()
	for _, want := range []string{"don't repeat", task, "- A fact.", "in the user's own words"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "behind") {
		t.Errorf("the handoff is up to date:\n%s", got)
	}
	s.stop()
	s.commit("notes.md")
	if got := s.preCompact(); !strings.Contains(got, "may be behind: new commits were made") {
		t.Errorf("a commit it does not cover:\n%s", got)
	}
	s.want("PreCompact does not use up the request", true, false)
}

// Without a handoff that is loaded again in full after compacting, the
// summary must stay complete.
func TestPreCompactStaysOutOfTheWay(t *testing.T) {
	for name, c := range map[string]struct{ handoff, config string }{
		"no HANDOFF.md": {"", ""},
		"no task in it": {empty, ""},
		"a secret":      {open + "- password: " + "Winter2027!x" + "\n", ""},
		"too long":      {open + strings.Repeat("- A long line of notes that goes on.\n", 300), ""},
		"auto off":      {open, "auto = false\n"},
		"offload off":   {open, "offload_at = 0\n"},
	} {
		s := newSession(t, c.handoff)
		write(t, s.env.Root, ".handoff.toml", c.config)
		if got := s.preCompact(); got != "" {
			t.Errorf("%s: want nothing, got:\n%s", name, got)
		}
	}
}

// Subagents compact too. HANDOFF.md describes the work of the main chat.
func TestCompactingSubagentIsLeftAlone(t *testing.T) {
	s := newSession(t, ticked)
	s.in = Input{SessionID: "a", AgentID: "agent-1", Source: "compact"}
	if got := s.preCompact(); got != "" {
		t.Errorf("PreCompact: want nothing, got:\n%s", got)
	}
	if got := s.sessionStart(); got != "" {
		t.Errorf("SessionStart: want nothing, got:\n%s", got)
	}
	s.in.AgentID = ""
	s.want("the offer to close was not used up", false, true)
}

func TestPreCompactFitsTheLimit(t *testing.T) {
	line := "- A long line of notes that goes on.\n"
	for n := 0; n < 300; n += 10 {
		s := newSession(t, open+strings.Repeat(line, n))
		if got := s.preCompact(); len(got) >= 10000 {
			t.Fatalf("%d lines: %d characters", n, len(got))
		}
	}
}
