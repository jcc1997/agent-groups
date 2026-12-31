package work

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// CronSpec is a parsed 5-field UTC cron expression
// (minute hour day-of-month month day-of-week).
type CronSpec struct {
	minute [60]bool
	hour   [24]bool
	dom    [32]bool // 1..31
	month  [13]bool // 1..12
	dow    [7]bool  // 0..6, 0 = Sunday
	// domRestricted/dowRestricted record whether the source field was anything
	// other than "*". Standard crontab semantics: when both are restricted a
	// day matches if either the day-of-month or the day-of-week matches;
	// otherwise the (single) restriction must match.
	domRestricted bool
	dowRestricted bool
}

// ParseCron parses a 5-field cron expression (UTC). Fields are
// minute hour day-of-month month day-of-week. Supported syntax: "*", numbers,
// "a-b", "*/k", "a-b/k" and comma-separated lists. Day-of-week is 0-6 with
// 0 = Sunday; 7 is accepted as an alias for Sunday. Invalid expressions return
// an error.
func ParseCron(expr string) (CronSpec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return CronSpec{}, fmt.Errorf("cron: want 5 fields, got %d", len(fields))
	}
	var spec CronSpec
	if vals, err := expandCronField(fields[0], 0, 59); err != nil {
		return CronSpec{}, fmt.Errorf("cron minute %q: %w", fields[0], err)
	} else {
		for _, v := range vals {
			spec.minute[v] = true
		}
	}
	if vals, err := expandCronField(fields[1], 0, 23); err != nil {
		return CronSpec{}, fmt.Errorf("cron hour %q: %w", fields[1], err)
	} else {
		for _, v := range vals {
			spec.hour[v] = true
		}
	}
	if vals, err := expandCronField(fields[2], 1, 31); err != nil {
		return CronSpec{}, fmt.Errorf("cron day-of-month %q: %w", fields[2], err)
	} else {
		for _, v := range vals {
			spec.dom[v] = true
		}
	}
	if vals, err := expandCronField(fields[3], 1, 12); err != nil {
		return CronSpec{}, fmt.Errorf("cron month %q: %w", fields[3], err)
	} else {
		for _, v := range vals {
			spec.month[v] = true
		}
	}
	// Day-of-week allows 0..7; 7 is an alias for Sunday (0).
	if vals, err := expandCronField(fields[4], 0, 7); err != nil {
		return CronSpec{}, fmt.Errorf("cron day-of-week %q: %w", fields[4], err)
	} else {
		for _, v := range vals {
			if v == 7 {
				v = 0
			}
			spec.dow[v] = true
		}
	}
	spec.domRestricted = fields[2] != "*"
	spec.dowRestricted = fields[4] != "*"
	return spec, nil
}

// expandCronField expands one comma-separated cron field into its selected
// integer values within [lo, hi].
func expandCronField(raw string, lo, hi int) ([]int, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty field")
	}
	var out []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("empty list item")
		}
		vals, err := expandCronPart(part, lo, hi)
		if err != nil {
			return nil, err
		}
		out = append(out, vals...)
	}
	return out, nil
}

// expandCronPart expands a single list item ("*", "n", "a-b", "*/k", "a-b/k" or
// "n/k") into its selected integer values within [lo, hi].
func expandCronPart(part string, lo, hi int) ([]int, error) {
	step := 1
	rangePart := part
	if strings.Contains(part, "/") {
		seg := strings.Split(part, "/")
		if len(seg) != 2 || seg[1] == "" {
			return nil, fmt.Errorf("invalid step %q", part)
		}
		n, err := strconv.Atoi(seg[1])
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid step %q", seg[1])
		}
		step = n
		rangePart = seg[0]
	}

	var start, end int
	switch {
	case rangePart == "*":
		start, end = lo, hi
	case strings.Contains(rangePart, "-"):
		seg := strings.Split(rangePart, "-")
		if len(seg) != 2 {
			return nil, fmt.Errorf("invalid range %q", rangePart)
		}
		a, err := strconv.Atoi(seg[0])
		if err != nil {
			return nil, fmt.Errorf("invalid range start %q", seg[0])
		}
		b, err := strconv.Atoi(seg[1])
		if err != nil {
			return nil, fmt.Errorf("invalid range end %q", seg[1])
		}
		if a < lo || a > hi || b < lo || b > hi || a > b {
			return nil, fmt.Errorf("range %q out of bounds %d-%d", rangePart, lo, hi)
		}
		start, end = a, b
	default:
		a, err := strconv.Atoi(rangePart)
		if err != nil {
			return nil, fmt.Errorf("invalid value %q", rangePart)
		}
		if a < lo || a > hi {
			return nil, fmt.Errorf("value %d out of bounds %d-%d", a, lo, hi)
		}
		if strings.Contains(part, "/") {
			start, end = a, hi
		} else {
			start, end = a, a
		}
	}

	var out []int
	for v := start; v <= end; v += step {
		out = append(out, v)
	}
	return out, nil
}

