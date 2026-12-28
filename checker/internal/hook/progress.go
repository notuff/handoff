package hook

import (
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/notuff/handoff/checker/internal/check"
)

// quiet is how old HANDOFF.md, and the last request about it, must be before
// the Stop hook asks about uncommitted work. It is also how long commits
// after a reset of HANDOFF.md are taken to belong to the closed task.
const quiet = 20 * time.Minute

// Progress is what the hooks remember to tell whether work happened that
// HANDOFF.md does not cover yet, and what they already asked for. The first
// group describes the moment HANDOFF.md last changed, the Asked fields the
// last request, or the last look that found nothing to ask about.
type Progress struct {
	Handoff string `json:"handoff"` // hash of HANDOFF.md
	Since   int64  `json:"since"`   // when that version was first seen, Unix time
	Log     int64  `json:"log"`     // size of git's reflog, -1 without one
	Head    string `json:"head"`    // commit id
	Branch  string `json:"branch"`
	Work    string `json:"work"` // mark of the uncommitted files

	AskedAt   int64  `json:"asked_at"`
	AskedLog  int64  `json:"asked_log"`
	AskedHead string `json:"asked_head"`
	AskedWork string `json:"asked_work"`

	Closed string `json:"closed"` // task for which closing was asked

	Loose []looseCommit `json:"loose,omitempty"`
	Told  []toldChat    `json:"told,omitempty"`
}

// looseCommit is a commit that HANDOFF.md does not cover although the file
// changed after it (see leftOpen).
type looseCommit struct {
	ID    string `json:"id"`
	At    int64  `json:"at"`  // when it was made, Unix time
	Log   int64  `json:"log"` // size of the reflog with it
	By    string `json:"by"`  // chat that made it, "" when any chat may be asked about it
	Asked bool   `json:"asked"`
}

// toldChat is how far in the reflog SessionStart told a chat about commits.
type toldChat struct {
	ID  string `json:"id"`
	Log int64  `json:"log"`
}

func (pr *Progress) tell(chat string, log int64) {
	if chat == "" || log < 0 {
		return
	}
	told := slices.DeleteFunc(slices.Clone(pr.Told), func(t toldChat) bool { return t.ID == chat })
	told = append(told, toldChat{chat, log})
	pr.Told = told[max(len(told)-maxChats, 0):]
}

func (pr *Progress) toldTo(chat string) int64 {
	for _, t := range pr.Told {
		if t.ID == chat && chat != "" {
			return t.Log
		}
	}
	return -1
}

// cover records that HANDOFF.md covers everything up to now.
func (pr *Progress) cover(g gitSnap) {
	pr.Log, pr.Head, pr.Branch, pr.Work = g.log, g.head, g.branch, g.work
	pr.AskedLog, pr.AskedHead, pr.AskedWork = g.log, g.head, g.work
}

// follow returns the progress for this run: that of the last run, or a fresh
// start when HANDOFF.md changed since.
func follow(env Env, p *check.Project, in Input, prev *Progress, handoff string, g gitSnap) Progress {
	if prev == nil || prev.Handoff != handoff {
		pr := Progress{Handoff: handoff, Since: env.Now.Unix()}
		pr.cover(g)
		if prev != nil {
			pr.Closed, pr.Told = prev.Closed, prev.Told
			pr.Loose = leftOpen(env, in, prev, g)
		}
		if !p.WorkingFilled() {
			pr.fromReset(env, prev, g)
			// What came after the reset is not loose but new.
			pr.Loose = slices.DeleteFunc(pr.Loose, func(c looseCommit) bool { return c.Log > pr.Log })
		}
		return pr
	}
	pr := *prev
	switch {
	case g.log < 0 && g.branch != pr.Branch:
		// Without a reflog a switch of branches looks like a new commit.
		pr.Head, pr.AskedHead, pr.Branch = g.head, g.head, g.branch
	case g.log >= 0 && (pr.Log < 0 || g.log < pr.AskedLog):
		// The reflog is new, or git expired old entries: start over.
		pr.Log, pr.AskedLog, pr.Told, pr.Loose = g.log, g.log, nil, nil
	}
	return pr
}

