package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveWebDir(t *testing.T) {
	built := t.TempDir()
	if err := os.WriteFile(filepath.Join(built, "index.html"), []byte("<html></html>"), 0o600); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	empty := t.TempDir()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "unset keeps embedded build", input: ""},
		{name: "built dist accepted", input: built, want: built},
		{name: "missing dir rejected", input: filepath.Join(built, "nope"), wantErr: true},
		{name: "dir without index rejected", input: empty, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveWebDir(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("resolveWebDir(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if tt.want == "" {
				if got != "" {
					t.Fatalf("resolveWebDir(%q) = %q, want empty", tt.input, got)
				}
				return
			}
			if got != tt.want {
				t.Fatalf("resolveWebDir(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
