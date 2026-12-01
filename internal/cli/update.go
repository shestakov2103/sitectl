package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/update"
)

// selfPath is the binary self-update replaces; tests point it to a copy.
var selfPath = func() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

func newSelfUpdateCmd(current string) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "self-update [версия]",
		Short: "Обновить sitectl до последнего релиза (или до указанной версии) из GitHub",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if runtime.GOOS != "linux" && os.Getenv("SITECTL_RELEASES") == "" {
				return errors.New("self-update — для сервера на Linux; здесь соберите sitectl из исходников")
			}
			version := ""
			if len(args) == 1 {
				version = args[0]
			} else {
				latest, err := update.Latest(cmd.Context())
				if err != nil {
					return err
				}
				version = latest
				if !force && !update.Newer(latest, current) {
					fmt.Fprintf(out, "Установлена последняя версия: %s.\n", current)
					return nil
				}
			}
			dest, err := selfPath()
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "Загружаю sitectl %s…\n", version)
			tmp, err := update.Download(cmd.Context(), version, dest)
			if err != nil {
				return err
			}
			if err := update.Replace(tmp, dest); err != nil {
				return fmt.Errorf("замена %s: %w", dest, err)
			}
			fmt.Fprintf(out, "sitectl обновлён: %s → %s (%s).\n", current, version, dest)
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "скачать последний релиз, даже если версия та же")
	return cmd
}

func newImagesCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "images", Short: "Образы сайтов: PHP, статика"}
	var apply bool
	pull := &cobra.Command{
		Use:   "pull",
		Short: "Скачать новые сборки образов; с --apply пересоздать сайты на обновлённых образах",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			updates, err := a.PullImages(cmd.Context(), apply)
			waiting := 0
			for _, u := range updates {
				switch {
				case u.Err != nil:
					fmt.Fprintf(out, "✗ %s: не скачан\n", u.Image)
				case u.Changed:
					fmt.Fprintf(out, "↑ %s: новая сборка", u.Image)
					if len(u.Sites) > 0 {
						fmt.Fprintf(out, ", сайты: %v", u.Sites)
						waiting += len(u.Sites)
					}
					fmt.Fprintln(out)
				default:
					fmt.Fprintf(out, "= %s: без изменений\n", u.Image)
				}
			}
			if waiting > 0 && !apply {
				fmt.Fprintln(out, "Сайты перейдут на новые образы после sitectl site apply --all (или images pull --apply).")
			}
			return err
		},
	}
	pull.Flags().BoolVar(&apply, "apply", false, "сразу пересоздать сайты на обновлённых образах")
	cmd.AddCommand(pull)
	return cmd
}