// fromReset takes the time at which HANDOFF.md was reset, not that of this
// first Stop after it: the same turn can hold work on a new task.
func (pr *Progress) fromReset(env Env, prev *Progress, g gitSnap) {
	fi, err := os.Stat(filepath.Join(env.Root, check.HandoffFile))
	if err != nil || env.Now.Sub(fi.ModTime()) > 24*time.Hour {
		return
	}
	pr.Since = min(pr.Since, fi.ModTime().Unix())
	if g.log >= 0 {
		from := int64(0)
		if prev != nil {
			from = min(max(prev.Log, 0), g.log)
		}
		pr.Log = from
		for _, e := range readReflog(g.logPath, from) {
			if e.at <= pr.Since {
				pr.Log = e.end
			}
		}
	}
	pr.Work = "" // the mark at the reset is not known
	if !newWork(env, *pr, g) {
		pr.cover(g)
		return
	}
	pr.AskedLog, pr.AskedWork = pr.Log, ""
}

// leftOpen returns the commits that a change of HANDOFF.md leaves uncovered:
//
//   - Git changed the file, with a checkout or a pull. It then covers the
//     commits up to the last one that holds the file.
//   - A chat changed it that did not make the commit and was not told about it
//     (see unknownTo).
//
// A commit that was asked about before counts as covered: whoever was asked
// has judged it.
func leftOpen(env Env, in Input, prev *Progress, g gitSnap) []looseCommit {
	fi, err := os.Stat(filepath.Join(env.Root, check.HandoffFile))
	if err != nil || g.log < 0 || prev.Log < 0 || g.log < prev.Log {
		return nil
	}
	entries := readReflog(g.logPath, prev.Log)
	open := slices.Clone(prev.Loose)
	for _, e := range entries {
		if e.amends != "" {
			open = slices.DeleteFunc(open, func(c looseCommit) bool { return c.ID == e.amends })
		}
		if e.kind == commitEntry {
			open = append(open, looseCommit{ID: e.id, At: e.at, Log: e.end, Asked: e.end <= prev.AskedLog})
		}
	}
	if len(open) == 0 {
		return nil
	}
	var ids []string
	first := open[0].At
	for _, c := range open {
		ids = append(ids, c.ID)
		first = min(first, c.At)
	}
	commits, ok := env.Git.CommitFiles(ids...)
	if !ok {
		return nil
	}
	files := map[string]check.Commit{}
	for _, c := range commits {
		files[c.ID] = c
	}
	holds := int64(0) // where in the reflog the last commit with the file is
	for _, c := range open {
		if slices.Contains(files[c.ID].Files, check.HandoffFile) {
			holds = c.Log
		}
	}
	byGit := slices.ContainsFunc(entries, func(e logEntry) bool { return e.kind == moveEntry && e.end > holds }) &&
		env.Git.Tracked(check.HandoffFile) && !slices.Contains(env.Git.Changed(), check.HandoffFile)
	open = slices.DeleteFunc(open, func(c looseCommit) bool {
		return c.Asked || !isWork(files[c.ID]) || byGit && c.Log <= holds
	})
	if byGit || len(open) == 0 {
		return open
	}
	if in.TranscriptPath == "" {
		return nil
	}
	chats := readChats(filepath.Dir(in.TranscriptPath), first)
	var left []looseCommit
	for _, c := range open {
		if c.By = unknownTo(chats, c, fi.ModTime().Unix(), prev.toldTo); c.By != "" {
			left = append(left, c)
		}
	}
	return left
}

// due says what work to ask an update for, "" for none, and records the
// request. A request that may not be made now (canAsk is false) is not
// recorded, so that it comes at a later Stop.
//
//   - New commits are asked about once.
//   - Uncommitted files are asked about when they changed since the last
//     request and that request, like HANDOFF.md, is older than quiet. Only
//     the coding profile knows them (see snapGit).
//   - Right after a reset of HANDOFF.md, work mostly belongs to the closed
//     task. Work on files that changed after the reset does not, but nothing
//     is asked until the reset is older than quiet.
//   - Commits that a change of HANDOFF.md left open are asked about once: of
//     the chat that made them, or of one that SessionStart told about them.
func due(env Env, p *check.Project, in Input, pr *Progress, g gitSnap, canAsk bool) string {
	now, wait := env.Now.Unix(), int64(quiet/time.Second)
	if !p.WorkingFilled() && now-pr.Since < wait {
		if !newWork(env, *pr, g) {
			pr.cover(g)
		}
		return ""
	}
	if !canAsk {
		return ""
	}
	var what []string
	switch {
	case madeCommits(env, g, pr.AskedLog, pr.AskedHead):
		what = append(what, "new commits were made since HANDOFF.md last changed")
	case g.work != "" && g.work != pr.Work && g.work != pr.AskedWork && now-max(pr.Since, pr.AskedAt) >= wait:
		what = append(what, "files were changed since HANDOFF.md last changed")
	}
	if len(what) > 0 {
		pr.AskedAt, pr.AskedWork = now, g.work
	}
	pr.AskedLog, pr.AskedHead = g.log, g.head
	var ask []looseCommit
	loose := slices.Clone(pr.Loose)
	for i, c := range loose {
		if !c.Asked && (c.By == "" || c.By == in.SessionID || pr.toldTo(in.SessionID) >= c.Log) {
			ask = append(ask, c)
			loose[i].Asked = true
		}
	}
	if len(ask) > 0 {
		pr.Loose = loose
		what = append(what, unaware("HANDOFF.md", ask))
	}
	return strings.Join(what, ", and ")
}

