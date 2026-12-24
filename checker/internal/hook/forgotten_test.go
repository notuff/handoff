package hook

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The promise "no work is forgotten": a change of HANDOFF.md does not cover
// work that whoever changed it knew nothing about.

// as makes the next hook runs those of the given chat, which has a transcript.
func (s *session) as(chat string) {
	s.T.Helper()
	path := filepath.Join(s.env.Root, "chats", chat+".jsonl")
	s.in = Input{SessionID: chat, TranscriptPath: path}
	if _, err := os.Stat(path); err != nil {
		s.line("user", start.Add(-time.Hour), `{"type":"text","text":"hi"}`)
	}
}

func (s *session) line(kind string, at time.Time, content string) {
	s.T.Helper()
	if err := os.MkdirAll(filepath.Dir(s.in.TranscriptPath), 0o755); err != nil {
		s.T.Fatal(err)
	}
	old, _ := os.ReadFile(s.in.TranscriptPath)
	write(s.T, filepath.Dir(s.in.TranscriptPath), filepath.Base(s.in.TranscriptPath), string(old)+fmt.Sprintf(
		`{"type":%q,"timestamp":%q,"message":{"content":[%s]}}`+"\n", kind, at.UTC().Format("2006-01-02T15:04:05.000Z"), content))
}

// ran writes to the transcript that the chat used a tool, for a few seconds.
func (s *session) ran(tool, input string, from, to time.Time) {
	s.T.Helper()
	id := fmt.Sprintf("toolu_%d", from.UnixNano())
	s.line("assistant", from, fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s}`, id, tool, input))
	s.line("user", to, fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":"ok"}`, id))
}

// commits has the chat commit a file with git.
func (s *session) commits(chat, file string) {
	s.T.Helper()
	s.as(chat)
	s.ran("Bash", `{"command":"git add -A && git commit -m work"}`, s.env.Now.Add(-2*time.Second), s.env.Now.Add(3*time.Second))
	s.commit(file)
}

func (s *session) id() string { return s.heads[s.branch][:7] }

// note has the chat write HANDOFF.md.
func (s *session) note(text string) {
	s.T.Helper()
	s.byHand(text)
	s.ran("Edit", `{"file_path":"C:\\p\\HANDOFF.md","new_string":"x"}`, s.env.Now.Add(-time.Second), s.env.Now.Add(time.Second))
}

// byHand has the user write HANDOFF.md, in an editor.
func (s *session) byHand(text string) {
	s.T.Helper()
	s.handoff(open + "\n" + text + "\n")
	if err := os.Chtimes(filepath.Join(s.root, "HANDOFF.md"), s.now(), s.now()); err != nil {
		s.T.Fatal(err)
	}
}

func (s *session) wantStart(when, want, not string) {
	s.T.Helper()
	got := s.sessionStart()
	if want != "" && !strings.Contains(got, want) || not != "" && strings.Contains(got, not) {
		head, _, _ := strings.Cut(got, "\n---")
		s.T.Fatalf("%s: want %q and not %q, got %q", when, want, not, head)
	}
}

func TestCommitOfAnotherChatIsNotCovered(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	s.commits("a", "notes.md") // and goes on working
	s.wait(1)
	s.as("b")
	s.note("Chat b: its own note.")
	s.want("b changed HANDOFF.md and knows nothing of the commit", silent, silent)
	s.want("b again", silent, silent)
	s.as("c")
	s.wantStart("a new chat meanwhile", "without knowledge of commit "+s.id(), "checks clean")

	s.as("a")
	m := request(s.stop())
	if !strings.Contains(m, "Update HANDOFF.md") || !strings.Contains(m, "without knowledge of commit "+s.id()) {
		t.Fatalf("want a to be asked about its commit, got %q", m)
	}
	s.want("a was asked already", silent, silent)
	s.note("Chat b: its own note. Chat a: the notes.")
	s.want("a wrote it down", silent, silent)
	s.as("d")
	s.wantStart("all is covered", "checks clean", "commit")
}

