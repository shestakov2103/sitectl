package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/project"
	"github.com/shestakov2103/sitectl/internal/registry"
)

func newSiteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "site",
		Short: "Сайты: список, добавление, настройки, запуск",
	}
	cmd.AddCommand(
		newSiteListCmd(),
		newSiteAddCmd(),
		newSiteShowCmd(),
		newSiteApplyCmd(),
		newSiteSimpleCmd("start", "Включить сайт и запустить его", (*app.App).Start),
		newSiteSimpleCmd("stop", "Выключить сайт (останется выключенным и после перезагрузки)", (*app.App).Stop),
		newSiteSimpleCmd("restart", "Перезапустить сайт: заново прочитать php.ini, rules.caddy, crontab", (*app.App).Restart),
		newSiteRemoveCmd(),
	)
	return cmd
}

func newSiteListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Все сайты сервера",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			sites, err := a.Status(cmd.Context())
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if len(sites) == 0 {
				fmt.Fprintln(out, "Сайтов пока нет: sitectl site add <домен>")
				return nil
			}

			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "САЙТ\tСОСТОЯНИЕ\tТИП\tДОМЕНЫ")
			for _, st := range sites {
				if st.Err != nil {
					fmt.Fprintf(w, "%s\t%s\t?\tошибка в site.yaml: %s\n", st.Slug, stateName(st.State), reason(st.Err))
					continue
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", st.Slug, stateName(st.State), kind(st.Site), strings.Join(st.Site.Hosts(), ", "))
			}
			return w.Flush()
		},
	}
}

func newSiteAddCmd() *cobra.Command {
	var opt app.AddOptions
	var siteType, image, command string
	var port int

	cmd := &cobra.Command{
		Use:   "add <домен>",
		Short: "Добавить сайт: пользователь, папка, контейнер, домены",
		Long: "Добавляет сайт и сразу запускает его. Файлы сайта загружаются в /srv/sites/<имя>/www; пустой сайт " +
			"отвечает 404. Домен второго уровня получает www с редиректом на основной.",
		Example: "  sitectl site add stim-tricotage.ru\n" +
			"  sitectl site add new.stim-tricotage.ru --slug stim --php 8.3\n" +
			"  sitectl site add land.ru --type static --webroot dist\n" +
			"  sitectl site add api.example.ru --type app --image node:22-alpine --command \"node server.js\" --port 3000",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opt.Domain = args[0]
			opt.Type = registry.SiteType(siteType)
			if opt.Type == registry.TypeApp {
				opt.App = &registry.App{Image: image, Command: strings.Fields(command), Port: port}
			} else if image != "" || command != "" || port != 0 {
				return errors.New("--image, --command и --port — только для --type app")
			}

			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			s, err := a.AddSite(cmd.Context(), opt)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Дальше: загрузите файлы в %s; настройки — sitectl site show %s\n",
				a.Layout.WWWDir(s.Slug), s.Slug)
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&opt.Slug, "slug", "", "имя сайта: папка, контейнер, пользователь, префикс баз (по умолчанию из домена)")
	f.StringVar(&siteType, "type", "php", "тип: php, static или app")
	f.StringVar(&opt.PHP, "php", "", "версия PHP (по умолчанию из /etc/sitectl/config.yaml)")
	f.StringVar(&opt.Memory, "memory", "", "лимит памяти контейнера, например 512m или 2g")
	f.StringVar(&opt.Webroot, "webroot", "", "подпапка, которая отдаётся в браузер (по умолчанию public/, если есть, или корень)")
	f.BoolVar(&opt.NoWWW, "no-www", false, "не добавлять www.<домен>")
	f.StringVar(&image, "image", "", "образ приложения (--type app)")
	f.StringVar(&command, "command", "", "команда запуска приложения (--type app)")
	f.IntVar(&port, "port", 0, "порт HTTP приложения внутри контейнера (--type app)")
	return cmd
}

func newSiteShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <сайт>",
		Short: "Настройки и состояние сайта",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			sites, err := a.Status(cmd.Context())
			if err != nil {
				return err
			}
			for _, st := range sites {
				if st.Slug != args[0] {
					continue
				}
				if st.Err != nil {
					return st.Err
				}
				printSite(cmd.OutOrStdout(), a, st)
				return nil
			}
			return fmt.Errorf("сайта %s нет (sitectl site list)", args[0])
		},
	}
}

