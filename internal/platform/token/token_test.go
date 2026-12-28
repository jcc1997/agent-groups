package token

import (
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestGeneratePrefixAndHash(t *testing.T) {
	bossRaw, bossHash, err := Generate(KindBoss)
	if err != nil {
		t.Fatalf("Generate(KindBoss) err = %v", err)
	}
	if !strings.HasPrefix(bossRaw, bossPrefix) {
		t.Fatalf("boss token = %q, want %q prefix", bossRaw, bossPrefix)
	}
	if bossHash != Hash(bossRaw) {
		t.Fatalf("hash mismatch")
	}
	agentRaw, agentHash, err := Generate(KindAgent)
	if err != nil {
		t.Fatalf("Generate(KindAgent) err = %v", err)
	}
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

func TestGenerateReturnsRandError(t *testing.T) {
	orig := randReader
	defer func() { randReader = orig }()

	boom := errors.New("entropy source unavailable")
	randReader = errReader{err: boom}
	raw, hash, err := Generate(KindBoss)
	if !errors.Is(err, boom) {
		t.Fatalf("Generate err = %v, want %v", err, boom)
	}
	if raw != "" || hash != "" {
		t.Fatalf("failed Generate returned raw=%q hash=%q, want empty", raw, hash)
	}
}

func TestGenerateShortReadFails(t *testing.T) {
	orig := randReader
	defer func() { randReader = orig }()

	// A source that yields only a few bytes then EOF must not produce a
	// low-entropy token.
	randReader = &shortReader{n: 10}
	raw, hash, err := Generate(KindAgent)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("Generate short-read err = %v, want %v", err, io.ErrUnexpectedEOF)
	}
	if raw != "" || hash != "" {
		t.Fatalf("short-read Generate returned raw=%q hash=%q, want empty", raw, hash)
	}
}

func TestGenerateReadsFullLength(t *testing.T) {
	orig := randReader
	defer func() { randReader = orig }()

	// A source that returns a couple of bytes per Read must still yield a
	// full 32-byte token through full reads.
	randReader = chunkReader{chunk: []byte{1, 2, 3}}
	raw, hash, err := Generate(KindNode)
	if err != nil {
		t.Fatalf("Generate(KindNode) err = %v", err)
	}
	if !strings.HasPrefix(raw, nodePrefix) || hash != Hash(raw) {
		t.Fatalf("node token = %q hash=%q", raw, hash)
	}
	wantLen := len(nodePrefix) + base64.RawURLEncoding.EncodedLen(32)
	if len(raw) != wantLen {
		t.Fatalf("node token length = %d, want %d", len(raw), wantLen)
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

type shortReader struct{ n int }

func (r *shortReader) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, io.EOF
	}
	k := len(p)
	if k > r.n {
		k = r.n
	}
	for i := 0; i < k; i++ {
		p[i] = 0
	}
	r.n -= k
	return k, nil
}

type chunkReader struct {
	chunk []byte
}

func (r chunkReader) Read(p []byte) (int, error) {
	return copy(p, r.chunk), nil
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
