package desktop

import (
	"encoding/base64"
	"encoding/binary"
	"unicode/utf16"
)

// encodedCommand is script as powershell.exe's -EncodedCommand wants it:
// UTF-16LE in base64. It passes quotes, newlines and non-ASCII through the
// Windows command line untouched.
func encodedCommand(script string) string {
	units := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(b[2*i:], u)
	}
	return base64.StdEncoding.EncodeToString(b)
}
