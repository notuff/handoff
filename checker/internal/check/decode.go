package check

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Decode returns the text of a file: valid UTF-8 without a byte order mark,
// with "\n" as line end. It also reads UTF-16, which Windows PowerShell 5
// writes with ">". Read as bytes, such text hides its secrets from the scan.
//
// ">>" adds UTF-16 to a file in UTF-8 as well, and other programs add UTF-8 to
// a file in UTF-16, so every line is looked at by itself.
func Decode(data []byte) string {
	var b strings.Builder
	var order binary.ByteOrder // nil for UTF-8
	for len(data) > 0 {
		if o := utf16Order(data); o != nil {
			order = o
		} else if utf8Line(data) {
			order = nil
		}
		var n int
		if order == nil {
			if n = bytes.IndexByte(data, '\n') + 1; n == 0 {
				n = len(data)
			}
			b.WriteString(strings.ToValidUTF8(string(data[:n]), "\ufffd"))
		} else {
			var units []uint16
			for n+1 < len(data) && (n == 0 || units[len(units)-1] != '\n') {
				units = append(units, order.Uint16(data[n:]))
				n += 2
			}
			if n+1 >= len(data) {
				n = len(data) // half a character at the end
			}
			b.WriteString(strings.TrimPrefix(string(utf16.Decode(units)), "\ufeff"))
		}
		data = data[n:]
	}
	// UTF-16 behind UTF-8 on one line leaves zero bytes between the letters.
	s := strings.ReplaceAll(b.String(), "\x00", "")
	return strings.ReplaceAll(strings.TrimPrefix(s, "\ufeff"), "\r\n", "\n")
}

// utf16Order returns the byte order of UTF-16 text, nil for other text. A
// line mostly starts with an ASCII character, so without a byte order mark a
// zero byte beside the first one tells.
func utf16Order(data []byte) binary.ByteOrder {
	if len(data) < 2 {
		return nil
	}
	switch a, b := data[0], data[1]; {
	case a == 0xff && b == 0xfe, a != 0 && b == 0:
		return binary.LittleEndian
	case a == 0xfe && b == 0xff, a == 0 && b != 0:
		return binary.BigEndian
	}
	return nil
}

// utf8Line reports whether data starts with a line of UTF-8. A line end in
// UTF-16 has a zero byte on one side.
func utf8Line(data []byte) bool {
	line, rest, _ := bytes.Cut(data, []byte("\n"))
	return !bytes.HasPrefix(rest, []byte{0}) && bytes.IndexByte(line, 0) < 0 && utf8.Valid(line)
}
