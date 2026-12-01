package cli

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/project"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/render"
)

// newDebugCmd holds commands for checking sitectl itself; they change nothing on the server.
func newDebugCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "debug",
		Short:  "Проверка sitectl: показать, что будет сгенерировано",
		Hidden: true,
	}
	cmd.AddCommand(newDebugComposeCmd())
	return cmd
}

func newDebugComposeCmd() *cobra.Command {
	var uid, gid int
	var www, dbPassword string

	cmd := &cobra.Command{
		Use:   "compose <site.yaml>",
		Short: "Показать compose.yaml, который sitectl сгенерирует из site.yaml",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			l := layout()
			cfg, err := registry.LoadConfig(l)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			s, err := registry.ParseSite(data, cfg)
			if err != nil {
				return err
			}

			if www == "" {
				www = l.WWWDir(s.Slug)
			}
			out, err := render.Compose(render.SiteInput{
				Site:       s,
				Config:     cfg,
				Layout:     l,
				UID:        uid,
				GID:        gid,
				Webroot:    project.Webroot(www, s.Webroot),
				DBPassword: dbPassword,
			})
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(out)
			return err
		},
	}

	cmd.Flags().IntVar(&uid, "uid", 1000, "UID пользователя сайта")
	cmd.Flags().IntVar(&gid, "gid", 1000, "GID пользователя сайта")
	cmd.Flags().StringVar(&www, "www", "", "папка с файлами сайта для определения корня (по умолчанию из раскладки сервера)")
	cmd.Flags().StringVar(&dbPassword, "db-password", "", "пароль базы для database.env")
	return cmd
}
