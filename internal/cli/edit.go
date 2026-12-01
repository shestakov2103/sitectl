package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/registry"
)

func newDomainCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "domain",
		Short: "Домены сайта: добавить, удалить, сделать основным",
	}
	var redirect bool
	add := &cobra.Command{
		Use:   "add <сайт> <домен>",
		Short: "Добавить домен: открывает сайт или (--redirect) переводит на основной",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			mode := registry.AliasServe
			if redirect {
				mode = registry.AliasRedirect
			}
			return a.AddDomain(cmd.Context(), args[0], args[1], mode)
		},
	}
	add.Flags().BoolVar(&redirect, "redirect", false, "301 на основной домен вместо открытия сайта")
	remove := &cobra.Command{
		Use:   "remove <сайт> <домен>",
		Short: "Удалить дополнительный домен",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			return a.RemoveDomain(cmd.Context(), args[0], args[1])
		},
	}
	primary := &cobra.Command{
		Use:   "primary <сайт> <домен>",
		Short: "Сделать домен основным; прежний переводит на него (301)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			return a.SetPrimary(cmd.Context(), args[0], args[1])
		},
	}
	cmd.AddCommand(add, remove, primary)
	return cmd
}

func newSiteSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <сайт> <настройка>=<значение>...",
		Short: "Изменить настройки: php=8.3 memory=2g cpus=1.5 webroot=public cron=on|off overlapping=on|off db-env=on|off",
		Example: "  sitectl site set example php=8.5\n" +
			"  sitectl site set example memory=2g cron=off",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			for _, kv := range args[1:] {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("%q: нужно настройка=значение", kv)
				}
				if err := a.SetSiteValue(cmd.Context(), args[0], k, v); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// editFile opens a file in the editor of the user; tests replace it.
var editFile = func(path string) error {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		for _, e := range []string{"nano", "vim", "vi"} {
			if _, err := exec.LookPath(e); err == nil {
				editor = e
				break
			}
		}
	}
	if editor == "" {
		return errors.New("нет редактора: задайте EDITOR")
	}
	parts := strings.Fields(editor)
	c := exec.Command(parts[0], append(parts[1:], path)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func newSiteEditCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "edit <сайт>",
		Short: "Открыть site.yaml в редакторе, проверить и применить (при ошибке — вернуться к правке)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			slug := args[0]
			orig, err := os.ReadFile(a.Layout.SiteFile(slug))
			if err != nil {
				return fmt.Errorf("сайта %s нет", slug)
			}
			dir, err := os.MkdirTemp("", "sitectl-edit-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(dir)
			tmp := filepath.Join(dir, "site.yaml")
			if err := os.WriteFile(tmp, orig, 0o600); err != nil {
				return err
			}
			in := bufio.NewReader(cmd.InOrStdin())
			for {
				if err := editFile(tmp); err != nil {
					return err
				}
				data, err := os.ReadFile(tmp)
				if err != nil {
					return err
				}
				if string(data) == string(orig) {
					fmt.Fprintln(out, "Изменений нет.")
					return nil
				}
				err = a.ReplaceSite(cmd.Context(), slug, data)
				if err == nil {
					fmt.Fprintf(out, "Сайт %s: изменения применены.\n", slug)
					return nil
				}
				fmt.Fprintf(out, "Ошибка: %v\n", err)
				if !interactive() {
					return errors.New("site.yaml не изменён")
				}
				fmt.Fprint(out, "Enter — исправить, q — отменить: ")
				answer, _ := in.ReadString('\n')
				if strings.TrimSpace(answer) == "q" {
					return errors.New("site.yaml не изменён")
				}
			}
		},
	}
}

func newCronCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "cron", Short: "Задачи cron сайта (.config/crontab)"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list <сайт>",
		Short: "Задачи, следующий запуск, последний запуск и его результат",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			info, err := a.CronJobs(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			printCron(out, info)
			return nil
		},
	})
	return cmd
}
