package check

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Git is what the rules need to know about the repository.
type Git interface {
	IsRepo() bool
	BranchExists(name string) bool
	Current() string   // checked-out branch, "" when HEAD is detached
	Changed() []string // paths of uncommitted files in the project
	Tracked(path string) bool
	Ignored(path string) bool
}

// NoGit is used when the project is not a git repository.
type NoGit struct{}

func (NoGit) IsRepo() bool             { return false }
func (NoGit) BranchExists(string) bool { return false }
func (NoGit) Current() string          { return "" }
func (NoGit) Changed() []string        { return nil }
func (NoGit) Tracked(string) bool      { return false }
func (NoGit) Ignored(string) bool      { return false }

// FakeGit is a fixed repository state, used by the fixtures.
type FakeGit struct {
	Branches    []string `json:"branches"`
	CurrentRef  string   `json:"current"`
	StatusList  []string `json:"status"`
	TrackedList []string `json:"tracked"`
	IgnoredList []string `json:"ignored"`
}

func (f *FakeGit) IsRepo() bool                  { return true }
func (f *FakeGit) BranchExists(name string) bool { return contains(f.Branches, name) }
func (f *FakeGit) Current() string               { return f.CurrentRef }
func (f *FakeGit) Tracked(p string) bool         { return contains(f.TrackedList, p) }
func (f *FakeGit) Ignored(p string) bool         { return contains(f.IgnoredList, p) }

