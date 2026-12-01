package app

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/cron"
	"github.com/shestakov2103/sitectl/internal/logs"
)

// CronJob is a job of .config/crontab with its next and last run.
type CronJob struct {
	cron.Job
	Next       time.Time // zero when unknown (NextErr)
	NextErr    error
	Last       time.Time // the last end seen in the log of the last two days; zero: none
	LastFailed bool
}

// CronInfo is the cron of a site.
type CronInfo struct {
	Enabled     bool
	Overlapping bool
	File        string
	Jobs        []CronJob
}

// CronJobs lists the jobs of .config/crontab of a site, when each runs next (in the time zone of the server) and how
// its last run ended (from the log of the container).
func (a *App) CronJobs(ctx context.Context, slug string) (CronInfo, error) {
	ctx = ctxOrBackground(ctx)
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return CronInfo{}, err
	}
	info := CronInfo{Enabled: s.Cron.Enabled, Overlapping: s.Cron.Overlapping,
		File: filepath.Join(a.Layout.WWWDir(slug), ".config", "crontab")}
	data, err := os.ReadFile(info.File)
	if errors.Is(err, os.ErrNotExist) {
		return info, nil
	}
	if err != nil {
		return info, err
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		loc = time.Local
	}
	now := a.now().In(loc)
	for _, j := range cron.Parse(string(data)) {
		cj := CronJob{Job: j}
		cj.Next, cj.NextErr = cron.Next(j.Schedule, now)
		info.Jobs = append(info.Jobs, cj)
	}

	if st, err := a.Docker.Inspect(ctx, slug); err == nil && st.Exists {
		var buf strings.Builder
		if a.Docker.Logs(ctx, &buf, slug, 20000, "48h", false) == nil {
			last := map[string]logs.Entry{}
			sc := bufio.NewScanner(strings.NewReader(buf.String()))
			sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
			for sc.Scan() {
				if e := logs.Parse(sc.Text()); e.JobDone {
					last[e.Job] = e
				}
			}
			for i := range info.Jobs {
				if e, ok := last[info.Jobs[i].Command]; ok {
					info.Jobs[i].Last, info.Jobs[i].LastFailed = e.Time, e.JobFailed
				}
			}
		}
	}
	return info, nil
}
