// Package view turns the state of the server and of sites into text: the command line prints it, the TUI shows it.
package view

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/shestakov2103/sitectl/internal/app"
)

func Server(out io.Writer, info app.ServerInfo) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	row := func(k, v string) { fmt.Fprintf(w, "%s\t%s\n", k, v) }
	if h := info.Host; h != nil {
		row("Память", fmt.Sprintf("занято %s из %s", Bytes(h.MemTotal-h.MemAvailable), Bytes(h.MemTotal)))
		if h.SwapTotal > 0 {
			row("Swap", fmt.Sprintf("занято %s из %s", Bytes(h.SwapTotal-h.SwapFree), Bytes(h.SwapTotal)))
		} else {
			row("Swap", "нет")
		}
		row("Диск", fmt.Sprintf("свободно %s из %s", Bytes(h.DiskAvailable), Bytes(h.DiskTotal)))
		row("Нагрузка", fmt.Sprintf("%.2f %.2f %.2f (ядер: %d)", h.Load1, h.Load5, h.Load15, h.CPUs))
	}
	row("Docker", orDash(info.Docker))
	row("Traefik", State(info.Traefik))
	row("MySQL", State(info.MySQL))
	if info.Banned >= 0 {
		row("fail2ban", fmt.Sprintf("заблокировано адресов: %d", info.Banned))
	}
	if info.SecurityUpdates > 0 {
		row("Обновления", fmt.Sprintf("ждут установки обновлений безопасности: %d (ставятся сами раз в день)", info.SecurityUpdates))
	} else if info.SecurityUpdates == 0 {
		row("Обновления", "установлены")
	}
	_ = w.Flush()

	fmt.Fprintln(out)
	if len(info.Sites) == 0 {
		fmt.Fprintln(out, "Сайтов нет: sitectl site add <домен>")
		return
	}
	w = tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "САЙТ\tДОМЕН\tСОСТОЯНИЕ\tПАМЯТЬ\tCPU")
	for _, s := range info.Sites {
		domain, mem, cpu := "—", "—", "—"
		state := State(s.State)
		if s.Site != nil {
			domain = s.Site.Domains.Primary
			if !s.Site.Enabled {
				state = "выключен"
			}
		} else {
			state = "ошибка в site.yaml"
		}
		if st, ok := info.Stats[s.Slug]; ok {
			mem = Bytes(st.MemUsed) + " / " + Bytes(st.MemLimit)
			cpu = fmt.Sprintf("%.1f%%", st.CPU)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Slug, domain, state, mem, cpu)
	}
	_ = w.Flush()
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// since says how long ago t was, in words.
func Since(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "меньше минуты"
	case d < time.Hour:
		return fmt.Sprintf("%d мин", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d ч", int(d.Hours()))
	}
	return fmt.Sprintf("%d дн", int(d.Hours()/24))
}

// printSiteInfo adds the live state to site show: resources, files, databases, certificates, mail, git.
func SiteInfo(out io.Writer, info app.SiteInfo, now time.Time) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	row := func(k, v string) { fmt.Fprintf(w, "%s\t%s\n", k, v) }
	if !info.Started.IsZero() {
		row("Работает", Since(info.Started, now))
	}
	if st := info.Stat; st != nil {
		row("Ресурсы", fmt.Sprintf("память %s / %s, CPU %.1f%%", Bytes(st.MemUsed), Bytes(st.MemLimit), st.CPU))
	}
	if info.FilesSize >= 0 {
		row("Размер файлов", Bytes(info.FilesSize))
	}
	for _, db := range info.Databases {
		row("База", db.Name+" "+Bytes(db.Bytes))
	}
	for _, c := range info.Certs {
		switch {
		case !c.NotAfter.IsZero() && c.NotAfter.Before(now):
			row("Сертификат", c.Domain+" — истёк "+c.NotAfter.Local().Format("02.01.2006"))
		case !c.NotAfter.IsZero():
			row("Сертификат", c.Domain+" — до "+c.NotAfter.Local().Format("02.01.2006"))
		case c.Problem != "":
			row("Сертификат", c.Domain+" — нет: "+OneLine(c.Problem))
		default:
			row("Сертификат", c.Domain+" — нет (ещё не выпущен: DNS должен указывать на этот сервер)")
		}
	}
	mail := info.Mail
	if !info.MailWorks && strings.Contains(mail, "не настроен") {
		mail += " (sitectl mail server)"
	}
	row("Почта", mail)
	if g := info.Git; g != nil {
		state := "файлы ещё не получены (sitectl deploy)"
		if g.Cloned {
			state = g.Commit + " · чисто"
			if len(g.Changes) > 0 {
				state = g.Commit + " · правки на сервере: " + app.Files(len(g.Changes))
			}
		}
		row("Git", g.URL+" @ "+g.Branch+" — "+state)
	}
	_ = w.Flush()
}

func OneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

func Cron(out io.Writer, info app.CronInfo) {
	switch {
	case len(info.Jobs) == 0:
		fmt.Fprintf(out, "Задач нет: %s не найден или пуст.\n", info.File)
		return
	case !info.Enabled:
		fmt.Fprintln(out, "Cron выключен (sitectl site set <сайт> cron=on): задачи не запускаются.")
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "РАСПИСАНИЕ\tКОМАНДА\tСЛЕДУЮЩИЙ\tПОСЛЕДНИЙ")
	for _, j := range info.Jobs {
		next := "—"
		switch {
		case j.Command == "":
			next = "ошибка в строке " + fmt.Sprint(j.Line)
		case j.NextErr != nil:
			next = "не понял расписание"
		case info.Enabled:
			next = j.Next.Format("02.01 15:04:05")
		}
		last := "нет за 2 дня"
		if !j.Last.IsZero() {
			mark := "✓"
			if j.LastFailed {
				mark = "✗ ошибка (sitectl logs --cron)"
			}
			last = j.Last.Local().Format("02.01 15:04:05") + " " + mark
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", j.Schedule, j.Command, next, last)
	}
	_ = w.Flush()
	if info.Overlapping {
		fmt.Fprintln(out, "Перекрытие разрешено: задача стартует, даже если прошлый запуск ещё идёт.")
	}
}

func GitStatus(out io.Writer, st app.GitStatus) {
	fmt.Fprintf(out, "Репозиторий   %s\n", st.URL)
	fmt.Fprintf(out, "Ветка         %s\n", st.Branch)
	switch {
	case !st.Cloned:
		fmt.Fprintln(out, "Коммит        файлы ещё не получены (sitectl deploy)")
	case len(st.Changes) == 0:
		fmt.Fprintf(out, "Коммит        %s\n", st.Commit)
		fmt.Fprintln(out, "Правки        нет")
	default:
		fmt.Fprintf(out, "Коммит        %s\n", st.Commit)
		fmt.Fprintf(out, "Правки        изменено на сервере: %s\n", app.Files(len(st.Changes)))
		for _, c := range st.Changes {
			fmt.Fprintf(out, "              %s\n", c)
		}
	}
}

func Bytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f ГБ", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f МБ", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f КБ", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d Б", n)
}

func State(state string) string {
	return map[string]string{
		"running":   "работает",
		"stopped":   "остановлен",
		"starting":  "запускается",
		"unhealthy": "не отвечает",
		"none":      "нет контейнера",
	}[state]
}
