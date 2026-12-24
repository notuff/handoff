package check

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type secretPattern struct {
	kind   string
	re     *regexp.Regexp
	group  int // submatch that holds the value; 0 is the whole match
	check  func(value string) bool
	public int // how many characters at the start are the same for every token of this kind
}

// secretWords name a password or a key. What stands in front of them does not
// matter: DB_PASSWORD and dbPassword are passwords too.
const secretWords = `(?:password|passwd|pwd|passphrase|secret|token|[a-z0-9]_pass|(?:api|access|private|secret)[_\-]?key)`

// assigned is a secret word up to the value that ":" or "=" gives it.
const assigned = `(?i)` + secretWords + `\b["'` + "`" + `]?\s*(?:\*\*)?\s*[:=]\s*(?:\*\*)?\s*`

var secretPatterns = []secretPattern{
	{kind: "GitHub token", re: regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36,}`), public: 4},
	{kind: "GitHub token", re: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`), public: 11},
	{kind: "GitLab token", re: regexp.MustCompile(`\bglpat-[A-Za-z0-9_\-]{20,}`), public: 6},
	{kind: "Anthropic API key", re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{20,}`), public: 7},
	{kind: "API key", re: regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`), public: 3},
	{kind: "Stripe key", re: regexp.MustCompile(`\b[rs]k_(?:live|test)_[A-Za-z0-9]{16,}`), public: 8},
	{kind: "AWS access key", re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), public: 4},
	{kind: "Slack token", re: regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9\-]{10,}`), public: 5},
	{kind: "Google API key", re: regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}`), public: 4},
	{kind: "npm token", re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}`), public: 4},
	{kind: "PyPI token", re: regexp.MustCompile(`\bpypi-[A-Za-z0-9_\-]{50,}`), public: 5},
	{kind: "Hugging Face token", re: regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}`), public: 3},
	{kind: "SendGrid key", re: regexp.MustCompile(`\bSG\.[A-Za-z0-9_\-]{16,}\.[A-Za-z0-9_\-]{32,}`), public: 3},
	{kind: "private key", re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`)},
	{kind: "JWT", re: regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`), public: 3},
	{
		kind:  "connection string with a password",
		re:    regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9+.\-]*://[^\s:/@]*:([^\s@/]+)@`),
		group: 1,
		check: realValue,
	},
	{
		kind:  "password or secret",
		re:    regexp.MustCompile(assigned + `["']?([^\s"'` + "`" + `,;]+)`),
		group: 1,
		check: assignedValue,
	},
	// Without ":" or "=" right before it, a value is less sure to be one.
	{
		kind:  "password or secret", // password: `value`
		re:    regexp.MustCompile(assigned + "`([^\\s`]+)`"),
		group: 1,
		check: likelyValue,
	},
	{
		kind:  "password or secret", // | password | value |
		re:    regexp.MustCompile(`(?i)` + secretWords + `\b[^|]{0,20}\|[\s"'*` + "`" + `]*([^\s|"'` + "`" + `]+)["'*` + "`" + `]*\s*(?:\||$)`),
		group: 1,
		check: likelyValue,
	},
	{
		kind:  "password or secret", // the password is value, password -> value
		re:    regexp.MustCompile(`(?i)` + secretWords + `\b["'*` + "`" + `]*(?:\s+(?:is|was)\s+|\s*(?:->|=>|→)\s*)["'*` + "`" + `]*([^\s"'` + "`" + `,;|]+)`),
		group: 1,
		check: likelyValue,
	},
	{
		kind:  "password or secret", // --password value
		re:    regexp.MustCompile(`(?i)--(?:[\w\-]*?` + secretWords + `|pass)\s+["']?([^\s"'` + "`" + `,;]+)`),
		group: 1,
		check: likelyValue,
	},
	{
		kind:  "password or secret", // curl -u name:value
		re:    regexp.MustCompile(`(?:^|\s)(?:-u|--user)[ =]?["']?[^\s:"'$]+:([^\s"'` + "`" + `]+)`),
		group: 1,
		check: likelyValue,
	},
	{
		kind:  "password or secret", // Authorization: Bearer value
		re:    regexp.MustCompile(`(?i)\b(?:bearer|authorization:\s*basic)\s+["'` + "`" + `]?([A-Za-z0-9+/=_.~\-]+)`),
		group: 1,
		check: likelyValue,
	},
}

