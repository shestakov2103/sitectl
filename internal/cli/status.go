package cli

import (
	"os"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/logs"
)

func newLogsCmd() *cobra.Command {
	var opt app.LogOptions
	var errorsOnly, cron, access, mail bool
	cmd := &cobra.Command{
		Use:   "logs <сайт>",
		Short: "Логи сайта: запросы, ошибки PHP, cron, почта; -f — следить",
		Example: "  sitectl logs example --errors --since 1h\n" +
			"  sitectl logs example -f --cron\n" +
			"  sitectl logs example --grep /order",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			for on, kind := range map[*bool]logs.Kind{&errorsOnly: logs.Error, &cron: logs.Cron, &access: logs.Access, &mail: logs.Mail} {
				if *on {
					opt.Filter.Kinds = append(opt.Filter.Kinds, kind)
				}
			}
			return a.Logs(cmd.Context(), args[0], opt, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVarP(&opt.Follow, "follow", "f", false, "следить за новыми строками (Ctrl+C — выйти)")
	cmd.Flags().IntVarP(&opt.Tail, "tail", "n", 0, "сколько последних строк контейнера читать (по умолчанию 200, с фильтром 5000)")
	cmd.Flags().StringVar(&opt.Since, "since", "", "с какого момента: 30m, 2h, 2026-12-01")
	cmd.Flags().StringVar(&opt.Filter.Grep, "grep", "", "только строки с этим текстом (без учёта регистра)")
	cmd.Flags().BoolVar(&opt.Filter.Raw, "raw", false, "строки как есть, со служебными")
	cmd.Flags().BoolVar(&errorsOnly, "errors", false, "ошибки: PHP, ответы 5xx, cron и почта с ошибкой")
	cmd.Flags().BoolVar(&cron, "cron", false, "cron")
	cmd.Flags().BoolVar(&access, "access", false, "запросы")
	cmd.Flags().BoolVar(&mail, "mail", false, "письма mail()")
	return cmd
}

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Состояние сервера и всех сайтов",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			onServer := runtime.GOOS == "linux" && os.Getenv(rootEnv) == ""
			info, err := a.ServerInfo(cmd.Context(), onServer)
			if err != nil {
				return err
			}
			printServer(out, info)
			return nil
		},
	}
}

func newShellCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "shell <сайт> [-- команда]",
		Short: "Командная строка в контейнере сайта от его пользователя (composer, php, git)",
		Example: "  sitectl shell example\n" +
			"  sitectl shell example -- composer install --no-dev",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			argv, err := a.ShellArgv(cmd.Context(), args[0], args[1:], interactive())
			if err != nil {
				return err
			}
			return execGate(argv)
		},
	}
}
