package app

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/logs"
	"github.com/shestakov2103/sitectl/internal/mysql"
	"github.com/shestakov2103/sitectl/internal/registry"
	"github.com/shestakov2103/sitectl/internal/run"
)

// certPEM is a self-signed certificate for the hosts, valid until notAfter.
func certPEM(t *testing.T, notAfter time.Time, hosts ...string) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: hosts[0]}, DNSNames: hosts,
		NotBefore: notAfter.Add(-90 * 24 * time.Hour), NotAfter: notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestParseACME(t *testing.T) {
	until := time.Date(2027, 2, 28, 12, 0, 0, 0, time.UTC)
	acme := map[string]any{"le": map[string]any{
		"Account": map[string]any{"Email": "a@b.ru"},
		"Certificates": []any{
			map[string]any{"domain": map[string]any{"main": "stim.ru", "sans": []string{"www.stim.ru"}},
				"certificate": certPEM(t, until, "stim.ru", "www.stim.ru"), "key": "x", "Store": "default"},
			map[string]any{"domain": map[string]any{"main": "broken.ru"}, "certificate": "not base64!"},
		},
	}}
	data, _ := json.Marshal(acme)
	got := parseACME(data)
	if !got["stim.ru"].Equal(until) || !got["www.stim.ru"].Equal(until) || !got["broken.ru"].IsZero() {
		t.Errorf("%v", got)
	}
	if len(parseACME([]byte("{}"))) != 0 || len(parseACME([]byte("garbage"))) != 0 {
		t.Error("empty or broken acme.json must give nothing")
	}
}

func TestACMEProblems(t *testing.T) {
	log := `2026-12-01T10:00:00.000Z {"level":"error","providerName":"le.acme","routerName":"stim-0@docker","rule":"Host(` + "`stim.ru`" + `)","ACME CA":"https://acme-v02.api.letsencrypt.org/directory","error":"unable to generate a certificate for the domains [stim.ru]: error: one or more domains had a problem:\n[stim.ru] invalid authorization: acme: error: 400 :: urn:ietf:params:acme:error:dns :: DNS problem: NXDOMAIN looking up A for stim.ru","domains":["stim.ru"],"time":"2026-12-01T10:00:00Z","message":"Unable to obtain ACME certificate for domains"}
2026-12-01T10:00:01.000Z {"level":"warn","message":"something else"}
not json at all`
	got := acmeProblems(log)
	if !strings.Contains(got["stim.ru"], "NXDOMAIN") || strings.Contains(got["stim.ru"], "unable to generate") {
		t.Errorf("reason: %q", got["stim.ru"])
	}
	if len(got) != 1 {
		t.Errorf("%v", got)
	}
}

func TestSiteInfo(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	f.app.MySQL = &sizesOnly{sizes: []mysql.Size{{Name: "stim__main", Bytes: 84 << 20}}}
	s, _ := registry.LoadSite(f.app.Layout, f.cfg, "stim")
	s.Database.Names = []string{"stim__main"}
	if err := registry.SaveSite(f.app.Layout, f.cfg, s); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(f.app.Layout.WWWDir("stim") + "/index.html") // the page of a new site: the site has its own files
	if err := os.WriteFile(f.app.Layout.WWWDir("stim")+"/index.php", []byte("<?php echo 1;"), 0o644); err != nil {
		t.Fatal(err)
	}
	until := time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)
	acme, _ := json.Marshal(map[string]any{"le": map[string]any{"Certificates": []any{
		map[string]any{"domain": map[string]any{"main": "stim.ru"}, "certificate": certPEM(t, until, "stim.ru")},
	}}})
	if err := os.WriteFile(f.app.Layout.ACMEFile(), acme, 0o600); err != nil {
		t.Fatal(err)
	}
	f.sim.Hook = func(c run.Cmd) (string, error, bool) {
		switch c.Args[0] {
		case "stats":
			return `{"Name":"stim","CPUPerc":"1.25%","MemUsage":"210MiB / 1GiB"}` + "\n", nil, true
		case "logs":
			_, _ = io.WriteString(c.Stdout, `2026-12-01T10:00:00Z {"level":"error","error":"acme: error: 400 :: DNS problem: NXDOMAIN","domains":["www.stim.ru"]}`+"\n")
			return "", nil, true
		}
		return "", nil, false
	}

	info, err := f.app.SiteInfo(ctx, "stim")
	if err != nil {
		t.Fatal(err)
	}
	if info.Status.State != "running" || info.Stat == nil || info.Stat.MemUsed != 210<<20 || info.Stat.MemLimit != 1<<30 ||
		info.Stat.CPU != 1.25 {
		t.Errorf("container: %+v %+v", info.Status, info.Stat)
	}
	if info.FilesSize != int64(len("<?php echo 1;")) {
		t.Errorf("files: %d", info.FilesSize)
	}
	if len(info.Certs) != 2 || !info.Certs[0].NotAfter.Equal(until) || info.Certs[1].Domain != "www.stim.ru" ||
		!strings.Contains(info.Certs[1].Problem, "NXDOMAIN") {
		t.Errorf("certs: %+v", info.Certs)
	}
	if len(info.Databases) != 1 || info.Databases[0].Bytes != 84<<20 {
		t.Errorf("databases: %+v", info.Databases)
	}
	if !strings.Contains(info.Mail, "не настроен") || info.MailWorks {
		t.Errorf("mail: %s", info.Mail)
	}
}

