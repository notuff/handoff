package check

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// wide is text in UTF-16, little endian, without a byte order mark.
func wide(text string) string {
	var b []byte
	for _, u := range utf16.Encode([]rune(text)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return string(b)
}

func TestDecode(t *testing.T) {
	for name, c := range map[string]struct{ data, want string }{
		"plain":                          {"# A\nb\n", "# A\nb\n"},
		"empty":                          {"", ""},
		"UTF-8 with a mark":              {"\xef\xbb\xbf# A", "# A"},
		"Windows line ends":              {"a\r\nb\r\n", "a\nb\n"},
		"UTF-16 little endian":           {"\xff\xfe#\x00 \x00\xe9\x00\r\x00\n\x00", "# é\n"},
		"UTF-16 big endian":              {"\xfe\xff\x00#\x00 \x00\xe9", "# é"},
		"UTF-16 without a mark":          {"#\x00 \x00A\x00", "# A"},
		"UTF-16 without a mark, big":     {"\x00#\x00 \x00A", "# A"},
		"UTF-16 cut in half a character": {"\xff\xfe#\x00 ", "#"},
		"bytes that are no text":         {"a\xffb", "a\ufffdb"},
		// ">>" adds text in the encoding of the program that writes it.
		"UTF-16 added to UTF-8":                {"é\r\n" + wide("- é\r\n→ b\r\n"), "é\n- é\n→ b\n"},
		"UTF-16 with a mark added to UTF-8":    {"a\n" + wide("\ufeffb\r\n"), "a\nb\n"},
		"UTF-16 added to a line without end":   {"a" + wide("bc\r\nd\r\n"), "abc\nd\n"},
		"UTF-8 added to UTF-16":                {wide("\ufeffa\r\n") + "- é\nc\n", "a\n- é\nc\n"},
		"UTF-8 added to UTF-16, then UTF-16":   {wide("\ufeffa\r\n") + "b\r\n" + wide("c\r\n"), "a\nb\nc\n"},
		"UTF-16 lines without a Latin letter":  {wide("\ufeffa\r\n中\r\n→→\r\n中文\r\n"), "a\n中\n→→\n中文\n"},
		"UTF-16 that ends without a line end":  {wide("\ufeffa\r\n中文"), "a\n中文"},
		"a zero byte in the middle of a value": {"pass\x00word", "password"},
	} {
		if got := Decode([]byte(c.data)); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestUTF16ConfigIsRead(t *testing.T) {
	root := t.TempDir()
	data := []byte("\xff\xfe")
	for _, c := range []byte("private = true\r\n") {
		data = append(data, c, 0)
	}
	if err := os.WriteFile(filepath.Join(root, ConfigFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if c, problems := LoadConfig(root, ""); !c.Private || len(problems) > 0 {
		t.Errorf("want private = true without problems, got %+v, %v", c, problems)
	}
}
