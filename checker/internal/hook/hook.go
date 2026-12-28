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
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/notuff/handoff/checker/internal/check"
)

// Input is the part of the hook's JSON input that is used here.
type Input struct {
	Cwd            string `json:"cwd"`
	HookEventName  string `json:"hook_event_name"`
	StopHookActive bool   `json:"stop_hook_active"`
	SessionID      string `json:"session_id"`
	AgentID        string `json:"agent_id"` // set when the hook runs for a subagent
	TranscriptPath string `json:"transcript_path"`

	// SessionStart only. The last two come when a chat is reopened.
	Source        string `json:"source"`
	ContextTokens Count  `json:"context_tokens"`
	CacheExpired  bool   `json:"prompt_cache_likely_expired"`
}

// Count is a number in the hook input. It also reads a number written with a
// fraction or an exponent, such as 150000.0, and takes anything else as 0, so
// that one odd field never makes the hook drop its whole input.
type Count int

// UnmarshalJSON implements json.Unmarshaler.
func (c *Count) UnmarshalJSON(b []byte) error {
	var f float64
	if json.Unmarshal(b, &f) != nil || f < 0 || f > 1e15 {
		*c = 0
		return nil
	}
	*c = Count(f)
	return nil
}

// Mode says what the Stop hook does with a new error.
type Mode string

const (
	// Block asks the agent to fix new errors before it stops, once: never
	// twice in a row.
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
		// CommitFiles returns the files the commits change.
		CommitFiles(revs ...string) ([]check.Commit, bool)
	}
	Today        time.Time
	Now          time.Time
	GlobalConfig string
	Version      string
	Mode         Mode // "" for the stop_mode setting
	Linked       bool // SessionStart only: Root is the main work tree of the linked one the chat is in
}

const (
	cacheDir     = ".handoff"
	cacheFile    = "cache.json"
	cacheVersion = 2    // 1: 0.1.0, which remembers only one held back chat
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
	Chats    []chatMark        `json:"chats,omitempty"`
	Held     []string          `json:"held,omitempty"` // chats whose last Stop this hook held back

	known bool // read from the file, so Held can be relied on
}

