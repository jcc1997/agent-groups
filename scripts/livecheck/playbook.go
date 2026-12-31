package main

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// provenancePrefix starts an optional HTML comment on the project-knowledge
// Playbook copy. The Hub project Playbook is the single authoritative source
// and the repo no longer carries a Playbook body or pointer page
// (docs/information-architecture.md), so provenance is not required; if a live
// copy still carries one, its fields are syntax-checked only.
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
