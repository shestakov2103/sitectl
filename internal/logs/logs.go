// Package logs reads the log of a site container (docker logs --timestamps): sorts every line into access,
// errors, cron, mail or system, and turns it into one short readable line. The container writes JSON lines of
// Caddy and FrankenPHP (requests, PHP errors), logfmt lines of supercronic (cron) and lines of msmtp (mail()).
package logs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Kind is what a line is about.
type Kind string

const (
	Access Kind = "access" // a request
	Error  Kind = "error"  // PHP errors and warnings, failed requests, failed cron jobs, failed mail
	Cron   Kind = "cron"   // cron jobs and their output
	Mail   Kind = "mail"   // letters of mail()
	System Kind = "system" // start and stop of the web server
)

// Entry is one parsed line.
type Entry struct {
	Time    time.Time
	Kinds   []Kind // a failed request is Access and Error
	Text    string // the readable line, without the time
	Noise   bool   // start-up chatter of Caddy and supercronic, hidden unless raw
	Raw     string
	Unknown bool // not one of the known formats: plain output of the site
	// Job is the command of a cron job the line is about; JobDone says it ended, JobFailed that it ended badly.
	Job       string
	JobDone   bool
	JobFailed bool
}

// Is reports whether the entry is of kind k.
func (e Entry) Is(k Kind) bool {
	for _, x := range e.Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Parse reads one line of "docker logs --timestamps".
func Parse(line string) Entry {
	e := Entry{Raw: line}
	rest := line
	if ts, after, ok := strings.Cut(line, " "); ok {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			e.Time, rest = t, after
		}
	}
	rest = strings.TrimRight(rest, "\r")

	switch {
	case strings.HasPrefix(rest, "{"):
		parseJSON(&e, rest)
	case strings.HasPrefix(rest, "time=") && strings.Contains(rest, " level="):
		parseCron(&e, rest)
	case strings.Contains(rest, " recipients=") && strings.Contains(rest, " exitcode="):
		parseMail(&e, rest)
	case strings.HasPrefix(rest, "msmtp: "):
		e.Kinds = []Kind{Mail, Error}
		e.Text = "почта: " + strings.TrimPrefix(rest, "msmtp: ")
	case isPHPError(rest):
		e.Kinds = []Kind{Error}
		e.Text = rest
	default:
		e.Kinds = []Kind{System}
		e.Text = rest
		e.Unknown = true
	}
	return e
}

