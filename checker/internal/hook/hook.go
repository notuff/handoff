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

// Cache is .handoff/cache.json. It holds only hashes, commit ids and finding
// keys, never file content.
type Cache struct {
	Version  int               `json:"version"`
	Inputs   map[string]string `json:"inputs"`
	Secret   bool              `json:"secret"`
	Reported []string          `json:"reported"`
	Progress *Progress         `json:"progress,omitempty"`
}

// Progress is what the hooks remember to tell whether work happened since
// HANDOFF.md last changed, and what they already asked the agent to do.
type Progress struct {
	Handoff string `json:"handoff"`          // hash of HANDOFF.md as last seen
	Head    string `json:"head"`             // HEAD when HANDOFF.md last changed
	Dirty   bool   `json:"dirty"`            // uncommitted changes then
	Asked   string `json:"asked,omitempty"`  // work mark of the last update request
	Closed  string `json:"closed,omitempty"` // HANDOFF.md hash for which closing was asked
}

// gitSnap is the git state of one hook run, read once.
type gitSnap struct {
	hash  string // changes whenever anything the rules read changes
	head  string // commit id of HEAD, "" when unknown
	dirty bool   // uncommitted changes; only known for the coding profile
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
func inputs(env Env, g gitSnap) map[string]string {
	in := map[string]string{
		"checker": env.Version,
		"handoff": fileHash(env.Root, check.HandoffFile),
		"claude":  fileHash(env.Root, check.ClaudeFile),
		"config":  fileHash(env.Root, check.ConfigFile),
		"global":  "none",
		"git":     g.hash,
	}
	if env.GlobalConfig != "" {
		in["global"] = fileHash(filepath.Dir(env.GlobalConfig), filepath.Base(env.GlobalConfig))
	}
	return in
}

// snapGit reads the git state the rules and the progress tracking depend on.
// Only the coding rules read the working tree, so for other profiles it reads
// a few files in .git instead of starting git, which is the slow part of a
// Stop.
func snapGit(env Env) gitSnap {
	if profileOf(env.Root) != "coding" {
		if s, ok := cheapGitState(env.Root); ok {
			// The commit id is part of the hash: .git/HEAD names only the
			// branch, and a commit need not change the index.
			head := cheapHead(env.Root)
			return gitSnap{hash: hash([]byte(s + ":" + head)), head: head}
		}
	}
	state := env.Git.State()
	g := gitSnap{hash: hash([]byte(state))}
	for _, ln := range strings.Split(strings.ReplaceAll(state, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(ln, "# branch.oid "):
			if oid := strings.TrimPrefix(ln, "# branch.oid "); oid != "(initial)" {
				g.head = oid
			}
		case ln != "" && !strings.HasPrefix(ln, "#"):
			g.dirty = true
		}
	}
	return g
}

// cheapHead resolves HEAD to a commit id from the files in .git, without
// starting git. It returns "" when it cannot.
func cheapHead(root string) string {
	dot := filepath.Join(root, ".git")
	data, err := os.ReadFile(filepath.Join(dot, "HEAD"))
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(data))
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok {
		return head
	}
	if data, err := os.ReadFile(filepath.Join(dot, filepath.FromSlash(ref))); err == nil {
		return strings.TrimSpace(string(data))
	}
	packed, err := os.ReadFile(filepath.Join(dot, "packed-refs"))
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(packed), "\n") {
		if id, name, ok := strings.Cut(strings.TrimSpace(ln), " "); ok && name == ref {
			return id
		}
	}
	return ""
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

