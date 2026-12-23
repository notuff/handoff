package check

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Severity of a finding.
type Severity string

const (
	Error Severity = "error"
	Warn  Severity = "warn"
)

// Finding is one problem in one file. Messages never contain a secret.
type Finding struct {
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	File     string   `json:"file"`
	Line     int      `json:"line,omitempty"`
	Message  string   `json:"message"`
	// Key identifies the finding across runs without its line number, so a
	// finding is reported once even when lines move. It holds only the rule,
	// the file name and a short hash.
	Key string `json:"-"`
}

// Rule is one check.
type Rule struct {
	ID       string
	Severity Severity
	Profile  string // "" for a core rule
	Locked   bool   // cannot be switched off or changed in severity
	Summary  string
	fn       func(p *Project, r *reporter)
}

type reporter struct {
	rule *Rule
	sev  Severity
	out  []Finding
}

func (r *reporter) add(file string, line int, disc, msg string) {
	h := sha256.Sum256([]byte(disc))
	r.out = append(r.out, Finding{
		Rule:     r.rule.ID,
		Severity: r.sev,
		File:     file,
		Line:     line,
		Message:  msg,
		Key:      r.rule.ID + ":" + file + ":" + hex.EncodeToString(h[:6]),
	})
}

// Rules lists every rule in the order they run.
var Rules = []*Rule{
	{ID: "S001", Severity: Error, Locked: true, Summary: "No tokens, keys, passwords or private keys in HANDOFF.md or CLAUDE.md", fn: checkS001},
	{ID: "H001", Severity: Error, Summary: "HANDOFF.md exists next to CLAUDE.md", fn: checkH001},
	{ID: "H002", Severity: Error, Summary: "All core sections are present", fn: checkH002},
	{ID: "H003", Severity: Error, Summary: `"Last updated" has a valid date (YYYY-MM-DD)`, fn: checkH003},
	{ID: "H004", Severity: Warn, Summary: `"Last updated" is not older than stale_days while "Working on" is filled`, fn: checkH004},
	{ID: "H005", Severity: Warn, Summary: "HANDOFF.md stays under max_lines", fn: checkH005},
	{ID: "H006", Severity: Warn, Summary: "No repeated dated entries", fn: checkH006},
	{ID: "H007", Severity: Error, Summary: `"Still to move" is empty when "Working on" is empty`, fn: checkH007},
	{ID: "H008", Severity: Warn, Summary: `Every item under "Open" is a checkbox`, fn: checkH008},
	{ID: "C001", Severity: Warn, Summary: `CLAUDE.md holds the "Working across sessions" section`, fn: checkC001},
	{ID: "C002", Severity: Error, Summary: "Every line of the settings files can be read", fn: checkC002},
	{ID: "C003", Severity: Warn, Summary: "Every setting in the settings files exists", fn: checkC003},
	{ID: "P001", Severity: Error, Summary: "No email addresses, phone numbers or denylisted names in tracked CLAUDE.md or HANDOFF.md", fn: checkP001},
	{ID: "P002", Severity: Error, Summary: "CLAUDE.md and HANDOFF.md are ignored by git when private = true", fn: checkP002},
	{ID: "K001", Severity: Warn, Profile: "coding", Summary: `The branch named in "Working on" exists in git`, fn: checkK001},
	{ID: "K002", Severity: Warn, Profile: "coding", Summary: "That branch is the one checked out", fn: checkK002},
	{ID: "K003", Severity: Warn, Profile: "coding", Summary: `"Uncommitted changes" agrees with git status`, fn: checkK003},
	{ID: "K004", Severity: Warn, Profile: "coding", Summary: `"Tests" names a command and a date`, fn: checkK004},
	{ID: "K005", Severity: Warn, Profile: "coding", Summary: `Every path under "Key files" exists`, fn: checkK005},
}

// Run applies every rule that fits the project's profile and config.
func Run(p *Project) []Finding {
	profile := p.Profile()
	var all []Finding
	for _, rule := range Rules {
		if rule.Profile != "" && rule.Profile != profile {
			continue
		}
		sev := rule.Severity
		if !rule.Locked {
			switch p.Config.Rules[rule.ID] {
			case "off":
				continue
			case "warn":
				sev = Warn
			case "error":
				sev = Error
			}
		}
		r := &reporter{rule: rule, sev: sev}
		rule.fn(p, r)
		for _, f := range r.out {
			if !rule.Locked {
				f.Message = maskSecrets(f.Message, f.Message, p.line(f))
			}
			all = append(all, f)
		}
	}
	order := map[string]int{HandoffFile: 1, ClaudeFile: 2, ConfigFile: 3} // others, 0, first
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.File != b.File {
			return order[a.File] < order[b.File]
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Rule < b.Rule
	})
	return all
}