func isPHPError(s string) bool {
	for _, p := range []string{"PHP Fatal error", "PHP Parse error", "PHP Warning", "PHP Notice", "PHP Deprecated",
		"Fatal error:", "Warning:", "Parse error:"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// caddyLine is what sitectl reads from a JSON line of Caddy or FrankenPHP.
type caddyLine struct {
	Level   string  `json:"level"`
	TS      float64 `json:"ts"`
	Logger  string  `json:"logger"`
	Msg     string  `json:"msg"`
	Status  int     `json:"status"`
	Dur     float64 `json:"duration"`
	Size    int64   `json:"size"`
	Request struct {
		ClientIP string `json:"client_ip"`
		Method   string `json:"method"`
		Host     string `json:"host"`
		URI      string `json:"uri"`
	} `json:"request"`
	Err string `json:"error"`
}

// noise is what Caddy and FrankenPHP say at every start.
var noise = []string{"maxprocs:", "GOMEMLIMIT", "using config from file", "adapted config to JSON",
	"admin endpoint disabled", "automatic HTTPS is completely disabled", "HTTP/2 skipped", "HTTP/3 skipped",
	"cleaning storage unit", "finished cleaning storage units", "started background certificate maintenance",
	"serving initial configuration", "process reaping disabled", "server running"}

func parseJSON(e *Entry, s string) {
	var c caddyLine
	if err := json.Unmarshal([]byte(s), &c); err != nil {
		e.Kinds, e.Text, e.Unknown = []Kind{System}, s, true
		return
	}
	if e.Time.IsZero() && c.TS > 0 {
		sec, frac := math.Modf(c.TS)
		e.Time = time.Unix(int64(sec), int64(frac*1e9))
	}

	switch {
	case strings.HasPrefix(c.Logger, "http.log.access"):
		e.Kinds = []Kind{Access}
		if c.Status >= 500 {
			e.Kinds = append(e.Kinds, Error)
		}
		r := c.Request
		e.Text = fmt.Sprintf("%d %s %s%s %s %s", c.Status, r.Method, r.Host, r.URI, duration(c.Dur), r.ClientIP)

	case c.Logger == "http.handlers.php" || strings.HasPrefix(c.Logger, "frankenphp"):
		msg := indent(c.Msg)
		if c.Level == "info" || c.Level == "debug" {
			e.Kinds = []Kind{System}
			if strings.HasPrefix(c.Msg, "FrankenPHP started") {
				e.Text = "веб-сервер запущен"
				return
			}
			// error_log() of the site with a notice level: the site wants it seen
			if c.Logger == "http.handlers.php" {
				e.Kinds = []Kind{Error}
			}
			e.Text = msg
			return
		}
		e.Kinds = []Kind{Error}
		e.Text = msg

	default:
		for _, n := range noise {
			if strings.Contains(c.Msg, n) {
				e.Kinds, e.Noise = []Kind{System}, true
				e.Text = c.Msg
				return
			}
		}
		e.Kinds = []Kind{System}
		if c.Level == "error" || c.Level == "fatal" || c.Level == "panic" {
			e.Kinds = []Kind{Error}
		}
		e.Text = strings.TrimSpace(c.Level + " " + c.Logger + ": " + c.Msg)
		if c.Err != "" {
			e.Text += ": " + c.Err
		}
	}
}

func parseCron(e *Entry, s string) {
	f := logfmt(s)
	if e.Time.IsZero() {
		if t, err := time.Parse(time.RFC3339, f["time"]); err == nil {
			e.Time = t
		}
	}
	job := f["job.command"]
	msg := f["msg"]
	e.Kinds = []Kind{Cron}
	e.Job = job
	switch {
	case job == "":
		// supercronic itself
		e.Noise = strings.Contains(msg, "process reaping disabled")
		if f["level"] == "error" || f["level"] == "fatal" {
			e.Kinds = append(e.Kinds, Error)
		}
		e.Text = "cron: " + msg
	case msg == "starting":
		e.Noise = true
		e.Text = "cron ▶ " + job
	case msg == "job succeeded":
		e.Text = "cron ✓ " + job
		e.JobDone = true
	case f["level"] == "error" || f["level"] == "fatal":
		e.Kinds = append(e.Kinds, Error)
		e.JobDone, e.JobFailed = true, true
		e.Text = "cron ✗ " + job + ": " + msg
	case f["channel"] != "":
		e.Text = "cron " + job + ": " + msg
		if f["channel"] == "stderr" {
			e.Text = "cron " + job + " (stderr): " + msg
		}
	default:
		e.Text = "cron " + job + ": " + msg
	}
}

func parseMail(e *Entry, s string) {
	f := logfmt(s)
	to := f["recipients"]
	if f["exitcode"] == "EX_OK" {
		e.Kinds = []Kind{Mail}
		e.Text = "почта → " + to + " отправлено (" + f["smtpmsg"] + ")"
		return
	}
	e.Kinds = []Kind{Mail, Error}
	reason := f["errormsg"]
	if reason == "" {
		reason = f["smtpmsg"]
	}
	e.Text = "почта → " + to + " не отправлено: " + reason
}

// logfmt reads key=value pairs, values in double or single quotes.
func logfmt(s string) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(s); {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		eq := strings.IndexByte(s[i:], '=')
		if eq < 0 {
			break
		}
		key := s[i : i+eq]
		if sp := strings.LastIndexByte(key, ' '); sp >= 0 {
			key = key[sp+1:]
		}
		i += eq + 1
		var val string
		if i < len(s) && (s[i] == '"' || s[i] == '\'') {
			q := s[i]
			j := i + 1
			var b strings.Builder
			for j < len(s) && s[j] != q {
				if s[j] == '\\' && j+1 < len(s) && q == '"' {
					j++
				}
				b.WriteByte(s[j])
				j++
			}
			val, i = b.String(), j+1
		} else {
			j := strings.IndexByte(s[i:], ' ')
			if j < 0 {
				j = len(s) - i
			}
			val, i = s[i:i+j], i+j
		}
		out[key] = val
	}
	return out
}

func duration(sec float64) string {
	ms := sec * 1000
	if ms < 1000 {
		return strconv.Itoa(int(math.Round(ms))) + "ms"
	}
	return strconv.FormatFloat(sec, 'f', 1, 64) + "s"
}

func indent(s string) string {
	return strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}

// Filter says which lines to show.
type Filter struct {
	Kinds []Kind // empty: all
	Grep  string // case-insensitive substring of the raw line
	Raw   bool   // the lines as the container wrote them, noise included
	Loc   *time.Location
}

func (f Filter) match(e Entry) bool {
	if e.Noise && !f.Raw {
		return false
	}
	if len(f.Kinds) > 0 {
		ok := false
		for _, k := range f.Kinds {
			ok = ok || e.Is(k)
		}
		if !ok {
			return false
		}
	}
	return f.Grep == "" || strings.Contains(strings.ToLower(e.Raw), strings.ToLower(f.Grep))
}

func (f Filter) format(e Entry) string {
	if f.Raw {
		return e.Raw
	}
	loc := f.Loc
	if loc == nil {
		loc = time.Local
	}
	stamp := "                   "
	if !e.Time.IsZero() {
		stamp = e.Time.In(loc).Format("2006-01-02 15:04:05")
	}
	return stamp + "  " + e.Text
}

// Copy reads "docker logs --timestamps" lines from r and writes the matching ones to w, formatted.
func Copy(w io.Writer, r io.Reader, f Filter) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		e := Parse(sc.Text())
		if !f.match(e) {
			continue
		}
		if _, err := fmt.Fprintln(w, f.format(e)); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Writer is Copy as an io.Writer, for a command that streams its output (docker logs -f).
type Writer struct {
	pr   *io.PipeWriter
	done chan error
}

// NewWriter returns a writer that filters and formats the lines written to it into w. Close waits for the end.
func NewWriter(w io.Writer, f Filter) *Writer {
	pr, pw := io.Pipe()
	lw := &Writer{pr: pw, done: make(chan error, 1)}
	go func() {
		err := Copy(w, pr, f)
		_ = pr.CloseWithError(err)
		lw.done <- err
	}()
	return lw
}

func (w *Writer) Write(p []byte) (int, error) { return w.pr.Write(p) }

// Close flushes the last line and returns the first error of the formatting.
func (w *Writer) Close() error {
	_ = w.pr.Close()
	return <-w.done
}
