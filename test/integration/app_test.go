//go:build integration

package integration

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/naming"
)

const nodeImage = "node:22-alpine"

// An app site runs any image that serves HTTP, here Node, with the same limits as a PHP site.
func TestAppSite(t *testing.T) {
	t.Parallel()
	server := `require("http").createServer((req, res) => {
	res.end("node uid=" + process.getuid() + " cwd=" + process.cwd() + " home=" + process.env.HOME + " url=" + req.url);
}).listen(3000);`

	s := newSite(t, siteOptions{
		yaml:  "type: app\napp: {image: '" + nodeImage + "', command: [node, server.js], port: 3000}\n",
		files: map[string]string{"server.js": server},
	})
	if err := s.up(); err != nil {
		t.Fatal(err)
	}

	// node:alpine has no curl: ask from another container on the network of the site
	var out string
	eventually(t, 60*time.Second, func() string {
		out, _ = docker("run", "--rm", "--network", naming.Network(s.slug), "--entrypoint", "curl",
			s.cfg.StaticImage(), "-s", "--max-time", "3", "http://"+s.slug+":3000/hello")
		if strings.Contains(out, "node ") {
			return ""
		}
		return "the app does not answer: " + short(out) + "\n" + s.logs()
	})

	want := "node uid=" + strconv.Itoa(os.Getuid()) + " cwd=/app home=/home/site url=/hello"
	if out != want {
		t.Errorf("app: %q, want %q", out, want)
	}

	status := s.mustExec("cat", "/proc/1/status")
	if !strings.Contains(status, "CapEff:\t0000000000000000") || !strings.Contains(status, "NoNewPrivs:\t1") {
		t.Error("the app container has privileges")
	}
}
