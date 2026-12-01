package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/git"
)

// interactive reports whether the user can answer on the terminal; tests replace it.
var interactive = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// maxKeyChecks is how many times connect asks the user to press Enter after adding the deploy key.
const maxKeyChecks = 5

func newGitCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "git",
		Short: "Репозиторий сайта: подключить, отключить, состояние, deploy key",
		Long: "Сайт получает файлы из git-репозитория: sitectl git connect, затем sitectl deploy. Для SSH-адреса " +
			"создаётся deploy key сайта (только чтение), его нужно добавить в настройки репозитория " +
			"(GitHub: Settings → Deploy keys). Git работает в контейнере от пользователя сайта, не от root.",
	}
	cmd.AddCommand(newGitConnectCmd(), newGitDisconnectCmd(), newGitStatusCmd(), newGitKeyCmd())
	return cmd
}

func newGitConnectCmd() *cobra.Command {
	var branch string
	cmd := &cobra.Command{
		Use:   "connect <сайт> <адрес>",
		Short: "Подключить репозиторий: git@github.com:owner/repo.git или https://…",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			slug := args[0]
			info, err := a.ConnectGit(cmd.Context(), slug, args[1], branch)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "Сайт %s подключён к %s, ветка %s.\n", slug, info.URL, info.Branch)
			if info.PublicKey != "" {
				fmt.Fprintf(out, "\nDeploy key сайта (добавьте в репозиторий, доступ только на чтение):\n\n%s\n\n", info.PublicKey)
			}

			access := info.Access
			if access != nil && info.Kind == git.KindSSH && interactive() {
				in := bufio.NewReader(cmd.InOrStdin())
				for i := 0; i < maxKeyChecks && access != nil; i++ {
					fmt.Fprintf(out, "%v\nДобавьте ключ и нажмите Enter, чтобы проверить ещё раз (Ctrl+C — позже).\n", access)
					if _, err := in.ReadString('\n'); err != nil {
						break
					}
					access = a.CheckGit(cmd.Context(), slug)
				}
			}
			if access != nil {
				return fmt.Errorf("%w\nКогда доступ появится: sitectl git status %s, затем sitectl deploy %s", access, slug, slug)
			}
			fmt.Fprintf(out, "Доступ к репозиторию есть. Получить файлы: sitectl deploy %s\n", slug)
			return nil
		},
	}
	cmd.Flags().StringVar(&branch, "branch", "main", "ветка")
	return cmd
}

func newGitDisconnectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "disconnect <сайт>",
		Short: "Отключить репозиторий и удалить deploy key; файлы остаются",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			return a.DisconnectGit(args[0])
		},
	}
}

func newGitStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status <сайт>",
		Short: "Репозиторий, ветка, текущий коммит, правки на сервере; доступ к репозиторию",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			st, err := a.GitState(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			printGitStatus(out, st)
			if err := a.CheckGit(cmd.Context(), args[0]); err != nil {
				fmt.Fprintf(out, "Доступ        нет: %v\n", err)
				if key := a.DeployKey(args[0]); key != "" {
					fmt.Fprintf(out, "Deploy key    %s\n", key)
				}
				return errors.New("нет доступа к репозиторию")
			}
			fmt.Fprintln(out, "Доступ        есть")
			return nil
		},
	}
}

func newGitKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "key <сайт>",
		Short: "Показать deploy key сайта",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			key := a.DeployKey(args[0])
			if key == "" {
				return fmt.Errorf("у сайта %s нет deploy key: он создаётся при sitectl git connect с SSH-адресом", args[0])
			}
			fmt.Fprintln(cmd.OutOrStdout(), key)
			return nil
		},
	}
}

func newDeployCmd() *cobra.Command {
	var opt app.DeployOptions
	cmd := &cobra.Command{
		Use:   "deploy <сайт>",
		Short: "Обновить сайт из git: fetch, проверка правок на сервере, fast-forward, .config/deploy",
		Long: "Получает новые коммиты ветки и переводит на них файлы сайта, только fast-forward. Если на сервере " +
			"правили файлы из git, деплой останавливается и показывает их: --discard сбрасывает правки, " +
			"--stash-branch сохраняет их в ветку server-changes-<время>. Если изменились .config/php.ini, rules.caddy " +
			"или crontab — сайт перезапускается (с проверкой). Затем выполняется .config/deploy, если он есть.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			_, err = a.Deploy(cmd.Context(), args[0], opt)
			return err
		},
	}
	cmd.Flags().BoolVar(&opt.Discard, "discard", false, "сбросить правки файлов, сделанные на сервере")
	cmd.Flags().BoolVar(&opt.StashBranch, "stash-branch", false, "сохранить правки на сервере в ветку server-changes-<время>")
	cmd.Flags().BoolVar(&opt.Attach, "attach", false, "в www/ уже есть файлы: привязать их к репозиторию")
	cmd.MarkFlagsMutuallyExclusive("discard", "stash-branch")
	return cmd
}
