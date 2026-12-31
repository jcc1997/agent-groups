package work

import (
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func mustCron(t *testing.T, expr string) CronSpec {
	t.Helper()
	spec, err := ParseCron(expr)
	if err != nil {
		t.Fatalf("ParseCron(%q): %v", expr, err)
	}
	return spec
}

func mustUTC(t *testing.T, s string) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return ts.UTC()
}

func TestParseCronValid(t *testing.T) {
	valid := []string{
		"* * * * *",
		"0 0 1 1 0",
		"1,2,3 * * * *",
		"0-5 * * * *",
		"*/15 * * * *",
		"5-20/5 * * * *",
		"0 0 * * 7",     // 7 = Sunday alias
		"0 0 * * 1-7",   // range including Sunday alias
		"59 23 31 12 6", // last minute of the year, Saturday
		"0 9-17 * * 1-5",
	}
	for _, expr := range valid {
		spec, err := ParseCron(expr)
		if err != nil {
			t.Errorf("ParseCron(%q) unexpected error: %v", expr, err)
			continue
		}
		if !anyTrue(spec.minute[:]) || !anyTrue(spec.hour[:]) || !anyTrue(spec.dom[:]) ||
			!anyTrue(spec.month[:]) || !anyTrue(spec.dow[:]) {
			t.Errorf("ParseCron(%q) produced an empty field", expr)
		}
	}

	// dow 7 selects Sunday and nothing else; dow 0-7 selects every day.
	sun := mustCron(t, "0 0 * * 7")
	if !sun.dow[0] {
		t.Errorf("dow 7 must select Sunday (index 0)")
	}
	for i := 1; i < 7; i++ {
		if sun.dow[i] {
			t.Errorf("dow 7 must not select weekday index %d", i)
		}
	}
	all := mustCron(t, "0 0 * * 0-7")
	for i := 0; i < 7; i++ {
		if !all.dow[i] {
			t.Errorf("dow 0-7 must select weekday index %d", i)
		}
	}
}

func TestParseCronInvalid(t *testing.T) {
	invalid := []string{
		"",
		"* * * *",       // 4 fields
		"* * * * * *",   // 6 fields
		"60 * * * *",    // minute out of range
		"* 24 * * *",    // hour out of range
		"* * 0 * *",     // dom 0
		"* * 32 * *",    // dom 32
		"* * * 0 *",     // month 0
		"* * * 13 *",    // month 13
		"* * * * 8",     // dow 8
		"*/0 * * * *",   // zero step
		"5-1 * * * *",   // descending range
		"1-63 * * * *",  // range end out of bounds
		"a * * * *",     // non-numeric
		"-1 * * * *",    // negative
		"1,,2 * * * *",  // empty list item
		"1-2-3 * * * *", // malformed range
		"* * * * 1/2/3", // malformed step
		"1/ * * * *",    // missing step
	}
	for _, expr := range invalid {
		if _, err := ParseCron(expr); err == nil {
			t.Errorf("ParseCron(%q) expected error, got nil", expr)
		}
	}
}

func anyTrue(b []bool) bool {
	for _, v := range b {
		if v {
			return true
		}
	}
	return false
}

