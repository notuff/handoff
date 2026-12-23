package check

import (
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

// Decode returns the text of a file: valid UTF-8 without a byte order mark,
// with "\n" as line end. It also reads UTF-16, which Windows PowerShell 5
// writes with ">". Read as bytes, such a file hides its secrets from the scan.
func Decode(data []byte) string {
	var s string
	if order := utf16Order(data); order != nil {
		units := make([]uint16, len(data)/2)
		for i := range units {
			units[i] = order.Uint16(data[2*i:])
		}
		s = string(utf16.Decode(units))
	} else {
		s = strings.ToValidUTF8(string(data), "\ufffd")
	}
	return strings.ReplaceAll(strings.TrimPrefix(s, "\ufeff"), "\r\n", "\n")
}

// utf16Order returns the byte order of UTF-16 text, nil for other text. The
// files read here start with an ASCII character, so without a byte order mark
// a zero byte beside the first one tells.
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
