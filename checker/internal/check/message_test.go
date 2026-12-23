package check

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// project writes the files and loads them with a repository that knows only
// the branch main.
func project(t *testing.T, files map[string]string) *Project {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := &FakeGit{Branches: []string{"main"}, CurrentRef: "main"}
	return Load(root, git, time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), "")
}

const codingDoc = "# H\n\n**Last updated:** 2026-12-23\n**Profile:** coding\n\n## Working on\nRetries.\n\nBRANCH\n\n## Done\n\n## Open\n- [ ] A.\n\n## Waiting on Sam\n\n## Problems\n\n## Still to move\n\n## Key files\nFILES\n"

// S001 masks a secret, so no other finding may show it.
func TestNoMessageShowsASecret(t *testing.T) {
	token, password := fake("ghp"+"_", 36), "Winter2027!x"
	doc := func(branch, files string) string {
		return strings.NewReplacer("BRANCH", branch, "FILES", files).Replace(codingDoc)
	}
	for name, c := range map[string]struct {
		rule, secret string
		handoff      string
		config       string
		current      string
	}{
		"branch":                    {rule: "K001", secret: token, handoff: doc("**Branch:** https://x:"+token+"@github.com/o/r", "")},
		"checked-out branch":        {rule: "K002", secret: token, handoff: doc("**Branch:** main", ""), current: "fix-" + token},
		"key file":                  {rule: "K005", secret: token, handoff: doc("", "- `keys/"+token+".txt`")},
		"key file, known by a word": {rule: "K005", secret: password, handoff: doc("", "- `"+password+"`, password: "+password)},
		"key file with a backslash": {rule: "K005", secret: `Winter\\2027!x`, handoff: doc("", "- `Winter\\2027!x`, password: Winter\\2027!x")},
		"setting that is not one":   {rule: "C003", secret: token, config: "[secrets]\n" + token + " = true\n"},
		"line that is no setting":   {rule: "C002", secret: password, config: "postgres://app:" + password + "@db.invalid/x?sslmode=require\n"},
		"known by a word":           {rule: "C003", secret: password, config: "\"password: " + password + "\" = true\n"},
	} {
		if c.handoff == "" {
			c.handoff = doc("", "")
		}
		p := project(t, map[string]string{HandoffFile: c.handoff, ClaudeFile: "# P\n\n## Working across sessions\n- x\n", ConfigFile: c.config})
		if c.current != "" {
			p.Git.(*FakeGit).CurrentRef = c.current
		}
		found := false
		for _, f := range Run(p) {
			found = found || f.Rule == c.rule
			if strings.Contains(f.Message, c.secret) {
				t.Errorf("%s: %s shows the secret: %s", name, f.Rule, strings.ReplaceAll(f.Message, c.secret, "<the secret>"))
			}
		}
		if !found {
			t.Errorf("%s: want a finding of %s", name, c.rule)
		}
	}
}

// A file that another program has open is not missing. "Run /handoff:init"
// could have the agent write over a good file. A folder with the file's name
// cannot be read either, and is easier to make in a test.
func TestAFileThatCannotBeReadIsNotMissing(t *testing.T) {
	for name, rule := range map[string]string{HandoffFile: "H001", ClaudeFile: "C001", ConfigFile: "C002"} {
		p := project(t, map[string]string{})
		if err := os.Mkdir(filepath.Join(p.Root, name), 0o755); err != nil {
			t.Fatal(err)
		}
		p = Load(p.Root, p.Git, p.Today, "")
		if len(p.Unreadable) != 1 || p.Unreadable[0] != name {
			t.Errorf("%s: want it in Unreadable, got %v", name, p.Unreadable)
		}
		msg := ""
		for _, f := range Run(p) {
			if f.Rule == rule {
				msg = f.Message
			}
		}
		if !strings.Contains(msg, "cannot be read") || strings.Contains(msg, "init") {
			t.Errorf("%s: want %s to say that it cannot be read, got %q", name, rule, msg)
		}
	}
}