// unaware says that file does not cover the commits.
func unaware(file string, commits []looseCommit) string {
	var ids []string
	for _, c := range commits {
		ids = append(ids, c.ID[:min(7, len(c.ID))])
	}
	if n := len(ids); n > 5 {
		ids = append(ids[:5], fmt.Sprintf("%d more", n-5))
	}
	return file + " last changed without knowledge of commit " + strings.Join(ids, ", ")
}

// uncovered says what happened that HANDOFF.md, called "it", does not cover,
// "" for nothing.
func uncovered(env Env, pr Progress, g gitSnap) string {
	var what []string
	if madeCommits(env, g, pr.Log, pr.Head) {
		what = append(what, "new commits were made")
	}
	if g.work != "" && g.work != pr.Work {
		what = append(what, "files were changed")
	}
	text := strings.Join(what, " and ")
	if text != "" {
		text += " since it last changed"
	}
	if len(pr.Loose) > 0 {
		if text != "" {
			text += ", and "
		}
		text += unaware("it", pr.Loose)
	}
	return text
}

// newWork reports whether the work since HANDOFF.md last changed holds a file
// that changed later than that. The commit that closes a task holds only
// older ones.
func newWork(env Env, pr Progress, g gitSnap) bool {
	found := false
	look := func(path string, until int64) {
		if check.OwnFile(path) {
			return
		}
		walk(filepath.Join(env.Root, filepath.FromSlash(path)), maxFiles, func(fi fs.FileInfo) {
			found = found || fi != nil && fi.ModTime().Unix() > pr.Since && fi.ModTime().Unix() <= until
		})
	}
	const always = math.MaxInt64
	if revs, _ := newCommits(g, pr.Log, pr.Head); len(revs) > 0 {
		// Going to another commit writes files again. After that, only a time
		// from before the file's own commit tells when it was edited.
		made, limit := map[string]int64{}, map[string]int64{}
		if g.log >= 0 {
			for _, e := range readReflog(g.logPath, pr.Log) {
				if e.kind == commitEntry {
					made[e.id] = e.at
				} else {
					maps.Copy(limit, made)
				}
			}
		}
		commits, _ := env.Git.CommitFiles(revs...)
		for _, c := range commits {
			until, ok := limit[c.ID]
			if !ok {
				until = always
			}
			for _, path := range c.Files {
				look(path, until)
			}
		}
	}
	if g.work != "" && g.work != pr.Work {
		for _, path := range env.Git.Changed() {
			look(path, always)
		}
	}
	return found
}

// madeCommits reports whether commits were made here since the reflog had
// the given size, or without a reflog since HEAD was at head. Moving to
// another branch, pulling and resetting make no commits. Commits that only
// touch the handoff's own files do not count.
func madeCommits(env Env, g gitSnap, size int64, head string) bool {
	revs, merged := newCommits(g, size, head)
	if merged || len(revs) == 0 {
		return merged
	}
	commits, ok := env.Git.CommitFiles(revs...)
	return !ok || slices.ContainsFunc(commits, isWork)
}

// isWork reports whether a commit touches more than the handoff's own files.
func isWork(c check.Commit) bool {
	return slices.ContainsFunc(c.Files, func(f string) bool { return !check.OwnFile(f) })
}

// newCommits returns the commits that madeCommits looks at, and whether a
// merge is among them. A fast-forward to a commit that was made here, such as
// merging a local branch whose commits were already asked about, is no merge:
// it brings nothing new.
func newCommits(g gitSnap, size int64, head string) (revs []string, merged bool) {
	switch {
	case g.log >= 0:
		made := map[string]bool{}
		for _, e := range readReflog(g.logPath, max(size-reflogLookBack, 0)) {
			if e.kind == commitEntry {
				made[e.id] = true
			}
			if e.end <= size {
				continue
			}
			if e.kind == commitEntry {
				revs = append(revs, e.id)
			}
			merged = merged || e.kind == mergeEntry && !(e.ff && made[e.id])
		}
		return revs, merged
	case g.head == head || g.head == "":
		return nil, false
	case head == "":
		return []string{g.head}, false
	}
	return []string{head + ".." + g.head}, false
}

