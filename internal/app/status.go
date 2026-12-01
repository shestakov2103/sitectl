package app

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/docker"
	"github.com/shestakov2103/sitectl/internal/logs"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
	"github.com/shestakov2103/sitectl/internal/system"
)

// LogOptions say which part of the log of a site to show.
type LogOptions struct {
	Tail   int    // last lines of the container log, before filtering
	Since  string // "1h", "2026-12-01": passed to docker logs
	Follow bool
	Filter logs.Filter
}

// Logs writes the log of a site to w: requests, PHP errors, cron, mail, filtered and readable.
func (a *App) Logs(ctx context.Context, slug string, opt LogOptions, w io.Writer) error {
	ctx = ctxOrBackground(ctx)
	if _, _, err := a.loadSite(slug); err != nil {
		return err
	}
	st, err := a.Docker.Inspect(ctx, slug)
	if err != nil {
		return err
	}
	if !st.Exists {
		return errors.New("у сайта " + slug + " нет контейнера: sitectl site apply " + slug)
	}
	if opt.Tail <= 0 {
		opt.Tail = 200
		if len(opt.Filter.Kinds) > 0 || opt.Filter.Grep != "" {
			opt.Tail = 5000 // the filter keeps a part of them
		}
	}
	lw := logs.NewWriter(w, opt.Filter)
	err = a.Docker.Logs(ctx, lw, slug, opt.Tail, opt.Since, opt.Follow)
	if cerr := lw.Close(); err == nil {
		err = cerr
	}
	return err
}

// Cert is the certificate of one domain.
type Cert struct {
	Domain   string
	NotAfter time.Time // zero: none
	Problem  string    // why there is none, from the log of Traefik
}

// SiteInfo is the state of one site for site show and the TUI card.
type SiteInfo struct {
	Status    SiteStatus
	Started   time.Time
	Stat      *docker.Stat // nil when the container does not run
	FilesSize int64        // www/, bytes; -1 when unknown
	Databases []DBSize
	Certs     []Cert
	Mail      string
	MailWorks bool
	Git       *GitStatus
}

// DBSize is a database of a site and its size.
type DBSize struct {
	Name  string
	Bytes int64
}

// SiteInfo collects the state of a site: container, resources, files, databases, certificates, mail, git.
// Parts that can not be read are left empty, the rest is still shown.
func (a *App) SiteInfo(ctx context.Context, slug string) (SiteInfo, error) {
	ctx = ctxOrBackground(ctx)
	cfg, s, err := a.loadSite(slug)
	if err != nil {
		return SiteInfo{}, err
	}
	info := SiteInfo{FilesSize: -1}
	cs, err := a.Docker.Inspect(ctx, slug)
	if err != nil {
		return info, err
	}
	info.Status = SiteStatus{Slug: slug, Site: s, State: containerState(cs.Exists, cs.Status, cs.Health)}
	if cs.Running() {
		info.Started = cs.Started
		if stats, err := a.Docker.Stats(ctx, slug); err == nil {
			if st, ok := stats[slug]; ok {
				info.Stat = &st
			}
		}
	}
	if size, err := dirSize(a.Layout.WWWDir(slug)); err == nil {
		info.FilesSize = size
	}
	if len(s.Database.Names) > 0 {
		if sizes, err := a.mysql(cfg).Sizes(ctx, s.Database.Names); err == nil {
			for _, sz := range sizes {
				info.Databases = append(info.Databases, DBSize{Name: sz.Name, Bytes: sz.Bytes})
			}
		}
	}
	info.Certs = a.certificates(ctx, cfg, s.Hosts())
	info.Mail, info.MailWorks, _ = a.MailState(slug)
	if s.Git != nil {
		if gs, err := a.GitState(ctx, slug); err == nil {
			info.Git = &gs
		}
	}
	return info, nil
}

// certificates reads the certificates Traefik keeps in acme.json; for a domain without one, the last ACME error
// of Traefik about it is the reason.
func (a *App) certificates(ctx context.Context, cfg *registry.Config, hosts []string) []Cert {
	have := map[string]time.Time{}
	if data, err := os.ReadFile(a.Layout.ACMEFile()); err == nil {
		have = parseACME(data)
	}
	var out []Cert
	var missing []string
	for _, h := range hosts {
		c := Cert{Domain: h, NotAfter: have[h]}
		if c.NotAfter.IsZero() {
			missing = append(missing, h)
		}
		out = append(out, c)
	}
	if len(missing) == 0 {
		return out
	}
	var buf strings.Builder
	_ = a.Docker.Logs(ctx, &buf, cfg.Stack.Traefik, 2000, "72h", false)
	problems := acmeProblems(buf.String())
	for i := range out {
		if out[i].NotAfter.IsZero() {
			out[i].Problem = problems[out[i].Domain]
		}
	}
	return out
}

