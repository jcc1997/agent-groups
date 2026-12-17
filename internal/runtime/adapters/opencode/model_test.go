package opencode

import (
	"strings"
	"testing"
)

func TestResolveModel(t *testing.T) {
	cases := []struct {
		name      string
		provider  string
		model     string
		wantFull  string
		wantProv  string
		wantModel string
		defaulted bool
		wantErr   bool
	}{
		{name: "both empty defaults to free model", wantFull: DefaultModel, wantProv: "opencode", wantModel: "deepseek-v4.1-flash-free", defaulted: true},
		{name: "provider opencode empty model defaults to free", provider: "opencode", wantFull: DefaultModel, wantProv: "opencode", wantModel: "deepseek-v4.1-flash-free", defaulted: true},
		{name: "provider off with empty model rejected", provider: "anthropic", wantErr: true},
		{name: "bare model with provider", provider: "opencode", model: "big-pickle", wantFull: "opencode/big-pickle", wantProv: "opencode", wantModel: "big-pickle"},
		{name: "bare model without provider assumes opencode", model: "big-pickle", wantFull: "opencode/big-pickle", wantProv: "opencode", wantModel: "big-pickle"},
		{name: "provider/model verbatim", provider: "ignored", model: "opencode/deepseek-v4.1-flash-free", wantFull: "opencode/deepseek-v4.1-flash-free", wantProv: "opencode", wantModel: "deepseek-v4.1-flash-free"},
		{name: "explicit non-opencode provider", provider: "deepseek", model: "deepseek-chat", wantFull: "deepseek/deepseek-chat", wantProv: "deepseek", wantModel: "deepseek-chat"},
		{name: "nested model id keeps first segment as provider", model: "openrouter/anthropic/claude-x", wantFull: "openrouter/anthropic/claude-x", wantProv: "openrouter", wantModel: "anthropic/claude-x"},
		{name: "whitespace in model rejected", model: "bad model", wantErr: true},
		{name: "empty provider segment rejected", model: "/model", wantErr: true},
		{name: "empty model segment rejected", model: "opencode/", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveModel(tc.provider, tc.model)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveModel(%q, %q) = %+v, want error", tc.provider, tc.model, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveModel(%q, %q): %v", tc.provider, tc.model, err)
			}
			if got.Full != tc.wantFull || got.Provider != tc.wantProv || got.Model != tc.wantModel || got.Defaulted != tc.defaulted {
				t.Fatalf("resolveModel(%q, %q) = %+v, want full=%q provider=%q model=%q defaulted=%v",
					tc.provider, tc.model, got, tc.wantFull, tc.wantProv, tc.wantModel, tc.defaulted)
			}
		})
	}
}

func TestDefaultModelIsFree(t *testing.T) {
	if !strings.HasSuffix(DefaultModel, "-free") {
		t.Fatalf("DefaultModel = %q; the zero-config default must stay a free model", DefaultModel)
	}
}