func TestNextCronFire(t *testing.T) {
	cases := []struct {
		name  string
		expr  string
		after string
		want  string
	}{
		{
			name:  "every minute strictly after",
			expr:  "* * * * *",
			after: "2026-01-01T00:00:00Z",
			want:  "2026-01-01T00:01:00Z",
		},
		{
			name:  "every minute drops sub-minute remainder",
			expr:  "* * * * *",
			after: "2026-01-01T00:00:30Z",
			want:  "2026-01-01T00:01:00Z",
		},
		{
			name:  "every 5 minutes from a matching minute advances",
			expr:  "*/5 * * * *",
			after: "2026-01-01T00:05:00Z",
			want:  "2026-01-01T00:10:00Z",
		},
		{
			name:  "every 5 minutes from 00:03",
			expr:  "*/5 * * * *",
			after: "2026-01-01T00:03:00Z",
			want:  "2026-01-01T00:05:00Z",
		},
		{
			name:  "every 15 minutes crosses hour",
			expr:  "*/15 * * * *",
			after: "2026-01-01T00:50:00Z",
			want:  "2026-01-01T01:00:00Z",
		},
		{
			name:  "top of the hour crosses hour",
			expr:  "0 * * * *",
			after: "2026-01-01T00:00:00Z",
			want:  "2026-01-01T01:00:00Z",
		},
		{
			name:  "daily fixed time later today",
			expr:  "30 14 * * *",
			after: "2026-01-01T14:29:59Z",
			want:  "2026-01-01T14:30:00Z",
		},
		{
			name:  "daily fixed time rolls to next day",
			expr:  "30 14 * * *",
			after: "2026-01-01T14:30:00Z",
			want:  "2026-01-02T14:30:00Z",
		},
		{
			name:  "monthly first day crosses month",
			expr:  "0 0 1 * *",
			after: "2026-01-15T00:00:00Z",
			want:  "2026-02-01T00:00:00Z",
		},
		{
			name:  "yearly first of january crosses year",
			expr:  "0 0 1 1 *",
			after: "2026-06-01T00:00:00Z",
			want:  "2027-01-01T00:00:00Z",
		},
		{
			name:  "leap day skips non-leap years",
			expr:  "0 0 29 2 *",
			after: "2026-01-01T00:00:00Z",
			want:  "2028-02-29T00:00:00Z",
		},
		{
			name:  "sunday via dow 0",
			expr:  "0 0 * * 0",
			after: "2026-01-01T00:00:00Z", // Thursday
			want:  "2026-01-04T00:00:00Z",
		},
		{
			name:  "sunday via dow 7 alias",
			expr:  "0 0 * * 7",
			after: "2026-01-01T00:00:00Z",
			want:  "2026-01-04T00:00:00Z",
		},
		{
			name:  "monday via dow 1",
			expr:  "0 0 * * 1",
			after: "2026-01-01T00:00:00Z",
			want:  "2026-01-05T00:00:00Z",
		},
		{
			name:  "dom and dow both restricted match either (dow wins first)",
			expr:  "0 0 1 * 0",
			after: "2026-01-01T00:00:00Z", // Jan 1 (dom) is Thursday; next Sunday Jan 4
			want:  "2026-01-04T00:00:00Z",
		},
		{
			name:  "business hours weekday schedule",
			expr:  "0 9-17 * * 1-5",
			after: "2026-01-02T17:00:00Z", // Friday 17:00 -> Monday 09:00
			want:  "2026-01-05T09:00:00Z",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := mustCron(t, tc.expr)
			got, ok := NextCronFire(spec, mustUTC(t, tc.after))
			if !ok {
				t.Fatalf("NextCronFire(%q, %s) = not found, want %s", tc.expr, tc.after, tc.want)
			}
			want := mustUTC(t, tc.want)
			if !got.Equal(want) {
				t.Fatalf("NextCronFire(%q, %s) = %s, want %s", tc.expr, tc.after, got.Format(time.RFC3339), want.Format(time.RFC3339))
			}
		})
	}
}

func TestNextCronFireImpossible(t *testing.T) {
	// February never has a 30th, so the schedule can never fire.
	spec := mustCron(t, "0 0 30 2 *")
	if got, ok := NextCronFire(spec, mustUTC(t, "2026-01-01T00:00:00Z")); ok {
		t.Fatalf("NextCronFire for impossible date returned %s, want not found", got.Format(time.RFC3339))
	}
}