// matchDay reports whether day matches the spec's month and day-of-month /
// day-of-week fields (standard crontab dom/dow OR semantics).
func (s CronSpec) matchDay(day time.Time) bool {
	if !s.month[int(day.Month())] {
		return false
	}
	domMatch := s.dom[day.Day()]
	dowMatch := s.dow[int(day.Weekday())]
	if s.domRestricted && s.dowRestricted {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// firstMatchOnDay returns the earliest matching (hour, minute) on day that is
// at or after from.
func (s CronSpec) firstMatchOnDay(day, from time.Time) (time.Time, bool) {
	for h := 0; h < 24; h++ {
		if !s.hour[h] {
			continue
		}
		for m := 0; m < 60; m++ {
			if !s.minute[m] {
				continue
			}
			cand := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, time.UTC)
			if cand.Before(from) {
				continue
			}
			return cand, true
		}
	}
	return time.Time{}, false
}

// NextCronFire returns the earliest minute strictly after `after` that matches
// spec, evaluated in UTC. It returns (zero, false) when no matching minute is
// found within a bounded search window (e.g. an impossible date like Feb 30).
func NextCronFire(spec CronSpec, after time.Time) (time.Time, bool) {
	from := after.UTC().Truncate(time.Minute).Add(time.Minute)
	y, m, d := from.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	const maxDays = 366 * 5 // covers leap-year and annual schedules
	for i := 0; i < maxDays; i++ {
		if spec.matchDay(day) {
			if t, ok := spec.firstMatchOnDay(day, from); ok {
				return t, true
			}
		}
		// Once we advance past the starting day the `from` lower bound no
		// longer applies to later days; firstMatchOnDay then naturally returns
		// the day's earliest matching time because every candidate is >= from
		// is false for later dates (cand is on a later date).
		day = day.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

// NextFireAt computes the next time a watchdog should fire, relative to the
// reference time `after` (UTC). It is a pure function over the watchdog's
// trigger configuration:
//   - schedule + cron: the next matching minute strictly after `after`;
//   - schedule + one-shot `at`: the `at` time while it is still after `after`;
//   - deadline: one-shot at `at`, else createdAt + afterSeconds, while the
//     target is still after `after`.
//
// It returns (zero, false) when there is no future fire: a one-shot target at
// or before `after` (already fired / retired), or an empty/invalid config.
func NextFireAt(w shared.Watchdog, after time.Time) (time.Time, bool) {
	after = after.UTC()
	switch w.Trigger {
	case shared.WatchdogTriggerSchedule:
		if strings.TrimSpace(w.Schedule) != "" {
			spec, err := ParseCron(w.Schedule)
			if err != nil {
				return time.Time{}, false
			}
			return NextCronFire(spec, after)
		}
		return oneShotFireAt(w.At, after)
	case shared.WatchdogTriggerDeadline:
		if strings.TrimSpace(w.At) != "" {
			return oneShotFireAt(w.At, after)
		}
		if w.CreatedAt != "" && w.AfterSeconds != nil && *w.AfterSeconds > 0 {
			base, err := time.Parse(time.RFC3339, w.CreatedAt)
			if err != nil {
				return time.Time{}, false
			}
			target := base.UTC().Add(time.Duration(*w.AfterSeconds) * time.Second)
			if target.After(after) {
				return target, true
			}
		}
		return time.Time{}, false
	default:
		return time.Time{}, false
	}
}

// oneShotFireAt parses an RFC3339 `at` time and returns it while it is strictly
// after `after`.
func oneShotFireAt(at string, after time.Time) (time.Time, bool) {
	if strings.TrimSpace(at) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return time.Time{}, false
	}
	t = t.UTC()
	if t.After(after) {
		return t, true
	}
	return time.Time{}, false
}
