package check

import (
	"os"
	"path/filepath"
	"testing"
)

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
