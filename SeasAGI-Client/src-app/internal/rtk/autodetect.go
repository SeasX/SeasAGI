package rtk

import (
	"strings"
)

type OutputType string

const (
	TypeGitDiff       OutputType = "git-diff"
	TypeGitStatus     OutputType = "git-status"
	TypeGrep          OutputType = "grep"
	TypeFind          OutputType = "find"
	TypeLs            OutputType = "ls"
	TypeReadNumbered  OutputType = "read-numbered"
	TypeSearchList    OutputType = "search-list"
	TypeDedupLog      OutputType = "dedup-log"
	TypeSmartTruncate OutputType = "smart-truncate"
	TypeUnknown       OutputType = "unknown"
)

const detectionWindowLines = 20

func DetectOutputType(content string) OutputType {
	lines := headLines(content, detectionWindowLines)
	if len(lines) == 0 {
		return TypeUnknown
	}

	if isGitDiff(lines) {
		return TypeGitDiff
	}
	if isGitStatus(lines) {
		return TypeGitStatus
	}
	if isGrepResult(lines) {
		return TypeGrep
	}
	// read-numbered must be checked before ls: ls matches any non-empty content with ≥3 lines,
	// so if ls ran first, numbered read output would always be misclassified as ls.
	if isReadNumbered(lines) {
		return TypeReadNumbered
	}
	if isFindResult(lines) {
		return TypeFind
	}
	if isSearchList(lines) {
		return TypeSearchList
	}

	totalLines := len(strings.Split(content, "\n"))
	// dedup-log/smart-truncate are fallbacks for large content and must be checked before ls, for the same reason.
	if totalLines > 200 && hasConsecutiveDupes(content) {
		return TypeDedupLog
	}
	if isLsResult(lines) {
		return TypeLs
	}
	if totalLines > 300 {
		return TypeSmartTruncate
	}

	return TypeUnknown
}

func headLines(content string, n int) []string {
	lines := strings.Split(content, "\n")
	if len(lines) > n {
		return lines[:n]
	}
	return lines
}

func isGitDiff(lines []string) bool {
	diffCount := 0
	hunkCount := 0
	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git") || strings.HasPrefix(line, "diff -") {
			diffCount++
		}
		if strings.HasPrefix(line, "@@") {
			hunkCount++
		}
	}
	return diffCount >= 1 || hunkCount >= 1
}

func isGitStatus(lines []string) bool {
	statusCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= 3 {
			c := trimmed[0]
			if (c == 'M' || c == 'A' || c == 'D' || c == 'R' || c == '?' || c == '!' || c == 'C' || c == 'U') &&
				(trimmed[1] == ' ' || trimmed[1] == 'M' || trimmed[1] == 'A' || trimmed[1] == 'D') {
				statusCount++
			}
		}
	}
	return statusCount >= 2
}

func isGrepResult(lines []string) bool {
	matchCount := 0
	for _, line := range lines {
		if idx := strings.Index(line, ":"); idx > 0 {
			before := line[:idx]
			if looksLikeFilePath(before) {
				matchCount++
			}
		}
	}
	return matchCount >= 3
}

func isFindResult(lines []string) bool {
	pathCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if looksLikeFilePath(trimmed) && !strings.Contains(trimmed, ":") {
			pathCount++
		}
	}
	return pathCount >= 3
}

// isLsResult applies a stricter check: it only counts lines that "look like ls entries" — long-format
// lines starting with permission bits, or whitespace-free single-token names. This avoids misclassifying
// prose paragraphs (lines containing spaces) as ls and rewriting their paths.
func isLsResult(lines []string) bool {
	entryCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "total") || strings.HasPrefix(trimmed, "ls:") {
			continue
		}
		if isPermissionLine(trimmed) || !strings.ContainsAny(trimmed, " \t") {
			entryCount++
		}
	}
	return entryCount >= 3
}

// isPermissionLine reports whether a line starts with ls -l style permission bits (e.g. -rw-r--r-- / drwxr-xr-x).
func isPermissionLine(s string) bool {
	if len(s) < 10 {
		return false
	}
	switch s[0] {
	case '-', 'd', 'l', 'b', 'c', 'p', 's':
	default:
		return false
	}
	for i := 1; i < 10; i++ {
		switch s[i] {
		case 'r', 'w', 'x', '-', 's', 'S', 't', 'T':
		default:
			return false
		}
	}
	return true
}

func isReadNumbered(lines []string) bool {
	numberedCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) > 4 {
			i := 0
			for i < len(trimmed) && (trimmed[i] >= '0' && trimmed[i] <= '9') {
				i++
			}
			if i > 0 && i < len(trimmed) && (trimmed[i] == ' ' || trimmed[i] == '|' || trimmed[i] == '\t') {
				numberedCount++
			}
		}
	}
	return numberedCount >= 3
}

func isSearchList(lines []string) bool {
	globCount := 0
	for _, line := range lines {
		if strings.Contains(line, "/") && (strings.Contains(line, ".ts") || strings.Contains(line, ".js") || strings.Contains(line, ".py") || strings.Contains(line, ".go")) {
			globCount++
		}
	}
	return globCount >= 3
}

func looksLikeFilePath(s string) bool {
	return strings.Contains(s, "/") || strings.Contains(s, "\\") ||
		strings.Contains(s, ".ts") || strings.Contains(s, ".js") ||
		strings.Contains(s, ".py") || strings.Contains(s, ".go") ||
		strings.Contains(s, ".rs") || strings.Contains(s, ".java")
}

func hasConsecutiveDupes(content string) bool {
	lines := strings.Split(content, "\n")
	dupeRuns := 0
	for i := 1; i < len(lines) && i < 100; i++ {
		if lines[i] == lines[i-1] && lines[i] != "" {
			dupeRuns++
		}
	}
	return dupeRuns >= 3
}