// line returns the text of the line a finding is about, "" for none.
func (p *Project) line(f Finding) string {
	for _, d := range docs(p) {
		if d.Name == f.File && f.Line > 0 {
			return d.Lines[f.Line-1].Text
		}
	}
	return ""
}

// Counts returns the number of errors and warnings.
func Counts(fs []Finding) (errs, warns int) {
	for _, f := range fs {
		if f.Severity == Error {
			errs++
		} else {
			warns++
		}
	}
	return
}

func docs(p *Project) []*Doc { return []*Doc{p.Handoff, p.Claude} }

// S001: secrets.
func checkS001(p *Project, r *reporter) {
	for _, d := range docs(p) {
		for _, ln := range d.Lines {
			for _, m := range findSecrets(ln.Text) {
				if p.Config.SecretAllow[m.hash] {
					continue
				}
				r.add(d.Name, ln.N, m.hash, fmt.Sprintf("%s (%s): remove it and name the credential instead", m.kind, m.mask))
			}
		}
	}
}

// H001: HANDOFF.md exists.
func checkH001(p *Project, r *reporter) {
	switch {
	case p.cannotRead(HandoffFile):
		r.add(HandoffFile, 0, "unreadable", "HANDOFF.md cannot be read: another program may have it open")
	case !p.Handoff.Exists:
		r.add(HandoffFile, 0, "", "HANDOFF.md is missing: run /handoff:init")
	}
}

func (p *Project) cannotRead(name string) bool { return contains(p.Unreadable, name) }

var coreSections = []string{"Working on", "Done", "Open", "Waiting on", "Problems", "Still to move"}

// H002: the six core sections.
func checkH002(p *Project, r *reporter) {
	if !p.Handoff.Exists {
		return
	}
	for _, s := range coreSections {
		if p.Handoff.Section(s) == nil {
			r.add(HandoffFile, 0, s, fmt.Sprintf(`the "## %s" section is missing`, s))
		}
	}
}

var dateRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(?:$|[\s,T])`)

func parseDate(v string) (time.Time, bool) {
	m := dateRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", m[1])
	return t, err == nil
}

// H003: "Last updated" has a valid date.
func checkH003(p *Project, r *reporter) {
	if !p.Handoff.Exists {
		return
	}
	v, line, ok := p.Handoff.Field("Last updated")
	if !ok {
		r.add(HandoffFile, 0, "missing", `the "**Last updated:** YYYY-MM-DD" line is missing`)
		return
	}
	if _, ok := parseDate(v); !ok {
		r.add(HandoffFile, line, "invalid", "Last updated has no valid date: use YYYY-MM-DD")
	}
}

// workingFilled reports whether "Working on" holds a task. The coding
// profile's Branch line alone does not count.
func workingFilled(p *Project) bool {
	s := p.Handoff.Section("Working on")
	if s == nil {
		return false
	}
	for _, ln := range s.Content() {
		if !strings.Contains(strings.ToLower(ln.Text), "**branch:**") {
			return true
		}
	}
	return false
}

// H004: stale while work is open.
func checkH004(p *Project, r *reporter) {
	if !p.Handoff.Exists {
		return
	}
	v, line, ok := p.Handoff.Field("Last updated")
	if !ok {
		return
	}
	date, ok := parseDate(v)
	if !ok || !workingFilled(p) {
		return
	}
	days := int(p.Today.Sub(date).Hours() / 24)
	if days > p.Config.StaleDays {
		r.add(HandoffFile, line, "", fmt.Sprintf("Last updated is %d days old (%s), but \"Working on\" is still filled", days, date.Format("2006-01-02")))
	}
}

// H005: the file stays short.
func checkH005(p *Project, r *reporter) {
	if n := len(p.Handoff.Lines); p.Handoff.Exists && n > p.Config.MaxLines {
		r.add(HandoffFile, 0, "", fmt.Sprintf("the file has %d lines, more than max_lines (%d): overwrite it, don't grow a log", n, p.Config.MaxLines))
	}
}

var datedLineRe = regexp.MustCompile(`^\s*(?:[-*+]\s+(?:\[[ xX]\]\s+)?)?(?:\*\*|__)?\d{4}-\d{2}-\d{2}`)

// H006: no log of dated entries.
func checkH006(p *Project, r *reporter) {
	count := 0
	for _, ln := range p.Handoff.Lines {
		if ln.InCode || !datedLineRe.MatchString(ln.Text) {
			continue
		}
		count++
		if count == 3 {
			r.add(HandoffFile, ln.N, "", "three or more lines start with a date: the file is growing into a log")
			return
		}
	}
}

// H007: task closed without moving the notes.
func checkH007(p *Project, r *reporter) {
	if !p.Handoff.Exists {
		return
	}
	w, m := p.Handoff.Section("Working on"), p.Handoff.Section("Still to move")
	if w == nil || m == nil || workingFilled(p) {
		return
	}
	if n := len(m.Content()); n > 0 {
		r.add(HandoffFile, m.Line, "", fmt.Sprintf(`"Still to move" has %d items, but "Working on" is empty: move them into CLAUDE.md (/handoff:done)`, n))
	}
}

var (
	topItemRe  = regexp.MustCompile(`^ ?[-*+]\s+`)
	checkboxRe = regexp.MustCompile(`^ ?[-*+]\s+\[[ xX]\]`)
)

// H008: Open items are checkboxes.
func checkH008(p *Project, r *reporter) {
	s := p.Handoff.Section("Open")
	if s == nil {
		return
	}
	for _, ln := range s.Body {
		if ln.InCode || !topItemRe.MatchString(ln.Text) || checkboxRe.MatchString(ln.Text) {
			continue
		}
		r.add(HandoffFile, ln.N, ln.Text, `item under "Open" is not a checkbox: use "- [ ]" or "- [x]"`)
	}
}

// C001: the session section in CLAUDE.md.
func checkC001(p *Project, r *reporter) {
	switch {
	case p.cannotRead(ClaudeFile):
		r.add(ClaudeFile, 0, "unreadable", "CLAUDE.md cannot be read: another program may have it open")
	case !p.Claude.Exists:
		r.add(ClaudeFile, 0, "missing", "CLAUDE.md is missing: run /handoff:init")
	case !p.Claude.HasHeading("Working across"):
		r.add(ClaudeFile, 0, "section", `CLAUDE.md has no "Working across sessions" section: run /handoff:init`)
	}
}

// C002: settings that cannot be read.
func checkC002(p *Project, r *reporter) { configProblems(p, r, false) }

// C003: settings that do not exist.
func checkC003(p *Project, r *reporter) { configProblems(p, r, true) }

func configProblems(p *Project, r *reporter, unknown bool) {
	for _, c := range p.ConfigProblems {
		if c.Unknown == unknown {
			r.add(c.File, c.Line, c.Msg, c.Msg)
		}
	}
}

var (
	emailRe      = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	intlPhoneRe  = regexp.MustCompile(`\+\d{1,3}[ .\-]?\(?\d{1,4}\)?(?:[ .\-]?\d{2,4}){2,4}`)
	localPhoneRe = regexp.MustCompile(`\b0\d{1,3}[ /.\-]?\d{2,3}(?:[ .\-]?\d{2}){2,3}\b`)
)

func digits(s string) int {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n++
		}
	}
	return n
}

// P001: personal data in files tracked by git. It reads the text first: most
// files hold none, and then git need not start.
func checkP001(p *Project, r *reporter) {
	for _, d := range docs(p) {
		found := &reporter{rule: r.rule, sev: r.sev}
		for _, ln := range d.Lines {
			for _, e := range emailRe.FindAllString(ln.Text, -1) {
				low := strings.ToLower(e)
				if strings.Contains(low, "noreply") || strings.HasPrefix(low, "git@") {
					continue
				}
				found.add(d.Name, ln.N, e, "email address in a file tracked by git: remove it or keep the file out of git")
			}
			for _, re := range []*regexp.Regexp{intlPhoneRe, localPhoneRe} {
				for _, ph := range re.FindAllString(ln.Text, -1) {
					if n := digits(ph); n >= 9 && n <= 15 {
						found.add(d.Name, ln.N, ph, "phone number in a file tracked by git: remove it or keep the file out of git")
					}
				}
			}
			low := strings.ToLower(ln.Text)
			for _, name := range p.Config.Denylist {
				if name != "" && strings.Contains(low, strings.ToLower(name)) {
					found.add(d.Name, ln.N, name, "name from the denylist in a file tracked by git: remove it or keep the file out of git")
				}
			}
		}
		if len(found.out) > 0 && p.Git.Tracked(d.Name) {
			r.out = append(r.out, found.out...)
		}
	}
}

// P002: private files stay out of git.
func checkP002(p *Project, r *reporter) {
	if !p.Config.Private || !p.Git.IsRepo() {
		return
	}
	for _, d := range docs(p) {
		if !d.Exists {
			continue
		}
		switch {
		case p.Git.Tracked(d.Name):
			r.add(d.Name, 0, "tracked", fmt.Sprintf("%s is tracked by git although private = true: run git rm --cached %s", d.Name, d.Name))
		case !p.Git.Ignored(d.Name):
			r.add(d.Name, 0, "ignored", fmt.Sprintf("%s is not ignored by git although private = true: add /%s to .git/info/exclude", d.Name, d.Name))
		}
	}
}

var branchRe = regexp.MustCompile(`(?i)\*\*Branch:\*\*\s*(.*)$`)

// branch returns the branch named in "Working on" and its line, or "".
func branch(p *Project) (string, int) {
	s := p.Handoff.Section("Working on")
	if s == nil || !p.Git.IsRepo() {
		return "", 0
	}
	for _, ln := range s.Body {
		if ln.InCode {
			continue
		}
		m := branchRe.FindStringSubmatch(ln.Text)
		if m == nil {
			continue
		}
		b := fieldPart(m[1])
		switch strings.ToLower(b) {
		case "", "none", "-", "n/a":
			return "", 0
		}
		if hasPlaceholder(b) {
			return "", 0
		}
		return b, ln.N
	}
	return "", 0
}

// K001: the branch exists.
func checkK001(p *Project, r *reporter) {
	if b, line := branch(p); b != "" && !p.Git.BranchExists(b) {
		r.add(HandoffFile, line, b, fmt.Sprintf("branch %q does not exist in git", b))
	}
}

// K002: the branch is checked out.
func checkK002(p *Project, r *reporter) {
	b, line := branch(p)
	if b == "" || !p.Git.BranchExists(b) {
		return
	}
	switch cur := p.Git.Current(); {
	case cur == "":
		r.add(HandoffFile, line, b, fmt.Sprintf("Working on names branch %q, but no branch is checked out", b))
	case cur != b:
		r.add(HandoffFile, line, b, fmt.Sprintf("Working on names branch %q, but %q is checked out", b, cur))
	}
}

var noneRe = regexp.MustCompile(`(?i)^(?:none|nothing|no changes|no uncommitted|clean)\b`)

// changedFiles are the uncommitted files, without the handoff's own files.
func changedFiles(p *Project) []string {
	var out []string
	for _, path := range p.Git.Changed() {
		if !OwnFile(path) {
			out = append(out, path)
		}
	}
	return out
}

// K003: "Uncommitted changes" agrees with git status.
func checkK003(p *Project, r *reporter) {
	if !p.Git.IsRepo() {
		return
	}
	v, line, ok := p.Handoff.Field("Uncommitted changes")
	if !ok || v == "" || hasPlaceholder(v) {
		return
	}
	changed := changedFiles(p)
	claimsNone := noneRe.MatchString(strings.Trim(v, "`*_ "))
	switch {
	case claimsNone && len(changed) > 0:
		r.add(HandoffFile, line, "dirty", fmt.Sprintf(`"Uncommitted changes" says none, but git status shows %d changed files`, len(changed)))
	case !claimsNone && len(changed) == 0:
		r.add(HandoffFile, line, "clean", `"Uncommitted changes" names changes, but git status shows a clean tree`)
	}
}

