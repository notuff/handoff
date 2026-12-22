package hook

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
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
}

// cover records that HANDOFF.md covers everything up to now.
func (pr *Progress) cover(g gitSnap) {
	pr.Log, pr.Head, pr.Branch, pr.Work = g.log, g.head, g.branch, g.work
	pr.AskedLog, pr.AskedHead, pr.AskedWork = g.log, g.head, g.work
}

// follow returns the progress for this run: that of the last run, or a fresh
// start when HANDOFF.md changed since.
func follow(prev *Progress, handoff string, g gitSnap, now time.Time) Progress {
	if prev == nil || prev.Handoff != handoff {
		pr := Progress{Handoff: handoff, Since: now.Unix()}
		pr.cover(g)
		if prev != nil {
			pr.Closed = prev.Closed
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
		pr.Log, pr.AskedLog = g.log, g.log
	}
	return pr
}

// due says what work to ask an update for, "" for none, and records the
// request. A request that may not be made now (canAsk is false) is not
// recorded, so that it comes at a later Stop.
//
//   - New commits are asked about once.
//   - Uncommitted files are asked about when they changed since the last
//     request and that request, like HANDOFF.md, is older than quiet. Only
//     the coding profile knows them (see snapGit).
//   - Right after a reset of HANDOFF.md, work belongs to the closed task.
func due(env Env, p *check.Project, pr *Progress, g gitSnap, canAsk bool) string {
	now, wait := env.Now.Unix(), int64(quiet/time.Second)
	if !p.WorkingFilled() && now-pr.Since < wait {
		pr.cover(g)
		return ""
	}
	if !canAsk {
		return ""
	}
	what := ""
	switch {
	case madeCommits(env, g, pr.AskedLog, pr.AskedHead):
		what = "new commits were made"
	case g.work != "" && g.work != pr.Work && g.work != pr.AskedWork && now-max(pr.Since, pr.AskedAt) >= wait:
		what = "files were changed"
	default:
		pr.AskedLog, pr.AskedHead = g.log, g.head
		return ""
	}
	pr.AskedAt, pr.AskedLog, pr.AskedHead, pr.AskedWork = now, g.log, g.head, g.work
	return what
}

// uncovered says what happened since HANDOFF.md last changed, "" for nothing.
func uncovered(env Env, pr Progress, g gitSnap) string {
	var what []string
	if madeCommits(env, g, pr.Log, pr.Head) {
		what = append(what, "new commits were made")
	}
	if g.work != "" && g.work != pr.Work {
		what = append(what, "files were changed")
	}
	return strings.Join(what, " and ")
}

// madeCommits reports whether commits were made here since the reflog had
// the given size, or without a reflog since HEAD was at head. Moving to
// another branch, pulling and resetting make no commits. Commits that only
// touch the handoff's own files do not count.
func madeCommits(env Env, g gitSnap, size int64, head string) bool {
	var revs []string
	switch {
	case g.log >= 0:
		var merged bool
		if revs, merged = reflogCommits(g.logPath, size); merged {
			return true
		}
	case g.head == head || g.head == "":
	case head == "":
		revs = []string{g.head}
	default:
		revs = []string{head + ".." + g.head}
	}
	if len(revs) == 0 {
		return false
	}
	files, ok := env.Git.CommitFiles(revs...)
	if !ok {
		return true
	}
	for _, f := range files {
		if !check.OwnFile(f) {
			return true
		}
	}
	return false
}

// reflogCommits returns the commits in the reflog after offset from, and
// whether a merge is among them.
func reflogCommits(path string, from int64) (revs []string, merged bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil, false
	}
	data, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	for _, ln := range strings.Split(string(data), "\n") {
		// <old id> <new id> <name> <email> <time> <zone> TAB <action>: <text>
		ids, action, ok := strings.Cut(ln, "\t")
		f := strings.Fields(ids)
		if !ok || len(f) < 2 {
			continue
		}
		switch word, _, _ := strings.Cut(action, ":"); {
		case word == "commit (merge)", strings.HasPrefix(word, "merge"):
			merged = true
		case strings.HasPrefix(word, "commit"), word == "cherry-pick", word == "revert", word == "am":
			revs = append(revs, f[1])
		}
	}
	return revs, merged
}

// workMark is a hash that changes whenever an uncommitted file under root
// changes, "" when there is none. The handoff's own files do not count.
func workMark(root, state string) string {
	var b strings.Builder
	for _, ln := range strings.Split(state, "\n") {
		path := statusPath(ln)
		if path == "" || strings.HasPrefix(path, "../") || check.OwnFile(path) {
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

// statusPath returns the path on a line of `git status --porcelain=v2`, ""
// on a header line.
func statusPath(ln string) string {
	fields := map[byte]int{'1': 9, '2': 10, 'u': 11, '?': 2}
	if ln == "" || fields[ln[0]] == 0 {
		return ""
	}
	f := strings.SplitN(ln, " ", fields[ln[0]])
	if len(f) < fields[ln[0]] {
		return ""
	}
	path, _, _ := strings.Cut(f[len(f)-1], "\t") // a rename: new TAB old
	return strings.Trim(path, `"`)
}

// stamp writes the size and time of a file. Git lists a new folder without
// its files, so for a folder it covers the files in it, up to a limit.
func stamp(b *strings.Builder, path string) {
	left := 1000
	_ = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if left--; left < 0 {
			return fs.SkipAll
		}
		if err != nil {
			b.WriteString(":gone")
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}
		if fi, err := d.Info(); err == nil && !d.IsDir() {
			fmt.Fprintf(b, ":%d:%d", fi.Size(), fi.ModTime().UnixNano())
		}
		return nil
	})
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
