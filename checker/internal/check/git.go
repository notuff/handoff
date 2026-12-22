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
	Current() string  // checked-out branch, "" when HEAD is detached
	Status() []string // `git status --porcelain=v1` lines
	Tracked(path string) bool
	Ignored(path string) bool
}

// NoGit is used when the project is not a git repository.
type NoGit struct{}

func (NoGit) IsRepo() bool             { return false }
func (NoGit) BranchExists(string) bool { return false }
func (NoGit) Current() string          { return "" }
func (NoGit) Status() []string         { return nil }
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
func (f *FakeGit) Status() []string              { return f.StatusList }
func (f *FakeGit) Tracked(p string) bool         { return contains(f.TrackedList, p) }
func (f *FakeGit) Ignored(p string) bool         { return contains(f.IgnoredList, p) }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// RealGit asks the git command line. Results are computed once.
type RealGit struct {
	root    string
	repo    *bool
	refs    []string
	refsOK  bool
	current *string
	status  []string
	statOK  bool
}

// NewRealGit returns a Git for the repository at root.
func NewRealGit(root string) *RealGit { return &RealGit{root: root} }

func (g *RealGit) run(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", g.root}, args...)...)
	out, err := cmd.Output()
	return strings.TrimRight(string(out), "\r\n"), err
}

func (g *RealGit) IsRepo() bool {
	if g.repo == nil {
		out, err := g.run("rev-parse", "--is-inside-work-tree")
		ok := err == nil && out == "true"
		g.repo = &ok
	}
	return *g.repo
}

func (g *RealGit) BranchExists(name string) bool {
	if !g.IsRepo() {
		return false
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

func (g *RealGit) Current() string {
	if g.current == nil {
		out, _ := g.run("branch", "--show-current")
		g.current = &out
	}
	return *g.current
}

func (g *RealGit) Status() []string {
	if !g.statOK {
		out, _ := g.run("status", "--porcelain=v1")
		g.status = splitLines(out)
		g.statOK = true
	}
	return g.status
}

// State returns HEAD, the branch and the working tree in one git call, for
// the Stop hook's cache. It is "" outside a repository.
func (g *RealGit) State() string {
	out, _ := g.run("-c", "core.quotepath=false", "status", "--porcelain=v2", "--branch")
	return out
}

func (g *RealGit) Tracked(p string) bool {
	out, err := g.run("ls-files", "--", p)
	return err == nil && out != ""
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

// CommitFiles returns the files under root that the commits change; merges
// list none. A rev may be a range. ok is false when git cannot tell.
func (g *RealGit) CommitFiles(revs ...string) (files []string, ok bool) {
	if len(revs) > 50 {
		revs = revs[len(revs)-50:]
	}
	args := []string{"-c", "core.quotepath=false", "log", "--no-walk", "--name-only", "--format=", "--relative"}
	out, err := g.run(append(args, revs...)...)
	return splitLines(out), err == nil
}

// OwnFile reports whether path, relative to the project root, is one of the
// handoff's own files.
func OwnFile(path string) bool {
	return path == HandoffFile || path == ClaudeFile || path == ConfigFile || strings.HasPrefix(path, ".handoff/")
}
