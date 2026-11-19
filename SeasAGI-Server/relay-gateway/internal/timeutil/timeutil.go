// Package timeutil unifies the write and read formats of database time fields (consistent with platform-api).
package timeutil

import (
	"strings"
	"time"
)

// SQLiteLayout is the UTC time format consistent with SQLite CURRENT_TIMESTAMP.
const SQLiteLayout = "2006-01-02 15:04:05"

// NowSQLite returns the current UTC time as a SQLite-format string.
func NowSQLite() string {
	return FormatSQLite(time.Now())
}

// FormatSQLite converts the time to a UTC SQLite-format string.
func FormatSQLite(t time.Time) string {
	return t.UTC().Format(SQLiteLayout)
}

// Normalize reads legacy data compatibly: it converts RFC3339 (with Z or timezone offset) to SQLite format;
// values already in SQLite format or unparsable are returned as-is.
func Normalize(s string) string {
	if t, ok := parseFlexible(s); ok {
		return FormatSQLite(t)
	}
	return s
}

// parseFlexible tries common time formats in order.
func parseFlexible(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		SQLiteLayout,
		"2006-01-02 15:04:05.999999999-07:00",
		time.RFC3339Nano,
		time.RFC3339,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
