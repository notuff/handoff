package hook

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/notuff/handoff/checker/internal/check"
)

// agentTime is how long an agent that a chat started may go on in the
// background, in seconds.
const agentTime = 60 * 60

var (
	agentTools = regexp.MustCompile(`^(?:Agent|Task|Workflow|SendMessage)$`)
	readTools  = regexp.MustCompile(`^(?:Read|Grep|Glob)$`)
	editTools  = regexp.MustCompile(`^(?:Edit|MultiEdit|Write)$`)
	commitCall = regexp.MustCompile(`\b(?:commit|merge|cherry-pick|revert|am)\b`)
)

// span is the time in which a tool call ran, in Unix seconds.
type span struct{ from, to int64 }

func during(spans []span, at int64) bool {
	return slices.ContainsFunc(spans, func(s span) bool { return s.from-1 <= at && at <= s.to+1 })
}

// chat holds the tool calls in the transcript of a chat that can have made a
// commit or changed HANDOFF.md.
type chat struct {
	id      string // the session id
	start   int64  // time of the first line that was read, 0 for none
	commits []span
	writes  []span // calls that name HANDOFF.md, and do more than read
	edits   []span // those of them that certainly change a file
	agents  []span // an agent can do both
}

// readChats reads the transcripts in dir of the chats that were active around
// the given time or later.
// Claude Code keeps those of one project together. Their format is not
// documented: what cannot be read is left out, and then nobody made a commit.
func readChats(dir string, since int64) (chats []chat) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if !ok || e.IsDir() {
			continue
		}
		// A call is written down before it runs, which can take a while.
		if fi, err := e.Info(); err != nil || fi.ModTime().Unix() < since-agentTime {
			continue
		}
		c := readChat(filepath.Join(dir, e.Name()), since-agentTime)
		c.id = id
		chats = append(chats, c)
	}
	return chats
}

// readChat reads the end of a transcript, from the given time on.
func readChat(path string, since int64) chat {
	f, err := os.Open(path)
	if err != nil {
		return chat{}
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return chat{}
	}
	for size := int64(256 << 10); ; size *= 8 {
		from := max(fi.Size()-size, 0)
		data := make([]byte, fi.Size()-from)
		if _, err := f.ReadAt(data, from); err != nil && err != io.EOF {
			return chat{}
		}
		if c := parseChat(data); from == 0 || size >= 16<<20 || c.start > 0 && c.start <= since {
			return c
		}
	}
}

func parseChat(data []byte) (c chat) {
	type call struct {
		list *[]span
		i    int
	}
	open := map[string][]call{} // calls without a result yet, by id
	for _, line := range bytes.Split(data, []byte("\n")) {
		var rec struct {
			Time    time.Time `json:"timestamp"`
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Time.IsZero() {
			continue
		}
		now := rec.Time.Unix()
		if c.start == 0 {
			c.start = now
		}
		var content []struct {
			Type   string          `json:"type"`
			ID     string          `json:"id"`
			Name   string          `json:"name"`
			Input  json.RawMessage `json:"input"`
			Result string          `json:"tool_use_id"`
		}
		if json.Unmarshal(rec.Message.Content, &content) != nil {
			continue // text only
		}
		for _, x := range content {
			add := func(list *[]span) {
				open[x.ID] = append(open[x.ID], call{list, len(*list)})
				*list = append(*list, span{now, now + agentTime})
			}
			switch {
			case x.Type == "tool_result":
				for _, o := range open[x.Result] {
					(*o.list)[o.i].to = now
				}
				delete(open, x.Result)
			case x.Type != "tool_use" || readTools.MatchString(x.Name):
			case agentTools.MatchString(x.Name):
				c.agents = append(c.agents, span{now, now + agentTime})
			default:
				edit := editTools.MatchString(x.Name)
				if !edit && commitCall.Match(x.Input) {
					add(&c.commits)
				}
				if bytes.Contains(x.Input, []byte(check.HandoffFile)) {
					add(&c.writes)
					if edit {
						add(&c.edits)
					}
				}
			}
		}
	}
	return c
}

// who returns the chats that had one of the listed calls running at that
// time, or else an agent.
func who(chats []chat, at int64, calls func(chat) []span) (found []chat) {
	for _, list := range []func(chat) []span{calls, func(c chat) []span { return c.agents }} {
		for _, c := range chats {
			if during(list(c), at) {
				found = append(found, c)
			}
		}
		if len(found) > 0 {
			break
		}
	}
	return found
}

// unknownTo returns the chat that made a commit when HANDOFF.md, which another
// chat changed after that, cannot tell of it. It returns "" when the commit
// is covered or when the transcripts don't tell: a needless request is worse
// for everyone who works in one chat than a missed one for the few who don't.
func unknownTo(chats []chat, c looseCommit, changed int64, told func(chat string) int64) string {
	makers := who(chats, c.At, func(c chat) []span { return c.commits })
	writers := who(chats, changed, func(c chat) []span { return c.writes })
	if len(makers) == 0 || len(writers) == 0 {
		return ""
	}
	for _, w := range writers {
		if told(w.id) >= c.Log || slices.ContainsFunc(makers, func(m chat) bool { return m.id == w.id }) {
			return ""
		}
	}
	for _, m := range makers {
		// The file can hold what the maker wrote before the last change, also
		// just before the commit.
		if slices.ContainsFunc(m.edits, func(s span) bool { return s.to >= c.At-int64(quiet/time.Second) }) {
			return ""
		}
	}
	return makers[0].id
}
