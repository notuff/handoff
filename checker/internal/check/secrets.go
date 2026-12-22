package check

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"regexp"
	"strings"
	"unicode"
)

type secretPattern struct {
	kind  string
	re    *regexp.Regexp
	group int // submatch that holds the value; 0 is the whole match
	check func(value string) bool
}

var secretPatterns = []secretPattern{
	{kind: "GitHub token", re: regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36,}`)},
	{kind: "GitHub token", re: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`)},
	{kind: "Anthropic API key", re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{20,}`)},
	{kind: "API key", re: regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`)},
	{kind: "AWS access key", re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{kind: "Slack token", re: regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9\-]{10,}`)},
	{kind: "Google API key", re: regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}`)},
	{kind: "private key", re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`)},
	{kind: "JWT", re: regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`)},
	{
		kind:  "connection string with a password",
		re:    regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9+.\-]*://[^\s:/@]+:([^\s@/]+)@`),
		group: 1,
		check: realValue,
	},
	{
		kind:  "password or secret",
		re:    regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|passphrase|secret|client_secret|token|api[_\-]?key|access[_\-]?key|private[_\-]?key|auth[_\-]?token)\b["']?\s*(?:\*\*)?\s*[:=]\s*(?:\*\*)?\s*["']?([^\s"'` + "`" + `,;]+)`),
		group: 1,
		check: assignedValue,
	},
}

var (
	secretWordRe = regexp.MustCompile(`(?i)\b(?:key|keys|token|tokens|secret|secrets|password|credential|credentials|apikey|api_key)\b`)
	longTokenRe  = regexp.MustCompile(`[A-Za-z0-9+/=_\-]{32,}`)
)

type secretMatch struct {
	kind  string
	hash  string // SHA-256 hex of the value
	mask  string // first four characters, then ****
	start int
	end   int
}

// findSecrets returns the secrets in one line. Overlapping matches count once,
// the more specific pattern first.
func findSecrets(line string) []secretMatch {
	var out []secretMatch
	taken := func(s, e int) bool {
		for _, m := range out {
			if s < m.end && e > m.start {
				return true
			}
		}
		return false
	}
	for _, p := range secretPatterns {
		for _, loc := range p.re.FindAllStringSubmatchIndex(line, -1) {
			s, e := loc[2*p.group], loc[2*p.group+1]
			if s < 0 || taken(loc[0], loc[1]) {
				continue
			}
			v := line[s:e]
			if p.check != nil && !p.check(v) {
				continue
			}
			out = append(out, newMatch(p.kind, v, loc[0], loc[1]))
		}
	}
	if secretWordRe.MatchString(line) {
		for _, loc := range longTokenRe.FindAllStringIndex(line, -1) {
			v := line[loc[0]:loc[1]]
			if taken(loc[0], loc[1]) || !randomLooking(v) {
				continue
			}
			out = append(out, newMatch("random-looking string next to a secret word", v, loc[0], loc[1]))
		}
	}
	return out
}

func newMatch(kind, v string, s, e int) secretMatch {
	h := sha256.Sum256([]byte(v))
	r := []rune(v)
	if len(r) > 4 {
		r = r[:4]
	}
	return secretMatch{kind: kind, hash: hex.EncodeToString(h[:]), mask: string(r) + "****", start: s, end: e}
}

// realValue rejects values that are clearly not a secret: placeholders,
// variables and masks.
func realValue(v string) bool {
	v = strings.Trim(v, `"'`+"`*")
	if len(v) < 4 {
		return false
	}
	switch {
	case strings.HasPrefix(v, "<"), strings.HasPrefix(v, "$"), strings.HasPrefix(v, "%"),
		strings.HasPrefix(v, "{"), strings.HasPrefix(v, "["):
		return false
	}
	if strings.Trim(v, "*xX.") == "" {
		return false
	}
	switch strings.ToLower(v) {
	case "password", "passwd", "secret", "token", "changeme", "example":
		return false
	}
	return true
}

// assignedValue is stricter than realValue: after a word like "password:" a
// value must be at least eight characters and contain a digit or a symbol,
// or mix upper and lower case, so that "token: held by the owner" passes.
func assignedValue(v string) bool {
	v = strings.Trim(v, `"'`+"`*")
	if !realValue(v) || len(v) < 8 {
		return false
	}
	var digit, symbol, upper, lower bool
	for _, r := range v {
		switch {
		case unicode.IsDigit(r):
			digit = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		default:
			symbol = true
		}
	}
	return digit || symbol || (upper && lower && len(v) >= 12)
}

// randomLooking reports whether a long string has the high entropy of a
// generated key. Hex strings, such as commit hashes, stay below the bar.
func randomLooking(v string) bool {
	var letter, digit bool
	counts := map[rune]int{}
	for _, r := range v {
		counts[r]++
		if unicode.IsLetter(r) {
			letter = true
		}
		if unicode.IsDigit(r) {
			digit = true
		}
	}
	if !letter || !digit {
		return false
	}
	var e float64
	n := float64(len(v))
	for _, c := range counts {
		p := float64(c) / n
		e -= p * math.Log2(p)
	}
	return e > 4.3
}
