package names

import (
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SlugPattern is the agent-id/name format: lowercase words joined by hyphens
// (e.g. "brave-otter"). It is URL-safe and usable as a DB/API/file key.
var SlugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidSlug reports whether s is a valid agent slug.
func ValidSlug(s string) bool { return SlugPattern.MatchString(s) }

// RandInt returns a pseudo-random int in [0,n) (injectable for tests).
type RandInt func(n int) int

// Generator produces unique adjective-noun slugs, mirroring the MVP generator
// (mvp/platform/names.ts + compadre with glue "-" and uniqueness set).
type Generator struct {
	mu      sync.Mutex
	taken   func() []string
	randInt RandInt
	issued  map[string]bool
}

// New builds a generator; taken returns ids already in use (checked on every
// Next so concurrent creators can pass a live list).
func New(taken func() []string) *Generator { return NewWithRand(taken, rand.IntN) }

// NewWithRand builds a generator with an explicit random source (tests).
func NewWithRand(taken func() []string, randInt RandInt) *Generator {
	if randInt == nil {
		randInt = rand.IntN
	}
	return &Generator{taken: taken, randInt: randInt, issued: map[string]bool{}}
}

const maxDictionaryAttempts = 200

// Next returns an unused slug. It tries 200 dictionary combinations then falls
// back to "agent-<base36>" so callers never loop forever on tiny/exhausted or
// fully-taken dictionaries.
func (g *Generator) Next() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	used := map[string]bool{}
	if g.taken != nil {
		for _, id := range g.taken() {
			used[strings.ToLower(id)] = true
		}
	}
	for id := range g.issued {
		used[id] = true
	}
	for attempt := 0; attempt < maxDictionaryAttempts; attempt++ {
		candidate := adjectives[g.randInt(len(adjectives))] + "-" + nouns[g.randInt(len(nouns))]
		candidate = strings.ToLower(candidate)
		if !used[candidate] {
			g.issued[candidate] = true
			return candidate
		}
	}
	for {
		candidate := fallbackCandidate()
		if !used[candidate] {
			g.issued[candidate] = true
			return candidate
		}
	}
}

// fallbackCandidate is the last-resort unique slug (compadre fallback analogue).
func fallbackCandidate() string {
	n := time.Now().UnixNano() + int64(rand.IntN(1<<20))
	return "agent-" + strconv.FormatInt(n, 36)
}

// DisplayName title-cases a slug for humans: "brave-otter" -> "Brave Otter".
func DisplayName(slug string) string {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return ""
	}
	parts := strings.Split(slug, "-")
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, " ")
}
