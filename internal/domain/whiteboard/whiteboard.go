// Package whiteboard holds the requirement-whiteboard file rules (D4 §2.2):
// markdown is the content truth, blocks carry stable `^id` markers, writes are
// serialized by the application layer, and cross-page references are validated.
package whiteboard

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"agent-groups/internal/domain/shared"
)

var (
	blockMarkerRe = regexp.MustCompile(`^\^([A-Za-z0-9_-]{1,64})\s*$`)
	refRe         = regexp.MustCompile(`\(\(([a-z0-9][a-z0-9_-]{0,63})#([A-Za-z0-9_-]{1,64})\)\)`)
	pageIDRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// ValidPageID reports whether a page id is filesystem/tool safe.
func ValidPageID(id string) bool { return pageIDRe.MatchString(id) }

// NewID returns a short random block id (stable once written).
func NewID(prefix string) string {
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	return prefix + "_" + hex.EncodeToString(buf)
}

// NewBlockID returns a fresh block id.
func NewBlockID() string { return NewID("b") }

// NewPageID derives a slug page id from a title, falling back to a random one.
func NewPageID(title string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == '_':
			if !prevDash && b.Len() > 0 {
				b.WriteRune('-')
				prevDash = true
			}
		default:
			if !prevDash && b.Len() > 0 {
				b.WriteRune('-')
				prevDash = true
			}
		}
	}
	id := strings.Trim(b.String(), "-")
	if id == "" || !ValidPageID(id) {
		return NewID("page")
	}
	if len(id) > 64 {
		id = id[:64]
	}
	return id
}

// Parse parses one page markdown file into blocks. Format:
//
//	# Page title
//
//	^blockid
//	block text (may contain blank lines)
//
//	^blockid2
//	...
//
// Blocks are delimited by `^blockid` marker lines; blank lines are preserved
// inside a block (they do not terminate it). Serialize writes a marker for
// every block, so multiline/multi-paragraph text round-trips.
func Parse(pageID string, raw []byte) (shared.BoardPage, error) {
	page := shared.BoardPage{ID: pageID, Blocks: []shared.BoardBlock{}}
	if !ValidPageID(pageID) {
		return page, fmt.Errorf("invalid page id %q", pageID)
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	seen := map[string]bool{}
	var current *shared.BoardBlock
	flush := func() {
		if current == nil {
			return
		}
		current.Text = strings.TrimRight(current.Text, "\n")
		current.Index = len(page.Blocks)
		page.Blocks = append(page.Blocks, *current)
		current = nil
	}
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if m := blockMarkerRe.FindStringSubmatch(strings.TrimSpace(trimmed)); m != nil {
			flush()
			id := m[1]
			if seen[id] {
				return page, fmt.Errorf("duplicate block id %q", id)
			}
			seen[id] = true
			current = &shared.BoardBlock{ID: id}
			continue
		}
		if current == nil {
			if strings.TrimSpace(trimmed) == "" {
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(trimmed), "# ") && page.Title == "" {
				page.Title = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(trimmed), "# "))
			}
			continue
		}
		if current.Text == "" && strings.TrimSpace(trimmed) == "" {
			// Ignore blank lines before the first line of a block; blank
			// lines after content start are part of the block text.
			continue
		}
		if current.Text == "" {
			current.Text = trimmed
		} else {
			current.Text += "\n" + trimmed
		}
	}
	flush()
	if page.Title == "" {
		page.Title = pageID
	}
	return page, nil
}

// Serialize renders a page back to markdown (the single write format).
func Serialize(page shared.BoardPage) []byte {
	var b strings.Builder
	title := strings.TrimSpace(page.Title)
	if title == "" {
		title = page.ID
	}
	b.WriteString("# " + title + "\n")
	for _, block := range page.Blocks {
		b.WriteString("\n^" + block.ID + "\n")
		text := strings.TrimSpace(block.Text)
		if text == "" {
			continue
		}
		b.WriteString(text + "\n")
	}
	return []byte(b.String())
}

// Ref is one ((pageId#blockId)) cross-page reference.
type Ref struct {
	PageID  string
	BlockID string
}

// RefsIn returns the cross-page references contained in text.
func RefsIn(text string) []Ref {
	matches := refRe.FindAllStringSubmatch(text, -1)
	out := make([]Ref, 0, len(matches))
	for _, m := range matches {
		out = append(out, Ref{PageID: m[1], BlockID: m[2]})
	}
	return out
}

// RenderRef renders one reference.
func RenderRef(pageID, blockID string) string { return "((" + pageID + "#" + blockID + "))" }
