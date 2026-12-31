package main

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// provenancePrefix starts an optional HTML comment on the project-knowledge
// Playbook copy. Since 2026-12-29 the Hub project Playbook is the single
// authoritative source and the repo docs/project/playbook.md is only a short
// pointer page (docs/information-architecture.md §3–§5.4), so provenance is no
// longer required; if a live copy still carries one, its fields are
// syntax-checked only (not compared against repo text).
const provenancePrefix = "<!-- agent-groups:playbook-source"

var (
	playbookVersionRe = regexp.MustCompile(`(?m)^#\s.*?（(v[0-9]+(?:\.[0-9]+)*)）\s*$`)
	sourceCommitRe    = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	sourceSHA256Re    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// normalizePlain normalizes line endings and outer whitespace. It deliberately
// preserves internal text and does not collapse meaningful spacing.
func normalizePlain(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimSpace(s)
}

// splitPlaybookProvenance splits the live knowledge text into the provenance
// fields and the Playbook body. ok is false when the provenance block is
// missing or malformed; in that case body is the whole normalized text.
func splitPlaybookProvenance(content string) (fields map[string]string, body string, ok bool) {
	c := strings.ReplaceAll(content, "\r\n", "\n")
	c = strings.TrimSpace(c)
	if !strings.HasPrefix(c, provenancePrefix) {
		return nil, c, false
	}
	end := strings.Index(c, "-->")
	if end < 0 {
		return nil, c, false
	}
	block := c[len(provenancePrefix):end]
	body = strings.TrimSpace(c[end+3:])
	fields = map[string]string{}
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return fields, body, true
}

// playbookVersion extracts the version from the H1, e.g.
// "# Agent Groups 项目运行手册（v3.0）" → "v3.0". Returns "" when absent.
func playbookVersion(content []byte) string {
	m := playbookVersionRe.FindSubmatch(content)
	if m == nil {
		return ""
	}
	return string(m[1])
}

// isPlaybookPointerPage reports whether the repo Playbook file is only a short
// pointer page to the Hub project Playbook (the single authoritative source).
// docs/information-architecture.md §3: repo docs/project/playbook.md must be a
// pointer page and never carry the full Playbook body again.
func isPlaybookPointerPage(content []byte) bool {
	text := normalizePlain(string(content))
	if !strings.Contains(text, "Hub 项目 Playbook") {
		return false
	}
	if !strings.Contains(text, "唯一权威源") && !strings.Contains(text, "指针") {
		return false
	}
	for _, bodyHeading := range []string{"\n## Track\n", "\n## Frame\n", "\n## Brief\n", "\n## Handback\n", "\n## Rollup\n", "\n## Proposal\n"} {
		if strings.Contains(text, bodyHeading) {
			return false
		}
	}
	return true
}