func TestAChatCoversWhatItKnows(t *testing.T) {
	for name, play := range map[string]func(s *session){
		"its own commit": func(s *session) {
			s.commits("a", "notes.md")
		},
		"a commit of its own agent": func(s *session) {
			s.as("a")
			s.ran("Agent", `{"prompt":"build it"}`, s.env.Now.Add(-5*time.Minute), s.env.Now.Add(time.Minute))
			s.commit("notes.md")
		},
		"a commit of its own agent in the background": func(s *session) {
			s.as("a")
			s.ran("Agent", `{"prompt":"build it"}`, s.env.Now.Add(-5*time.Minute), s.env.Now.Add(-5*time.Minute))
			s.commit("notes.md")
		},
		"a commit it was asked about": func(s *session) {
			s.as("b")
			s.stop()
			s.commits("a", "notes.md")
			s.as("b")
			s.want("b stops first", true, false)
			s.wait(1)
		},
		"a commit SessionStart told it about": func(s *session) {
			s.commits("a", "notes.md")
			s.as("b")
			s.wantStart("a died before its Stop", "may be behind", "")
		},
		"a commit that the user made": func(s *session) {
			s.commit("notes.md")
			s.wait(2)
		},
		"a commit made in another folder's chat, or in another format": func(s *session) {
			s.commits("a", "notes.md")
			write(s.T, filepath.Dir(s.in.TranscriptPath), "a.jsonl", "another format\n")
			s.wait(5)
			s.as("b")
		},
	} {
		s := newSession(t, open)
		s.as("a")
		s.stop()
		s.wait(30)
		play(s)
		s.note("All of it.")
		s.want(name, silent, silent)
		s.as("new")
		s.wantStart(name, "checks clean", "commit")
	}
}

// Chat b commits and writes it down, twice. Chat a has nothing to do with it.
func TestAChatIsNotAskedAboutWorkThatIsCovered(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	for i := range 2 {
		s.wait(5)
		s.commits("b", "notes.md")
		s.note(fmt.Sprintf("Chat b: part %d.", i))
		s.want("b covers its own commit", silent, silent)
		s.as("a")
		s.want("a", silent, silent)
	}
}

// Two chats both commit; each writes down only its own.
func TestEachChatCoversItsOwnCommits(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	s.commits("a", "a.md")
	first := s.id()
	s.wait(5)
	s.commits("b", "b.md")
	s.note("Chat b: b.md.")
	s.want("b", silent, silent)
	s.as("a")
	if got := request(s.stop()); !strings.Contains(got, first) || strings.Contains(got, s.id()) {
		t.Fatalf("want a to be asked about %s only, got %q", first, got)
	}
}

func TestACheckoutOrPullDoesNotCoverWork(t *testing.T) {
	other := open + "\nAnother branch, or somebody else.\n"
	for name, c := range map[string]struct {
		play func(s *session)
		ask  bool
	}{
		"commit on a branch, then back": {func(s *session) {
			s.checkout("feature")
			s.commit("notes.md")
			s.checkout("main")
			s.handoff(other)
		}, true},
		"to a branch, then a commit": {func(s *session) {
			s.checkout("feature")
			s.handoff(other)
			s.commit("notes.md")
		}, true},
		"commit, then a pull": {func(s *session) {
			s.commit("notes.md")
			s.move("pull --rebase (finish): returning to refs/heads/main", "HANDOFF.md")
			s.handoff(other)
		}, true},
		"the commit holds the handoff": {func(s *session) {
			s.checkout("feature")
			s.commit("notes.md", "HANDOFF.md")
			s.checkout("main")
			s.handoff(other)
		}, false},
		"the handoff is committed after it": {func(s *session) {
			s.commit("notes.md")
			s.commit("HANDOFF.md")
			s.checkout("main")
			s.handoff(other)
		}, false},
		"only a checkout": {func(s *session) {
			s.checkout("feature")
			s.handoff(other)
		}, false},
		"new branch, then commit and handoff": {func(s *session) {
			s.checkout("feature")
			s.commit("notes.md")
			s.handoff(other)
			s.changed["HANDOFF.md"] = true
		}, false},
	} {
		for _, text := range []string{open, coding(open)} {
			s := newSession(t, text)
			s.tracked = true
			s.stop()
			c.play(s)
			other := s.id()
			if c.ask {
				for id, files := range s.files {
					if len(files) == 1 && files[0] == "notes.md" {
						other = id[:7]
					}
				}
				s.wantStart(name, "without knowledge of commit "+other, "checks clean")
				s.want(name, true, false)
			}
			s.want(name+", nothing left to ask", silent, silent)
		}
	}
}

// Git can rewrite the line ends of a file by itself.
func TestNewLineEndsDoNotCoverWork(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	s.handoff(strings.ReplaceAll(open, "\n", "\r\n"))
	s.want("a commit, and other line ends", true, false)
}

