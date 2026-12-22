package check

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const testdata = "../../testdata"

type fixture struct {
	Today        string   `json:"today"`
	Git          *FakeGit `json:"git"`
	GlobalConfig string   `json:"global_config"`
	ForbidOutput []string `json:"forbid_output"`
	Expect       []string `json:"expect"`
	Description  string   `json:"description"`
}

func loadFixture(t *testing.T, dir string) fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("fixture.json: %v", err)
	}
	return f
}

func fixtureDirs(t *testing.T) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(testdata, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, "fixture.json")); err == nil {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		t.Fatal("no fixtures found")
	}
	return out
}

func runFixture(t *testing.T, dir string, f fixture) []Finding {
	t.Helper()
	today, err := time.Parse("2006-01-02", f.Today)
	if err != nil {
		t.Fatalf("today: %v", err)
	}
	var git Git = NoGit{}
	if f.Git != nil {
		git = f.Git
	}
	global := ""
	if f.GlobalConfig != "" {
		global = filepath.Join(dir, f.GlobalConfig)
	}
	p := Load(dir, git, today, global)
	if len(p.ConfigProblems) > 0 {
		t.Fatalf("config problems: %v", p.ConfigProblems)
	}
	return Run(p)
}

func TestFixtures(t *testing.T) {
	for _, dir := range fixtureDirs(t) {
		name := filepath.ToSlash(strings.TrimPrefix(dir, filepath.Clean(testdata)+string(filepath.Separator)))
		t.Run(name, func(t *testing.T) {
			f := loadFixture(t, dir)
			findings := runFixture(t, dir, f)

			seen := map[string]bool{}
			var got []string
			for _, fd := range findings {
				if !seen[fd.Rule] {
					seen[fd.Rule] = true
					got = append(got, fd.Rule)
				}
			}
			sort.Strings(got)
			want := append([]string{}, f.Expect...)
			sort.Strings(want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("%s\ngot rules  %v\nwant rules %v\n%s", f.Description, got, want, Text(findings))
			}

			js, err := JSON("test", findings)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range f.ForbidOutput {
				if strings.Contains(Text(findings), secret) || strings.Contains(string(js), secret) {
					t.Errorf("output shows %q", secret)
				}
			}
		})
	}
}

// TestEveryRuleHasFixtures makes sure each rule has a passing and a failing
// fixture, and that the failing one fails on that rule.
func TestEveryRuleHasFixtures(t *testing.T) {
	for _, r := range Rules {
		var pass, fail bool
		dirs, _ := filepath.Glob(filepath.Join(testdata, r.ID, "*"))
		for _, d := range dirs {
			base := filepath.Base(d)
			f := loadFixture(t, d)
			switch {
			case strings.HasPrefix(base, "pass"):
				pass = true
			case strings.HasPrefix(base, "fail"):
				for _, id := range f.Expect {
					if id == r.ID {
						fail = true
					}
				}
			}
		}
		if !pass || !fail {
			t.Errorf("%s: needs a pass fixture and a fail fixture that expects %s (pass=%v, fail=%v)", r.ID, r.ID, pass, fail)
		}
	}
}
