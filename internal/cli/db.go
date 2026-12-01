package cli

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/registry"
)

func newDBCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "db",
		Short: "Базы данных сайтов (MySQL)",
		Long: "Базы сайта называются <сайт>_<имя>, у сайта один пользователь MySQL с доступом ко всем его базам. " +
			"Из контейнера сайта MySQL доступен по имени mysql, порт 3306.",
	}
	cmd.AddCommand(newDBListCmd(), newDBAddCmd(), newDBRemoveCmd(), newDBPasswordCmd(), newDBInfoCmd(),
		newDBImportCmd(), newDBExportCmd())
	return cmd
}

func newDBListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list [сайт]",
		Short: "Базы всех сайтов или одного",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			slugs := args
			if len(slugs) == 0 {
				if slugs, err = registry.ListSites(a.Layout); err != nil {
					return err
				}
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "БАЗА\tСАЙТ\tПОЛЬЗОВАТЕЛЬ\tТАБЛИЦ\tРАЗМЕР")
			count := 0
			for _, slug := range slugs {
				cfg, err := a.Config()
				if err != nil {
					return err
				}
				s, err := registry.LoadSite(a.Layout, cfg, slug)
				if err != nil {
					if len(args) > 0 {
						return err
					}
					continue
				}
				if len(s.Database.Names) == 0 {
					continue
				}
				info, err := a.DatabaseInfo(cmd.Context(), slug)
				if err != nil {
					return err
				}
				for _, d := range info.Databases {
					fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", d.Name, slug, info.User, d.Tables, humanBytes(d.Bytes))
					count++
				}
			}
			if count == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Баз пока нет: sitectl db add <сайт>")
				return nil
			}
			return w.Flush()
		},
	}
}

func newDBAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "add <сайт> [имя]",
		Short:   "Создать базу <сайт>_<имя> (по умолчанию <сайт>_main) и пользователя сайта",
		Example: "  sitectl db add stim\n  sitectl db add stim shop",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			suffix := ""
			if len(args) == 2 {
				suffix = args[1]
			}
			if _, err := a.AddDatabase(cmd.Context(), args[0], suffix); err != nil {
				return err
			}
			info, err := a.DatabaseInfo(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout())
			printDBInfo(cmd.OutOrStdout(), info)
			return nil
		},
	}
}

func newDBRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove <сайт> <база>",
		Short: "Удалить базу со всеми данными",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if !yes {
				if err := confirm(cmd, "База "+args[1]+" будет удалена со всеми данными без возможности восстановления.\n"+
					"Сделать копию: sitectl db export "+args[0]+" "+args[1], args[1]); err != nil {
					return err
				}
			}
			return a.RemoveDatabase(cmd.Context(), args[0], args[1])
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "не спрашивать подтверждение (для скриптов)")
	return cmd
}

func newDBPasswordCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "password <сайт>",
		Short: "Новый пароль пользователя MySQL сайта",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if _, err := a.ResetDBPassword(cmd.Context(), args[0]); err != nil {
				return err
			}
			info, err := a.DatabaseInfo(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Пароль изменён. Старый больше не работает: впишите новый в настройки сайта, "+
				"если он не берёт DB_PASSWORD из окружения (database.env).")
			fmt.Fprintln(cmd.OutOrStdout())
			printDBInfo(cmd.OutOrStdout(), info)
			return nil
		},
	}
}

func newDBInfoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "info <сайт>",
		Short: "Данные для подключения: хост, пользователь, пароль, блоки для .env и database.php",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			info, err := a.DatabaseInfo(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if len(info.Databases) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "У сайта %s нет баз: sitectl db add %s\n", args[0], args[0])
				return nil
			}
			printDBInfo(cmd.OutOrStdout(), info)
			return nil
		},
	}
}

func newDBImportCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "import <сайт> <база> <файл>",
		Short:   "Загрузить дамп (.sql или .sql.gz) в базу сайта",
		Long:    "Загружает дамп поверх того, что есть в базе. Строки GTID из дампа другого сервера MySQL 8+/9 пропускаются.",
		Example: "  sitectl db import stim stim_main /root/stim.sql.gz",
		Args:    cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			return a.ImportDatabase(cmd.Context(), args[0], args[1], args[2])
		},
	}
}

func newDBExportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "export <сайт> <база> [файл]",
		Short: "Сохранить дамп базы: файл .sql.gz (по умолчанию <база>-<дата>.sql.gz здесь), .sql или - (в вывод)",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			slug, name := args[0], args[1]
			file := name + "-" + time.Now().Format("20060102-1504") + ".sql.gz"
			if len(args) == 3 {
				file = args[2]
			}
			if file == "-" {
				return a.ExportDatabase(cmd.Context(), slug, name, cmd.OutOrStdout())
			}
			if err := exportToFile(cmd, a, slug, name, file); err != nil {
				return err
			}
			info, _ := os.Stat(file)
			size := int64(0)
			if info != nil {
				size = info.Size()
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Дамп %s: %s (%s)\n", name, file, humanBytes(size))
			return nil
		},
	}
}

// exportToFile writes the dump through a temporary file, so a failed export never leaves a half dump under the
// final name; .gz files are compressed.
func exportToFile(cmd *cobra.Command, a *app.App, slug, name, file string) (err error) {
	if _, err := os.Stat(file); err == nil {
		return fmt.Errorf("файл %s уже есть", file)
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}

	buf := bufio.NewWriterSize(tmp, 1<<20)
	var w io.Writer = buf
	var gz *gzip.Writer
	if strings.HasSuffix(file, ".gz") {
		gz = gzip.NewWriter(buf)
		w = gz
	}
	if err := a.ExportDatabase(cmd.Context(), slug, name, w); err != nil {
		return err
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			return err
		}
	}
	if err := buf.Flush(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

func printDBInfo(out io.Writer, info app.DBInfo) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Хост\t%s (из контейнера сайта), порт %d\n", info.Host, info.Port)
	fmt.Fprintf(w, "Пользователь\t%s\n", info.User)
	fmt.Fprintf(w, "Пароль\t%s\n", info.Password)
	for _, d := range info.Databases {
		fmt.Fprintf(w, "База\t%s (%d таблиц, %s)\n", d.Name, d.Tables, humanBytes(d.Bytes))
	}
	_ = w.Flush()
	if len(info.Databases) == 0 {
		return
	}
	db := info.Databases[0].Name

	fmt.Fprintf(out, "\nLaravel, .env:\n")
	fmt.Fprintf(out, "DB_CONNECTION=mysql\nDB_HOST=%s\nDB_PORT=%d\nDB_DATABASE=%s\nDB_USERNAME=%s\nDB_PASSWORD=%s\n",
		info.Host, info.Port, db, info.User, info.Password)
	fmt.Fprintf(out, "\nJSmart, application/config/database.php:\n")
	fmt.Fprintf(out, "    'hostname' => '%s',\n    'username' => '%s',\n    'password' => '%s',\n    'database' => '%s',\n",
		info.Host, info.User, info.Password, db)
}

// confirm prints a warning and asks to type word; anything else cancels.
func confirm(cmd *cobra.Command, warning, word string) error {
	fmt.Fprintln(cmd.OutOrStdout(), warning)
	fmt.Fprintf(cmd.OutOrStdout(), "Для подтверждения введите %s: ", word)
	answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if strings.TrimSpace(answer) != word {
		return errors.New("не подтверждено, ничего не удалено")
	}
	return nil
}

func humanBytes(n int64) string {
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
