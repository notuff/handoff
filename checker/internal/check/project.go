package check

import (
	"os"
	"path/filepath"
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
	ConfigProblems []string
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

// FindRoot picks the project root for dir: dir itself when it holds
// HANDOFF.md, CLAUDE.md or .handoff.toml, else the top of the git work tree,
// else dir.
func FindRoot(dir string) string {
	for _, f := range []string{HandoffFile, ClaudeFile, ConfigFile} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return dir
		}
	}
	if top := TopLevel(dir); top != "" {
		return filepath.FromSlash(top)
	}
	return dir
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

func (p *Project) exists(rel string) bool {
	path := rel
	if !filepath.IsAbs(rel) {
		path = filepath.Join(p.Root, filepath.FromSlash(rel))
	}
	_, err := os.Stat(path)
	return err == nil
}
