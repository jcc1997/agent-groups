package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// provenancePrefix starts the HTML comment that the project-knowledge copy
// carries on top of the canonical repo text. Comments are invisible when
// rendered but parseable by this tool. Everything after the closing "-->" is
// the canonical repo body (normalized only for line endings / outer whitespace).
const provenancePrefix = "<!-- agent-groups:playbook-source"

var (
	playbookVersionRe   = regexp.MustCompile(`(?m)^#\s.*?（(v[0-9]+(?:\.[0-9]+)*)）\s*$`)
	sourceCommitRe      = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	sourceSHA256Re      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	validProvenanceKeys = map[string]bool{
		"source_path":      true,
		"source_commit":    true,
		"source_sha256":    true,
		"playbook_version": true,
		"synced_at":        true,
	}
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
// fields and the canonical body. ok is false when the provenance block is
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
// "# Agent Groups 项目运行手册（v3.0）" → "v3.0".
func playbookVersion(repoContent []byte) string {
	m := playbookVersionRe.FindSubmatch(repoContent)
	if m == nil {
		return ""
	}
	return string(m[1])
}

// buildPlaybookPayload builds exactly what the lead writes to project knowledge
// (path playbook.md) via kb_write: a provenance comment + the canonical repo
// text verbatim (line endings normalized).
func buildPlaybookPayload(repoContent []byte, sourcePath, sourceCommit, version string, syncedAt time.Time) string {
	body := normalizePlain(string(repoContent))
	synced := syncedAt.UTC().Format(time.RFC3339)
	return fmt.Sprintf("%s\nsource_path: %s\nsource_commit: %s\nsource_sha256: %s\nplaybook_version: %s\nsynced_at: %s\n-->\n\n%s\n",
		provenancePrefix, sourcePath, sourceCommit, sha256Hex(repoContent), version, synced, body)
}
