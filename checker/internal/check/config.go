package check

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds the settings from .handoff.toml and the global config file.
type Config struct {
	Lang           string
	Private        bool
	Auto           bool   // the hooks ask the agent to set up, update and close the handoff
	StopMode       string // what the Stop hook does with an error: "block" or "warn"
	OffloadAt      int    // tokens from which a chat is written down in HANDOFF.md; 0 for never
	StaleDays      int
	MaxLines       int
	LastingHeading string
	Rules          map[string]string // rule id -> "off", "warn" or "error"
	SecretAllow    map[string]bool   // SHA-256 hex of allowed values
	Denylist       []string
}

// Defaults returns the settings used when no config file says otherwise.
func Defaults() Config {
	return Config{
		Lang:           "en",
		Auto:           true,
		StopMode:       "block",
		OffloadAt:      150000,
		StaleDays:      7,
		MaxLines:       120,
		LastingHeading: "## Lasting notes",
		Rules:          map[string]string{},
		SecretAllow:    map[string]bool{},
	}
}

// GlobalConfigPath returns the path of the personal config file. The
// HANDOFF_CONFIG environment variable overrides it.
func GlobalConfigPath() string {
	if p, ok := os.LookupEnv("HANDOFF_CONFIG"); ok {
		return p
	}
	var dirs []string
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		dirs = append(dirs, x)
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".config"))
	}
	if u, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, u)
	}
	for _, d := range dirs {
		p := filepath.Join(d, "handoff", "config.toml")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// ConfigProblem is a line in a settings file that has no effect. Msg never
// repeats a value: the personal file may hold names that must stay private.
type ConfigProblem struct {
	File       string
	Line       int
	Msg        string
	Unknown    bool // readable, but there is no such setting
	Unreadable bool // the whole file cannot be read now
}

// LoadConfig reads the global file (if any), then each .handoff.toml from the
// top of the git work tree down to the project's own, so that settings at the
// top of a monorepo also count in a project below it and the nearest file
// wins. A line that cannot be read costs only that line: the other settings,
// such as private = true, still count.
func LoadConfig(root, globalPath string) (Config, []ConfigProblem) {
	c := Defaults()
	var problems []ConfigProblem
	for _, p := range append([]string{globalPath}, projectConfigs(root)...) {
		if p == "" {
			continue
		}
		file := filepath.Base(p)
		if p != globalPath {
			if rel, err := filepath.Rel(root, p); err == nil {
				file = filepath.ToSlash(rel)
			}
		}
		data, err := ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			problems = append(problems, ConfigProblem{File: file, Msg: "the file cannot be read", Unreadable: true})
			continue
		}
		text := Decode(data)
		settings, bad := parseTOML(text)
		for _, s := range settings {
			if msg, known := c.set(s); msg != "" {
				bad = append(bad, ConfigProblem{Line: s.line, Msg: msg, Unknown: !known})
			}
		}
		for _, b := range bad {
			b.File = file
			// A line that is no setting can hold anything.
			b.Msg = maskSecrets(b.Msg, b.Msg, strings.Split(text, "\n")[b.Line-1])
			problems = append(problems, b)
		}
	}
	return c, problems
}

// projectConfigs lists the .handoff.toml files that apply to root, outermost
// first: those in the folders from the top of its git work tree down to root.
// It does not start git.
func projectConfigs(root string) []string {
	paths := []string{filepath.Join(root, ConfigFile)}
	top, _ := GitDir(root)
	if top == "" {
		return paths
	}
	for d := root; d != top; {
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
		paths = append([]string{filepath.Join(d, ConfigFile)}, paths...)
	}
	return paths
}

// set applies one setting. It returns "" when that worked, else what is
// wrong with it and whether the setting exists at all.
func (c *Config) set(s setting) (msg string, known bool) {
	str, isStr := s.value.(string)
	num, isNum := s.value.(int)
	list, isList := s.value.([]string)
	flag, isBool := s.value.(bool)
	want := func(ok bool, what string) (string, bool) {
		if ok {
			return "", true
		}
		return s.name() + " must be " + what, true
	}
	switch s.name() {
	case "lang":
		if isStr {
			c.Lang = str
		}
		return want(isStr, "a text in quotes")
	case "private":
		if isBool {
			c.Private = flag
		}
		return want(isBool, "true or false")
	case "auto":
		if isBool {
			c.Auto = flag
		}
		return want(isBool, "true or false")
	case "stop_mode":
		ok := str == "block" || str == "warn"
		if ok {
			c.StopMode = str
		}
		return want(ok, `"block" or "warn"`)
	case "offload_at":
		if isNum && num >= 0 {
			c.OffloadAt = num
		}
		return want(isNum && num >= 0, "a whole number of tokens, 0 for never")
	case "stale_days":
		if isNum && num > 0 {
			c.StaleDays = num
		}
		return want(isNum && num > 0, "a whole number above 0")
	case "max_lines":
		if isNum && num > 0 {
			c.MaxLines = num
		}
		return want(isNum && num > 0, "a whole number above 0")
	case "lasting_heading":
		if isStr {
			c.LastingHeading = str
		}
		return want(isStr, "a text in quotes")
	case "secrets.allow":
		for _, h := range list {
			c.SecretAllow[strings.ToLower(h)] = true
		}
		return want(isList, "a list of texts in quotes")
	case "privacy.denylist":
		c.Denylist = append(c.Denylist, list...)
		return want(isList, "a list of texts in quotes")
	}
	if id := strings.ToUpper(s.key); s.table == "rules" && isRule(id) {
		ok := str == "off" || str == "warn" || str == "error"
		if ok {
			c.Rules[id] = str
		}
		return want(ok, `"off", "warn" or "error"`)
	}
	return "there is no setting " + s.name() + ": it has no effect", false
}

