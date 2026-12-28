package check

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// load reads text as a project's .handoff.toml. Problems come back as
// "line: message", with "?" in front for an unknown setting.
func load(t *testing.T, text string) (Config, []string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ConfigFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	c, problems := LoadConfig(root, "")
	var out []string
	for _, p := range problems {
		mark := ""
		if p.Unknown {
			mark = "?"
		}
		out = append(out, fmt.Sprintf("%s%d: %s", mark, p.Line, p.Msg))
	}
	return c, out
}

func TestLoadConfig(t *testing.T) {
	c, problems := load(t, `# settings
private = true   # keep out of git
auto = false
stop_mode = "warn"
stale_days = 14
offload_at = 0
lasting_heading = "## Notes # kept"

[rules]
H006 = "off"
p001 = 'warn'

[secrets]
allow = [
  "abc",  # first
  "def",
]
`)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if !c.Private || c.Auto || c.StopMode != "warn" || c.StaleDays != 14 || c.OffloadAt != 0 || c.LastingHeading != "## Notes # kept" {
		t.Fatalf("top level: %+v", c)
	}
	if c.Rules["H006"] != "off" || c.Rules["P001"] != "warn" {
		t.Fatalf("rules: %v", c.Rules)
	}
	if !c.SecretAllow["abc"] || !c.SecretAllow["def"] {
		t.Fatalf("allow: %v", c.SecretAllow)
	}
}

func TestDefaults(t *testing.T) {
	c, problems := load(t, "")
	if len(problems) > 0 || !c.Auto || c.StopMode != "block" || c.OffloadAt != 150000 || c.Private || c.StaleDays != 7 || c.MaxLines != 120 {
		t.Fatalf("got %+v, %v", c, problems)
	}
}

// A line that cannot be read must not switch off the settings around it,
// such as private = true.
func TestConfigProblemsCostOnlyTheirOwnLine(t *testing.T) {
	for _, c := range []struct {
		name, line string
		want       string // start of the only problem
	}{
		{"unquoted text", `stale_days = 7 days`, "2: stale_days"},
		{"no equals sign", `stale_days 7`, "2: "},
		{"wrong type", `auto = "no"`, "2: auto"},
		{"wrong mode", `stop_mode = "silent"`, "2: stop_mode"},
		{"number out of range", `max_lines = 0`, "2: max_lines"},
		{"negative size", `offload_at = -1`, "2: offload_at"},
		{"unknown setting", `atuo = false`, "?2: "},
		{"unclosed array", `allow = ["abc"`, "2: allow"},
		{"unclosed string", `lang = "en`, "2: lang"},
	} {
		cfg, problems := load(t, "stale_days = 9\n"+c.line+"\nprivate = true\n[rules]\nH006 = \"off\"\n")
		if !cfg.Private || cfg.Rules["H006"] != "off" || cfg.StaleDays != 9 {
			t.Errorf("%s: other settings lost: %+v", c.name, cfg)
		}
		if len(problems) != 1 || !strings.HasPrefix(problems[0], c.want) {
			t.Errorf("%s: got problems %q, want one that starts with %q", c.name, problems, c.want)
		}
	}
}

func TestConfigProblemsInTables(t *testing.T) {
	cfg, problems := load(t, "[rules]\nH006 = \"never\"\nH999 = \"off\"\nH005 = \"off\"\n[secrets\nallow = [\"abc\"]\n[colours]\nred = 1\n[secrets]\nallow = [1, 2]\n")
	got := strings.Join(problems, "\n")
	for _, want := range []string{"2: rules.H006", "?3: ", "5: ", "?8: ", "10: secrets.allow"} {
		if !strings.Contains("\n"+got, "\n"+want) {
			t.Errorf("no problem that starts with %q in:\n%s", want, got)
		}
	}
	if len(problems) != 5 {
		t.Errorf("want 5 problems, got:\n%s", got)
	}
	if cfg.Rules["H005"] != "off" || cfg.SecretAllow["abc"] {
		t.Errorf("got %+v", cfg)
	}
}

// The personal config holds names that must stay private.
func TestConfigProblemsDoNotRepeatValues(t *testing.T) {
	_, problems := load(t, "[privacy]\ndenylist = Jane Example\n")
	if len(problems) != 1 || strings.Contains(problems[0], "Jane") {
		t.Fatalf("got %q", problems)
	}
}

// In a monorepo, settings at the top of the work tree count in a project
// below it, and the project's own file wins where both set something.
func TestLoadConfigReadsSettingsAboveTheProject(t *testing.T) {
	root := tree(t, ".git/", "apps/web/HANDOFF.md")
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".handoff.toml", "auto = false\nstop_mode = \"warn\"\nstale_days = nine\n")
	write("apps/web/.handoff.toml", "stop_mode = \"block\"\n")
	c, problems := LoadConfig(filepath.Join(root, "apps", "web"), "")
	if c.Auto || c.StopMode != "block" {
		t.Errorf("got auto = %v, stop_mode = %q; want false and block", c.Auto, c.StopMode)
	}
	if len(problems) != 1 || problems[0].File != "../../.handoff.toml" || problems[0].Line != 3 {
		t.Errorf("problems: %+v", problems)
	}
	if c, _ := LoadConfig(root, ""); c.Auto || c.StopMode != "warn" {
		t.Errorf("at the top: auto = %v, stop_mode = %q", c.Auto, c.StopMode)
	}
}
