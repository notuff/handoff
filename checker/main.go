// Command handoff-check checks HANDOFF.md and CLAUDE.md against the handoff
// format (SPEC.md) and runs as the plugin's SessionStart and Stop hooks.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/notuff/handoff/checker/internal/check"
	"github.com/notuff/handoff/checker/internal/hook"
)

// maxInput bounds what a hook reads from stdin. Claude Code puts the last
// answer in the Stop hook's input, so it can be far bigger than the few fields
// used here.
const maxInput = 64 << 20

// readInput decodes the hook's JSON input. A field of an unexpected type is
// left at its zero value instead of losing the rest, and empty input is an
// empty Input.
func readInput(r io.Reader) (hook.Input, error) {
	var in hook.Input
	err := json.NewDecoder(io.LimitReader(r, maxInput)).Decode(&in)
	var typeErr *json.UnmarshalTypeError
	if err == nil || errors.Is(err, io.EOF) || errors.As(err, &typeErr) {
		return in, nil
	}
	return in, err
}

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.1.1"

const usage = `handoff-check checks HANDOFF.md and CLAUDE.md in a project.

Usage:
  handoff-check [flags]                 check the project, print findings
  handoff-check rules                   list the rules
  handoff-check hook session-start      run as a SessionStart hook (JSON on stdin)
  handoff-check hook stop [--mode M]    run as a Stop hook (JSON on stdin)
  handoff-check hook pre-compact        run as a PreCompact hook (JSON on stdin)
  handoff-check version

Flags:
  --dir DIR        project folder (default: the current folder)
  --format F       text or json (default: text)
  --today DATE     check as if today were DATE (YYYY-MM-DD)
  --config FILE    personal config file (default: ~/.config/handoff/config.toml)

Exit status: 0 when there are no errors, 1 when there are, 2 on bad usage.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "version", "--version":
			fmt.Fprintln(stdout, "handoff-check", version)
			return 0
		case "help", "-h", "--help":
			fmt.Fprint(stdout, usage)
			return 0
		case "rules":
			for _, r := range check.Rules {
				scope := "core"
				if r.Profile != "" {
					scope = r.Profile
				}
				fmt.Fprintf(stdout, "%s  %-5s  %-7s %s\n", r.ID, r.Severity, scope, r.Summary)
			}
			return 0
		case "hook":
			return runHook(args[1:], stdin, stdout, stderr)
		}
	}
	return runCheck(args, stdout, stderr)
}

type common struct {
	dir, today, config string
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.dir, "dir", "", "project folder")
	fs.StringVar(&c.today, "today", "", "check as if today were this date (YYYY-MM-DD)")
	fs.StringVar(&c.config, "config", "", "personal config file")
}

func (c *common) resolve(cwd string) (root string, today time.Time, global string, err error) {
	dir := c.dir
	if dir == "" {
		dir = cwd
	}
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return
		}
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return
	}
	c.dir = dir
	root = check.FindRoot(dir)
	today = time.Now()
	if c.today != "" {
		if today, err = time.Parse("2006-01-02", c.today); err != nil {
			err = fmt.Errorf("--today: use YYYY-MM-DD")
			return
		}
	}
	global = c.config
	if global == "" {
		global = check.GlobalConfigPath()
	}
	return
}

func runCheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("handoff-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	var c common
	c.register(fs)
	format := fs.String("format", "text", "text or json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "handoff-check: unknown argument %q\n\n%s", fs.Arg(0), usage)
		return 2
	}
	root, today, global, err := c.resolve("")
	if err != nil {
		fmt.Fprintln(stderr, "handoff-check:", err)
		return 2
	}
	p := check.Load(root, check.NewRealGit(root), today, global)
	findings := check.Run(p)
	switch *format {
	case "json":
		data, err := check.JSON(version, findings)
		if err != nil {
			fmt.Fprintln(stderr, "handoff-check:", err)
			return 2
		}
		fmt.Fprintln(stdout, string(data))
	case "text":
		if len(findings) == 0 {
			fmt.Fprintln(stdout, "handoff-check: no findings")
		} else {
			fmt.Fprintf(stdout, "handoff-check: %s\n%s", check.Summary(findings), check.Text(findings))
		}
	default:
		fmt.Fprintln(stderr, "handoff-check: --format must be text or json")
		return 2
	}
	if errs, _ := check.Counts(findings); errs > 0 {
		return 1
	}
	return 0
}

// runHook never fails the session: problems go to stderr and the exit status
// is 0, so Claude Code carries on.
func runHook(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintln(stderr, "handoff-check: internal error:", r)
			code = 0
		}
	}()
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 0
	}
	event := args[0]
	fs := flag.NewFlagSet("hook "+event, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var c common
	c.register(fs)
	mode := fs.String("mode", "", "block or warn; the default is the stop_mode setting")
	if err := fs.Parse(args[1:]); err != nil {
		return 0
	}
	if m := hook.Mode(*mode); m != "" && m != hook.Block && m != hook.Warn {
		fmt.Fprintf(stderr, "handoff-check: --mode must be block or warn, not %q; using warn\n", *mode)
		*mode = string(hook.Warn)
	}

	in, err := readInput(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "handoff-check: hook input is not JSON:", err)
		return 0
	}
	root, today, global, err := c.resolve(in.Cwd)
	if err != nil {
		fmt.Fprintln(stderr, "handoff-check:", err)
		return 0
	}
	linked := false
	if event == "session-start" {
		if main := check.MainRoot(c.dir); main != "" {
			root, linked = main, true
		}
	}
	env := hook.Env{
		Root:         root,
		Git:          check.NewRealGit(root),
		Today:        today,
		Now:          time.Now(),
		GlobalConfig: global,
		Version:      version,
		Mode:         hook.Mode(*mode),
		Linked:       linked,
	}
	var out []byte
	switch event {
	case "session-start":
		out, err = hook.SessionStart(env, in)
	case "pre-compact":
		out, err = hook.PreCompact(env, in)
	case "stop":
		out, err = hook.Stop(env, in)
	default:
		fmt.Fprintf(stderr, "handoff-check: unknown hook %q\n", event)
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "handoff-check:", err)
	}
	if len(out) > 0 {
		fmt.Fprintln(stdout, string(out))
	}
	return 0
}
