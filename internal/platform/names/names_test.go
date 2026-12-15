package names

import (
	"strings"
	"testing"
)

func TestWordBankIsCurated(t *testing.T) {
	if len(adjectives) < 50 || len(personNames) < 50 {
		t.Fatalf("word bank too small: adjectives=%d personNames=%d", len(adjectives), len(personNames))
	}
	check := func(kind string, words []string) {
		for _, word := range words {
			if word == "" || strings.ToLower(word) != word || strings.ContainsAny(word, " -'") {
				t.Fatalf("%s word %q is not a slug-safe lowercase word", kind, word)
			}
		}
	}
	check("adjective", adjectives)
	check("person name", personNames)
}

func TestWordBankContainsSecretaryDefault(t *testing.T) {
	contains := func(words []string, want string) bool {
		for _, word := range words {
			if word == want {
				return true
			}
		}
		return false
	}
	if !contains(adjectives, "old") || !contains(personNames, "humpy") {
		t.Fatal("word bank must contain old + humpy for the default secretary name")
	}
	if got := DisplayName("old-humpy"); got != "Old Humpy" {
		t.Fatalf("DisplayName(old-humpy) = %q", got)
	}
}

func TestGenerateFormatAndDisplay(t *testing.T) {
	index := 0
	gen := NewWithRand(nil, func(n int) int {
		index++
		return index % n
	})
	for i := 0; i < 100; i++ {
		slug := gen.Next()
		if !SlugPattern.MatchString(slug) {
			t.Fatalf("generated slug %q does not match %s", slug, SlugPattern)
		}
		display := DisplayName(slug)
		parts := strings.Split(display, " ")
		if len(parts) != 2 || parts[0][0] < 'A' || parts[0][0] > 'Z' {
			t.Fatalf("display name %q is not title-cased two-word", display)
		}
	}
	if got := DisplayName("brave-alice"); got != "Brave Alice" {
		t.Fatalf("DisplayName = %q", got)
	}
	if got := DisplayName("agent-m3k2"); got != "Agent M3k2" {
		t.Fatalf("fallback DisplayName = %q", got)
	}
	if got := DisplayName(""); got != "" {
		t.Fatalf("empty DisplayName = %q", got)
	}
}

func TestAvoidsTakenIDs(t *testing.T) {
	taken := []string{"old-humpy", "brave-alice"}
	gen := New(func() []string { return taken })
	for i := 0; i < 50; i++ {
		slug := gen.Next()
		for _, used := range taken {
			if slug == used {
				t.Fatalf("generator returned taken id %q", slug)
			}
		}
		taken = append(taken, slug)
	}
	seen := map[string]bool{}
	for _, id := range taken[2:] {
		if seen[id] {
			t.Fatalf("duplicate generated id %q", id)
		}
		seen[id] = true
	}
}

func TestFallbackWhenDictionaryUnavailable(t *testing.T) {
	// Always propose the same candidate, and mark it taken > 200 times.
	fixed := "able-alice"
	gen := NewWithRand(func() []string { return []string{fixed} }, func(n int) int { return 0 })
	slug := gen.Next()
	if slug == fixed {
		t.Fatalf("fallback did not avoid taken candidate")
	}
	if !strings.HasPrefix(slug, "agent-") || !SlugPattern.MatchString(slug) {
		t.Fatalf("fallback slug = %q", slug)
	}
}

func TestDisplayNameRoundTripForGeneratedIDs(t *testing.T) {
	gen := New(nil)
	for i := 0; i < 20; i++ {
		slug := gen.Next()
		if got := strings.ToLower(strings.ReplaceAll(DisplayName(slug), " ", "-")); got != slug {
			t.Fatalf("DisplayName(%q) round trip = %q", slug, got)
		}
	}
}
