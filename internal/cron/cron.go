// Package cron reads .config/crontab of a site the way supercronic does, and tells when each job runs next.
// Supported: 5 fields (minute hour day month weekday), 6 (plus year), 7 (seconds first, year last), the
// descriptors @yearly @monthly @weekly @daily @hourly, lists, ranges, steps, month and weekday names. What it does not
// understand (L, W, #) gets no next time; supercronic itself checks the file before the site restarts.
package cron

import (
	"bufio"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Job is one line of a crontab.
type Job struct {
	Line     int
	Schedule string
	Command  string
}

var envRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\s*=`)

var descriptors = map[string]string{
	"@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *", "@monthly": "0 0 1 * *", "@weekly": "0 0 * * 0",
	"@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *",
}

// Parse reads the jobs of a crontab: comments, empty lines and VAR=value lines are skipped.
func Parse(text string) []Job {
	var jobs []Job
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || envRe.MatchString(line) {
			continue
		}
		fields := strings.Fields(line)
		if strings.HasPrefix(fields[0], "@") {
			jobs = append(jobs, Job{Line: n, Schedule: fields[0], Command: strings.TrimSpace(strings.TrimPrefix(line, fields[0]))})
			continue
		}
		// the schedule is as many fields as parse; supercronic decides between 5, 6 and 7 the same way
		count := 5
		for _, c := range []int{7, 6} {
			if len(fields) > c {
				if _, err := compile(strings.Join(fields[:c], " ")); err == nil {
					count = c
					break
				}
			}
		}
		if len(fields) <= count {
			jobs = append(jobs, Job{Line: n, Schedule: line})
			continue
		}
		jobs = append(jobs, Job{Line: n, Schedule: strings.Join(fields[:count], " "),
			Command: strings.Join(fields[count:], " ")})
	}
	return jobs
}

// Next returns the first time after from when schedule fires, within five years.
func Next(schedule string, from time.Time) (time.Time, error) {
	s, err := compile(schedule)
	if err != nil {
		return time.Time{}, err
	}
	t := from.Truncate(time.Second).Add(time.Second)
	end := from.AddDate(5, 0, 0)
	// whole minutes are tried; inside a matching minute, the first matching second
	for m := t.Truncate(time.Minute); m.Before(end); m = m.Add(time.Minute) {
		if !s.matchMinute(m) {
			continue
		}
		for sec := 0; sec < 60; sec++ {
			c := m.Add(time.Duration(sec) * time.Second)
			if !c.Before(t) && s.sec[sec] {
				return c, nil
			}
		}
	}
	return time.Time{}, fmt.Errorf("%s: не срабатывает в ближайшие 5 лет", schedule)
}

type sched struct {
	sec, min, hour, dom, mon, dow [61]bool
	years                         map[int]bool // nil: any
	domAny, dowAny                bool
}

func (s *sched) matchMinute(t time.Time) bool {
	if !s.min[t.Minute()] || !s.hour[t.Hour()] || !s.mon[int(t.Month())] {
		return false
	}
	if s.years != nil && !s.years[t.Year()] {
		return false
	}
	dom, dow := s.dom[t.Day()], s.dow[int(t.Weekday())]
	switch {
	case s.domAny && s.dowAny:
		return true
	case s.domAny:
		return dow
	case s.dowAny:
		return dom
	}
	return dom || dow // both given: either one, as in Vixie cron
}

var (
	monthNames = map[string]int{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8,
		"sep": 9, "oct": 10, "nov": 11, "dec": 12}
	dayNames = map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
)

func compile(schedule string) (*sched, error) {
	if d, ok := descriptors[strings.ToLower(schedule)]; ok {
		schedule = d
	}
	f := strings.Fields(schedule)
	s := &sched{}
	switch len(f) {
	case 5:
		s.sec[0] = true
	case 6:
		s.sec[0] = true
	case 7:
		if err := field(f[0], 0, 59, nil, s.sec[:]); err != nil {
			return nil, err
		}
		f = f[1:]
	default:
		return nil, fmt.Errorf("%q: нужно 5, 6 или 7 полей", schedule)
	}
	specs := []struct {
		lo, hi int
		names  map[string]int
		dst    []bool
	}{{0, 59, nil, s.min[:]}, {0, 23, nil, s.hour[:]}, {1, 31, nil, s.dom[:]}, {1, 12, monthNames, s.mon[:]},
		{0, 7, dayNames, s.dow[:]}}
	for i, sp := range specs {
		if err := field(f[i], sp.lo, sp.hi, sp.names, sp.dst); err != nil {
			return nil, err
		}
	}
	if s.dow[7] {
		s.dow[0] = true
	}
	s.domAny = f[2] == "*" || f[2] == "?"
	s.dowAny = f[4] == "*" || f[4] == "?"
	if len(f) == 6 && f[5] != "*" {
		var years [3000]bool
		if err := field(f[5], 1970, 2099, nil, years[:]); err != nil {
			return nil, err
		}
		s.years = map[int]bool{}
		for y := 1970; y <= 2099; y++ {
			if years[y] {
				s.years[y] = true
			}
		}
	}
	return s, nil
}

// field sets dst[v] for every value of a cron field: *, ?, a, a-b, */n, a-b/n, a/n, lists of them.
func field(expr string, lo, hi int, names map[string]int, dst []bool) error {
	num := func(s string) (int, error) {
		if v, ok := names[strings.ToLower(s)]; ok {
			return v, nil
		}
		v, err := strconv.Atoi(s)
		if err != nil || v < lo || v > hi {
			return 0, fmt.Errorf("%q: значение %q вне %d–%d", expr, s, lo, hi)
		}
		return v, nil
	}
	for _, part := range strings.Split(expr, ",") {
		rng, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			var err error
			if step, err = strconv.Atoi(stepStr); err != nil || step < 1 {
				return fmt.Errorf("%q: шаг %q", expr, stepStr)
			}
		}
		from, to := lo, hi
		switch {
		case rng == "*" || rng == "?":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var err error
			if from, err = num(a); err != nil {
				return err
			}
			if to, err = num(b); err != nil {
				return err
			}
			if to < from {
				return fmt.Errorf("%q: диапазон %s", expr, rng)
			}
		default:
			v, err := num(rng)
			if err != nil {
				return err
			}
			from = v
			if !hasStep {
				to = v
			}
		}
		for v := from; v <= to; v += step {
			dst[v] = true
		}
	}
	return nil
}
