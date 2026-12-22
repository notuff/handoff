package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/notuff/handoff/checker/internal/check"
)

// Offloading: the state of the work lives in HANDOFF.md, so that the chat
// itself can be small. A plugin cannot clear or compact a chat, and nothing
// tells it that the prompt cache is about to expire. So the Stop hook has a
// big chat written down early (offload), PreCompact keeps the summary short,
// and SessionStart tells the user when a cold chat costs more than a new one.

// chatMark is the size at which a chat was last asked to offload.
type chatMark struct {
	ID     string `json:"id"`
	Tokens int    `json:"tokens"`
}

const maxChats = 20 // how many chats the cache remembers

// offload reports whether to ask the chat to write its state down: when it
// holds limit tokens, and again each time it grew by as many. A chat that was
// compacted counts from its new size.
func offload(marks []chatMark, id string, tokens, limit int) (ask bool, next []chatMark) {
	if limit <= 0 || tokens <= 0 || id == "" {
		return false, marks
	}
	last := chatMark{ID: id}
	for _, m := range marks {
		if m.ID == id {
			last = m
		} else {
			next = append(next, m)
		}
	}
	switch {
	case tokens >= limit && tokens >= last.Tokens+limit:
		ask, last.Tokens = true, tokens
	case tokens < last.Tokens:
		last.Tokens = tokens
	default:
		return false, marks
	}
	next = append(next, last)
	if len(next) > maxChats {
		next = next[len(next)-maxChats:]
	}
	return ask, next
}

// chatTokens reads from the end of a transcript how many tokens the chat
// holds: those of the last request and its answer. It returns 0 when it
// cannot tell. The transcript format is not documented, so nothing may
// depend on this but the offer to offload.
func chatTokens(path string) int {
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = home + rest
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0
	}
	// Tool output between two answers can be large: read more when needed.
	for size := int64(256 << 10); size <= 32<<20; size *= 8 {
		from := max(fi.Size()-size, 0)
		data := make([]byte, fi.Size()-from)
		if _, err := f.ReadAt(data, from); err != nil && err != io.EOF {
			return 0
		}
		if n, found := lastTokens(data); found || from == 0 {
			return n
		}
	}
	return 0
}

// lastTokens finds the last answer in a piece of a transcript. found is also
// true when the chat was compacted after it, which makes the size unknown.
func lastTokens(data []byte) (tokens int, found bool) {
	for len(data) > 0 {
		data = bytes.TrimRight(data, "\r\n")
		i := bytes.LastIndexByte(data, '\n')
		line := data[i+1:]
		data = data[:i+1]
		if !bytes.Contains(line, []byte(`"usage"`)) && !bytes.Contains(line, []byte(`"compact_boundary"`)) {
			continue
		}
		var rec struct {
			Type      string `json:"type"`
			Subtype   string `json:"subtype"`
			Sidechain bool   `json:"isSidechain"`
			Message   struct {
				Usage struct {
					Input  int `json:"input_tokens"`
					Write  int `json:"cache_creation_input_tokens"`
					Read   int `json:"cache_read_input_tokens"`
					Output int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Sidechain {
			continue
		}
		if rec.Subtype == "compact_boundary" {
			return 0, true
		}
		u := rec.Message.Usage
		if n := u.Input + u.Write + u.Read + u.Output; rec.Type == "assistant" && n > 0 {
			return n, true
		}
	}
	return 0, false
}

// about writes a number of tokens to the nearest thousand.
func about(tokens int) string {
	k := (tokens + 500) / 1000
	if k >= 1000 {
		return fmt.Sprintf("about %d,%03d,000 tokens", k/1000, k%1000)
	}
	return fmt.Sprintf("about %d,000 tokens", k)
}

// coldChat returns the line for the user when they reopen a big chat that is
// no longer in the prompt cache, "" when there is nothing to say.
func coldChat(p *check.Project, in Input, behind string) string {
	limit := p.Config.OffloadAt
	if limit <= 0 || !in.CacheExpired || in.ContextTokens < limit {
		return ""
	}
	msg := "handoff: this chat holds " + about(in.ContextTokens) + " and is no longer cached, so your next message has to process all of it again. "
	switch {
	case !p.WorkingFilled():
		return msg + "For something new, /clear starts with a small chat. HANDOFF.md names no open task, so what only this chat knows would be lost."
	case behind != "":
		return msg + "/clear carries on from HANDOFF.md with a small chat, but the file may be behind: " + behind + " since it last changed."
	}
	return msg + "/clear carries on from HANDOFF.md with a small chat."
}

// maxOffloaded is the longest HANDOFF.md that PreCompact relies on. It must
// fit in the instructions, and in what SessionStart loads afterwards.
const maxOffloaded = 8000

// PreCompact returns instructions for the summary that replaces the chat when
// it is compacted, by /compact, because it is full, or because the user is
// away. SessionStart loads HANDOFF.md again after that, so the summary need
// not repeat it. When the file cannot be relied on it returns nothing, and
// the summary stays complete.
func PreCompact(env Env, in Input) ([]byte, error) {
	if in.AgentID != "" {
		return nil, nil // a subagent; the handoff is not about its work
	}
	data, err := os.ReadFile(filepath.Join(env.Root, check.HandoffFile))
	if err != nil {
		return nil, nil
	}
	p := check.Load(env.Root, env.Git, env.Today, env.GlobalConfig)
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !p.Config.Auto || p.Config.OffloadAt <= 0 || !p.WorkingFilled() || len(text) > maxOffloaded {
		return nil, nil
	}
	for _, f := range check.Run(p) {
		if f.Rule == "S001" {
			return nil, nil
		}
	}
	g := snapGit(env)
	pr := follow(loadCache(env.Root).Progress, hash(data), g, env.Now)
	var b strings.Builder
	b.WriteString("HANDOFF.md, shown below, is loaded again right after this compaction, so don't repeat what it says; refer to it. Keep the summary short and spend it on what the file does not hold: the user's latest requests, corrections and limits, in the user's own words; what was being done at this moment and the next step; findings, exact names and values that are still needed; what was tried and failed; and anything promised to the user. When in doubt, keep it.\n")
	if behind := uncovered(env, pr, g); behind != "" {
		b.WriteString("HANDOFF.md may be behind: " + behind + " since it last changed. Describe that work in full.\n")
	}
	b.WriteString("\n--- HANDOFF.md ---\n" + text)
	return []byte(b.String()), nil
}