// gitSnap is the git state of one hook run, read once.
type gitSnap struct {
	hash    string // changes whenever anything the rules read changes
	head    string // commit id of HEAD, "" when unknown
	branch  string // "" when HEAD is detached
	work    string // mark of the uncommitted files, "" for none or unknown
	logPath string // git's reflog of HEAD
	log     int64  // its size, -1 when git keeps none
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func fileHash(root, name string) string {
	data, err := check.ReadFile(filepath.Join(root, name))
	if err != nil {
		return "missing"
	}
	return hash(data)
}

func docHash(d *check.Doc) string {
	if !d.Exists {
		return "missing"
	}
	return hash([]byte(d.Text))
}

// load reads the project, and the hashes that decide whether the Stop hook
// must run the rules again. A file can change while a hook runs, so nothing
// reads HANDOFF.md or CLAUDE.md a second time: the hash, and the text that
// SessionStart prints, are those of what the rules saw. The settings are
// hashed before they are read: a change in between makes the rules run again.
func load(env Env, g gitSnap) (*check.Project, map[string]string) {
	in := map[string]string{
		"checker": env.Version,
		"config":  fileHash(env.Root, check.ConfigFile),
		"global":  "none",
		"git":     g.hash,
	}
	if env.GlobalConfig != "" {
		in["global"] = fileHash(filepath.Dir(env.GlobalConfig), filepath.Base(env.GlobalConfig))
	}
	p := check.Load(env.Root, env.Git, env.Today, env.GlobalConfig)
	in["handoff"], in["claude"] = docHash(p.Handoff), docHash(p.Claude)
	return p, in
}

// snapGit reads the git state the rules and the progress tracking depend on.
// Only the coding rules read the working tree, so for other profiles it reads
// a few files in .git instead of starting git, which is the slow part of a
// Stop.
func snapGit(env Env) gitSnap {
	g, ok := gitSnap{}, false
	coding := profileOf(env.Root) == "coding"
	if !coding {
		var s string
		if s, ok = cheapGitState(env.Root); ok {
			// The commit id is part of the hash: .git/HEAD names only the
			// branch, and a commit need not change the index.
			g.branch, g.head = cheapHead(env.Root)
			g.hash = hash([]byte(s + ":" + g.head))
		}
	}
	if !ok {
		state := env.Git.State()
		g.hash = hash([]byte(state))
		if coding {
			g.work = workMark(env.Root, state)
		}
		g.head, g.branch = check.Head(state)
	}
	g.logPath = reflog(env.Root)
	if fi, err := os.Stat(g.logPath); err == nil {
		g.log = fi.Size()
	} else if g.head != "" {
		g.log = -1 // there are commits, but no reflog
	}
	return g
}

// reflog returns the path of git's reflog of HEAD, "" outside a repository.
func reflog(root string) string {
	if _, dot := check.GitDir(root); dot != "" {
		return filepath.Join(dot, "logs", "HEAD")
	}
	return ""
}

// takeTurn reads the git state and gives this hook its turn with the cache
// (see lock). Starting git is the slow part, so that comes before the turn.
// Another chat may record newer commits in between; commits are counted in
// the reflog, so reading its size again is enough. Without a reflog the git
// state has to be read during the turn.
func takeTurn(env Env) (g gitSnap, unlock func(), ok bool) {
	log := reflog(env.Root)
	if _, err := os.Stat(log); err != nil {
		unlock, ok = lock(env.Root)
		return snapGit(env), unlock, ok
	}
	g = snapGit(env)
	unlock, ok = lock(env.Root)
	if fi, err := os.Stat(log); err == nil {
		g.log = fi.Size()
	}
	return g, unlock, ok
}

// cheapHead reads the branch and the commit id of HEAD from the files in
// .git, without starting git. What it cannot find is "".
func cheapHead(root string) (branch, head string) {
	dot := filepath.Join(root, ".git")
	data, err := os.ReadFile(filepath.Join(dot, "HEAD"))
	if err != nil {
		return "", ""
	}
	head = strings.TrimSpace(string(data))
	ref, ok := strings.CutPrefix(head, "ref: ")
	if !ok {
		return "", head
	}
	branch = strings.TrimPrefix(ref, "refs/heads/")
	if data, err := os.ReadFile(filepath.Join(dot, filepath.FromSlash(ref))); err == nil {
		return branch, strings.TrimSpace(string(data))
	}
	packed, _ := os.ReadFile(filepath.Join(dot, "packed-refs"))
	for _, ln := range strings.Split(string(packed), "\n") {
		if id, name, ok := strings.Cut(strings.TrimSpace(ln), " "); ok && name == ref {
			return branch, id
		}
	}
	return branch, ""
}

func profileOf(root string) string {
	data, err := check.ReadFile(filepath.Join(root, check.HandoffFile))
	p := &check.Project{Handoff: check.ParseDoc(check.HandoffFile, data, err == nil)}
	return p.Profile()
}

// cheapGitState covers what the core rules read from git: HEAD, the index
// (which files are tracked) and the ignore files. It works only when root
// holds a .git folder that is not in git's reftable format, where HEAD is a
// dummy.
func cheapGitState(root string) (string, bool) {
	dot := filepath.Join(root, ".git")
	if fi, err := os.Stat(dot); err != nil || !fi.IsDir() {
		return "", false
	}
	if branch, _ := cheapHead(root); branch == ".invalid" {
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
	if err != nil || json.Unmarshal(data, &c) != nil || c.Version < 1 || c.Version > cacheVersion {
		return Cache{Version: cacheVersion}
	}
	// Two versions can take turns in one folder, because a chat keeps the
	// version it started with.
	c.known = c.Version == cacheVersion
	c.Version = cacheVersion
	return c
}

// makeCacheDir makes the folder for the cache and keeps it out of git.
func makeCacheDir(root string) error {
	dir := filepath.Join(root, cacheDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ignore := filepath.Join(dir, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, os.ErrNotExist) {
		_ = os.WriteFile(ignore, []byte("# Written by handoff: this folder is a local cache.\n*\n"), 0o644)
	}
	return nil
}

func saveCache(root string, c Cache) error {
	if err := makeCacheDir(root); err != nil {
		return err
	}
	dir := filepath.Join(root, cacheDir)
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
	// On Windows this fails while another program, such as a virus scanner,
	// has the file open.
	for try := 0; ; try++ {
		if err = os.Rename(tmp.Name(), filepath.Join(dir, cacheFile)); err == nil {
			return nil
		}
		if try == 50 {
			os.Remove(tmp.Name())
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hold returns the chats that are held back, with or without the given one.
// Two chats can work in one folder, so one must not wipe out the other.
func hold(held []string, id string, on bool) []string {
	if id == "" || on == slices.Contains(held, id) {
		return held
	}
	if !on {
		return slices.DeleteFunc(slices.Clone(held), func(h string) bool { return h == id })
	}
	held = append(slices.Clone(held), id)
	return held[max(len(held)-maxChats, 0):]
}

func exists(root, name string) bool {
	_, err := os.Stat(filepath.Join(root, name))
	return err == nil
}

func newCache(in map[string]string, fs []check.Finding, old Cache) Cache {
	c := Cache{Version: cacheVersion, Inputs: in, Reported: []string{}, Progress: old.Progress, Chats: old.Chats, Held: old.Held}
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
//   - The rules run only when their input changed since the last run (other
//     hashes) or a secret was found then, and only findings not reported
//     before are reported. S001 is reported on every Stop until it is gone.
//   - A new error blocks the stop once in Block mode. The hook never blocks
//     twice in a row, so it cannot loop. That rests on the cache: when this
//     Stop cannot be recorded there, it only shows what it found.
//   - With auto on (the default) and in Block mode, it also asks the agent
//     to update HANDOFF.md after work it does not cover yet (see due), and to
//     run /handoff:done once when every item under "Open" is ticked, and to
//     move the state of a big chat into HANDOFF.md (see offload). A
//     request that is due while the agent continues because of this hook comes at the
//     next Stop.
func Stop(env Env, in Input) ([]byte, error) {
	if !exists(env.Root, check.HandoffFile) && !exists(env.Root, check.ConfigFile) {
		return nil, nil
	}
	g, unlock, turn := takeTurn(env)
	defer unlock()
	p, ins := load(env, g)
	// With a file that cannot be read now, the hook does not know enough to
	// hold Claude back or to record anything. The next Stop looks again.
	turn = turn && len(p.Unreadable) == 0
	old := loadCache(env.Root)
	mode := env.Mode
	if mode == "" {
		mode = Mode(p.Config.StopMode)
	}
	// The agent may be continuing because of another hook, such as a /goal
	// that keeps it going for hours. Only our own block holds us back, or
	// one we may have made when the cache is gone.
	ours := in.StopHookActive && (in.SessionID == "" || !old.known || slices.Contains(old.Held, in.SessionID))
	mayBlock := mode == Block && !ours && turn

	next, changed := old, false
	var fresh []check.Finding
	if !sameInputs(old.Inputs, ins) || old.Secret {
		reported := map[string]bool{}
		for _, k := range old.Reported {
			reported[k] = true
		}
		findings := check.Run(p)
		for _, f := range findings {
			if f.Rule == "S001" || !reported[f.Key] {
				fresh = append(fresh, f)
			}
		}
		next, changed = newCache(ins, findings, old), true
	}
	var asks []string
	if p.Handoff.Exists {
		pr := follow(env, p, in, old.Progress, ins["handoff"], g)
		canAsk := p.Config.Auto && mayBlock
		what := due(env, p, in, &pr, g, canAsk)
		big := false
		if limit := p.Config.OffloadAt; canAsk && limit > 0 {
			tokens := chatTokens(in.TranscriptPath)
			var marks []chatMark
			if big, marks = offload(old.Chats, in.SessionID, tokens, limit); !slices.Equal(marks, old.Chats) {
				next.Chats, changed = marks, true
			}
			if big {
				asks = append(asks, fmt.Sprintf(askOffload, about(tokens)))
			}
		}
		if what != "" && !big { // offloading updates HANDOFF.md too
			asks = append(asks, fmt.Sprintf(askUpdate, what))
		}
		if canAsk && p.AllTicked() && pr.Closed != taskKey(p) {
			asks = append(asks, askClose)
			pr.Closed = taskKey(p)
		}
		if old.Progress == nil || !reflect.DeepEqual(pr, *old.Progress) {
			next.Progress, changed = &pr, true
		}
	}
	errs, _ := check.Counts(fresh)
	blocks := mayBlock && errs > 0 || len(asks) > 0
	if held := hold(old.Held, in.SessionID, blocks); !slices.Equal(held, old.Held) {
		next.Held, changed = held, true
	}
	var saveErr error
	if changed && turn {
		saveErr = saveCache(env.Root, next)
	}
	if saveErr != nil {
		mayBlock, asks = false, nil
	}
	if len(fresh) == 0 && len(asks) == 0 {
		return nil, saveErr
	}

	body := check.Text(fresh) + adviceFor(fresh)
	var out any
	switch {
	case errs > 0 && mayBlock:
		out = map[string]any{
			"decision": "block",
			"reason": "handoff: HANDOFF.md, CLAUDE.md or the settings need a fix before you stop (" + check.Summary(fresh) + "):\n" +
				body + strings.Join(asks, "") + "Fix the errors, then finish. This check asks only once.",
		}
	case len(asks) > 0:
		if len(fresh) > 0 {
			body = "The check also found " + check.Summary(fresh) + ":\n" + body
		}
		// Keeps the agent going like a block, but is not shown as an error.
		out = map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "Stop",
				"additionalContext": strings.Join(asks, "") + body + "Then finish as you meant to.",
			},
		}
	default:
		out = map[string]any{
			"systemMessage": "handoff: " + check.Summary(fresh) + "\n" + strings.TrimRight(body, "\n"),
		}
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return data, saveErr
}

const (
	askUpdate  = "handoff: %s. Update HANDOFF.md now, so that another session or account can carry on from it: \"Working on\", \"Done\", \"Open\", \"Code state\", and new decisions or lessons under \"Still to move\". Read HANDOFF.md again first: another session may have changed it, and what it says about other work must stay. Don't add a log. Tell the user in a few words that you updated it. If it already covers this work, or the work is not worth keeping, leave it as it is.\n"
	askOffload = "handoff: this chat holds %s. Move its state into HANDOFF.md now, so that a new session can carry on without this chat: the task and what the user asked for, what is done and the next step, decisions with their reasons, what was tried and failed, and under \"Key files\" the files to read (their paths, not their content). Read HANDOFF.md again first: another session may have changed it, and what it says about other work must stay. Keep it short and don't add a log. Then tell the user in a sentence or two that the state is in HANDOFF.md, and that /clear, now or before a longer break, carries on from it with a small chat. If you are in the middle of something that still needs this chat, tell them that instead.\n"
	askClose   = "handoff: every item under \"Open\" in HANDOFF.md is ticked, so the task looks done. Run /handoff:done now: it shows the user the change to CLAUDE.md and waits for their yes before it resets HANDOFF.md. If more work on this task is coming, add it under \"Open\" instead.\n"
	askInit    = "handoff: this project has no HANDOFF.md yet. Before you start work that changes files here (not for a quick question), run /handoff:init yourself, as its section \"When you run it on your own\" says, and tell the user in a line what you created.\n"

	offerClose = "handoff: every item under \"Open\" in HANDOFF.md is ticked, so the task looks done. Offer the user to close it with /handoff:done before new work starts.\n"
)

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
// under "Open" are all ticked gets an offer to close it. It also says when
// work happened that HANDOFF.md does not cover, for example because the last
// session hit its usage limit before it could write it down.
func SessionStart(env Env, in Input) ([]byte, error) {
	if in.AgentID != "" {
		return nil, nil // a subagent that was compacted; the handoff is not about its work
	}
	if !exists(env.Root, check.HandoffFile) {
		cfg, _ := check.LoadConfig(env.Root, env.GlobalConfig)
		uses := exists(env.Root, check.ConfigFile)
		switch {
		case cfg.Auto && (uses || exists(env.Root, check.ClaudeFile) && env.Git.IsRepo()):
			return contextJSON(askInit, "")
		case uses:
			return contextJSON("handoff: this project uses handoff, but HANDOFF.md is missing. Suggest /handoff:init to the user.", "")
		}
		return nil, nil
	}
	g, unlock, turn := takeTurn(env) // first, so that the rules can use its git status
	defer unlock()
	p, ins := load(env, g)
	if !p.Handoff.Exists {
		return contextJSON("handoff: HANDOFF.md could not be read just now: another program may have it open. Read it before you start, and don't make a new one.", "")
	}
	turn = turn && len(p.Unreadable) == 0
	findings := check.Run(p)
	old := loadCache(env.Root)
	pr := follow(env, p, in, old.Progress, ins["handoff"], g)
	behind := uncovered(env, pr, g)
	if behind != "" {
		pr.tell(in.SessionID, g.log)
	}
	offer := p.Config.Auto && p.AllTicked() && pr.Closed != taskKey(p)
	if offer {
		pr.Closed = taskKey(p)
	}
	old.Progress = &pr
	var saveErr error
	if turn {
		saveErr = saveCache(env.Root, newCache(ins, findings, old))
	}

	var b strings.Builder
	if env.Linked {
		b.WriteString("handoff: this folder is a linked work tree, and git leaves HANDOFF.md out of it. This project's HANDOFF.md is " + filepath.Join(env.Root, check.HandoffFile) + ". Keep the state of your work there, next to what it says about other work, and don't make a second one here.\n")
	}
	secret := false
	for _, f := range findings {
		if f.Rule == "S001" && f.File == check.HandoffFile {
			secret = true
		}
	}
	if len(findings) > 0 {
		fmt.Fprintf(&b, "handoff: HANDOFF.md check found %s:\n%s", check.Summary(findings), check.Text(findings))
		b.WriteString(adviceFor(findings))
	}
	switch {
	case behind != "" && !p.WorkingFilled():
		b.WriteString("handoff: HANDOFF.md names no open task, but " + behind + ". To carry on with recent work, check git log and git status.\n")
	case behind != "":
		b.WriteString("handoff: HANDOFF.md may be behind: " + behind + ". Check git log and git status before you rely on it.\n")
	case len(findings) == 0:
		b.WriteString("handoff: HANDOFF.md checks clean. It holds the state of the work in progress; read it before you start.\n")
	}
	if offer {
		b.WriteString(offerClose)
	}
	if secret {
		b.WriteString("\nHANDOFF.md was not loaded because it holds a secret (S001). Ask the user to remove it; do not open the file to read the value.\n")
	} else {
		text := p.Handoff.Text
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
	msg := ""
	if !secret {
		msg = coldChat(p, in, behind)
	}
	out, err := contextJSON(b.String(), msg)
	if err != nil {
		return nil, err
	}
	return out, saveErr
}

// contextJSON is a SessionStart output: text for the agent, and a line for
// the user unless it is "".
func contextJSON(text, message string) ([]byte, error) {
	out := map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "SessionStart",
			"additionalContext": text,
		},
	}
	if message != "" {
		out["systemMessage"] = message
	}
	return json.Marshal(out)
}
