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
	Auto           bool // the hooks ask the agent to set up, update and close the handoff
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

// LoadConfig reads the global file (if any), then the project's
// .handoff.toml. Problems are returned as messages; the defaults are kept for
// whatever could not be read.
func LoadConfig(root, globalPath string) (Config, []string) {
	c := Defaults()
	var problems []string
	for _, p := range []string{globalPath, filepath.Join(root, ".handoff.toml")} {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		tables, err := parseTOML(string(data))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", filepath.Base(p), err))
			continue
		}
		problems = append(problems, c.apply(filepath.Base(p), tables)...)
	}
	return c, problems
}

func (c *Config) apply(file string, t map[string]map[string]any) []string {
	var problems []string
	bad := func(key string) { problems = append(problems, fmt.Sprintf("%s: %s has the wrong type", file, key)) }
	for k, v := range t[""] {
		switch k {
		case "lang":
			if s, ok := v.(string); ok {
				c.Lang = s
			} else {
				bad(k)
			}
		case "private":
			if b, ok := v.(bool); ok {
				c.Private = b
			} else {
				bad(k)
			}
		case "auto":
			if b, ok := v.(bool); ok {
				c.Auto = b
			} else {
				bad(k)
			}
		case "stale_days":
			if n, ok := v.(int); ok && n > 0 {
				c.StaleDays = n
			} else {
				bad(k)
			}
		case "max_lines":
			if n, ok := v.(int); ok && n > 0 {
				c.MaxLines = n
			} else {
				bad(k)
			}
		case "lasting_heading":
			if s, ok := v.(string); ok {
				c.LastingHeading = s
			} else {
				bad(k)
			}
		}
	}
	for id, v := range t["rules"] {
		s, ok := v.(string)
		if !ok || (s != "off" && s != "warn" && s != "error") {
			problems = append(problems, fmt.Sprintf("%s: rules.%s must be \"off\", \"warn\" or \"error\"", file, id))
			continue
		}
		c.Rules[strings.ToUpper(id)] = s
	}
	if v, ok := t["secrets"]["allow"]; ok {
		if list, ok := v.([]string); ok {
			for _, h := range list {
				c.SecretAllow[strings.ToLower(h)] = true
			}
		} else {
			bad("secrets.allow")
		}
	}
	if v, ok := t["privacy"]["denylist"]; ok {
		if list, ok := v.([]string); ok {
			c.Denylist = append(c.Denylist, list...)
		} else {
			bad("privacy.denylist")
		}
	}
	return problems
}

// parseTOML reads the small part of TOML that the config needs: tables,
// strings, integers, booleans and arrays of strings.
func parseTOML(src string) (map[string]map[string]any, error) {
	out := map[string]map[string]any{"": {}}
	table := ""
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		n := i + 1
		line := strings.TrimSpace(stripComment(lines[i]))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if !strings.HasSuffix(line, "]") || strings.HasPrefix(line, "[[") {
				return nil, fmt.Errorf("line %d: unsupported table header", n)
			}
			table = strings.TrimSpace(line[1 : len(line)-1])
			if out[table] == nil {
				out[table] = map[string]any{}
			}
			continue
		}
		eq := strings.Index(line, "=")
		if eq < 0 {
			return nil, fmt.Errorf("line %d: expected key = value", n)
		}
		key := strings.Trim(strings.TrimSpace(line[:eq]), `"`)
		val := strings.TrimSpace(line[eq+1:])
		if strings.HasPrefix(val, "[") {
			for !arrayClosed(val) && i+1 < len(lines) {
				i++
				val += " " + strings.TrimSpace(stripComment(lines[i]))
			}
		}
		v, err := parseValue(val)
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", n, err)
		}
		out[table][key] = v
	}
	return out, nil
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
		return nil, fmt.Errorf("unsupported value %q", v)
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
				return "", "", fmt.Errorf("bad string: %v", err)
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