func isRule(id string) bool {
	for _, r := range Rules {
		if r.ID == id {
			return true
		}
	}
	return false
}

// setting is one "key = value" line of a settings file.
type setting struct {
	table, key string
	value      any
	line       int
}

func (s setting) name() string {
	if s.table == "" {
		return s.key
	}
	return s.table + "." + s.key
}

// parseTOML reads the small part of TOML that the config needs: tables,
// strings, integers, booleans and arrays of strings. It skips a line it
// cannot read, and the settings under a table header it cannot read.
func parseTOML(src string) (settings []setting, problems []ConfigProblem) {
	table, skip := "", false
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		n := i + 1
		bad := func(msg string) { problems = append(problems, ConfigProblem{Line: n, Msg: msg}) }
		line := strings.TrimSpace(stripComment(lines[i]))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			skip = !strings.HasSuffix(line, "]") || strings.HasPrefix(line, "[[")
			if skip {
				bad("this table header cannot be read: the settings under it have no effect")
				continue
			}
			table = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if skip {
			continue
		}
		eq := strings.Index(line, "=")
		if eq < 0 {
			bad("this line is not a setting (key = value)")
			continue
		}
		s := setting{table: table, key: strings.Trim(strings.TrimSpace(line[:eq]), `"`), line: n}
		val, last := strings.TrimSpace(line[eq+1:]), i
		if strings.HasPrefix(val, "[") {
			for !arrayClosed(val) && last+1 < len(lines) {
				last++
				val += " " + strings.TrimSpace(stripComment(lines[last]))
			}
		}
		v, err := parseValue(val)
		if err != nil {
			bad(fmt.Sprintf("%s cannot be read: %v", s.name(), err))
			continue // with the next line, also after an array that never closes
		}
		s.value = v
		settings = append(settings, s)
		i = last
	}
	return settings, problems
}

// stripComment removes a # comment that is not inside a string.
func stripComment(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#':
			return s[:i]
		}
	}
	return s
}

func arrayClosed(s string) bool {
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[':
			depth++
		case c == ']':
			depth--
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

func parseValue(v string) (any, error) {
	switch {
	case v == "true":
		return true, nil
	case v == "false":
		return false, nil
	case strings.HasPrefix(v, `"`) || strings.HasPrefix(v, "'"):
		s, rest, err := parseString(v)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(rest) != "" {
			return nil, fmt.Errorf("unexpected text after string")
		}
		return s, nil
	case strings.HasPrefix(v, "["):
		return parseArray(v)
	}
	n, err := strconv.Atoi(strings.ReplaceAll(v, "_", ""))
	if err != nil {
		return nil, fmt.Errorf("a text needs quotes, a number only digits")
	}
	return n, nil
}

// parseString reads one quoted string at the start of s and returns it with
// the text after it.
func parseString(s string) (string, string, error) {
	q := s[0]
	for i := 1; i < len(s); i++ {
		if q == '"' && s[i] == '\\' {
			i++
			continue
		}
		if s[i] == q {
			if q == '\'' {
				return s[1:i], s[i+1:], nil
			}
			u, err := strconv.Unquote(s[:i+1])
			if err != nil {
				return "", "", fmt.Errorf("a text holds a bad escape")
			}
			return u, s[i+1:], nil
		}
	}
	return "", "", fmt.Errorf("unterminated string")
}

func parseArray(v string) ([]string, error) {
	rest := strings.TrimSpace(v[1:])
	list := []string{}
	for {
		rest = strings.TrimLeft(rest, " \t,")
		if rest == "" {
			return nil, fmt.Errorf("unterminated array")
		}
		if rest[0] == ']' {
			if strings.TrimSpace(rest[1:]) != "" {
				return nil, fmt.Errorf("unexpected text after array")
			}
			return list, nil
		}
		if rest[0] != '"' && rest[0] != '\'' {
			return nil, fmt.Errorf("arrays may only hold strings")
		}
		s, r, err := parseString(rest)
		if err != nil {
			return nil, err
		}
		list = append(list, s)
		rest = r
	}
}
