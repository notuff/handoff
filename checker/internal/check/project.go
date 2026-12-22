package check

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// File names the checker reads, relative to the project root.
const (
	HandoffFile = "HANDOFF.md"
	ClaudeFile  = "CLAUDE.md"
	ConfigFile  = ".handoff.toml"
)

// Project is everything the rules look at.
type Project struct {
	Root           string
	Handoff        *Doc
	Claude         *Doc
	Config         Config
	ConfigProblems []ConfigProblem
	Git            Git
	Today          time.Time // a date at 00:00 UTC
}

// Load reads the project at root. globalConfig is the personal config file,
// "" for none.
func Load(root string, git Git, today time.Time, globalConfig string) *Project {
	cfg, problems := LoadConfig(root, globalConfig)
	y, m, d := today.Date()
	return &Project{
		Root:           root,
		Handoff:        readDoc(root, HandoffFile),
		Claude:         readDoc(root, ClaudeFile),
		Config:         cfg,
		ConfigProblems: problems,
		Git:            git,
		Today:          time.Date(y, m, d, 0, 0, 0, 0, time.UTC),
	}
}

func readDoc(root, name string) *Doc {
	data, err := os.ReadFile(filepath.Join(root, name))
	return ParseDoc(name, data, err == nil)
}

// FindRoot picks the project root for dir: the nearest folder, from dir up
// to the top of its git work tree, that holds HANDOFF.md or .handoff.toml,
// else the top of the work tree, else dir. A CLAUDE.md does not decide it,
// because subfolders of a project may have their own. The Stop hook runs
// this in every folder, so it does not start git.
func FindRoot(dir string) string {
	top, _ := GitDir(dir)
	if top == "" {
		return dir
	}
	for d := dir; ; d = filepath.Dir(d) {
		for _, f := range []string{HandoffFile, ConfigFile} {
			if _, err := os.Stat(filepath.Join(d, f)); err == nil {
				return d
			}
		}
		if d == top {
			return top
		}
	}
}

// Profile returns the profile named on the "**Profile:**" line, "general"
// when there is none.
func (p *Project) Profile() string {
	v, _, ok := p.Handoff.Field("Profile")
	if !ok {
		return "general"
	}
	f := strings.Fields(strings.ToLower(strings.Trim(v, "`")))
	if len(f) == 0 || isPlaceholder(f[0]) {
		return "general"
	}
	return f[0]
}

// WorkingFilled reports whether "Working on" names a task.
func (p *Project) WorkingFilled() bool { return workingFilled(p) }

var openItemRe = regexp.MustCompile(`^(\s*)(?:[-*+]|\d+[.)])\s+(?:\[([ xX])\]\s)?`)

// OpenItems counts the items under "Open" that are still open and those that
// are ticked, sub-items included. A top-level item without a checkbox is
// open; one without a checkbox further down is a note. Placeholder lines and
// code do not count.
func (p *Project) OpenItems() (open, ticked int) {
	s := p.Handoff.Section("Open")
	if s == nil {
		return 0, 0
	}
	for _, ln := range s.Body {
		m := openItemRe.FindStringSubmatch(ln.Text)
		if ln.InCode || m == nil || !meaningful(ln.Text) {
			continue
		}
		switch {
		case m[2] == "x" || m[2] == "X":
			ticked++
		case m[2] == " " || len(m[1]) < 2:
			open++
		}
	}
	return open, ticked
}

// AllTicked reports whether the task looks finished: "Working on" is filled
// and every item under "Open" is ticked.
func (p *Project) AllTicked() bool {
	open, ticked := p.OpenItems()
	return open == 0 && ticked > 0 && p.WorkingFilled()
}

func (p *Project) exists(rel string) bool {
	path := rel
	if !filepath.IsAbs(rel) {
		path = filepath.Join(p.Root, filepath.FromSlash(rel))
	}
	_, err := os.Stat(path)
	return err == nil
}
