package adapterutil

import (
	"reflect"
	"testing"
)

func TestTokenCountsIsZero(t *testing.T) {
	cases := []struct {
		name string
		in   TokenCounts
		want bool
	}{
		{"zero value", TokenCounts{}, true},
		{"input", TokenCounts{Input: -1}, false},
		{"output", TokenCounts{Output: 1}, false},
		{"reasoning", TokenCounts{Reasoning: 1}, false},
		{"cache read", TokenCounts{CacheRead: 1}, false},
		{"cache write", TokenCounts{CacheWrite: 1}, false},
		{"all set", TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.IsZero(); got != tc.want {
				t.Fatalf("%+v.IsZero() = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestTokenCountsAdd(t *testing.T) {
	cases := []struct {
		name string
		a, b TokenCounts
		want TokenCounts
	}{
		{"zero plus zero", TokenCounts{}, TokenCounts{}, TokenCounts{}},
		{"zero plus self", TokenCounts{}, TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}, TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}},
		{"per-field sum", TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}, TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50}, TokenCounts{Input: 11, Output: 22, Reasoning: 33, CacheRead: 44, CacheWrite: 55}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, b := tc.a, tc.b
			got := a.Add(b)
			if got != tc.want {
				t.Fatalf("%+v.Add(%+v) = %+v, want %+v", a, b, got, tc.want)
			}
			if a != tc.a || b != tc.b {
				t.Fatalf("Add mutated operands: a=%+v b=%+v, want a=%+v b=%+v", a, b, tc.a, tc.b)
			}
		})
	}
}

func TestTokenCountsDelta(t *testing.T) {
	cases := []struct {
		name string
		cur  TokenCounts
		prev TokenCounts
		want TokenCounts
	}{
		{
			name: "zero baseline yields full current",
			cur:  TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
			want: TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
		},
		{
			name: "monotonic increase yields difference",
			cur:  TokenCounts{Input: 15, Output: 25, Reasoning: 35, CacheRead: 45, CacheWrite: 55},
			prev: TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
			want: TokenCounts{Input: 5, Output: 5, Reasoning: 5, CacheRead: 5, CacheWrite: 5},
		},
		{
			name: "equal yields zero",
			cur:  TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
			prev: TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
			want: TokenCounts{},
		},
		{
			name: "single field rollback uses current value only for that field",
			cur:  TokenCounts{Input: 3, Output: 25, Reasoning: 35, CacheRead: 45, CacheWrite: 55},
			prev: TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
			want: TokenCounts{Input: 3, Output: 5, Reasoning: 5, CacheRead: 5, CacheWrite: 5},
		},
		{
			name: "all fields rollback use current values",
			cur:  TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5},
			prev: TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
			want: TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5},
		},
		{
			name: "zero current against non-zero baseline yields zero",
			cur:  TokenCounts{},
			prev: TokenCounts{Input: 10, Output: 20, Reasoning: 30, CacheRead: 40, CacheWrite: 50},
			want: TokenCounts{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cur, prev := tc.cur, tc.prev
			got := cur.Delta(prev)
			if got != tc.want {
				t.Fatalf("%+v.Delta(%+v) = %+v, want %+v", cur, prev, got, tc.want)
			}
			if cur != tc.cur || prev != tc.prev {
				t.Fatalf("Delta mutated operands: cur=%+v prev=%+v", cur, prev)
			}
		})
	}
}

func TestTokenCountsClampNonNegative(t *testing.T) {
	cases := []struct {
		name string
		in   TokenCounts
		want TokenCounts
	}{
		{"all non-negative unchanged", TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}, TokenCounts{Input: 1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}},
		{"zero unchanged", TokenCounts{}, TokenCounts{}},
		{"negative input clamped", TokenCounts{Input: -1, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}, TokenCounts{Input: 0, Output: 2, Reasoning: 3, CacheRead: 4, CacheWrite: 5}},
		{"each negative field clamped independently", TokenCounts{Input: -1, Output: 2, Reasoning: -3, CacheRead: -4, CacheWrite: 5}, TokenCounts{Input: 0, Output: 2, Reasoning: 0, CacheRead: 0, CacheWrite: 5}},
		{"all negative yields zero value", TokenCounts{Input: -1, Output: -2, Reasoning: -3, CacheRead: -4, CacheWrite: -5}, TokenCounts{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			got := in.ClampNonNegative()
			if got != tc.want {
				t.Fatalf("%+v.ClampNonNegative() = %+v, want %+v", in, got, tc.want)
			}
			if in != tc.in {
				t.Fatalf("ClampNonNegative mutated receiver: %+v, want %+v", in, tc.in)
			}
		})
	}
}

func TestTokenCountsAsMap(t *testing.T) {
	cases := []struct {
		name string
		in   TokenCounts
		want map[string]any
	}{
		{
			name: "zero value",
			in:   TokenCounts{},
			want: map[string]any{
				"input":     int64(0),
				"output":    int64(0),
				"reasoning": int64(0),
				"cache": map[string]any{
					"read":  int64(0),
					"write": int64(0),
				},
			},
		},
		{
			name: "populated values keep int64 type",
			in:   TokenCounts{Input: 11, Output: 22, Reasoning: 33, CacheRead: 44, CacheWrite: 55},
			want: map[string]any{
				"input":     int64(11),
				"output":    int64(22),
				"reasoning": int64(33),
				"cache": map[string]any{
					"read":  int64(44),
					"write": int64(55),
				},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.AsMap()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("AsMap() = %#v, want %#v", got, tc.want)
			}
			if len(got) != 4 {
				t.Fatalf("AsMap() has %d top-level keys, want 4: %#v", len(got), got)
			}
			for _, forbidden := range []string{"cost", "total"} {
				if _, ok := got[forbidden]; ok {
					t.Fatalf("AsMap() unexpectedly contains %q: %#v", forbidden, got)
				}
			}
			inner, ok := got["cache"].(map[string]any)
			if !ok {
				t.Fatalf("AsMap()[cache] = %T, want map[string]any", got["cache"])
			}
			if len(inner) != 2 {
				t.Fatalf("AsMap()[cache] has %d keys, want 2: %#v", len(inner), inner)
			}
			if _, ok := inner["read"].(int64); !ok {
				t.Fatalf("AsMap()[cache][read] = %T, want int64", inner["read"])
			}
			if _, ok := inner["write"].(int64); !ok {
				t.Fatalf("AsMap()[cache][write] = %T, want int64", inner["write"])
			}
		})
	}
}