// Changed takes the paths from the fixture's `git status --porcelain=v1` lines.
func (f *FakeGit) Changed() []string {
	var out []string
	for _, l := range f.StatusList {
		out = append(out, l[3:])
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// RealGit asks the git command line. Starting git is slow on some PCs, so it
// asks each thing once, and takes what it can from State.
type RealGit struct {
	root    string
	repo    *bool
	state   *string
	refs    []string
	refsOK  bool
	tracked []string
	trackOK bool
}

// NewRealGit returns a Git for the repository at root.
func NewRealGit(root string) *RealGit { return &RealGit{root: root} }

func (g *RealGit) run(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", g.root}, args...)...)
	out, err := cmd.Output()
	return strings.TrimRight(string(out), "\r\n"), err
}

func (g *RealGit) IsRepo() bool {
	if g.state != nil {
		return *g.state != ""
	}
	if g.repo == nil {
		ok := false
		if top, _ := GitDir(g.root); top != "" {
			out, err := g.run("rev-parse", "--is-inside-work-tree")
			ok = err == nil && out == "true"
		}
		g.repo = &ok
	}
	return *g.repo
}

func (g *RealGit) BranchExists(name string) bool {
	if !g.IsRepo() {
		return false
	}
	if name == g.Current() {
		return true
	}
	if !g.refsOK {
		out, _ := g.run("for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
		g.refs = splitLines(out)
		g.refsOK = true
	}
	for _, r := range g.refs {
		if r == "refs/heads/"+name {
			return true
		}
		if strings.HasPrefix(r, "refs/remotes/") {
			rest := strings.TrimPrefix(r, "refs/remotes/")
			if i := strings.Index(rest, "/"); i >= 0 && rest[i+1:] == name {
				return true
			}
		}
	}
	return false
}

// State returns HEAD, the branch and the working tree in one git call, as
// `git status --porcelain=v2 --branch` with paths relative to root, new files
// included even when status.showUntrackedFiles is no. It is ""
// outside a repository.
func (g *RealGit) State() string {
	if g.state == nil {
		out := ""
		if top, _ := GitDir(g.root); top != "" {
			out, _ = g.run("-c", "core.quotepath=false", "-c", "status.relativePaths=true", "status", "--porcelain=v2", "--branch", "--untracked-files=normal")
			out = strings.ReplaceAll(out, "\r\n", "\n")
		}
		g.state = &out
	}
	return *g.state
}

func (g *RealGit) Current() string {
	_, branch := Head(g.State())
	return branch
}

func (g *RealGit) Changed() []string { return ChangedPaths(g.State()) }

// Head returns the commit and the branch in a State. The commit is "" before
// the first one, the branch when HEAD is detached.
func Head(state string) (commit, branch string) {
	for _, ln := range strings.Split(state, "\n") {
		if v, ok := strings.CutPrefix(ln, "# branch.oid "); ok && v != "(initial)" {
			commit = v
		}
		if v, ok := strings.CutPrefix(ln, "# branch.head "); ok && v != "(detached)" {
			branch = v
		}
	}
	return commit, branch
}

// ChangedPaths returns the uncommitted files in a State. Files outside the
// project do not count.
func ChangedPaths(state string) []string {
	fields := map[byte]int{'1': 9, '2': 10, 'u': 11, '?': 2} // the path is the last
	var out []string
	for _, ln := range strings.Split(state, "\n") {
		if ln == "" || fields[ln[0]] == 0 {
			continue
		}
		f := strings.SplitN(ln, " ", fields[ln[0]])
		if len(f) < fields[ln[0]] {
			continue
		}
		path, _, _ := strings.Cut(f[len(f)-1], "\t") // a rename: new TAB old
		if path = strings.Trim(path, `"`); !strings.HasPrefix(path, "../") {
			out = append(out, path)
		}
	}
	return out
}

// Tracked works for HANDOFF.md and CLAUDE.md, the files the rules ask about.
func (g *RealGit) Tracked(p string) bool {
	if !g.trackOK {
		out, _ := g.run("ls-files", "--", HandoffFile, ClaudeFile)
		g.tracked, g.trackOK = splitLines(out), true
	}
	return contains(g.tracked, p)
}

func (g *RealGit) Ignored(p string) bool {
	_, err := g.run("check-ignore", "-q", "--", p)
	return err == nil
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
}

// GitDir finds the git work tree that holds dir, without starting git. It
// returns the top of the tree and its git folder, "" and "" outside a
// repository. In a linked work tree or a submodule .git is a file that names
// the git folder.
func GitDir(dir string) (top, gitDir string) {
	for {
		dot := filepath.Join(dir, ".git")
		if fi, err := os.Stat(dot); err == nil {
			if fi.IsDir() {
				return dir, dot
			}
			data, _ := os.ReadFile(dot)
			if to, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: "); ok {
				to = filepath.FromSlash(to)
				if !filepath.IsAbs(to) {
					to = filepath.Join(dir, to)
				}
				return dir, to
			}
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", ""
		}
		dir = up
	}
}

// Commit is a commit with the files under the project root that it changes.
type Commit struct {
	ID    string
	Files []string
}

// CommitFiles returns the last 50 of the commits, in the order git lists them.
// A merge has no files. A rev may be a range. ok is false when git cannot
// tell.
func (g *RealGit) CommitFiles(revs ...string) (commits []Commit, ok bool) {
	if len(revs) > 50 {
		revs = revs[len(revs)-50:]
	}
	args := []string{"-c", "core.quotepath=false", "log", "--no-walk", "--name-only", "--format=commit %H", "--relative"}
	out, err := g.run(append(args, revs...)...)
	for _, ln := range splitLines(out) {
		if id, ok := strings.CutPrefix(ln, "commit "); ok && len(id) >= 40 && !strings.Contains(id, " ") {
			commits = append(commits, Commit{ID: id})
		} else if n := len(commits); ln != "" && n > 0 {
			commits[n-1].Files = append(commits[n-1].Files, ln)
		}
	}
	return commits, err == nil
}

// MainRoot returns the project folder in the main work tree when dir is in a
// linked one that has no HANDOFF.md and the main one has: git leaves a file
// that it ignores out of linked work trees. Else it returns "".
func MainRoot(dir string) string {
	top, dot := GitDir(dir)
	if top == "" || hasHandoff(FindRoot(dir)) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dot, "commondir")) // only a linked work tree has it
	if err != nil {
		return ""
	}
	common := filepath.FromSlash(strings.TrimSpace(string(data)))
	if !filepath.IsAbs(common) {
		common = filepath.Join(dot, common)
	}
	rel, err := filepath.Rel(top, dir)
	if err != nil || filepath.Base(common) != ".git" {
		return "" // a bare repository has no main work tree
	}
	if root := FindRoot(filepath.Join(filepath.Dir(common), rel)); hasHandoff(root) {
		return root
	}
	return ""
}

func hasHandoff(root string) bool {
	_, err := os.Stat(filepath.Join(root, HandoffFile))
	return err == nil
}

// OwnFile reports whether path, relative to the project root, is one of the
// handoff's own files.
func OwnFile(path string) bool {
	return path == HandoffFile || path == ClaudeFile || path == ConfigFile || strings.HasPrefix(path, ".handoff/")
}
