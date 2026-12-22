// Package hook runs the checker as a Claude Code SessionStart or Stop hook.
package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/notuff/handoff/checker/internal/check"
)

// Input is the part of the hook's JSON input that is used here.
type Input struct {
	Cwd            string `json:"cwd"`
	HookEventName  string `json:"hook_event_name"`
	StopHookActive bool   `json:"stop_hook_active"`
}

// Mode says what the Stop hook does with a new error.
type Mode string

const (
	// Block asks the agent to fix new errors before it stops, once: never
	// while the agent is already continuing because of a Stop hook.
	Block Mode = "block"
	// Warn only shows new findings to the user.
	Warn Mode = "warn"
)

// Env is what a hook run needs besides its input.
type Env struct {
	Root string
	Git  interface {
		check.Git
		// State is a summary of HEAD, branch and working tree that
		// changes whenever any of them changes.
		State() string
	}
	Today        time.Time
	GlobalConfig string
	Version      string
	Mode         Mode
}

const (
	cacheDir     = ".handoff"
	cacheFile    = "cache.json"
	cacheVersion = 1
	contextLimit = 9500 // Claude Code caps hook context at 10,000 characters
)

// Cache is .handoff/cache.json. It holds only hashes and finding keys, never
// file content.
type Cache struct {
	Version  int               `json:"version"`
	Inputs   map[string]string `json:"inputs"`
	Secret   bool              `json:"secret"`
	Reported []string          `json:"reported"`
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func fileHash(root, name string) string {
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return "missing"
	}
	return hash(data)
}

// inputs are the hashes that decide whether the Stop hook must run again.
func inputs(env Env) map[string]string {
	in := map[string]string{
		"checker": env.Version,
		"handoff": fileHash(env.Root, check.HandoffFile),
		"claude":  fileHash(env.Root, check.ClaudeFile),
		"config":  fileHash(env.Root, check.ConfigFile),
		"global":  "none",
		"git":     gitState(env),
	}
	if env.GlobalConfig != "" {
		in["global"] = fileHash(filepath.Dir(env.GlobalConfig), filepath.Base(env.GlobalConfig))
	}
	return in
}

// gitState summarises the git state the rules depend on. Only the coding
// rules read the working tree, so for other profiles it reads a few files in
// .git instead of starting git, which is the slow part of a Stop.
func gitState(env Env) string {
	if profileOf(env.Root) != "coding" {
		if s, ok := cheapGitState(env.Root); ok {
			return s
		}
	}
	return hash([]byte(env.Git.State()))
}

func profileOf(root string) string {
	data, err := os.ReadFile(filepath.Join(root, check.HandoffFile))
	p := &check.Project{Handoff: check.ParseDoc(check.HandoffFile, data, err == nil)}
	return p.Profile()
}

// cheapGitState covers what the core rules read from git: HEAD, the index
// (which files are tracked) and the ignore files. It works only when root
// holds a .git folder.
func cheapGitState(root string) (string, bool) {
	dot := filepath.Join(root, ".git")
	if fi, err := os.Stat(dot); err != nil || !fi.IsDir() {
		return "", false
	}
	var b strings.Builder
	b.WriteString(fileHash(dot, "HEAD"))
	if st, err := os.Stat(filepath.Join(dot, "index")); err == nil {
		fmt.Fprintf(&b, ":%d:%d", st.Size(), st.ModTime().UnixNano())
	}
	b.WriteString(":" + fileHash(filepath.Join(dot, "info"), "exclude"))
	b.WriteString(":" + fileHash(root, ".gitignore"))
	return hash([]byte(b.String())), true
}

