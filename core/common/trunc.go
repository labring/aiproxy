package common

import (
	"unicode/utf8"

	"github.com/labring/aiproxy/core/common/conv"
)

// TruncateByRune cuts s down to at most length bytes without splitting a
// character: a cut that would land inside one ends before it instead. An
// invalid byte is one byte wide.
func TruncateByRune[T ~string](s T, length int) T {
	if len(s) <= length {
		return s
	}

	return s[:lastRuneStart(s, length)]
}

// TruncateBytesByRune cuts b down to at most length bytes without splitting a
// character, the way TruncateByRune does.
func TruncateBytesByRune(b []byte, length int) []byte {
	if len(b) <= length {
		return b
	}

	return b[:lastRuneStart(conv.BytesToString(b), length)]
}

// lastRuneStart returns the position of the latest byte at or before length
// that starts a character, so that a cut there leaves none split. Stepping
// back over the bytes that continue a character holds for invalid input as
// well: such a byte never starts one.
func lastRuneStart[T ~string](s T, length int) int {
	for length > 0 && !utf8.RuneStart(s[length]) {
		length--
	}

	return max(length, 0)
}