// parseACME returns the expiry of each domain of the certificates in acme.json of Traefik.
func parseACME(data []byte) map[string]time.Time {
	var resolvers map[string]struct {
		Certificates []struct {
			Domain struct {
				Main string   `json:"main"`
				SANs []string `json:"sans"`
			} `json:"domain"`
			Certificate string `json:"certificate"`
		}
	}
	out := map[string]time.Time{}
	if json.Unmarshal(data, &resolvers) != nil {
		return out
	}
	for _, r := range resolvers {
		for _, c := range r.Certificates {
			raw, err := base64.StdEncoding.DecodeString(c.Certificate)
			if err != nil {
				continue
			}
			block, _ := pem.Decode(raw)
			if block == nil {
				continue
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				continue
			}
			for _, d := range append([]string{c.Domain.Main}, c.Domain.SANs...) {
				if d != "" && cert.NotAfter.After(out[d]) {
					out[d] = cert.NotAfter
				}
			}
		}
	}
	return out
}

// acmeProblems reads the JSON log of Traefik and keeps, for each domain, the last reason a certificate failed.
func acmeProblems(log string) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(log))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '{'); i > 0 {
			line = line[i:] // docker logs --timestamps
		}
		var e struct {
			Level   string   `json:"level"`
			Error   string   `json:"error"`
			Message string   `json:"message"`
			Domains []string `json:"domains"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Error == "" || len(e.Domains) == 0 {
			continue
		}
		for _, d := range e.Domains {
			out[d] = shortACMEError(e.Error)
		}
	}
	return out
}

// shortACMEError keeps the useful end of an error of Let's Encrypt: the long chains repeat the domain list.
func shortACMEError(s string) string {
	for _, marker := range []string{"acme: error: ", "error: "} {
		if i := strings.LastIndex(s, marker); i >= 0 {
			s = s[i+len(marker):]
			break
		}
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func dirSize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a folder the walk can not read is left out
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, err
}

// ServerInfo is the state of the server for sitectl status.
type ServerInfo struct {
	Host            *system.HostStats // nil when it can not be read (not Linux)
	Docker          string            // version of the engine
	Traefik, MySQL  string            // state of the containers
	Banned          int               // addresses fail2ban blocks for SSH; -1 unknown
	SecurityUpdates int               // -1 unknown
	Sites           []SiteStatus
	Stats           map[string]docker.Stat
}

// ServerInfo collects the state of the server and of all sites. host says whether this machine is the server
// (fail2ban, apt and /proc are read only then).
func (a *App) ServerInfo(ctx context.Context, host bool) (ServerInfo, error) {
	ctx = ctxOrBackground(ctx)
	cfg, err := a.Config()
	if err != nil {
		return ServerInfo{}, err
	}
	info := ServerInfo{Banned: -1, SecurityUpdates: -1}
	if v, err := a.Docker.Run(ctx, "version", "--format", "{{.Server.Version}}"); err == nil {
		info.Docker = strings.TrimSpace(v)
	}
	for name, dst := range map[string]*string{cfg.Stack.Traefik: &info.Traefik, cfg.Stack.MySQL: &info.MySQL} {
		cs, err := a.Docker.Inspect(ctx, name)
		if err != nil {
			return info, err
		}
		*dst = containerState(cs.Exists, cs.Status, cs.Health)
	}
	if info.Sites, err = a.Status(ctx); err != nil {
		return info, err
	}
	var names []string
	for _, s := range info.Sites {
		if s.State == "running" || s.State == "starting" || s.State == "unhealthy" {
			names = append(names, s.Slug)
		}
	}
	info.Stats, _ = a.Docker.Stats(ctx, names...)

	if host && runtime.GOOS == "linux" {
		if st, err := system.ReadHostStats("/proc", a.Layout.SitesDir); err == nil {
			info.Host = &st
		}
		r := a.sys()
		if n, err := system.Banned(ctx, r); err == nil {
			info.Banned = n
		}
		if n, err := system.SecurityUpdates(ctx, r); err == nil {
			info.SecurityUpdates = n
		}
	}
	return info, nil
}

func (a *App) sys() run.Runner {
	if a.Sys != nil {
		return a.Sys
	}
	return run.Exec{}
}
