// Package cli is the command line of sitectl (cobra). Commands only parse arguments and print results; the work is
// done by the app layer, which the TUI calls too.
package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// env SITECTL_ROOT puts every sitectl folder under another root, for local experiments: SITECTL_ROOT=/tmp/srv.
const rootEnv = "SITECTL_ROOT"

// Execute runs the command line and returns the exit code.
func Execute(version string) int {
	root := newRoot(version)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Ошибка:", err)
		return 1
	}
	return 0
}

func newRoot(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "sitectl",
		Short:         "Сайты на своём сервере: Docker, Traefik, MySQL, SFTP, git",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate("sitectl {{.Version}}\n")
	root.CompletionOptions.HiddenDefaultCmd = true

	root.AddCommand(
		newVersionCmd(version),
		newInitCmd(),
		newSiteCmd(),
		newDBCmd(),
		newDebugCmd(),
	)
	return root
}

func newVersionCmd(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Версия sitectl",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintln(cmd.OutOrStdout(), "sitectl", version)
		},
	}
}

// layout is the layout of the server, or of SITECTL_ROOT when it is set.
func layout() registry.Layout {
	if root := os.Getenv(rootEnv); root != "" {
		return registry.LayoutAt(root)
	}
	return registry.DefaultLayout()
}
