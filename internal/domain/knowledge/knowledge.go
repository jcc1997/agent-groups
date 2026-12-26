// Package knowledge holds knowledge file naming helpers (D1 §3.2 / D4 §4).
package knowledge

import (
	"strings"
)

// MemoryFile is one rendered knowledge file.
type MemoryFile struct {
	Path    string // relative to the knowledge root, slash-separated
	Content string
}

// SafeIssueFile returns a filesystem-safe file name for an issue.
func SafeIssueFile(issueID string) string {
	var b strings.Builder
	for _, r := range issueID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = "issue"
	}
	return name + ".md"
}
