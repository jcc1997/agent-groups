package adapterproto

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

func TestLineDecoderRejectsOversizedLine(t *testing.T) {
	const limit = 64 * 1024
	dec := NewLineDecoderLimit(strings.NewReader("ok\n"+strings.Repeat("x", limit+1)+"\n"), limit)
	first, err := dec.NextRaw()
	if err != nil || string(first) != "ok" {
		t.Fatalf("first line = %q, err = %v", string(first), err)
	}
	if _, err := dec.NextRaw(); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("oversized line error = %v, want ErrLineTooLong", err)
	}
}

func TestLineErrorWrapsTooLongWithLimit(t *testing.T) {
	err := LineError(bufio.ErrTooLong, MaxLineBytes)
	if !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("LineError(too long) = %v, want ErrLineTooLong", err)
	}
	if !strings.Contains(err.Error(), "8388608") {
		t.Fatalf("LineError message missing limit: %v", err)
	}
	plain := errors.New("read failed")
	if got := LineError(plain, MaxLineBytes); got != plain {
		t.Fatalf("LineError(plain) = %v, want original error", got)
	}
}

func TestSharedLimitsAreOrdered(t *testing.T) {
	if MaxEventTextBytes >= MaxLineBytes {
		t.Fatalf("MaxEventTextBytes (%d) must be below MaxLineBytes (%d)", MaxEventTextBytes, MaxLineBytes)
	}
	if MaxNativeLineBytes < MaxLineBytes {
		t.Fatalf("MaxNativeLineBytes (%d) must be >= MaxLineBytes (%d)", MaxNativeLineBytes, MaxLineBytes)
	}
}
