package hook

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/notuff/handoff/checker/internal/check"
)

var start = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

// repo is a git repository made of the files the hooks read in .git, with a
// State in the shape of `git status --porcelain=v2 --branch`.
type repo struct {
	check.NoGit
	t        *testing.T
	root     string
	branch   string
	heads    map[string]string   // branch -> commit
	files    map[string][]string // commit -> files it changed
	changed  map[string]bool     // uncommitted files
	tracked  bool                // git tracks HANDOFF.md
	clock    *time.Time          // for the reflog and for edited files
	noLog    bool                // core.logAllRefUpdates is off
	reftable bool                // the repository uses git's reftable format
}

func newRepo(t *testing.T, root string) *repo {
	r := &repo{t: t, root: root, branch: "main", heads: map[string]string{}, files: map[string][]string{}, changed: map[string]bool{}}
	r.commit("start.txt")
	return r
}

func (r *repo) put(name, text string) {
	r.t.Helper()
	path := filepath.Join(r.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) log(from, to, action string) {
	if r.reftable {
		// The files in .git say nothing about HEAD, and nothing changes in
		// them but the tables.
		r.put(".git/HEAD", "ref: refs/heads/.invalid\n")
		for _, d := range []string{"logs", "refs"} {
			os.RemoveAll(filepath.Join(r.root, ".git", d))
		}
		r.put(".git/refs/heads", "this repository uses the reftable format\n")
		return
	}
	r.put(".git/HEAD", "ref: refs/heads/"+r.branch+"\n")
	r.put(".git/refs/heads/"+r.branch, to+"\n")
	if r.noLog {
		os.RemoveAll(filepath.Join(r.root, ".git", "logs"))
		return
	}
	old, _ := os.ReadFile(filepath.Join(r.root, ".git", "logs", "HEAD"))
	r.put(".git/logs/HEAD", string(old)+from+" "+to+fmt.Sprintf(" T de Vries <t@example.invalid> %d +0100\t%s\n", r.now().Unix(), action))
}

func (r *repo) now() time.Time {
	if r.clock == nil {
		return start
	}
	return *r.clock
}

// move adds a commit with the given reflog action.
func (r *repo) move(action string, files ...string) {
	from := r.heads[r.branch]
	to := fmt.Sprintf("%07x%033d", len(r.files)+1, 0)
	r.heads[r.branch] = to
	r.files[to] = files
	r.changed = map[string]bool{}
	r.log(from, to, action)
}

func (r *repo) commit(files ...string) { r.move("commit: work", files...) }

// fastForward merges branch into the checked-out one, which has no commits of
// its own.
func (r *repo) fastForward(branch string) {
	from, to := r.heads[r.branch], r.heads[branch]
	r.heads[r.branch] = to
	r.log(from, to, "merge "+branch+": Fast-forward")
}

func (r *repo) checkout(branch string) {
	from, old := r.heads[r.branch], r.branch
	if _, ok := r.heads[branch]; !ok {
		r.heads[branch] = from
	}
	r.branch = branch
	r.log(from, r.heads[branch], "checkout: moving from "+old+" to "+branch)
}

// edit adds a line to a file and leaves it uncommitted.
func (r *repo) edit(name string) {
	old, _ := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(name)))
	r.put(name, string(old)+"more\n")
	if err := os.Chtimes(filepath.Join(r.root, filepath.FromSlash(name)), r.now(), r.now()); err != nil {
		r.t.Fatal(err)
	}
	r.changed[name] = true
}

func (r *repo) Tracked(name string) bool { return r.tracked && name == check.HandoffFile }

func (r *repo) Changed() []string { return check.ChangedPaths(r.State()) }

func (r *repo) IsRepo() bool { return true }

func (r *repo) State() string {
	s := "# branch.oid " + r.heads[r.branch] + "\n# branch.head " + r.branch + "\n"
	var names []string
	for n := range r.changed {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if strings.HasSuffix(n, "/") {
			s += "? " + n + "\n"
		} else {
			s += "1 .M N... 100644 100644 100644 0 0 " + n + "\n"
		}
	}
	return s
}

func (r *repo) CommitFiles(revs ...string) ([]check.Commit, bool) {
	var out []check.Commit
	for _, rev := range revs {
		if i := strings.Index(rev, ".."); i >= 0 {
			rev = rev[i+2:]
		}
		out = append(out, check.Commit{ID: rev, Files: r.files[rev]})
	}
	return out, true
}

// session is a project in a repo, with a clock the test moves.
type session struct {
	*testing.T
	*repo
	env Env
	in  Input
}

