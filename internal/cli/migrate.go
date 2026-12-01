package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/app"
)

func newMigrateCmd() *cobra.Command {
	var dryRun, yes bool
	var slugs []string
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Перенести сайты старого скрипта site (/srv/sites/<домен>/site.env) под sitectl",
		Long: "Находит сайты старого скрипта, показывает план и переносит: Traefik и MySQL — на sitectl с теми же данными, " +
			"паролем и сертификатами; каждый сайт — в папку /srv/sites/<slug>, со старыми пользователем Linux, базой и " +
			"пользователем MySQL, правилами jsmart.caddy и cron (crunz). Сайты недоступны, пока идёт перенос.",
		Example: "  sitectl migrate --dry-run\n  sitectl migrate --slug stim-tricotage.ru=stim",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			opt := app.MigrateOptions{Slugs: map[string]string{}}
			for _, kv := range slugs {
				d, s, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("--slug %q: нужно домен=имя", kv)
				}
				opt.Slugs[d] = s
			}
			plan, err := a.PlanMigrate(cmd.Context(), opt)
			if err != nil {
				return err
			}
			movable := printPlan(out, plan)
			if dryRun {
				fmt.Fprintln(out, "\n--dry-run: ничего не изменено.")
				return nil
			}
			if movable == 0 && !plan.Stack {
				return errors.New("переносить нечего")
			}
			if !yes {
				fmt.Fprint(out, "\nПеренести? Введите migrate: ")
				answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if strings.TrimSpace(answer) != "migrate" {
					return errors.New("не подтверждено, ничего не изменено")
				}
			}
			if err := a.Migrate(cmd.Context(), plan); err != nil {
				return err
			}
			fmt.Fprintln(out, "Переезд закончен: sitectl status")
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "только показать план")
	cmd.Flags().BoolVar(&yes, "yes", false, "не спрашивать подтверждение")
	cmd.Flags().StringSliceVar(&slugs, "slug", nil, "своё имя сайта: домен=имя (можно несколько)")
	return cmd
}

// printPlan shows the plan and returns how many sites can be moved.
func printPlan(out io.Writer, plan app.MigratePlan) int {
	if plan.Stack {
		fmt.Fprintf(out, "Traefik и MySQL: заменить контейнерами sitectl (данные MySQL — том %s, тот же пароль root, "+
			"сертификаты).\n", plan.OldVolume)
	}
	n := 0
	for _, ms := range plan.Sites {
		if ms.Err != nil {
			fmt.Fprintf(out, "✗ %s: %v\n", orDomain(ms), ms.Err)
			continue
		}
		n++
		s := ms.Site
		fmt.Fprintf(out, "→ %s → сайт %s (папка %s), домены %s\n", ms.Old.Domain, s.Slug, s.Slug, strings.Join(s.Hosts(), ", "))
		db := "нет"
		if len(s.Database.Names) > 0 {
			db = strings.Join(s.Database.Names, ", ") + ", пользователь " + s.Database.User
		}
		fmt.Fprintf(out, "    пользователь %s, база %s, PHP %s, память %s, cron %s\n", s.Access.User, db, s.PHP.Version,
			s.Memory, map[bool]string{true: "вкл", false: "выкл"}[s.Cron.Enabled])
		if ms.Rules {
			fmt.Fprintln(out, "    .config/rules.caddy: import jsmart.caddy")
		}
		if ms.Crontab {
			fmt.Fprintln(out, "    .config/crontab: crunz каждую минуту")
		}
		for _, w := range ms.Warnings {
			fmt.Fprintf(out, "    ! %s\n", w)
		}
	}
	for _, w := range plan.Warnings {
		fmt.Fprintf(out, "! %s\n", w)
	}
	return n
}

func orDomain(ms app.MigrateSite) string {
	if ms.Old.Domain != "" {
		return ms.Old.Domain
	}
	return ms.Old.Dir
}