var (
	secretWordRe = regexp.MustCompile(`(?i)(?:\b|_)(?:key|keys|token|tokens|secret|secrets|password|credential|credentials|apikey|api_key)(?:\b|_)`)
	longTokenRe  = regexp.MustCompile(`[A-Za-z0-9+/=_\-]{32,}`)
)

type secretMatch struct {
	kind  string
	value string // never to be shown
	hash  string // SHA-256 hex of the value
	mask  string // the public prefix, if any, then ****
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
			v := strings.TrimSuffix(line[s:e], "**")
			if p.check != nil && !p.check(v) {
				continue
			}
			out = append(out, newMatch(p.kind, v, p.public, loc[0], loc[1]))
		}
	}
	if secretWordRe.MatchString(line) {
		for _, loc := range longTokenRe.FindAllStringIndex(line, -1) {
			v := line[loc[0]:loc[1]]
			if taken(loc[0], loc[1]) || !randomLooking(v) {
				continue
			}
			out = append(out, newMatch("random-looking string next to a secret word", v, 0, loc[0], loc[1]))
		}
	}
	return out
}

// newMatch shows only the first public characters of the value, which say
// what kind of token it is, and nothing of the secret itself.
func newMatch(kind, v string, public, s, e int) secretMatch {
	h := sha256.Sum256([]byte(v))
	return secretMatch{kind: kind, value: v, hash: hex.EncodeToString(h[:]), mask: v[:public] + "****", start: s, end: e}
}

// maskSecrets hides in msg the secrets that the sources hold. A message may
// repeat only a part of a line, in which the value no longer stands out.
func maskSecrets(msg string, sources ...string) string {
	for _, src := range sources {
		for _, m := range findSecrets(src) {
			quoted := strconv.Quote(m.value)
			for _, v := range []string{m.value, quoted[1 : len(quoted)-1]} {
				msg = strings.ReplaceAll(msg, v, m.mask)
			}
		}
	}
	return msg
}

// plainRe matches what often follows a secret word but is no secret: a date,
// a version, or code that reads the value from somewhere.
var plainRe = regexp.MustCompile(`(?i)^(?:\d{4}-\d{2}-\d{2}|v?\d+(?:\.\d+)+|(?:process\.env|import\.meta\.env|os\.environ|os\.getenv|env|secrets|vars|config|settings)[.\[(].*)$`)

// wordsRe matches words joined by hyphens, such as "base64-encoded".
var wordsRe = regexp.MustCompile(`^(?:[A-Za-z]+\d*|\d+[A-Za-z]*)(?:-(?:[A-Za-z]+\d*|\d+[A-Za-z]*))+$`)

// pointerRe matches a value that says where a secret is kept: a URL without
// a password or parameters, a path that starts at a known place, or a file.
var pointerRe = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+.\-]*://[^\s@?=]+|(?:~|\.{1,2}|[a-z]:)[/\\].*|\.env(?:\.[a-z]+)*|[\w./\\\-]+\.(?:cfg|conf|csv|docx|env|ini|json|kdbx|key|md|pdf|pem|toml|txt|xlsx|ya?ml))$`)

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
	if strings.Trim(v, "*xX.") == "" || hasPrefixFold(v, "your") {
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
// or mix upper and lower case, so that "token: held by the owner" passes. A
// path or URL that says where the secret is kept passes too.
func assignedValue(v string) bool {
	v = strings.Trim(v, `"'`+"`*")
	if !realValue(v) || len(v) < 8 {
		return false
	}
	if t := strings.TrimRight(v, ".)"); pointerRe.MatchString(t) || plainRe.MatchString(t) {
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

// likelyValue is stricter than assignedValue, for places where ordinary words
// stand too: a value must hold a letter, and a digit or a symbol that words
// and code rarely hold.
func likelyValue(v string) bool {
	v = strings.TrimRight(v, ".)")
	return assignedValue(v) && !wordsRe.MatchString(v) && strings.ContainsFunc(v, unicode.IsLetter) &&
		strings.ContainsAny(v, "0123456789!@#$%^&*+?~")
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
