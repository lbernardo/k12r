package backup

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a five-field cron expression (minute hour day-of-month month
// day-of-week) evaluated in UTC. Fields accept "*", numbers, ranges "a-b",
// lists "a,b" and steps "*/n" or "a-b/n". When both day fields are restricted
// either may match, like in Vixie cron.
type Schedule struct {
	min, hour, dom, month, dow uint64
	domStar, dowStar           bool
}

// ParseSchedule parses a cron expression.
func ParseSchedule(expr string) (*Schedule, error) {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, fmt.Errorf("schedule %q: want 5 fields (minute hour day month weekday)", expr)
	}
	limits := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	var bits [5]uint64
	for i, field := range f {
		b, err := parseField(field, limits[i][0], limits[i][1])
		if err != nil {
			return nil, fmt.Errorf("schedule %q: %w", expr, err)
		}
		bits[i] = b
	}
	if bits[4]&(1<<7) != 0 { // 7 is Sunday too
		bits[4] |= 1
	}
	return &Schedule{min: bits[0], hour: bits[1], dom: bits[2], month: bits[3], dow: bits[4] &^ (1 << 7),
		domStar: f[2] == "*" || strings.HasPrefix(f[2], "*/"), dowStar: f[4] == "*" || strings.HasPrefix(f[4], "*/")}, nil
}

func parseField(field string, lo, hi int) (uint64, error) {
	var out uint64
	for _, part := range strings.Split(field, ",") {
		rng, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			s, err := strconv.Atoi(stepStr)
			if err != nil || s < 1 {
				return 0, fmt.Errorf("invalid step %q", part)
			}
			step = s
		}
		a, b := lo, hi
		if rng != "*" {
			x, y, isRange := strings.Cut(rng, "-")
			var err error
			if a, err = strconv.Atoi(x); err != nil {
				return 0, fmt.Errorf("invalid value %q", part)
			}
			b = a
			if isRange {
				if b, err = strconv.Atoi(y); err != nil {
					return 0, fmt.Errorf("invalid range %q", part)
				}
			} else if hasStep {
				b = hi
			}
		}
		if a < lo || b > hi || a > b {
			return 0, fmt.Errorf("%q is out of range %d-%d", part, lo, hi)
		}
		for v := a; v <= b; v += step {
			out |= 1 << uint(v)
		}
	}
	return out, nil
}

// Matches reports whether t (truncated to the minute, UTC) is a firing time.
func (s *Schedule) Matches(t time.Time) bool {
	t = t.UTC()
	if s.min&(1<<uint(t.Minute())) == 0 || s.hour&(1<<uint(t.Hour())) == 0 || s.month&(1<<uint(t.Month())) == 0 {
		return false
	}
	domOK := s.dom&(1<<uint(t.Day())) != 0
	dowOK := s.dow&(1<<uint(t.Weekday())) != 0
	if !s.domStar && !s.dowStar {
		return domOK || dowOK
	}
	return domOK && dowOK
}
