// Package timeutil standardizes the write and read format of database time fields.
//
// SQLite's CURRENT_TIMESTAMP uses "2006-01-02 15:04:05" (UTC), while some
// legacy code writes RFC3339 to the same fields, mixing two formats;
// this package standardizes the write format and accepts both when reading.
package timeutil

import (
	"strings"
	"time"
)

// SQLiteLayout is the UTC time format consistent with SQLite CURRENT_TIMESTAMP.
const SQLiteLayout = "2006-01-02 15:04:05"

// NowSQLite returns the current UTC time as a SQLite-formatted string.
func NowSQLite() string {
	return FormatSQLite(time.Now())
}

// FormatSQLite converts t to a UTC SQLite-formatted string.
func FormatSQLite(t time.Time) string {
	return t.UTC().Format(SQLiteLayout)
}

// Normalize reads legacy data compatibly: it converts RFC3339 (with Z or a
// timezone offset) to SQLite format; values already in SQLite format or
// unparsable are returned unchanged.
func Normalize(s string) string {
	if t, ok := parseFlexible(s); ok {
		return FormatSQLite(t)
	}
	return s
}

// parseFlexible tries common time layouts in order.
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