func printSite(out io.Writer, a *app.App, st app.SiteStatus) {
	s := st.Site
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	row := func(k, v string) { fmt.Fprintf(w, "%s\t%s\n", k, v) }

	row("Сайт", s.Slug)
	row("Состояние", stateName(st.State)+map[bool]string{true: "", false: " (выключен)"}[s.Enabled])
	row("Тип", kind(s))
	row("Основной домен", s.Domains.Primary)
	for _, al := range s.Domains.Aliases {
		mode := "открывает сайт"
		if al.Mode == registry.AliasRedirect {
			mode = "301 на основной"
		}
		row("Алиас", al.Host+" — "+mode)
	}
	root := project.ContainerWebroot(st.Webroot)
	if s.Webroot == "" {
		root += " (определён сам)"
	}
	row("Корень", root)
	row("Файлы", a.Layout.WWWDir(s.Slug))
	row("Память", s.Memory)
	cron := "включён"
	if !s.Cron.Enabled {
		cron = "выключен"
	}
	row("Cron", cron)
	row("Пользователь", s.LinuxUser())
	if len(s.Database.Names) > 0 {
		row("Базы", strings.Join(s.Database.Names, ", ")+" (sitectl db info "+s.Slug+")")
	}
	row("Настройки", a.Layout.SiteFile(s.Slug))
	row("Создан", s.Created)
	_ = w.Flush()
}

func newSiteApplyCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "apply <сайт>",
		Short: "Применить site.yaml и .config/: проверить и пересоздать контейнер, если что-то изменилось",
		Args: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) == 1) {
				return errors.New("укажите сайт или --all")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if !all {
				return a.Apply(cmd.Context(), args[0])
			}
			slugs, err := registry.ListSites(a.Layout)
			if err != nil {
				return err
			}
			var failed []string
			for _, slug := range slugs {
				if err := a.Apply(cmd.Context(), slug); err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "%s: %v\n", slug, err)
					failed = append(failed, slug)
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("не применены: %s", strings.Join(failed, ", "))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "все сайты")
	return cmd
}

func newSiteSimpleCmd(use, short string, action func(*app.App, context.Context, string) error) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <сайт>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			return action(a, cmd.Context(), args[0])
		},
	}
}

func newSiteRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove <сайт>",
		Short: "Удалить сайт: контейнер, сеть, папку со всеми файлами, пользователя",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := args[0]
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			cfg, err := a.Config()
			if err != nil {
				return err
			}
			s, err := registry.LoadSite(a.Layout, cfg, slug)
			if err != nil {
				return err
			}

			if !yes {
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "Будет удалено без возможности восстановления:\n")
				fmt.Fprintf(out, "  контейнер и сеть сайта %s\n", slug)
				fmt.Fprintf(out, "  папка %s со всеми файлами\n", a.Layout.SiteDir(slug))
				for _, db := range s.Database.Names {
					fmt.Fprintf(out, "  база %s со всеми данными\n", db)
				}
				if len(s.Database.Names) > 0 {
					fmt.Fprintf(out, "  пользователь MySQL %s\n", s.DBUser())
				}
				if s.Access.User == "" {
					fmt.Fprintf(out, "  пользователь Linux %s\n", s.LinuxUser())
				}
				fmt.Fprintf(out, "Домены освободятся: %s\n", strings.Join(s.Hosts(), ", "))
				fmt.Fprintf(out, "Для подтверждения введите имя сайта (%s): ", slug)

				answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if strings.TrimSpace(answer) != slug {
					return errors.New("не подтверждено, ничего не удалено")
				}
			}
			return a.Remove(cmd.Context(), slug)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "не спрашивать подтверждение (для скриптов)")
	return cmd
}

func kind(s *registry.Site) string {
	switch s.Type {
	case registry.TypePHP:
		return "php " + s.PHP.Version
	case registry.TypeApp:
		return "app " + s.App.Image
	}
	return string(s.Type)
}

func stateName(state string) string {
	return map[string]string{
		"running":   "работает",
		"stopped":   "остановлен",
		"starting":  "запускается",
		"unhealthy": "не отвечает",
		"none":      "нет контейнера",
	}[state]
}

// reason is the first problem of an error: the wrapped error without the file name, its first line.
func reason(err error) string {
	if inner := errors.Unwrap(err); inner != nil {
		err = inner
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}
