package check

import (
	"strings"
	"testing"
)

// Fake secrets are built at run time so that secret scanners do not flag
// this file. None of them is a real credential.
func fake(prefix string, n int) string {
	const chars = "aB3dE5fG7hJ9kLmN2pQ4rS6tU8vWxYz"
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; i < n; i++ {
		b.WriteByte(chars[(i*7)%len(chars)])
	}
	return b.String()
}

func TestFindSecrets(t *testing.T) {
	cases := []struct {
		line string
		kind string // "" means no secret
	}{
		{"token " + fake("ghp"+"_", 36), "GitHub token"},
		{"pat " + fake("github"+"_pat_", 40), "GitHub token"},
		{"key " + fake("sk-"+"ant-", 40), "Anthropic API key"},
		{"key " + fake("sk"+"-", 40), "API key"},
		{"slack " + fake("xox"+"b-", 24), "Slack token"},
		{"maps " + fake("AI"+"za", 35), "Google API key"},
		{"-----BEGIN " + "OPENSSH PRIVATE KEY-----", "private key"},
		{"jwt " + fake("ey"+"J", 20) + "." + fake("ey"+"J", 20) + "." + fake("", 20), "JWT"},
		{"db: postgres://app:" + "s3cretPass9" + "@db.local/app", "connection string with a password"},
		{"- **Password:** " + "Winter2027!x", "password or secret"},
		{"api_key = " + "Zx81kLmQp0aa", "password or secret"},
		{"the signing secret is " + fake("", 40), "random-looking string next to a secret word"},
		// Not secrets.
		{"GitHub token, held by the repo owner", ""},
		{"token: held by Sam", ""},
		{"password: <ask the owner>", ""},
		{"password = $DB_PASSWORD", ""},
		{"password: keepassxc", ""},
		{"postgres://app:<password>@db.local/app", ""},
		{"commit key 2df040c1a3b4c5d6e7f8a9b0c1d2e3f4a5b6c7d8", ""},
		{"`go test ./...` passed, run 2026-12-22", ""},
	}
	for _, c := range cases {
		got := findSecrets(c.line)
		switch {
		case c.kind == "" && len(got) > 0:
			t.Errorf("%q: want no secret, got %s", c.line, got[0].kind)
		case c.kind != "" && len(got) == 0:
			t.Errorf("%q: want %s, got none", c.line, c.kind)
		case c.kind != "" && got[0].kind != c.kind:
			t.Errorf("%q: want %s, got %s", c.line, c.kind, got[0].kind)
		}
		for _, m := range got {
			if !strings.HasSuffix(m.mask, "****") || len(m.mask) > 8 {
				t.Errorf("%q: bad mask %q", c.line, m.mask)
			}
		}
	}
}

func TestParseDocSkipsCodeHeadings(t *testing.T) {
	d := ParseDoc("HANDOFF.md", []byte("# T\r\n\r\n## Working on\r\nx\r\n```\r\n## Not a heading\r\n```\r\n## Done\r\n- y\r\n"), true)
	if len(d.Sections) != 3 {
		t.Fatalf("want 3 sections, got %d", len(d.Sections))
	}
	w := d.Section("working on")
	if w == nil || len(w.Body) != 4 {
		t.Fatalf("Working on body: %+v", w)
	}
	if d.Section("Not a") != nil {
		t.Fatal("heading inside code was parsed")
	}
}

func TestMeaningful(t *testing.T) {
	for line, want := range map[string]bool{
		"":                                    false,
		"   ":                                 false,
		"> guidance":                          false,
		"- <next step>":                       false,
		"- [ ] <next step>":                   false,
		"- <finished change> (<commit hash>)": false,
		"- [ ] Write the tests":               true,
		"Fix <the> bug":                       true,
	} {
		if got := meaningful(line); got != want {
			t.Errorf("meaningful(%q) = %v, want %v", line, got, want)
		}
	}
}

func TestParseTOML(t *testing.T) {
	src := `# settings
private = true   # keep out of git
stale_days = 14
lasting_heading = "## Notes # kept"

[rules]
H006 = "off"
p001 = 'warn'

[secrets]
allow = [
  "abc",  # first
  "def",
]
`
	tables, err := parseTOML(src)
	if err != nil {
		t.Fatal(err)
	}
	c := Defaults()
	if probs := c.apply("x", tables); len(probs) > 0 {
		t.Fatal(probs)
	}
	if !c.Private || c.StaleDays != 14 || c.LastingHeading != "## Notes # kept" {
		t.Fatalf("top level: %+v", c)
	}
	if c.Rules["H006"] != "off" || c.Rules["P001"] != "warn" {
		t.Fatalf("rules: %v", c.Rules)
	}
	if !c.SecretAllow["abc"] || !c.SecretAllow["def"] {
		t.Fatalf("allow: %v", c.SecretAllow)
	}
	if _, err := parseTOML("x = [1, 2]"); err == nil {
		t.Fatal("want an error for a number array")
	}
}

func TestAutoSetting(t *testing.T) {
	if !Defaults().Auto {
		t.Fatal("auto must be on by default")
	}
	tables, err := parseTOML("auto = false\n")
	if err != nil {
		t.Fatal(err)
	}
	c := Defaults()
	if problems := c.apply("x.toml", tables); len(problems) > 0 || c.Auto {
		t.Fatalf("auto = false not applied: %v, %v", c.Auto, problems)
	}
	tables, _ = parseTOML("auto = \"no\"\n")
	if problems := c.apply("x.toml", tables); len(problems) != 1 {
		t.Fatalf("want one problem for a string, got %v", problems)
	}
}

func TestOpenItems(t *testing.T) {
	doc := func(open string) *Project {
		text := "# H\n\n## Working on\nA task.\n\n## Open\n" + open + "\n\n## Code state\n- none\n"
		return &Project{Handoff: ParseDoc(HandoffFile, []byte(text), true)}
	}
	cases := []struct {
		open         string
		todo, ticked int
		done         bool
	}{
		{"- [ ] <next step, with the file it touches>", 0, 0, false},
		{"- [ ] Draft.\n- [x] Outline.", 1, 1, false},
		{"- [x] Draft.\n- [X] Outline.\n  - [ ] a sub-step does not count", 0, 2, true},
		{"- Draft.", 0, 0, false},
		{"```\n- [ ] in code\n```\n- [x] Draft.", 0, 1, true},
	}
	for _, c := range cases {
		p := doc(c.open)
		todo, ticked := p.OpenItems()
		if todo != c.todo || ticked != c.ticked || p.AllTicked() != c.done {
			t.Errorf("%q: got %d open, %d ticked, done %v", c.open, todo, ticked, p.AllTicked())
		}
	}
	empty := &Project{Handoff: ParseDoc(HandoffFile, []byte("# H\n\n## Working on\n<the task>\n\n## Open\n- [x] Draft.\n"), true)}
	if empty.AllTicked() {
		t.Error(`all ticked but "Working on" empty: not a finished task`)
	}
}
