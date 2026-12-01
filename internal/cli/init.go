package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

// newHost builds the preparation of this machine; tests replace it.
var newHost = func(out io.Writer, cfg *registry.Config, only []string) hostPreparer {
	return &system.Host{R: run.Exec{}, Out: out, Timezone: cfg.Timezone, Only: only, AllowPorts: cfg.Firewall.Allow}
}

type hostPreparer interface {
	Prepare(ctx context.Context) error
}

func newInitCmd() *cobra.Command {
	var opt app.StackOptions
	var skipHost, skipStack bool
	var only []string

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Подготовить сервер: Docker, firewall, fail2ban, swap, Traefik, MySQL (можно запускать повторно)",
		Long: "Готовит сервер к сайтам: пакеты, Docker, ротация логов, swap, часовой пояс, firewall (SSH, 80, 443), " +
			"fail2ban, обновления безопасности, затем Traefik и MySQL. Повторный запуск только добавляет недостающее " +
			"и применяет изменения /etc/sitectl/config.yaml; работающие сайты не трогаются.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}

			if !skipHost {
				switch {
				case runtime.GOOS != "linux":
					fmt.Fprintln(out, "Подготовка системы пропущена: это не Linux.")
				case os.Getenv(rootEnv) != "":
					fmt.Fprintf(out, "Подготовка системы пропущена: %s задан, это опыт, а не сервер.\n", rootEnv)
				default:
					cfg, err := a.Config()
					if err != nil {
						return err
					}
					if err := newHost(out, cfg, only).Prepare(cmd.Context()); err != nil {
						return err
					}
				}
			}
			if skipStack {
				return nil
			}
			return a.InitStack(cmd.Context(), opt)
		},
	}
	cmd.Flags().StringVar(&opt.Email, "email", "", "почта для Let's Encrypt (необязательно)")
	cmd.Flags().BoolVar(&skipHost, "skip-host", false, "не трогать систему, только Traefik и MySQL")
	cmd.Flags().BoolVar(&skipStack, "skip-stack", false, "только система, без Traefik и MySQL")
	cmd.Flags().StringSliceVar(&only, "only", nil, "только эти шаги системы: "+strings.Join(system.StepNames, ", "))
	_ = cmd.Flags().MarkHidden("skip-host")
	_ = cmd.Flags().MarkHidden("skip-stack")
	return cmd
}
