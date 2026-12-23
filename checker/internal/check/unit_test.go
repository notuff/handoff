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
		{"the signing secret is " + fake("", 40), "password or secret"},
		{"signing secret (base64) " + fake("", 40), "random-looking string next to a secret word"},
		{"pay " + fake("sk"+"_live_", 24), "Stripe key"},
		{"pay " + fake("rk"+"_test_", 24), "Stripe key"},
		{"ci " + fake("gl"+"pat-", 20), "GitLab token"},
		{"publish " + fake("np"+"m_", 36), "npm token"},
		{"model " + fake("h"+"f_", 34), "Hugging Face token"},
		{"mail " + fake("S"+"G.", 22) + "." + fake("", 43), "SendGrid key"},
		{"upload " + fake("py"+"pi-", 60), "PyPI token"},
		{"password: " + "Tr0ub4dor/and/3", "password or secret"},
		{"- password: `" + "Winter2027!x" + "`", "password or secret"},
		{"- `password`: **" + "Winter2027!x" + "**", "password or secret"},
		{"DB_PASSWORD=" + "Winter2027!x", "password or secret"},
		{"export API_TOKEN='" + "Zx81kLmQp0aa" + "'", "password or secret"},
		{"AWS_SECRET_ACCESS_KEY=" + "Zx81kLmQp0aa", "password or secret"},
		{"SECRET_KEY = \"" + "Zx81kLmQp0aa" + "\"", "password or secret"},
		{"DB_PASS=" + "Winter2027!x", "password or secret"},
		{"dbPassword: " + "Winter2027!x", "password or secret"},
		{"| password | " + "Winter2027!x" + " |", "password or secret"},
		{"| **Admin password** | `" + "Winter2027!x" + "` | Sam |", "password or secret"},
		{"the password is " + "Winter2027!x" + ".", "password or secret"},
		{"password -> " + "Winter2027!x", "password or secret"},
		{"run it with --password " + "Winter2027!x", "password or secret"},
		{"run it with --db-password '" + "Winter2027!x" + "'", "password or secret"},
		{"Authorization: Bearer " + "Zx81kLmQp0aa", "password or secret"},
		{"curl -H 'Authorization: Basic " + "YWRtaW46V2ludGVyMjAyNw==" + "'", "password or secret"},
		{"curl -u admin:" + "Winter2027!x" + " https://db.local", "password or secret"},
		{"redis://:" + "s3cretPass9" + "@cache.local:6379", "connection string with a password"},
		{"MY_API_KEY " + fake("", 40), "random-looking string next to a secret word"},
		// Not secrets.
		{"GitHub token, held by the repo owner", ""},
		{"token: held by Sam", ""},
		{"password: <ask the owner>", ""},
		{"password = $DB_PASSWORD", ""},
		{"password: keepassxc", ""},
		{"postgres://app:<password>@db.local/app", ""},
		{"commit key 2df040c1a3b4c5d6e7f8a9b0c1d2e3f4a5b6c7d8", ""},
		{"`go test ./...` passed, run 2026-12-22", ""},
		{"Secret: docs/ACCESS.md", ""},
		{"Secret: see the vault (token: docs/ACCESS.md).", ""},
		{"token: see-the-vault/readme.md", ""},
		{"password: https://vault.example.com/item/12", ""},
		{"api_key: op://Team/service/key", ""},
		{"secret: .env.local", ""},
		{"private_key: ~/.ssh/id_ed25519", ""},
		{"token: C:\\Users\\me\\token.txt", ""},
		{"DB_PASSWORD=$PROD_PASSWORD", ""},
		{"DB_PASSWORD=<ask Sam>", ""},
		{"password = os.environ[\"DB_PASSWORD\"]", ""},
		{"token: process.env.API_TOKEN", ""},
		{"GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}", ""},
		{"token: `gh auth token -u work`", ""},
		{"password: `docs/ACCESS.md`", ""},
		{"| token | description |", ""},
		{"| API key | Last-rotated |", ""},
		{"| API key | 2026-12-23 | Sam |", ""},
		{"| Password | ask Sam | in the vault |", ""},
		{"| token | v2.1.355 |", ""},
		{"API key: 2026-12-23, rotated by Sam", ""},
		{"the password is base64-encoded", ""},
		{"the token is HS256-signed", ""},
		{"the secret is 32-byte random data", ""},
		{"the token is read-only", ""},
		{"the password is in the vault", ""},
		{"pass --password <value> or --token $TOKEN", ""},
		{"use --password-stdin instead", ""},
		{"send a Bearer token in the header", ""},
		{"Bearer authentication", ""},
		{"docker run -u 1000:1000 app", ""},
		{"curl -u \"${NAME:-token}:${API_TOKEN}\" https://api.local", ""},
		{"export API_TOKEN=\"your-api-token\"", ""},
		{"max_tokens: 150000.0", ""},
		{"all tests pass: 2026-12-23", ""},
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
		{"- [x] Draft.\n- [X] Outline.", 0, 2, true},
		{"- [x] Draft.\n  - [ ] a sub-step", 1, 1, false},
		{"- [x] Draft.\n  - [x] a sub-step", 0, 2, true},
		{"1. [x] Draft.\n2. [ ] Outline.", 1, 1, false},
		{"- [ ] Fix the [x] parser.", 1, 0, false},
		{"- Not a checkbox.\n- [x] Draft.", 1, 1, false},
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

// A message may show the fixed prefix of a token, which says what it is, but
// never a character of the secret itself.
func TestMaskShowsNoPartOfTheSecret(t *testing.T) {
	for line, want := range map[string]string{
		"password: " + "Hond2027!x":                             "****",
		"db: postgres://app:" + "s3cretPass9" + "@db.local/app": "****",
		"the signing secret is " + fake("", 40):                 "****",
		"key " + fake("sk-"+"ant-", 40):                         "sk-ant-****",
		"token " + fake("ghp"+"_", 36):                          "ghp_****",
		"pay " + fake("sk"+"_live_", 24):                        "sk_live_****",
		"-----BEGIN " + "OPENSSH PRIVATE KEY-----":              "****",
		"password: `" + "Hond2027!x" + "`":                      "****",
	} {
		got := findSecrets(line)
		if len(got) != 1 || got[0].mask != want {
			t.Errorf("%q: got %+v, want one match with mask %q", line, got, want)
		}
	}
}