var (
	commandRe = regexp.MustCompile("`[^`]+`")
	anyDateRe = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`)
	noTestsRe = regexp.MustCompile(`(?i)^(?:none|no tests)\b`)
	keyFileRe = regexp.MustCompile("`([^`]+)`")
	lineSufRe = regexp.MustCompile(`:\d+(?:-\d+)?$`)
)

// K004: "Tests" names a command and a date.
func checkK004(p *Project, r *reporter) {
	v, line, ok := p.Handoff.Field("Tests")
	if !ok || v == "" || hasPlaceholder(v) || noTestsRe.MatchString(v) {
		return
	}
	if !commandRe.MatchString(v) || !anyDateRe.MatchString(v) {
		r.add(HandoffFile, line, "", `"Tests" should name the command (in backticks) and the date it ran (YYYY-MM-DD)`)
	}
}

// K005: key files exist.
func checkK005(p *Project, r *reporter) {
	s := p.Handoff.Section("Key files")
	if s == nil {
		return
	}
	for _, ln := range s.Body {
		if ln.InCode || !topItemRe.MatchString(ln.Text) {
			continue
		}
		m := keyFileRe.FindStringSubmatch(ln.Text)
		if m == nil {
			continue
		}
		path := strings.TrimSpace(m[1])
		if path == "" || hasPlaceholder(path) || strings.ContainsAny(path, "*?") || strings.Contains(path, "://") {
			continue
		}
		path = lineSufRe.ReplaceAllString(path, "")
		if !p.exists(path) {
			r.add(HandoffFile, ln.N, path, fmt.Sprintf("key file %q does not exist", path))
		}
	}
}