// A handoff without a task, as /handoff:done and /handoff:init leave it.
func TestNewTaskRightAfterAResetIsNotForgotten(t *testing.T) {
	for _, text := range []string{empty, coding(empty)} {
		s := newSession(t, text)
		s.want("reset", silent, silent)
		s.wait(5)
		s.edit("new.md")
		s.commit("new.md")
		s.want("too early to ask", silent, silent)
		s.wantStart("the next session", "names no open task, but new commits were made", "checks clean")
		s.wait(5)
		s.edit("newer.md")
		s.commit("newer.md")
		s.want("still too early", silent, silent)
		s.wait(11)
		s.want("21 minutes after the reset", true, false)
		s.wait(60)
		s.want("asked once", silent, silent)
	}
}

func TestEditsRightAfterAResetAreNotForgotten(t *testing.T) {
	s := newSession(t, coding(empty))
	s.stop()
	s.wait(5)
	s.edit("new.md")
	s.want("too early to ask", silent, silent)
	s.wait(16)
	s.want("21 minutes after the reset", true, false)
}

// The files of the closed task are older than the reset.
func TestUncommittedFilesOfTheClosedTaskAreNotNewWork(t *testing.T) {
	s := newSession(t, coding(open))
	s.edit("one.md")
	s.edit("two.md")
	s.stop()
	s.wait(5)
	s.handoff(coding(empty))
	s.want("reset", silent, silent)
	s.wait(5)
	s.commit("one.md")
	s.changed["two.md"] = true
	s.want("a part is committed", silent, silent)
	s.wait(60)
	s.want("an hour later", silent, silent)
}

// Git lists a new folder without its files. A big folder in it, such as
// node_modules, must not hide the others.
func TestABigFolderDoesNotHideItsNeighbours(t *testing.T) {
	defer func(n int) { maxFiles = n }(maxFiles)
	maxFiles = 100
	s := newSession(t, coding(open))
	for i := range 300 {
		s.put(fmt.Sprintf("app/node_modules/p%d/index.js", i), "x\n")
	}
	s.put("app/src/deep/main.js", "1\n")
	s.changed["app/"] = true
	s.stop()
	s.wait(30)
	s.want("nothing new", silent, silent)
	s.put("app/src/deep/main.js", "real work\n")
	s.want("an edit next to a big folder", true, false)
}

// Claude can create or reset HANDOFF.md, start on a task and commit it, all
// before its first Stop.
func TestWorkInTheTurnOfTheResetIsNotForgotten(t *testing.T) {
	reset := func(s *session, text string) {
		s.handoff(text)
		if err := os.Chtimes(filepath.Join(s.root, "HANDOFF.md"), s.now(), s.now()); err != nil {
			t.Fatal(err)
		}
		s.wait(2)
	}
	for _, before := range []string{"", open} {
		for _, text := range []string{empty, coding(empty)} {
			s := newSession(t, before)
			s.stop()
			s.wait(5)
			reset(s, text)
			s.edit("new.md")
			s.commit("new.md")
			s.want("the first Stop", silent, silent)
			s.wantStart("the next session", "names no open task, but new commits were made", "checks clean")
			s.wait(20)
			s.want("22 minutes after the reset", true, false)
		}
		s := newSession(t, before)
		s.stop()
		reset(s, coding(empty))
		s.edit("new.md")
		s.want("the first Stop, not committed", silent, silent)
		s.wait(20)
		s.want("22 minutes after the reset, not committed", true, false)

		s = newSession(t, before)
		s.edit("old.md")
		s.wait(1)
		reset(s, coding(empty))
		s.commit("old.md")
		s.want("the closed task is committed in the same turn", silent, silent)
		s.wait(60)
		s.want("an hour later", silent, silent)
	}
}

func TestAnOldEmptyHandoffAsksNothingAtFirst(t *testing.T) {
	s := newSession(t, empty)
	old := start.Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(s.root, "HANDOFF.md"), old, old); err != nil {
		t.Fatal(err)
	}
	s.edit("notes.md")
	s.commit("notes.md")
	s.want("the plugin is new here", silent, silent)
	s.wait(60)
	s.want("an hour later", silent, silent)
}