func newCache(in map[string]string, fs []check.Finding, prog *Progress) Cache {
	c := Cache{Version: cacheVersion, Inputs: in, Reported: []string{}, Progress: prog}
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
//   - With auto on (the default) and in Block mode, it also asks the agent,
//     once, to update HANDOFF.md after work it does not describe yet (see
//     track), and to run /handoff:done when every item under "Open" is
//     ticked.
func Stop(env Env, in Input) ([]byte, error) {
	if !exists(env.Root, check.HandoffFile) && !exists(env.Root, check.ConfigFile) {
		return nil, nil
	}
	g := snapGit(env)
	ins := inputs(env, g)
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
	canAsk := p.Config.Auto && env.Mode == Block && !in.StopHookActive
	prog, asks := track(p, ins["handoff"], g, old.Progress, canAsk)
	saveErr := saveCache(env.Root, newCache(ins, findings, prog))
	if len(fresh) == 0 && len(asks) == 0 {
		return nil, saveErr
	}

	errs, _ := check.Counts(fresh)
	body := check.Text(fresh)
	advice := adviceFor(fresh)
	var out any
	switch {
	case errs > 0 && env.Mode == Block && !in.StopHookActive:
		out = map[string]any{
			"decision": "block",
			"reason": "handoff: HANDOFF.md or CLAUDE.md needs a fix before you stop (" + check.Summary(fresh) + "):\n" +
				body + advice + strings.Join(asks, "") + "Fix the errors, then finish. This check asks only once.",
		}
	case len(asks) > 0:
		notes := ""
		if len(fresh) > 0 {
			notes = "The check also found " + check.Summary(fresh) + ":\n" + body + advice
		}
		out = map[string]any{
			"decision": "block",
			"reason":   strings.Join(asks, "") + notes + "Then finish as you meant to. This asks only once.",
		}
	default:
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

const (
	askUpdate = "handoff: %s since HANDOFF.md last changed. Update HANDOFF.md now, so that another session or account can carry on from it: \"Working on\", \"Done\", \"Open\", \"Code state\", and new decisions or lessons under \"Still to move\". Overwrite it; don't add a log. If it already covers this work, or the work is not worth keeping, leave it as it is. You need not mention this to the user.\n"
	askClose  = "handoff: every item under \"Open\" in HANDOFF.md is ticked, so the task looks done. Run /handoff:done now: it shows the user the change to CLAUDE.md and waits for their yes before it resets HANDOFF.md. If more work on this task is coming, add it under \"Open\" instead.\n"
	askInit   = "handoff: this project has no HANDOFF.md yet. Before you start work that changes files here (not for a quick question), run /handoff:init yourself, as its section \"When you run it on your own\" says, and tell the user in a line what you created.\n"
)

// track keeps Progress up to date and returns what to ask the agent. canAsk
// is false when the agent may not be asked now (auto off, Warn mode, or
// already continuing because of a Stop hook); a request held back then is
// made at a later Stop.
//
// An update is asked for at most once per new commit, and once for
// uncommitted changes made since HANDOFF.md last changed (seen only in the
// coding profile). A change to HANDOFF.md starts over. Closing is asked for
// once per version of HANDOFF.md.
func track(p *check.Project, handoff string, g gitSnap, prev *Progress, canAsk bool) (*Progress, []string) {
	if !p.Handoff.Exists {
		return prev, nil
	}
	var asks []string
	var prog Progress
	if prev == nil || prev.Handoff != handoff {
		prog = Progress{Handoff: handoff, Head: g.head, Dirty: g.dirty}
		if prev != nil {
			prog.Closed = prev.Closed
		}
	} else {
		prog = *prev
		mark, what := "", ""
		switch {
		case g.head != prog.Head:
			mark, what = g.head, "New commits were made"
		case g.dirty && !prog.Dirty:
			mark, what = g.head+":dirty", "Files were changed"
		}
		if canAsk && mark != "" && mark != prog.Asked {
			asks = append(asks, fmt.Sprintf(askUpdate, what))
			prog.Asked = mark
		}
	}
	if canAsk && prog.Closed != handoff && p.AllTicked() {
		asks = append(asks, askClose)
		prog.Closed = handoff
	}
	return &prog, asks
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
//
// With auto on (the default), a git project that has CLAUDE.md but no
// HANDOFF.md gets a request to run /handoff:init, and a handoff whose items
// under "Open" are all ticked gets a request to run /handoff:done.
func SessionStart(env Env) ([]byte, error) {
	if !exists(env.Root, check.HandoffFile) {
		cfg, _ := check.LoadConfig(env.Root, env.GlobalConfig)
		uses := exists(env.Root, check.ConfigFile)
		switch {
		case cfg.Auto && (uses || exists(env.Root, check.ClaudeFile) && env.Git.IsRepo()):
			return contextJSON(askInit)
		case uses:
			return contextJSON("handoff: this project uses handoff, but HANDOFF.md is missing. Suggest /handoff:init to the user.")
		}
		return nil, nil
	}
	p := check.Load(env.Root, env.Git, env.Today, env.GlobalConfig)
	findings := check.Run(p)
	g := snapGit(env)
	ins := inputs(env, g)
	prog, _ := track(p, ins["handoff"], g, loadCache(env.Root).Progress, false)
	closeAsk := p.Config.Auto && prog.Closed != ins["handoff"] && p.AllTicked()
	if closeAsk {
		prog.Closed = ins["handoff"]
	}
	saveErr := saveCache(env.Root, newCache(ins, findings, prog))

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
	if closeAsk {
		b.WriteString(askClose)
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
