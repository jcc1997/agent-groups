package shared

import "testing"

// TestRuntimesIncludeOpencode pins the Stage 5 fifth runtime in the shared
// display-order runtime list without disturbing the earlier four.
func TestRuntimesIncludeOpencode(t *testing.T) {
	wantPrefix := []string{RuntimeDSH, RuntimeCodex, RuntimeClaude, RuntimePi}
	got := Runtimes()
	if len(got) != len(wantPrefix)+1 {
		t.Fatalf("Runtimes() = %v, want the four existing runtimes followed by opencode", got)
	}
	for i, want := range wantPrefix {
		if got[i] != want {
			t.Fatalf("Runtimes()[%d] = %q, want %q (order must stay stable)", i, got[i], want)
		}
	}
	if got[len(got)-1] != RuntimeOpencode {
		t.Fatalf("Runtimes() last = %q, want %q", got[len(got)-1], RuntimeOpencode)
	}
	if !IsRuntime(RuntimeOpencode) || !IsRuntime(RuntimeFake) {
		t.Fatalf("IsRuntime must accept opencode and fake")
	}
	if IsRuntime("bogus-runtime") {
		t.Fatalf("IsRuntime accepted an unknown runtime")
	}
}