func sameInputs(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func loadCache(root string) Cache {
	var c Cache
	data, err := os.ReadFile(filepath.Join(root, cacheDir, cacheFile))
	if err != nil || json.Unmarshal(data, &c) != nil || c.Version != cacheVersion {
		return Cache{Version: cacheVersion}
	}
	return c
}

func saveCache(root string, c Cache) error {
	dir := filepath.Join(root, cacheDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ignore := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		_ = os.WriteFile(ignore, []byte("# Written by handoff: this folder is a local cache.\n*\n"), 0o644)
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "cache-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	if err := os.Rename(tmp.Name(), filepath.Join(dir, cacheFile)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

func exists(root, name string) bool {
	_, err := os.Stat(filepath.Join(root, name))
	return err == nil
}

func newCache(in map[string]string, fs []check.Finding) Cache {
	c := Cache{Version: cacheVersion, Inputs: in, Reported: []string{}}
	for _, f := range fs {
		c.Reported = append(c.Reported, f.Key)
		if f.Rule == "S001" {
			c.Secret = true
		}
	}
	return c
}

// Stop runs on every Stop event. It returns the JSON to print, or nil to
// print nothing.
//
//   - Nothing changed since the last run (same hashes) and no secret was
//     found then: return at once.
//   - Otherwise run the checker and report only findings not reported
//     before. S001 is reported on every Stop until it is gone.
//   - A new error blocks the stop once in Block mode; while the agent is
//     already continuing because of a Stop hook it never blocks, so the hook
//     cannot loop.
func Stop(env Env, in Input) ([]byte, error) {
	if !exists(env.Root, check.HandoffFile) && !exists(env.Root, check.ConfigFile) {
		return nil, nil
	}
	ins := inputs(env)
	old := loadCache(env.Root)
	if sameInputs(old.Inputs, ins) && !old.Secret {
		return nil, nil
	}

	p := check.Load(env.Root, env.Git, env.Today, env.GlobalConfig)
	findings := check.Run(p)
	reported := map[string]bool{}
	for _, k := range old.Reported {
		reported[k] = true
	}
	var fresh []check.Finding
	for _, f := range findings {
		if f.Rule == "S001" || !reported[f.Key] {
			fresh = append(fresh, f)
		}
	}
	saveErr := saveCache(env.Root, newCache(ins, findings))
	if len(fresh) == 0 {
		return nil, saveErr
	}

	errs, _ := check.Counts(fresh)
	body := check.Text(fresh)
	advice := adviceFor(fresh)
	var out any
	if errs > 0 && env.Mode == Block && !in.StopHookActive {
		out = map[string]any{
			"decision": "block",
			"reason": "handoff: HANDOFF.md or CLAUDE.md needs a fix before you stop (" + check.Summary(fresh) + "):\n" +
				body + advice + "Fix the errors, then finish. This check asks only once.",
		}
	} else {
		out = map[string]any{
			"systemMessage": "handoff: " + check.Summary(fresh) + " in HANDOFF.md or CLAUDE.md\n" + strings.TrimRight(body+advice, "\n"),
		}
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return data, saveErr
}

func adviceFor(fs []check.Finding) string {
	for _, f := range fs {
		if f.Rule == "S001" {
			return "For S001: remove the value and write what it is and who holds it instead, for example \"GitHub token, held by the repo owner\".\n"
		}
	}
	return ""
}

// SessionStart puts HANDOFF.md into the new session's context, with the
// check result on top. A file that holds a secret is not loaded.
func SessionStart(env Env) ([]byte, error) {
	if !exists(env.Root, check.HandoffFile) {
		if !exists(env.Root, check.ConfigFile) {
			return nil, nil
		}
		return contextJSON("handoff: this project uses handoff, but HANDOFF.md is missing. Suggest /handoff:init to the user.")
	}
	p := check.Load(env.Root, env.Git, env.Today, env.GlobalConfig)
	findings := check.Run(p)
	saveErr := saveCache(env.Root, newCache(inputs(env), findings))

	var b strings.Builder
	secret := false
	for _, f := range findings {
		if f.Rule == "S001" && f.File == check.HandoffFile {
			secret = true
		}
	}
	if len(findings) == 0 {
		b.WriteString("handoff: HANDOFF.md checks clean. It holds the state of the work in progress; read it before you start.\n")
	} else {
		fmt.Fprintf(&b, "handoff: HANDOFF.md check found %s:\n%s", check.Summary(findings), check.Text(findings))
		b.WriteString(adviceFor(findings))
	}
	if secret {
		b.WriteString("\nHANDOFF.md was not loaded because it holds a secret (S001). Ask the user to remove it; do not open the file to read the value.\n")
	} else {
		data, err := os.ReadFile(filepath.Join(env.Root, check.HandoffFile))
		if err != nil {
			return nil, err
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		room := contextLimit - b.Len() - 200
		if room < 0 {
			room = 0
		}
		if len(text) > room {
			text = strings.ToValidUTF8(text[:room], "") + "\n[... cut: HANDOFF.md is longer than the hook may load. Read the file for the rest.]"
		}
		b.WriteString("\n--- HANDOFF.md ---\n")
		b.WriteString(text)
	}
	out, err := contextJSON(b.String())
	if err != nil {
		return nil, err
	}
	return out, saveErr
}

func contextJSON(text string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "SessionStart",
			"additionalContext": text,
		},
	})
}
