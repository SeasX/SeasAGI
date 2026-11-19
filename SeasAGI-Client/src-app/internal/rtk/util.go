package rtk

import (
	"strconv"
)

func truncateToMax(s string, maxChars int) string {
	if maxChars <= 0 {
		maxChars = 8000
	}
	// Count and truncate by rune to avoid cutting in the middle of a multi-byte UTF-8 character and producing garbled output.
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars]) + "\n... (truncated) ..."
}

func itoa(n int) string {
	return strconv.Itoa(n)
}