func newSession(t *testing.T, handoffText string) *session {
	env := setup(t, handoffText)
	r := newRepo(t, env.Root)
	env.Git = r
	s := &session{T: t, repo: r, env: env}
	r.clock = &s.env.Now
	return s
}

func coding(text string) string {
	return strings.Replace(text, "**Profile:** general", "**Profile:** coding", 1)
}

func (s *session) wait(minutes int) { s.env.Now = s.env.Now.Add(time.Duration(minutes) * time.Minute) }

func (s *session) handoff(text string) { write(s.T, s.env.Root, "HANDOFF.md", text) }

func (s *session) stop() map[string]any {
	s.Helper()
	out, err := Stop(s.env, s.in)
	if err != nil {
		s.Fatal(err)
	}
	return decode(s.T, out)
}

// request is what a Stop asks Claude to do besides fixing errors. It must not
// look like an error to the user, so it is no "block" decision.
func request(m map[string]any) string {
	out, _ := m["hookSpecificOutput"].(map[string]any)
	if out["hookEventName"] != "Stop" || m["decision"] != nil {
		return ""
	}
	text, _ := out["additionalContext"].(string)
	return text
}

// want runs a normal Stop and checks which requests it makes.
func (s *session) want(when string, update, done bool) {
	s.Helper()
	m := s.stop()
	gotUpdate := strings.Contains(request(m), "Update HANDOFF.md")
	gotDone := strings.Contains(request(m), "/handoff:done")
	if gotUpdate != update || gotDone != done {
		s.Fatalf("%s: want update=%v done=%v, got %v", when, update, done, m)
	}
	if !update && !done && m != nil {
		s.Fatalf("%s: want silence, got %v", when, m)
	}
}

func (s *session) sessionStart() string {
	s.Helper()
	out, err := SessionStart(s.env, s.in)
	if err != nil {
		s.Fatal(err)
	}
	if out == nil {
		return ""
	}
	return decode(s.T, out)["hookSpecificOutput"].(map[string]any)["additionalContext"].(string)
}

const (
	task   = "Write the notes."
	fact   = "- A fact."
	trap   = "- A trap."
	silent = false
)

var (
	open   = handoff(task, fact, trap)
	ticked = strings.Replace(open, "- [ ] Draft.", "- [x] Draft.", 1)
	empty  = strings.Replace(handoff("<the task>", "- <notes>", "- <traps>"), "- [ ] Draft.", "- [ ] <next step>", 1)
)

func TestUpdateIsAskedOncePerCommit(t *testing.T) {
	for _, text := range []string{open, coding(open)} {
		s := newSession(t, text)
		s.want("first run only records the state", silent, silent)
		s.commit("notes.md")
		s.want("new commit", true, false)
		s.want("nothing new", silent, silent)
		s.commit("notes.md")
		s.want("next commit", true, false)
		s.handoff(text + "\nMore.\n")
		s.want("handoff updated", silent, silent)
	}
}

func TestNoUpdateRequestWhenHandoffChangesWithTheCommit(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	s.handoff(open + "\nMore.\n")
	s.want("both in one turn", silent, silent)
}

// The request must not get lost when Claude is already continuing because of
// a Stop hook, even when nothing changes after that.
func TestHeldBackUpdateRequestComesAtTheNextStop(t *testing.T) {
	s := newSession(t, coding(open))
	s.stop()
	s.commit("notes.md")
	if m := stop(t, s.env, true); m != nil {
		t.Fatalf("already continuing: want silence, got %v", m)
	}
	s.want("next normal stop, nothing changed", true, false)
}

func TestLastBoxTickedWhileContinuingStillCloses(t *testing.T) {
	s := newSession(t, coding(open))
	s.stop()
	s.commit("notes.md")
	s.want("new commit", true, false)
	s.handoff(coding(ticked))
	if m := stop(t, s.env, true); m != nil {
		t.Fatalf("already continuing: want silence, got %v", m)
	}
	s.want("next normal stop", false, true)
}

func TestUncommittedWorkIsAskedAboutEveryTwentyMinutes(t *testing.T) {
	s := newSession(t, coding(open))
	s.stop()
	s.wait(1)
	s.edit("notes.md")
	s.want("handoff is one minute old", silent, silent)
	s.wait(20)
	s.want("21 minutes, files changed", true, false)
	s.wait(5)
	s.edit("notes.md")
	s.want("asked five minutes ago", silent, silent)
	s.wait(20)
	s.want("the same file changed again since", true, false)
	s.wait(60)
	s.want("an hour later, no new work", silent, silent)
	s.edit("notes.md")
	s.handoff(coding(open) + "\nMore.\n")
	s.want("handoff updated", silent, silent)
	s.wait(60)
	s.want("handoff covers all the work", silent, silent)
}

