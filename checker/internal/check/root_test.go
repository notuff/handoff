package check

import (
	"os"
	"path/filepath"
	"testing"
)

// tree makes files (and folders, for names that end in "/") in a new folder.
func tree(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		path := filepath.Join(root, filepath.FromSlash(n))
		dir := filepath.Dir(path)
		if n[len(n)-1] == '/' {
			dir = path
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if n[len(n)-1] != '/' {
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func TestFindRoot(t *testing.T) {
	for _, c := range []struct {
		name  string
		files []string
		from  string
		want  string
	}{
		{"subfolder with its own CLAUDE.md", []string{".git/", "HANDOFF.md", "CLAUDE.md", "web/CLAUDE.md"}, "web", "."},
		{"subfolder with its own HANDOFF.md", []string{".git/", "HANDOFF.md", "web/HANDOFF.md", "web/src/"}, "web/src", "web"},
		{"folder in between with settings", []string{".git/", "HANDOFF.md", "web/.handoff.toml", "web/src/"}, "web/src", "web"},
		{"no handoff yet", []string{".git/", "CLAUDE.md", "web/CLAUDE.md"}, "web", "."},
		{"a repository inside another", []string{".git/", "HANDOFF.md", "lib/.git/", "lib/src/"}, "lib/src", "lib"},
		{"not in git", []string{"HANDOFF.md", "web/"}, "web", "web"},
	} {
		root := tree(t, c.files...)
		got := FindRoot(filepath.Join(root, filepath.FromSlash(c.from)))
		if want := filepath.Join(root, filepath.FromSlash(c.want)); got != want {
			t.Errorf("%s: got %s, want %s", c.name, got, want)
		}
	}
}

// The Stop hook looks for the project after every answer, in every folder,
// so it must not start git for that.
func TestFindRootDoesNotStartGit(t *testing.T) {
	root := tree(t, ".git/", "sub/")
	t.Setenv("PATH", "")
	if got := FindRoot(filepath.Join(root, "sub")); got != root {
		t.Fatalf("got %s, want %s", got, root)
	}
}

func TestGitDirOfLinkedWorkTree(t *testing.T) {
	root := tree(t, "main/.git/worktrees/wt/", "wt/src/", "sub/module/")
	for file, text := range map[string]string{
		"wt/.git":         "gitdir: " + filepath.ToSlash(filepath.Join(root, "main/.git/worktrees/wt")) + "\n",
		"sub/module/.git": "gitdir: ../../main/.git\n",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(file)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for from, want := range map[string][2]string{
		"wt/src":     {"wt", "main/.git/worktrees/wt"},
		"sub/module": {"sub/module", "main/.git"},
	} {
		top, dot := GitDir(filepath.Join(root, filepath.FromSlash(from)))
		if top != filepath.Join(root, filepath.FromSlash(want[0])) || dot != filepath.Join(root, filepath.FromSlash(want[1])) {
			t.Errorf("%s: got %s, %s", from, top, dot)
		}
	}
}
