package cli

import (
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/registry"
)

func newSiteCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "site",
		Short: "Сайты: список, добавление, настройки, запуск",
	}
	cmd.AddCommand(newSiteListCmd())
	return cmd
}

func newSiteListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Все сайты сервера",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l := layout()
			cfg, err := registry.LoadConfig(l)
			if err != nil {
				return err
			}
			slugs, err := registry.ListSites(l)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if len(slugs) == 0 {
				fmt.Fprintln(out, "Сайтов пока нет: sitectl site add <домен>")
				return nil
			}

			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "САЙТ\tТИП\tДОМЕНЫ")
			for _, slug := range slugs {
				s, err := registry.LoadSite(l, cfg, slug)
				if err != nil {
					fmt.Fprintf(w, "%s\t?\tошибка в site.yaml: %s\n", slug, reason(err))
					continue
				}
				kind := string(s.Type)
				if s.Type == registry.TypePHP {
					kind += " " + s.PHP.Version
				}
				fmt.Fprintf(w, "%s\t%s\t%s\n", s.Slug, kind, strings.Join(s.Hosts(), ", "))
			}
			return w.Flush()
		},
	}
}

// reason is the first problem of an error: the wrapped error without the file name, its first line.
func reason(err error) string {
	if inner := errors.Unwrap(err); inner != nil {
		err = inner
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}
