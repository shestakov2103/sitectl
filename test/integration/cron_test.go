//go:build integration

package integration

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// supercronic understands a seconds field (7 fields), so the tests do not wait for whole minutes.

func TestCronRunsAsSiteUser(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{
		"index.php":       "<?php echo 1;",
		".config/crontab": "*/1 * * * * * * php -r 'file_put_contents(\"cron.log\", posix_getuid().\" \".getcwd().\"\\n\", FILE_APPEND);'\n",
	}}).start()

	want := strconv.Itoa(os.Getuid()) + " /app"
	eventually(t, 20*time.Second, func() string {
		data, _ := os.ReadFile(s.file("cron.log"))
		if strings.Contains(string(data), want) {
			return ""
		}
		return "cron did not write " + want + " into /app/cron.log: " + string(data)
	})

	// the output of a task is in the log of the site
	s.writeFile(".config/crontab", "*/1 * * * * * * echo sitectl-cron-output\n")
	mustDocker(t, "restart", s.slug)
	eventually(t, 20*time.Second, func() string {
		if strings.Contains(s.logs(), "sitectl-cron-output") {
			return ""
		}
		return "the output of the task is not in the container log"
	})
}

func TestCronDisabled(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{
		yaml: "cron: {enabled: false}\n",
		files: map[string]string{
			"index.php":       "<?php echo 1;",
			".config/crontab": "*/1 * * * * * * touch /app/cron-ran\n",
		},
	}).start()

	time.Sleep(4 * time.Second)
	if _, err := os.Stat(s.file("cron-ran")); err == nil {
		t.Error("cron ran with cron.enabled: false")
	}
	if out, _ := s.exec("pgrep", "-x", "supercronic"); strings.TrimSpace(out) != "" {
		t.Errorf("supercronic is running: %s", out)
	}
}

func TestCronWithoutCrontab(t *testing.T) {
	t.Parallel()
	s := newSite(t, siteOptions{files: map[string]string{"index.php": "<?php echo 1;"}}).start()
	if out, _ := s.exec("pgrep", "-x", "supercronic"); strings.TrimSpace(out) != "" {
		t.Errorf("supercronic runs for a site without .config/crontab: %s", out)
	}
}

// A task every second that takes 3 seconds: without overlapping it starts about once per 3 seconds, with overlapping
// every second.
func TestCronOverlapping(t *testing.T) {
	t.Parallel()

	starts := func(overlapping bool) int {
		s := newSite(t, siteOptions{
			yaml: "cron: {overlapping: " + strconv.FormatBool(overlapping) + "}\n",
			files: map[string]string{
				"index.php":       "<?php echo 1;",
				".config/crontab": "*/1 * * * * * * sh -c 'echo start >> /app/starts.log; sleep 3'\n",
			},
		}).start()
		time.Sleep(7 * time.Second)
		data, _ := os.ReadFile(s.file("starts.log"))
		return strings.Count(string(data), "start")
	}

	if n := starts(false); n < 1 || n > 3 {
		t.Errorf("without overlapping: %d starts in 7 s, want 1-3", n)
	}
	if n := starts(true); n < 5 {
		t.Errorf("with overlapping: %d starts in 7 s, want 5 or more", n)
	}
}
