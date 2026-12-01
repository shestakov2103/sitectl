package cli

import "github.com/shestakov2103/sitectl/internal/view"

func humanBytes(n int64) string     { return view.Bytes(n) }
func stateName(state string) string { return view.State(state) }

var (
	printServer    = view.Server
	printSiteInfo  = view.SiteInfo
	printCron      = view.Cron
	printGitStatus = view.GitStatus
	since          = view.Since
)
