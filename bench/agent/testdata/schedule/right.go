// Package schedule finds the next run of a schedule.
package schedule

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var form = regexp.MustCompile(`^every ([0-9]+)([mh])(?: from ([0-9]{2}:[0-9]{2}) to ([0-9]{2}:[0-9]{2}))?(?: on (\S+))?(?: except (\S+))?$`)

var names = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Next returns the first run of a schedule that is later than after.
func Next(schedule string, after time.Time) (time.Time, error) {
	m := form.FindStringSubmatch(strings.Join(strings.FieldsFunc(schedule, func(r rune) bool { return r == ' ' }), " "))
	if m == nil {
		return time.Time{}, fmt.Errorf("bad schedule %q", schedule)
	}
	every, err := strconv.Atoi(m[1])
	if err != nil || every > 24*60 {
		return time.Time{}, fmt.Errorf("bad interval in %q", schedule)
	}
	if m[2] == "h" {
		every *= 60
	}
	if every < 1 || every > 24*60 {
		return time.Time{}, fmt.Errorf("bad interval in %q", schedule)
	}
	from, to := 0, 24*60-1
	if m[3] != "" {
		a, err1 := time.Parse("15:04", m[3])
		b, err2 := time.Parse("15:04", m[4])
		from, to = a.Hour()*60+a.Minute(), b.Hour()*60+b.Minute()
		if err1 != nil || err2 != nil || from > to {
			return time.Time{}, fmt.Errorf("bad times in %q", schedule)
		}
	}
	days := [7]bool{true, true, true, true, true, true, true}
	if m[5] != "" {
		days = [7]bool{}
		for _, part := range strings.Split(m[5], ",") {
			first, last, isRange := strings.Cut(part, "-")
			if !isRange {
				last = first
			}
			a, b := slices.Index(names, first), slices.Index(names, last)
			if a < 0 || b < 0 {
				return time.Time{}, fmt.Errorf("bad days in %q", schedule)
			}
			for d := a; ; d = (d + 1) % 7 {
				days[d] = true
				if d == b {
					break
				}
			}
		}
	}
	except := map[string]bool{}
	if m[6] != "" {
		for _, d := range strings.Split(m[6], ",") {
			if _, err := time.Parse("2006-01-02", d); err != nil {
				return time.Time{}, fmt.Errorf("bad dates in %q", schedule)
			}
			except[d] = true
		}
	}
	after = after.UTC()
	for day := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, time.UTC); ; day = day.AddDate(0, 0, 1) {
		if !days[day.Weekday()] || except[day.Format("2006-01-02")] {
			continue
		}
		for at := from; at <= to; at += every {
			if run := day.Add(time.Duration(at) * time.Minute); run.After(after) {
				return run, nil
			}
		}
	}
}
