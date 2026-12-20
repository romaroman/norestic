package monitor

import (
	"fmt"
	"time"
)

func (c Config) RetentionWarnings(points []Snapshot, now time.Time) []string {
	var warnings []string
	if n := len(points); n < c.Last {
		warnings = append(warnings, fmt.Sprintf("Expected %d snapshots, found %d", c.Last, n))
	}
	week := func(t time.Time) string { y, w := t.ISOWeek(); return fmt.Sprintf("%04d-W%02d", y, w) }
	seen := map[string]bool{}
	for _, s := range points {
		t := s.Time.In(now.Location())
		for _, key := range []string{t.Format(time.DateOnly), week(t), t.Format("2006-01"), t.Format("2006")} {
			seen[key] = true
		}
	}
	check := func(key string) {
		if !seen[key] {
			warnings = append(warnings, "Missing backup for "+key)
		}
	}
	for i := 0; i < c.Daily; i++ {
		check(now.AddDate(0, 0, -i).Format(time.DateOnly))
	}
	for i := 0; i < c.Weekly; i++ {
		check(week(now.AddDate(0, 0, -7*i)))
	}
	first := now.AddDate(0, 0, 1-now.Day())
	for i := 0; i < c.Monthly; i++ {
		check(first.AddDate(0, -i, 0).Format("2006-01"))
	}
	for i := 0; i < c.Yearly; i++ {
		check(first.AddDate(-i, 0, 0).Format("2006"))
	}
	return warnings
}