func TestNewFilesInANewFolderCountAsWork(t *testing.T) {
	s := newSession(t, coding(open))
	s.put("new/a.txt", "a\n")
	s.changed["new/"] = true // git lists an untracked folder, not its files
	s.stop()
	s.wait(30)
	s.want("nothing new", silent, silent)
	s.put("new/deep/b.txt", "b\n")
	s.want("a file deeper in the folder", true, false)
}

// Other profiles ask about commits only, also where the hook has to start git.
func TestUncommittedWorkIsAskedAboutOnlyForCoding(t *testing.T) {
	for _, reftable := range []bool{false, true} {
		s := newSession(t, open)
		s.reftable = reftable
		s.commit("notes.md")
		s.stop()
		s.wait(30)
		s.edit("notes.md")
		s.want("changed file in a general project", silent, silent)
	}
}

func TestSwitchingBranchesIsNotWork(t *testing.T) {
	for _, text := range []string{open, coding(open)} {
		for _, kind := range []string{"", "no reflog", "reftable"} {
			s := newSession(t, text)
			s.checkout("other")
			s.commit("notes.md")
			s.noLog, s.reftable = kind == "no reflog", kind == "reftable"
			s.checkout("main")
			s.stop()
			s.checkout("other")
			s.want("only a checkout", silent, silent)
			s.commit("notes.md")
			s.want("a commit on that branch", true, false)
			s.checkout("main")
			s.want("back again", silent, silent)
		}
	}
}

func TestBranchAndCommitInOneTurnIsWork(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.checkout("feature")
	s.commit("notes.md")
	s.checkout("main")
	s.want("commit on a branch, then back", true, false)
}

func TestPulledCommitsAreNotWork(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.move("pull: Fast-forward", "notes.md")
	s.want("a pull", silent, silent)
	s.move("reset: moving to HEAD~1", "notes.md")
	s.want("a reset", silent, silent)
	s.move("merge feature: Fast-forward")
	s.want("a merge", true, false)
}

// Merging a local branch whose commits were asked about brings nothing new.
func TestFastForwardToCommitsMadeHereIsNotWork(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.checkout("feature")
	s.commit("notes.md")
	s.want("commit on feature", true, false)
	s.handoff(strings.Replace(open, task, task+" The notes are on feature.", 1))
	s.stop()
	s.checkout("main")
	s.fastForward("feature")
	s.want("fast-forward to it on main", silent, silent)
}

func TestCommitOfOnlyTheHandoffIsNotWork(t *testing.T) {
	for _, text := range []string{open, coding(open)} {
		s := newSession(t, text)
		s.stop()
		s.handoff(text + "\nMore.\n")
		s.changed["HANDOFF.md"] = true
		s.want("handoff updated", silent, silent)
		s.commit("HANDOFF.md", "CLAUDE.md")
		s.want("commit of the handoff's own files", silent, silent)
		s.commit("HANDOFF.md", "notes.md")
		s.want("commit with other files too", true, false)
	}
}

func TestTheHandoffItselfIsNotUncommittedWork(t *testing.T) {
	s := newSession(t, coding(open))
	s.stop()
	s.wait(30)
	s.changed["CLAUDE.md"] = true
	s.want("only CLAUDE.md changed", silent, silent)
}

func TestClosingCommitAfterDoneIsNotNewWork(t *testing.T) {
	s := newSession(t, coding(open))
	s.edit("notes.md")
	s.stop()
	s.handoff(coding(empty)) // what /handoff:done leaves
	s.want("reset", silent, silent)
	s.wait(2)
	s.commit("notes.md")
	s.want("the closed task is committed", silent, silent)
	s.wait(60)
	s.want("an hour later, no new work", silent, silent)
	s.commit("other.md")
	s.want("new work without a task in the handoff", true, false)
}

func TestSessionStartSaysTheHandoffIsBehind(t *testing.T) {
	s := newSession(t, coding(open))
	if ctx := s.sessionStart(); !strings.Contains(ctx, "checks clean") || strings.Contains(ctx, "behind") {
		t.Fatalf("up to date: got %q", ctx)
	}
	s.commit("notes.md") // and the session dies before its Stop hook runs
	ctx := s.sessionStart()
	if !strings.Contains(ctx, "may be behind: new commits were made since") || strings.Contains(ctx, "checks clean") {
		t.Fatalf("a commit it does not cover: got %q", ctx)
	}
	s.edit("notes.md")
	if ctx := s.sessionStart(); !strings.Contains(ctx, "new commits were made and files were changed since") {
		t.Fatalf("commit and changed files: got %q", ctx)
	}
	s.want("the first stop makes sure it is updated", true, false)
	s.handoff(coding(open) + "\nMore.\n")
	if ctx := s.sessionStart(); strings.Contains(ctx, "behind") {
		t.Fatalf("handoff updated: got %q", ctx)
	}
}

