// Package knowledge renders the minimal acceptance knowledge memory written on
// a successful acceptance (D1 §3.2 knowledge: file content truth source is
// markdown under projects/<id>/knowledge/, D4 §4).
package knowledge

import (
	"fmt"
	"path"
	"strings"

	"agent-groups/internal/domain/shared"
)

// AcceptanceDir is the knowledge subdirectory for acceptance memories.
const AcceptanceDir = "acceptance"

// MemoryFile is the rendered acceptance memory.
type MemoryFile struct {
	Path    string // relative to the knowledge root, slash-separated
	Content string
}

// SafeRequirementFile returns a filesystem-safe file name for a requirement.
func SafeRequirementFile(requirementID string) string {
	var b strings.Builder
	for _, r := range requirementID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name == "" {
		name = "requirement"
	}
	return name + ".md"
}

// RenderAcceptanceMemory renders projects/<id>/knowledge/acceptance/<req>.md.
// It is intentionally minimal (title, goal, accepted summary, evidence, note).
func RenderAcceptanceMemory(project shared.Project, req shared.Requirement, acc shared.Acceptance, note string) MemoryFile {
	var b strings.Builder
	fmt.Fprintf(&b, "# 验收知识：%s\n\n", req.Title)
	fmt.Fprintf(&b, "- requirement: %s\n", req.ID)
	fmt.Fprintf(&b, "- project: %s\n", project.ID)
	fmt.Fprintf(&b, "- accepted_at: %s\n", acc.ResolvedAt)
	fmt.Fprintf(&b, "- round: %d\n", acc.Round)
	if acc.Branch != "" {
		fmt.Fprintf(&b, "- branch: %s\n", acc.Branch)
	}
	b.WriteString("\n## 验收摘要\n\n")
	b.WriteString(strings.TrimSpace(acc.Summary))
	b.WriteString("\n\n## 证据\n\n")
	if strings.TrimSpace(acc.Evidence) != "" && acc.Evidence != "[]" {
		b.WriteString(acc.Evidence)
	} else {
		b.WriteString("(none)")
	}
	if strings.TrimSpace(req.Acceptance) != "" {
		b.WriteString("\n\n## 验收口径\n\n")
		b.WriteString(strings.TrimSpace(req.Acceptance))
	}
	if strings.TrimSpace(note) != "" {
		b.WriteString("\n\n## boss 结论\n\n")
		b.WriteString(strings.TrimSpace(note))
	}
	b.WriteString("\n")
	return MemoryFile{
		Path:    path.Join(AcceptanceDir, SafeRequirementFile(req.ID)),
		Content: b.String(),
	}
}
