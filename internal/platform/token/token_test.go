package token

import (
	"strings"
	"testing"
)

func TestGeneratePrefixAndHash(t *testing.T) {
	bossRaw, bossHash := Generate(KindBoss)
	if !strings.HasPrefix(bossRaw, bossPrefix) {
		t.Fatalf("boss token = %q, want %q prefix", bossRaw, bossPrefix)
	}
	if bossHash != Hash(bossRaw) {
		t.Fatalf("hash mismatch")
	}
	agentRaw, agentHash := Generate(KindAgent)
	if !strings.HasPrefix(agentRaw, agentPrefix) {
		t.Fatalf("agent token = %q, want %q prefix", agentRaw, agentPrefix)
	}
	if agentHash != Hash(agentRaw) {
		t.Fatalf("agent hash mismatch")
	}
	if bossRaw == agentRaw {
		t.Fatalf("tokens should be unique")
	}
}

func TestHashIsStable(t *testing.T) {
	raw := "agb_abc"
	if Hash(raw) != Hash(raw) {
		t.Fatalf("hash should be deterministic")
	}
	if Hash(raw) == Hash(raw+"x") {
		t.Fatalf("hash should change with input")
	}
}
