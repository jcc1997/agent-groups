package runtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEventuallyJSONWaitsForPartialWrite covers the race behind
// TestPromptInjectionDrivers/claude (remediation_test.go): a fake CLI creates
// the dump file and writes its JSON in pieces. A single ReadFile+Unmarshal in
// that window failed with "unexpected end of JSON input"; eventuallyJSON must
// keep polling and return only once the content parses.
func TestEventuallyJSONWaitsForPartialWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "args.json")
	go func() {
		_ = os.WriteFile(path, []byte(`["partial`), 0o600)
		time.Sleep(120 * time.Millisecond)
		_ = os.WriteFile(path, []byte(`["complete","now"]`), 0o600)
	}()

	var got []string
	eventuallyJSON(t, path, &got)
	if len(got) != 2 || got[0] != "complete" || got[1] != "now" {
		t.Fatalf("eventuallyJSON decoded %v, want [complete now]", got)
	}
}

// TestEventuallyJSONWaitsForEmptyFileThenContent covers the create-before-write
// window where the file exists (stat succeeds) but is still zero bytes.
func TestEventuallyJSONWaitsForEmptyFileThenContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env.json")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	go func() {
		time.Sleep(80 * time.Millisecond)
		_ = os.WriteFile(path, []byte(`{"AG_CWD":"/tmp/wt"}`), 0o600)
	}()

	var got map[string]string
	eventuallyJSON(t, path, &got)
	if got["AG_CWD"] != "/tmp/wt" {
		t.Fatalf("eventuallyJSON decoded %v", got)
	}
}

func TestWaitJSONWithinTimeoutPath(t *testing.T) {
	dir := t.TempDir()
	invalid := filepath.Join(dir, "never.json")
	if err := os.WriteFile(invalid, []byte(`["unfinished`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	var got []string
	start := time.Now()
	if err := waitJSONWithin(invalid, &got, 150*time.Millisecond); err == nil {
		t.Fatalf("waitJSONWithin succeeded on an unparseable file")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("waitJSONWithin timeout path took too long: %s", time.Since(start))
	}
	if err := waitJSONWithin(filepath.Join(dir, "missing.json"), &got, 100*time.Millisecond); err == nil {
		t.Fatalf("waitJSONWithin succeeded on a missing file")
	}
}

// TestEventuallyFileWaitsForNonEmptyStableContent pins that eventuallyFile no
// longer returns in the create-before-write window (a bare os.Stat did).
func TestEventuallyFileWaitsForNonEmptyStableContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dump.txt")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		_ = os.WriteFile(path, []byte("line one\n"), 0o600)
	}()

	eventuallyFile(t, path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after eventuallyFile: %v", err)
	}
	if info.Size() == 0 {
		t.Fatalf("eventuallyFile returned before content landed")
	}
}

func TestWaitFileReadyWithinTimeoutPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := waitFileReadyWithin(path, 150*time.Millisecond); err == nil {
		t.Fatalf("waitFileReadyWithin accepted an empty file")
	}
}