// The chats stop in another order than they worked.
func TestWhoStopsFirstDoesNotMatter(t *testing.T) {
	setup := func() *session {
		s := newSession(t, open)
		s.as("b")
		s.stop()
		s.as("a")
		s.stop()
		return s
	}

	s := setup()
	s.commits("a", "notes.md")
	s.wait(5)
	s.as("b")
	s.note("Chat b: its own note.") // and goes on working
	s.as("a")
	if got := request(s.stop()); !strings.Contains(got, "without knowledge of commit "+s.id()) {
		t.Fatalf("a stops before b: want a to be asked about its commit, got %q", got)
	}
	s.as("b")
	s.want("b has nothing to do with it", silent, silent)

	s = setup()
	s.commits("b", "notes.md")
	s.wait(5)
	s.note("Chat b: its own commit.")
	s.as("a")
	s.want("a stops before b, which covered its own commit", silent, silent)
	s.as("c")
	s.wantStart("a new chat before b stops", "checks clean", "knowledge")
	s.as("b")
	s.want("b", silent, silent)

	s = setup()
	s.as("b")
	s.note("Chat b: what it is about to commit.")
	s.wait(5)
	s.commits("b", "notes.md")
	s.wait(5)
	s.as("a")
	s.note("Chat a: something else.")
	s.want("b wrote it down before its commit", silent, silent)
	s.as("b")
	s.want("b", silent, silent)
}

// Esc ends a turn without a Stop.
func TestAnInterruptedChatCoveredItsWork(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	s.commits("a", "notes.md")
	s.wait(1)
	s.note("Chat a: the notes.")
	s.wait(1)
	s.as("b")
	s.wantStart("after Esc and /clear", "checks clean", "commit")
	s.want("the new chat", silent, silent)
}

func TestTheUserWritesTheHandoff(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	s.commits("a", "notes.md")
	s.wait(10)
	s.byHand("What I want next.")
	s.want("nothing tells what the user knows", silent, silent)
}

// Compacting starts a session in the middle of a chat.
func TestWorkIsNotForgottenAtACompaction(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	s.commits("a", "notes.md")
	s.wait(5)
	s.as("b")
	s.note("Chat b: its own note.")
	s.as("a")
	s.wantStart("compaction", "without knowledge of commit "+s.id(), "checks clean")
	s.want("a stops", true, false)
	s.want("asked once", silent, silent)
}

// A chat that was asked about its commit and left HANDOFF.md as it is, has
// judged that.
func TestAnAnsweredRequestIsNotRepeated(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	s.commits("a", "notes.md")
	s.want("asked", true, false)
	s.wait(5)
	s.as("b")
	s.note("Chat b: its own note.")
	s.want("b", silent, silent)
	s.as("a")
	s.want("a", silent, silent)
	s.as("c")
	s.wantStart("a new chat", "checks clean", "commit")
}

// Claude Code writes a call to the transcript before it runs, and its result
// after. A hook of another chat can come in between.
func TestACommitWhoseCallStillRuns(t *testing.T) {
	s := newSession(t, open)
	s.as("a")
	s.stop()
	s.line("assistant", s.env.Now, `{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./... && git commit -m work && git push"}}`)
	if err := os.Chtimes(s.in.TranscriptPath, s.now(), s.now()); err != nil {
		t.Fatal(err)
	}
	s.wait(4)
	s.commit("notes.md")
	s.wait(1)
	s.as("b")
	s.note("Chat b: its own note.")
	s.want("b", silent, silent)
	s.as("c")
	s.wantStart("a new chat", "without knowledge of commit "+s.id(), "checks clean")
}

func TestAFileEditedAgainAfterItsCommitIsNewWork(t *testing.T) {
	s := newSession(t, empty)
	s.stop()
	s.wait(1)
	s.edit("new.md")
	s.wait(1)
	s.commit("new.md")
	s.wait(1)
	s.edit("new.md")
	s.want("too early to ask", silent, silent)
	s.wait(20)
	s.want("23 minutes after the reset", true, false)
}

// Going to another branch and back writes the files again.
func TestClosingCommitThatIsMergedIsNotNewWork(t *testing.T) {
	for _, text := range []string{empty, coding(empty)} {
		s := newSession(t, open)
		s.checkout("feature")
		s.edit("one.md")
		s.stop()
		s.wait(5)
		s.handoff(text)
		s.want("reset", silent, silent)
		s.wait(1)
		s.commit("one.md")
		delete(s.changed, "one.md")
		s.wait(1)
		s.checkout("main")
		s.move("merge feature: Fast-forward", "one.md")
		if err := os.Chtimes(filepath.Join(s.root, "one.md"), s.now(), s.now()); err != nil {
			t.Fatal(err)
		}
		s.want("committed and merged in one turn", silent, silent)
		s.wait(60)
		s.want("an hour later", silent, silent)
		s.wantStart("the next session", "checks clean", "commit")
	}
}