func TestSessionStartPointsAtWorkWithoutATask(t *testing.T) {
	s := newSession(t, empty)
	s.sessionStart()
	s.commit("notes.md")
	if ctx := s.sessionStart(); !strings.Contains(ctx, "names no open task, but new commits were made") {
		t.Fatalf("empty handoff, new commit: got %q", ctx)
	}
}

func TestUpdateRequestJoinsAFindingBlock(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	write(t, s.env.Root, "CLAUDE.md", "# P\n") // C001, a warning
	if got := request(s.stop()); !strings.Contains(got, "Update HANDOFF.md") || !strings.Contains(got, "C001") {
		t.Fatalf("want one message with the request and C001, got %q", got)
	}

	s.commit("notes.md")
	write(t, s.env.Root, ".handoff.toml", "max_lines = many\n") // C002, an error
	m := s.stop()
	reason, _ := m["reason"].(string)
	if m["decision"] != "block" || !strings.Contains(reason, "Update HANDOFF.md") || !strings.Contains(reason, "C002") {
		t.Fatalf("want one block with the request and C002, got %v", m)
	}
}

func TestUpdateRequestIsNotHiddenFromTheUser(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	if got := request(s.stop()); strings.Contains(got, "need not mention") || !strings.Contains(got, "Tell the user") {
		t.Fatalf("the user must hear about the edit: %q", got)
	}
}

func TestAutoOffAsksNothing(t *testing.T) {
	s := newSession(t, ticked)
	write(t, s.env.Root, ".handoff.toml", "auto = false\n")
	s.want("all ticked", silent, silent)
	s.commit("notes.md")
	s.want("new commit", silent, silent)
}

func TestStopModeSetting(t *testing.T) {
	bad := handoff("", fact, trap) // H007, an error
	for _, c := range []struct {
		config string
		flag   Mode
		block  bool
	}{
		{"", "", true},
		{"stop_mode = \"warn\"\n", "", false},
		{"stop_mode = \"block\"\n", "", true},
		{"stop_mode = \"warn\"\n", Block, true}, // the flag wins
	} {
		s := newSession(t, bad)
		s.env.Mode = c.flag
		write(t, s.env.Root, ".handoff.toml", c.config)
		m := s.stop()
		if (m["decision"] == "block") != c.block || (m["systemMessage"] != nil) == c.block {
			t.Errorf("config %q, flag %q: want block=%v, got %v", c.config, c.flag, c.block, m)
		}
	}
	s := newSession(t, ticked)
	s.env.Mode = ""
	write(t, s.env.Root, ".handoff.toml", "stop_mode = \"warn\"\n")
	s.want("warn mode cannot ask Claude for anything", silent, silent)
}

func TestCloseIsAskedOncePerSetOfOpenItems(t *testing.T) {
	s := newSession(t, ticked)
	s.want("every item ticked", false, true)
	s.handoff(strings.Replace(ticked, trap, "- Another trap.", 1))
	s.want("only another section changed", silent, silent)
	s.handoff(strings.Replace(ticked, "- [x] Draft.", "- [x] Draft.\n- [x] Review.", 1))
	s.want("a new item, ticked too", false, true)
}

func TestNoCloseRequestWithoutATask(t *testing.T) {
	s := newSession(t, strings.Replace(empty, "- [ ] <next step>", "- [x] Draft.", 1))
	s.want("Working on is empty", silent, silent)
}

func TestSessionStartOffersToClose(t *testing.T) {
	s := newSession(t, ticked)
	if ctx := s.sessionStart(); !strings.Contains(ctx, "/handoff:done") {
		t.Fatalf("every item ticked: got %q", ctx)
	}
	s.want("SessionStart said it already", silent, silent)
}

func TestSessionStartAsksToInit(t *testing.T) {
	s := newSession(t, "")
	if ctx := s.sessionStart(); !strings.Contains(ctx, "run /handoff:init yourself") {
		t.Fatalf("git project with CLAUDE.md and no HANDOFF.md: got %q", ctx)
	}
	if _, err := os.Stat(filepath.Join(s.env.Root, ".handoff")); err == nil {
		t.Fatal("cache written in a project that does not use handoff yet")
	}
	os.Remove(filepath.Join(s.env.Root, "CLAUDE.md"))
	if ctx := s.sessionStart(); ctx != "" {
		t.Fatalf("no CLAUDE.md: want nothing, got %q", ctx)
	}
}

