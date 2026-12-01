package logs

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func sample(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/php.log")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func show(t *testing.T, f Filter) []string {
	t.Helper()
	f.Loc = time.UTC
	var out bytes.Buffer
	if err := Copy(&out, bytes.NewReader(sample(t)), f); err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
}

func TestAllHidesNoise(t *testing.T) {
	got := show(t, Filter{})
	want := []string{
		"2026-12-01 15:12:50  cron: read crontab: /app/.config/crontab",
		"2026-12-01 15:12:50  веб-сервер запущен",
		"2026-12-01 15:12:51  cron echo cron-out; echo cron-err >&2 (stderr): cron-err",
		"2026-12-01 15:12:51  cron echo cron-out; echo cron-err >&2: cron-out",
		"2026-12-01 15:12:51  cron ✓ echo cron-out; echo cron-err >&2",
		"2026-12-01 15:12:52  cron ✗ false: error running command: exit status 1",
		"2026-12-01 15:12:54  custom error_log line",
		"2026-12-01 15:12:54  PHP Warning:  a warning here in /app/index.php on line 3",
		"2026-12-01 15:12:54  200 GET stim.ru/catalog?page=2 10ms 203.0.113.7",
		"2026-12-01 15:12:54  PHP Fatal error:  Uncaught Error: Call to undefined function undefined_function() in /app/index.php:5\n" +
			"    Stack trace:\n    #0 {main}\n      thrown in /app/index.php on line 5",
		"2026-12-01 15:12:54  500 POST stim.ru/order 1.5s 203.0.113.7",
		"2026-12-01 15:12:55  почта → client@example.ru отправлено (250 2.0.0 Ok: queued as 3f2)",
		"2026-12-01 15:12:55  почта → x@y.ru не отправлено: cannot connect to 127.0.0.1, port 1: Connection refused",
		"2026-12-01 15:12:55  почта: could not send mail (account default from /etc/msmtprc)",
		"2026-12-01 15:12:56  hello from a script of the site",
	}
	joined := strings.Join(got, "\n")
	if joined != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\n\nwant:\n%s", joined, strings.Join(want, "\n"))
	}
}

func TestErrorsOnly(t *testing.T) {
	got := strings.Join(show(t, Filter{Kinds: []Kind{Error}}), "\n")
	for _, want := range []string{"cron ✗ false", "custom error_log line", "PHP Warning", "PHP Fatal error", "500 POST",
		"x@y.ru не отправлено", "could not send mail"} {
		if !strings.Contains(got, want) {
			t.Errorf("errors lack %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"200 GET", "cron-out", "client@example.ru", "веб-сервер", "hello from"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("errors contain %q:\n%s", unwanted, got)
		}
	}
}

func TestKinds(t *testing.T) {
	cases := map[Kind][]string{
		Access: {"200 GET", "500 POST"},
		Cron:   {"read crontab", "cron-out", "cron ✓", "cron ✗"},
		Mail:   {"client@example.ru", "x@y.ru", "could not send"},
	}
	for kind, wants := range cases {
		got := show(t, Filter{Kinds: []Kind{kind}})
		if len(got) != map[Kind]int{Access: 2, Cron: 5, Mail: 3}[kind] {
			t.Errorf("%s: %d lines:\n%s", kind, len(got), strings.Join(got, "\n"))
		}
		joined := strings.Join(got, "\n")
		for _, w := range wants {
			if !strings.Contains(joined, w) {
				t.Errorf("%s lacks %q", kind, w)
			}
		}
	}
}

func TestGrepAndRaw(t *testing.T) {
	got := show(t, Filter{Grep: "CATALOG"})
	if len(got) != 1 || !strings.Contains(got[0], "/catalog") {
		t.Errorf("grep: %q", got)
	}
	raw := show(t, Filter{Raw: true})
	if len(raw) != strings.Count(string(sample(t)), "\n") || !strings.HasPrefix(raw[0], "2026-12-01T15:12:50.1") {
		t.Errorf("raw must keep every line as it is: %d lines, %q", len(raw), raw[0])
	}
}

func TestParseOddLines(t *testing.T) {
	for _, line := range []string{"", "{not json", "time=x level=", "2026-12-01T15:12:56Z", "PHP Parse error: x"} {
		e := Parse(line) // must not panic
		if line == "PHP Parse error: x" && !e.Is(Error) {
			t.Error("a plain PHP error is not an error")
		}
	}
	if f := logfmt(`a=1 b="x \"y\" z" c='q r' d=`); f["a"] != "1" || f["b"] != `x "y" z` || f["c"] != "q r" || f["d"] != "" {
		t.Errorf("logfmt: %q", f)
	}
}

func TestWriterStreams(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, Filter{Kinds: []Kind{Access}, Loc: time.UTC})
	data := sample(t)
	// in odd pieces, as a pipe delivers them
	for len(data) > 0 {
		n := 37
		if n > len(data) {
			n = len(data)
		}
		if _, err := w.Write(data[:n]); err != nil {
			t.Fatal(err)
		}
		data = data[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "\n") != 2 {
		t.Errorf("streamed:\n%s", out.String())
	}
}
