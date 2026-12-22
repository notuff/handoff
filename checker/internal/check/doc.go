package check

import (
	"regexp"
	"strings"
	"unicode"
)

// Line is one line of a Markdown file.
type Line struct {
	N      int    // 1-based line number
	Text   string // the line without its line ending
	InCode bool   // inside a fenced code block, fence lines included
}

// Section is a heading and the lines under it, up to the next heading of the
// same or a higher level.
type Section struct {
	Level int
	Title string
	Line  int
	Body  []Line
}

// Doc is a parsed Markdown file.
type Doc struct {
	Name     string // path relative to the project root, with forward slashes
	Exists   bool
	Lines    []Line
	Sections []*Section
}

var headingRe = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+(.*?)[ \t]*#*[ \t]*$`)

// ParseDoc reads Markdown into lines and sections. Headings inside fenced
// code blocks are not headings.
func ParseDoc(name string, data []byte, exists bool) *Doc {
	d := &Doc{Name: name, Exists: exists}
	if !exists {
		return d
	}
	s := strings.TrimPrefix(string(data), "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return d
	}
	fence := ""
	for i, t := range strings.Split(s, "\n") {
		ln := Line{N: i + 1, Text: t}
		trimmed := strings.TrimLeft(t, " ")
		if fence == "" {
			if f := fenceStart(trimmed); f != "" {
				fence = f
				ln.InCode = true
			}
		} else {
			ln.InCode = true
			if strings.HasPrefix(trimmed, fence) && strings.TrimSpace(strings.TrimLeft(trimmed, fence[:1])) == "" {
				fence = ""
			}
		}
		d.Lines = append(d.Lines, ln)
	}

	type heading struct {
		idx, level int
		title      string
	}
	var hs []heading
	for i, ln := range d.Lines {
		if ln.InCode {
			continue
		}
		if m := headingRe.FindStringSubmatch(ln.Text); m != nil {
			hs = append(hs, heading{i, len(m[1]), strings.TrimSpace(m[2])})
		}
	}
	for k, h := range hs {
		end := len(d.Lines)
		for _, n := range hs[k+1:] {
			if n.level <= h.level {
				end = n.idx
				break
			}
		}
		d.Sections = append(d.Sections, &Section{
			Level: h.level,
			Title: h.title,
			Line:  d.Lines[h.idx].N,
			Body:  d.Lines[h.idx+1 : end],
		})
	}
	return d
}

func fenceStart(t string) string {
	for _, c := range []string{"```", "~~~"} {
		if strings.HasPrefix(t, c) {
			n := len(t) - len(strings.TrimLeft(t, c[:1]))
			return strings.Repeat(c[:1], n)
		}
	}
	return ""
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// Section returns the first H2 section whose title starts with prefix,
// ignoring case, or nil.
func (d *Doc) Section(prefix string) *Section {
	for _, s := range d.Sections {
		if s.Level == 2 && hasPrefixFold(s.Title, prefix) {
			return s
		}
	}
	return nil
}

// HasHeading reports whether any heading, at any level, starts with prefix.
func (d *Doc) HasHeading(prefix string) bool {
	for _, s := range d.Sections {
		if hasPrefixFold(s.Title, prefix) {
			return true
		}
	}
	return false
}

// Field finds the first line outside code of the form "**Name:** value"
// (optionally as a list item) and returns the value and its line number.
func (d *Doc) Field(name string) (string, int, bool) {
	re := fieldRe(name)
	for _, ln := range d.Lines {
		if ln.InCode {
			continue
		}
		if m := re.FindStringSubmatch(ln.Text); m != nil {
			return strings.TrimSpace(m[1]), ln.N, true
		}
	}
	return "", 0, false
}

func fieldRe(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^\s*(?:[-*+]\s+)?\*\*` + regexp.QuoteMeta(name) + `(?::\*\*|\*\*\s*:)\s*(.*)$`)
}

// fieldPart cuts a value at the next field on the same line, as in
// "feat/x · **PR:** none · **Base:** main".
func fieldPart(v string) string {
	for _, sep := range []string{"·", "|", " **"} {
		if i := strings.Index(v, sep); i >= 0 {
			v = v[:i]
		}
	}
	return strings.Trim(strings.TrimSpace(v), "`")
}

var (
	placeholderRe = regexp.MustCompile(`<[^<>\n]+>`)
	listMarkerRe  = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+(?:\[[ xX]\]\s*)?`)
)

// isPlaceholder reports whether t is only template placeholders such as
// "<next step>" or "<finished change> (<commit hash>)".
func isPlaceholder(t string) bool {
	if !placeholderRe.MatchString(t) {
		return false
	}
	for _, r := range placeholderRe.ReplaceAllString(t, "") {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func hasPlaceholder(t string) bool { return placeholderRe.MatchString(t) }

// meaningful reports whether a line outside code carries content: not blank,
// not a guidance quote or comment, not only a list marker or placeholder.
func meaningful(t string) bool {
	t = strings.TrimSpace(t)
	if t == "" || strings.HasPrefix(t, ">") || strings.HasPrefix(t, "<!--") {
		return false
	}
	t = strings.TrimSpace(listMarkerRe.ReplaceAllString(t, ""))
	return t != "" && !isPlaceholder(t)
}

// Content returns the lines of a section that carry content. Lines inside
// code blocks count, fence lines do not.
func (s *Section) Content() []Line {
	var out []Line
	for _, ln := range s.Body {
		if ln.InCode {
			t := strings.TrimSpace(ln.Text)
			if t == "" || strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				continue
			}
			out = append(out, ln)
			continue
		}
		if meaningful(ln.Text) {
			out = append(out, ln)
		}
	}
	return out
}