// sizesOnly is a MySQL that only answers sizes.
type sizesOnly struct {
	MySQL
	sizes []mysql.Size
}

func (s *sizesOnly) Sizes(_ context.Context, _ []string) ([]mysql.Size, error) { return s.sizes, nil }

func TestLogs(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	var args []string
	f.sim.Hook = func(c run.Cmd) (string, error, bool) {
		if c.Args[0] != "logs" {
			return "", nil, false
		}
		args = c.Args
		if c.Stdout != c.Stderr {
			t.Error("stdout and stderr of docker logs must go to the same writer")
		}
		_, _ = io.WriteString(c.Stdout,
			`2026-12-01T10:00:00Z {"level":"info","ts":1,"logger":"http.log.access.log0","request":{"method":"GET","host":"stim.ru","uri":"/"},"status":200,"duration":0.01}`+"\n"+
				`2026-12-01T10:00:01Z {"level":"warn","ts":2,"logger":"http.handlers.php","msg":"PHP Warning:  oops"}`+"\n")
		return "", nil, true
	}

	var out bytes.Buffer
	err := f.app.Logs(ctx, "stim", LogOptions{Since: "1h", Follow: true,
		Filter: logs.Filter{Kinds: []logs.Kind{logs.Error}, Loc: time.UTC}}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(args, " ") != "logs --timestamps --tail 5000 --since 1h --follow stim" {
		t.Errorf("args: %v", args)
	}
	if out.String() != "1970-01-01 00:00:02  PHP Warning:  oops\n" && !strings.HasSuffix(out.String(), "PHP Warning:  oops\n") {
		t.Errorf("out: %q", out.String())
	}
	if strings.Contains(out.String(), "GET") {
		t.Error("the error filter let a request through")
	}

	if err := f.app.Logs(ctx, "none", LogOptions{}, &out); err == nil {
		t.Error("logs of a missing site")
	}
}

func TestShellArgv(t *testing.T) {
	f := newFixture(t, true)
	f.add(t, AddOptions{Domain: "stim.ru", Slug: "stim"})
	t.Setenv("TERM", "xterm-256color")

	argv, err := f.app.ShellArgv(ctx, "stim", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(argv, " ")
	if !strings.HasPrefix(got, "docker exec -i -t -u 1001:1001 -w /app -e HOME=/home/site -e TERM=xterm-256color stim sh -c") {
		t.Errorf("shell: %s", got)
	}
	argv, _ = f.app.ShellArgv(ctx, "stim", []string{"composer", "install", "--no-dev"}, false)
	if got := strings.Join(argv, " "); !strings.HasSuffix(got, "stim composer install --no-dev") || strings.Contains(got, " -t ") {
		t.Errorf("command: %s", got)
	}
	f.journalHas(t, "shell: stim composer install --no-dev")

	if err := f.app.Stop(ctx, "stim"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.ShellArgv(ctx, "stim", nil, false); err == nil || !strings.Contains(err.Error(), "не запущен") {
		t.Errorf("stopped site: %v", err)
	}
}
