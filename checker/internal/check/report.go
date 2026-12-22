package check

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Location returns "FILE:LINE", or "FILE" for a finding about the whole file.
func (f Finding) Location() string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	return f.File
}

// Text renders findings one per line, aligned.
func Text(fs []Finding) string {
	width := 0
	for _, f := range fs {
		if n := len(f.Location()); n > width {
			width = n
		}
	}
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "  %-*s  %-5s  %s %s\n", width, f.Location(), f.Severity, f.Rule, f.Message)
	}
	return b.String()
}

// Summary is a short count, such as "1 error, 2 warnings".
func Summary(fs []Finding) string {
	e, w := Counts(fs)
	if e == 0 && w == 0 {
		return "no findings"
	}
	var parts []string
	if e > 0 {
		parts = append(parts, plural(e, "error"))
	}
	if w > 0 {
		parts = append(parts, plural(w, "warning"))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// JSON renders findings as a JSON document.
func JSON(version string, fs []Finding) ([]byte, error) {
	e, w := Counts(fs)
	if fs == nil {
		fs = []Finding{}
	}
	return json.MarshalIndent(struct {
		Version  string    `json:"version"`
		Errors   int       `json:"errors"`
		Warnings int       `json:"warnings"`
		Findings []Finding `json:"findings"`
	}{version, e, w, fs}, "", "  ")
}