const (
	moveEntry   = iota // HEAD moved to a commit that exists: checkout, pull, reset, rebase
	commitEntry        // a new commit
	mergeEntry
)

// reflogLookBack is how much of the reflog before the new part newCommits
// reads to find the commits made here.
const reflogLookBack = 256 << 10

// logEntry is a line in git's reflog.
type logEntry struct {
	kind   int
	ff     bool   // a merge that was a fast-forward
	id     string // the commit HEAD moved to
	amends string // the commit it replaces, "" for none
	at     int64  // Unix time
	end    int64  // size of the reflog with this line
}

// readReflog returns what happened after offset from.
func readReflog(path string, from int64) (entries []logEntry) {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil
	}
	data, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	for _, ln := range strings.SplitAfter(string(data), "\n") {
		from += int64(len(ln))
		// <old id> <new id> <name> <email> <time> <zone> TAB <action>: <text>
		ids, action, ok := strings.Cut(ln, "\t")
		f := strings.Fields(ids)
		if !ok || len(f) < 4 {
			continue
		}
		e := logEntry{id: f[1], end: from}
		e.at, _ = strconv.ParseInt(f[len(f)-2], 10, 64)
		switch word, _, _ := strings.Cut(action, ":"); {
		case word == "commit (merge)", strings.HasPrefix(word, "merge"):
			e.kind = mergeEntry
			e.ff = strings.Contains(action, ": Fast-forward")
		case strings.HasPrefix(word, "commit"), word == "cherry-pick", word == "revert", word == "am":
			e.kind = commitEntry
			if word == "commit (amend)" {
				e.amends = f[0]
			}
		}
		entries = append(entries, e)
	}
	return entries
}

// workMark is a hash that changes whenever an uncommitted file under root
// changes, "" when there is none. The handoff's own files do not count.
func workMark(root, state string) string {
	var b strings.Builder
	for _, path := range check.ChangedPaths(state) {
		if check.OwnFile(path) {
			continue
		}
		b.WriteString(path)
		stamp(&b, filepath.Join(root, filepath.FromSlash(path)))
	}
	if b.Len() == 0 {
		return ""
	}
	return hash([]byte(b.String()))
}

// stamp writes the size and time of a file. Git lists a new folder without
// its files, so for a folder it covers the files in it, up to a limit.
func stamp(b *strings.Builder, path string) {
	walk(path, maxFiles, func(fi fs.FileInfo) {
		if fi == nil {
			b.WriteString(":gone")
			return
		}
		fmt.Fprintf(b, ":%d:%d", fi.Size(), fi.ModTime().UnixNano())
	})
}

// maxFiles is how many files of a new folder the hooks look at.
var maxFiles = 5000

// walk visits path, or the files in it when it is a folder: at most limit of
// them, nil for one that is gone. Each folder gets a fair share of the limit,
// so that a big one, such as node_modules, does not hide its neighbours. It
// returns what is left of the limit.
func walk(path string, limit int, visit func(fs.FileInfo)) int {
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		visit(fi)
		return limit - 1
	}
	return walkDir(path, limit-1, visit)
}

func walkDir(path string, limit int, visit func(fs.FileInfo)) int {
	entries, _ := os.ReadDir(path)
	var dirs []string
	for _, e := range entries {
		switch {
		case e.IsDir() && e.Name() != ".git":
			dirs = append(dirs, filepath.Join(path, e.Name()))
		case !e.IsDir() && limit > 0:
			if fi, err := e.Info(); err == nil {
				visit(fi)
			}
			limit--
		}
	}
	for i, dir := range dirs {
		if share := limit / (len(dirs) - i); share > 0 {
			limit -= share - walkDir(dir, share-1, visit)
		}
	}
	return limit
}

// taskKey identifies the task and its items, so that closing is not asked
// for again when only another section changed.
func taskKey(p *check.Project) string {
	var b strings.Builder
	for _, name := range []string{"Working on", "Open"} {
		if s := p.Handoff.Section(name); s != nil {
			for _, ln := range s.Content() {
				b.WriteString(ln.Text + "\n")
			}
		}
	}
	return hash([]byte(b.String()))
}