func TestSessionStartInitAutoOff(t *testing.T) {
	s := newSession(t, "")
	s.env.GlobalConfig = filepath.Join(t.TempDir(), "config.toml")
	write(t, filepath.Dir(s.env.GlobalConfig), "config.toml", "auto = false\n")
	if ctx := s.sessionStart(); ctx != "" {
		t.Fatalf("auto = false: want nothing, got %q", ctx)
	}
	write(t, s.env.Root, ".handoff.toml", "auto = false\n")
	if ctx := s.sessionStart(); !strings.Contains(ctx, "Suggest /handoff:init") {
		t.Fatalf("project uses handoff, auto off: got %q", ctx)
	}
}

func TestCheapHead(t *testing.T) {
	root := t.TempDir()
	dot := filepath.Join(root, ".git")
	if err := os.MkdirAll(filepath.Join(dot, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, file, text, branch, head string }{
		{"unborn branch", "HEAD", "ref: refs/heads/main\n", "main", ""},
		{"packed ref", "packed-refs", "# pack-refs with: peeled\naaa111 refs/heads/main\nbbb222 refs/tags/v1\n", "main", "aaa111"},
		{"loose ref", "refs/heads/main", "ccc333\n", "main", "ccc333"},
		{"detached", "HEAD", "ddd444\n", "", "ddd444"},
	} {
		write(t, dot, filepath.FromSlash(c.file), c.text)
		if branch, head := cheapHead(root); branch != c.branch || head != c.head {
			t.Errorf("%s: got %q, %q", c.name, branch, head)
		}
	}
}

// Another Stop hook, such as a /goal, can keep the agent going for hours.
// Every Stop is then marked as "already continuing", but not because of us.
func TestRequestsComeThroughWhileAnotherHookKeepsClaudeGoing(t *testing.T) {
	s := newSession(t, open)
	s.in = Input{SessionID: "a", StopHookActive: true}
	s.want("nothing new", silent, silent)
	s.commit("notes.md")
	s.want("new commit", true, false)
	s.commit("notes.md")
	s.want("never twice in a row", silent, silent)
	s.want("the held-back request", true, false)
	s.want("nothing new", silent, silent)

	s.commit("notes.md")
	s.want("commit", true, false)
	s.commit("notes.md")
	s.in.SessionID = "b"
	s.want("another chat was not the one we kept going", true, false)
}

func TestNewErrorBlocksWhileAnotherHookKeepsClaudeGoing(t *testing.T) {
	s := newSession(t, open)
	s.in = Input{SessionID: "a", StopHookActive: true}
	s.stop()
	s.handoff(handoff("", fact, trap)) // H007
	if m := s.stop(); m["decision"] != "block" {
		t.Fatalf("new error: got %v", m)
	}
	if m := s.stop(); m != nil {
		t.Fatalf("reported once: got %v", m)
	}
}

// Two sessions can work in one folder. Each must be held back at most once in
// a row, also when the other one is held back in between.
func TestTwoChatsAreNotHeldBackInTurns(t *testing.T) {
	s := newSession(t, open+"- password: "+"Winter2027!x"+"\n")
	for _, id := range []string{"a", "b"} {
		s.in.SessionID = id
		if m := s.stop(); m["decision"] != "block" {
			t.Fatalf("chat %s: want a block for the secret, got %v", id, m)
		}
	}
	s.in.StopHookActive = true
	for _, id := range []string{"a", "b"} {
		s.in.SessionID = id
		if m := s.stop(); m["decision"] == "block" {
			t.Fatalf("chat %s: blocked twice in a row", id)
		}
	}
	s.in.StopHookActive = false
	for _, id := range []string{"a", "b"} {
		s.in.SessionID = id
		if m := s.stop(); m["decision"] != "block" {
			t.Fatalf("chat %s: want a block at a new stop, got %v", id, m)
		}
	}
}

// Another session may have updated HANDOFF.md since this chat last saw it.
func TestRequestsSayToReadTheHandoffAgain(t *testing.T) {
	s := newSession(t, open)
	s.stop()
	s.commit("notes.md")
	update := request(s.stop())
	s.chat("a", 160000)
	for name, text := range map[string]string{"update": update, "offload": request(s.stop())} {
		if !strings.Contains(text, "Read HANDOFF.md again first") {
			t.Errorf("%s: does not say to read the file first: %q", name, text)
		}
	}
}
