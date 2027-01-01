package core

import (
	"fmt"
	"unicode/utf8"
)

// MaxNameLen is the longest table or column name, in characters.
const MaxNameLen = 200

// ErrNameTooLong is the reason a typed name is refused.
var ErrNameTooLong = fmt.Sprintf("names are at most %d characters", MaxNameLen)

// NameTooLong is whether a typed name is over MaxNameLen.
func NameTooLong(s string) bool { return utf8.RuneCountInString(s) > MaxNameLen }

// ClipName cuts a name to MaxNameLen characters: for names Dust didn't type (a CSV header, a CRM field).
func ClipName(s string) string {
	if !NameTooLong(s) {
		return s
	}
	return string([]rune(s)[:MaxNameLen])
}
