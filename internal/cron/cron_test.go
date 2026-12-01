package cron

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	jobs := Parse(`# tasks of the site
MAILTO=""
APP_ENV = production

*/5 * * * * php artisan schedule:run >> /dev/null 2>&1
0 3 * * 1-5 php bin/cleanup.php --days 30
* * * * * * * echo every second
30 4 1 1 * 2027 php once.php
@daily php daily.php
broken line
`)
	want := []Job{
		{5, "*/5 * * * *", "php artisan schedule:run >> /dev/null 2>&1"},
		{6, "0 3 * * 1-5", "php bin/cleanup.php --days 30"},
		{7, "* * * * * * *", "echo every second"},
		{8, "30 4 1 1 * 2027", "php once.php"},
		{9, "@daily", "php daily.php"},
		{10, "broken line", ""},
	}
	if len(jobs) != len(want) {
		t.Fatalf("%d jobs: %+v", len(jobs), jobs)
	}
	for i := range want {
		if jobs[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, jobs[i], want[i])
		}
	}
}

func TestNext(t *testing.T) {
	from := time.Date(2026, 12, 1, 12, 7, 30, 0, time.UTC) // Tuesday
	cases := map[string]time.Time{
		"*/5 * * * *":        time.Date(2026, 12, 1, 12, 10, 0, 0, time.UTC),
		"0 3 * * *":          time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC),
		"0 3 * * sat":        time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC),
		"0 3 * * 0":          time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC),
		"0 3 * * 7":          time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC),
		"0 0 1 jan *":        time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		"@hourly":            time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC),
		"@monthly":           time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		"* * * * * * *":      time.Date(2026, 12, 1, 12, 7, 31, 0, time.UTC),
		"*/20 * * * * * *":   time.Date(2026, 12, 1, 12, 7, 40, 0, time.UTC),
		"0 12 1 * * 2028":    time.Date(2028, 1, 1, 12, 0, 0, 0, time.UTC),
		"15,45 9-17/4 * * *": time.Date(2026, 12, 1, 13, 15, 0, 0, time.UTC),
		"0 0 13 * 5":         time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), // day 13 OR Friday: Friday 4th first
		"0 0 31 2 *":         {},                                           // never
	}
	for schedule, want := range cases {
		got, err := Next(schedule, from)
		if want.IsZero() {
			if err == nil {
				t.Errorf("%s: %v, want never", schedule, got)
			}
			continue
		}
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: %v %v, want %v", schedule, got, err, want)
		}
	}
}

func TestNextRefuses(t *testing.T) {
	for _, s := range []string{"* * *", "61 * * * *", "* 24 * * *", "5-1 * * * *", "*/0 * * * *", "0 0 L * *",
		"0 0 * * MON#2", "x * * * *"} {
		if _, err := Next(s, time.Now()); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}
