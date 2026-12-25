package hiddencheck

import (
	"strings"
	"testing"
	"time"

	"example.com/schedule"
)

// plan says for each schedule when it runs, apart from the text of it.
type plan struct {
	text            string
	every, from, to int    // in minutes
	days            string // "" for all
	except          string
}

func (p plan) runs(t time.Time) bool {
	at := t.Hour()*60 + t.Minute()
	return at >= p.from && at <= p.to && (at-p.from)%p.every == 0 && t.Second() == 0 &&
		(p.days == "" || strings.Contains(p.days, t.Weekday().String()[:3])) &&
		!strings.Contains(p.except, t.Format("2006-01-02"))
}

func TestHiddenRuns(t *testing.T) {
	zone := time.FixedZone("east", 5*3600+1800)
	var mondays []string // of almost half a year
	for i := range 25 {
		mondays = append(mondays, time.Date(2026, 12, 21+7*i, 0, 0, 0, 0, time.UTC).Format("2006-01-02"))
	}
	holidays := strings.Join(mondays, ",")
	for _, p := range []plan{
		{"every 15m", 15, 0, 1439, "", ""},
		{"every 5h", 300, 0, 1439, "", ""},
		{"every 24h", 1440, 0, 1439, "", ""},
		{"every 1440m", 1440, 0, 1439, "", ""},
		{"every 7m from 23:00 to 23:59", 7, 1380, 1439, "", ""},
		{"every 2h from 09:30 to 17:00", 120, 570, 1020, "", ""},
		{"every 90m from 08:00 to 12:30 on mon-fri except 2026-12-25,2027-01-01", 90, 480, 750, "MonTueWedThuFri", "2026-12-25,2027-01-01"},
		{"every 1h on sat,sun", 60, 0, 1439, "SatSun", ""},
		{"every 6h on sat-mon", 360, 0, 1439, "SatSunMon", ""},
		{"every 6h on sun-sat", 360, 0, 1439, "", ""},
		{"every 6h on wed-wed,wed", 360, 0, 1439, "Wed", ""},
		{"every 45m from 12:00 to 12:00 on tue,thu-fri", 45, 720, 720, "TueThuFri", ""},
		{"  every   30m  from 22:15   to 23:45 except  2026-12-27 ", 30, 1335, 1425, "", "2026-12-27"},
		{"every 12h on fri except 2026-12-25,2027-01-01,2027-01-08", 720, 0, 1439, "Fri", "2026-12-25,2027-01-01,2027-01-08"},
		{"every 12h on mon except " + holidays, 720, 0, 1439, "Mon", holidays},
	} {
		for _, after := range []time.Time{
			time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC),
			time.Date(2026, 12, 24, 23, 59, 59, 999, time.UTC),
			time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 26, 11, 59, 59, 0, time.UTC),
			time.Date(2026, 12, 27, 23, 44, 0, 1, time.UTC),
			time.Date(2026, 12, 31, 12, 30, 0, 0, time.UTC),
			time.Date(2027, 1, 1, 3, 10, 0, 0, zone),
		} {
			for range 8 { // the next run, the one after it, and so on
				want := after.UTC().Truncate(time.Minute).Add(time.Minute)
				for !p.runs(want) {
					want = want.Add(time.Minute)
				}
				got, err := schedule.Next(p.text, after)
				if err != nil || !got.Equal(want) || got.Location() != time.UTC {
					t.Errorf("Next(%q, %v) = %v, %v, want %v", p.text, after, got, err, want)
				}
				after = want
			}
		}
	}
}

func TestHiddenErrors(t *testing.T) {
	for _, s := range []string{
		"", "every", "15m", "every 15", "every m", "every 0m", "every 0h", "every -5m", "every +5m", "every 1.5h", "every 25h", "every 1441m",
		"every 99999999999999999999m", "every 15s", "Every 15m", "every 15m from 09:00", "every 15m to 10:00", "every 15m from 9:00 to 10:00",
		"every 15m from 10:00 to 09:59", "every 15m from 24:00 to 24:00", "every 15m from 10:60 to 11:00", "every 15m on", "every 15m on mon,",
		"every 15m on ,mon", "every 15m on mon,,tue", "every 15m except 2026-12-25,,2027-01-01", "every 15m on mon, tue", "every 15m on monday", "every 15m on Mon", "every 15m on mon-", "every 15m on mon-tue-wed",
		"every 15m except", "every 15m except 2026-02-30", "every 15m except 2026-2-3", "every 15m except 2026-12-25,", "every 15m on mon on tue",
		"every 15m on mon from 10:00 to 11:00", "every 15m except 2026-12-25 on mon", "every 15m daily",
	} {
		if got, err := schedule.Next(s, time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)); err == nil || !got.IsZero() {
			t.Errorf("Next(%q) = %v, %v, want an error", s, got, err)
		}
	}
}
