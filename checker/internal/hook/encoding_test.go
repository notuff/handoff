package hook

import (
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// utf16Text is text as Windows PowerShell 5 writes it with ">": UTF-16 with
// a byte order mark.
func utf16Text(text string, order binary.AppendByteOrder) string {
	var b []byte
	for _, u := range utf16.Encode([]rune("\ufeff" + text)) {
		b = order.AppendUint16(b, u)
	}
	return string(b)
}

func TestSecretInAUTF16HandoffIsWithheld(t *testing.T) {
	secret := "Winter2027!x"
	for name, order := range map[string]binary.AppendByteOrder{"little endian": binary.LittleEndian, "big endian": binary.BigEndian} {
		s := newSession(t, utf16Text(open+"- password: "+secret+"\n", order))
		text := s.sessionStart()
		if !strings.Contains(text, "S001") {
			t.Errorf("%s: SessionStart does not report the secret: %q", name, text)
		}
		if strings.Contains(strings.ReplaceAll(text, "\x00", ""), secret) {
			t.Errorf("%s: SessionStart shows the secret", name)
		}
		if out, _ := PreCompact(s.env, s.in); out != nil {
			t.Errorf("%s: PreCompact relies on a file with a secret: %q", name, out)
		}
	}
}

func TestUTF16HandoffIsLoadedAsText(t *testing.T) {
	s := newSession(t, utf16Text(open, binary.LittleEndian))
	if text := s.sessionStart(); !strings.Contains(text, task) {
		t.Errorf("SessionStart: want %q as plain text, got %q", task, text)
	}
	out, err := PreCompact(s.env, s.in)
	if err != nil || !strings.Contains(string(out), task) {
		t.Errorf("PreCompact: want %q as plain text, got %q, %v", task, out, err)
	}
}

func TestPreCompactPrintsValidUTF8(t *testing.T) {
	s := newSession(t, open+"\nCaf\xe9\n") // Latin-1
	out, err := PreCompact(s.env, s.in)
	if err != nil || out == nil || !utf8.Valid(out) {
		t.Fatalf("want valid UTF-8, got %q, %v", out, err)
	}
}