func TestNextCronFireUTC(t *testing.T) {
	// A non-UTC input is evaluated in UTC.
	loc := time.FixedZone("UTC+8", 8*3600)
	after := time.Date(2026, 1, 1, 8, 0, 0, 0, loc) // 00:00 UTC
	spec := mustCron(t, "5 0 * * *")                // 00:05 UTC daily
	got, ok := NextCronFire(spec, after)
	if !ok {
		t.Fatalf("NextCronFire returned not found")
	}
	want := time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("NextCronFire = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
	}
}

func TestNextFireAtSchemas(t *testing.T) {
	now := mustUTC(t, "2026-01-01T00:00:00Z")

	t.Run("schedule cron", func(t *testing.T) {
		w := shared.Watchdog{
			Trigger:  shared.WatchdogTriggerSchedule,
			Schedule: "0 9 * * *",
		}
		got, ok := NextFireAt(w, now)
		if !ok {
			t.Fatalf("NextFireAt = not found, want 2026-01-01T09:00:00Z")
		}
		if want := mustUTC(t, "2026-01-01T09:00:00Z"); !got.Equal(want) {
			t.Fatalf("NextFireAt = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
		}
	})

	t.Run("schedule one-shot at in the future", func(t *testing.T) {
		w := shared.Watchdog{
			Trigger: shared.WatchdogTriggerSchedule,
			At:      "2026-01-01T01:00:00Z",
		}
		got, ok := NextFireAt(w, now)
		if !ok || !got.Equal(mustUTC(t, "2026-01-01T01:00:00Z")) {
			t.Fatalf("NextFireAt = %v (%v), want 2026-01-01T01:00:00Z", got, ok)
		}
		// Once the at time is reached, a one-shot schedule stops firing.
		if _, ok := NextFireAt(w, mustUTC(t, "2026-01-01T01:00:00Z")); ok {
			t.Fatalf("one-shot schedule must stop at/after its at time")
		}
	})

	t.Run("deadline afterSeconds", func(t *testing.T) {
		secs := 90
		w := shared.Watchdog{
			Trigger:      shared.WatchdogTriggerDeadline,
			CreatedAt:    "2026-01-01T00:00:00Z",
			AfterSeconds: &secs,
		}
		got, ok := NextFireAt(w, now)
		if !ok {
			t.Fatalf("NextFireAt = not found")
		}
		if want := mustUTC(t, "2026-01-01T00:01:30Z"); !got.Equal(want) {
			t.Fatalf("NextFireAt = %s, want %s", got.Format(time.RFC3339), want.Format(time.RFC3339))
		}
		// After the deadline passes it fires once and stops.
		if _, ok := NextFireAt(w, mustUTC(t, "2026-01-01T00:01:30Z")); ok {
			t.Fatalf("deadline must stop at/after its target")
		}
	})

	t.Run("deadline at wins over afterSeconds", func(t *testing.T) {
		secs := 999
		w := shared.Watchdog{
			Trigger:      shared.WatchdogTriggerDeadline,
			At:           "2026-01-01T02:00:00Z",
			CreatedAt:    "2026-01-01T00:00:00Z",
			AfterSeconds: &secs,
		}
		got, ok := NextFireAt(w, now)
		if !ok || !got.Equal(mustUTC(t, "2026-01-01T02:00:00Z")) {
			t.Fatalf("NextFireAt = %v (%v), want 2026-01-01T02:00:00Z", got, ok)
		}
	})

	t.Run("callback and empty configs never fire", func(t *testing.T) {
		if _, ok := NextFireAt(shared.Watchdog{Trigger: shared.WatchdogTriggerCallback}, now); ok {
			t.Fatalf("callback watchdog must not have a computed fire time")
		}
		if _, ok := NextFireAt(shared.Watchdog{Trigger: shared.WatchdogTriggerSchedule}, now); ok {
			t.Fatalf("schedule watchdog without cron/at must not fire")
		}
		if _, ok := NextFireAt(shared.Watchdog{Trigger: shared.WatchdogTriggerDeadline}, now); ok {
			t.Fatalf("deadline watchdog without at/afterSeconds must not fire")
		}
	})
}
