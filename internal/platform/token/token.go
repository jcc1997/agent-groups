// Package token issues and hashes bearer tokens.
//
// Boss tokens authenticate the local Web UI/API; agent tokens authenticate the
// shared MCP endpoint per agent (D3 §1.2, ADR-0008). Only the SHA-256 hash is
// stored in the database.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
)

// randReader is the randomness source for Generate (crypto/rand.Reader in
// production); tests swap it to simulate entropy failures.
var randReader io.Reader = rand.Reader

// Kind values for access_tokens.kind.
const (
	KindBoss  = "boss"
	KindAgent = "agent"
	KindNode  = "node"
)

const (
	bossPrefix  = "agb_"
	agentPrefix = "aga_"
	nodePrefix  = "agn_"
)

// Generate creates a new raw token and its storage hash. It never returns a
// token when the random source fails or yields fewer bytes than required.
func Generate(kind string) (raw string, hash string, err error) {
	prefix := bossPrefix
	switch kind {
	case KindAgent:
		prefix = agentPrefix
	case KindNode:
		prefix = nodePrefix
	}
	buf := make([]byte, 32)
	if _, err := io.ReadFull(randReader, buf); err != nil {
		return "", "", fmt.Errorf("generate token: %w", err)
	}
	raw = prefix + base64.RawURLEncoding.EncodeToString(buf)
	return raw, Hash(raw), nil
}

// Hash returns the hex SHA-256 hash used for storage and lookup.
func Hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
