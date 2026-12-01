package docker

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shestakov2103/sitectl/internal/run"
)

var ctx = context.Background()

func TestComposeCommands(t *testing.T) {
	f := &run.Fake{}
	c := &Client{R: f}

	_ = c.ComposeUp(ctx, "/srv/sites/stim/compose.yaml")
	_ = c.ComposeDown(ctx, "/srv/sites/stim/compose.yaml")
	_ = c.ComposeStop(ctx, "/srv/sites/stim/compose.yaml")
	_ = c.ComposeRestart(ctx, "/srv/sites/stim/compose.yaml")

	want := []string{
		"docker compose -f /srv/sites/stim/compose.yaml up -d --remove-orphans --quiet-pull",
		"docker compose -f /srv/sites/stim/compose.yaml down --remove-orphans --timeout 20",
		"docker compose -f /srv/sites/stim/compose.yaml stop --timeout 20",
		"docker compose -f /srv/sites/stim/compose.yaml restart --timeout 20",
	}
	if strings.Join(f.Calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s", strings.Join(f.Calls, "\n"))
	}
}

func TestInspect(t *testing.T) {
	f := (&run.Fake{}).On("docker inspect", `{"Status":"running","StartedAt":"2026-12-01T10:00:00Z","Health":{"Status":"healthy"}}`+"\t"+`{"sitectl.site":"stim"}`+"\n", nil)
	s, err := (&Client{R: f}).Inspect(ctx, "stim")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Exists || !s.Running() || s.Health != "healthy" || s.Labels["sitectl.site"] != "stim" || s.Started.Year() != 2026 {
		t.Errorf("state %+v", s)
	}

	f = (&run.Fake{}).On("docker inspect", `{"Status":"exited","StartedAt":"0001-01-01T00:00:00Z","Health":null}`+"\tnull\n", nil)
	s, err = (&Client{R: f}).Inspect(ctx, "stim")
	if err != nil || s.Running() || s.Health != "" || s.Labels != nil {
		t.Errorf("exited: %+v, %v", s, err)
	}
}

func TestInspectMissing(t *testing.T) {
	f := (&run.Fake{}).Fail("docker inspect", "Error: No such container: stim")
	s, err := (&Client{R: f}).Inspect(ctx, "stim")
	if err != nil || s.Exists {
		t.Errorf("a missing container is not an error: %+v, %v", s, err)
	}

	f = (&run.Fake{}).Fail("docker inspect", "Cannot connect to the Docker daemon")
	if _, err := (&Client{R: f}).Inspect(ctx, "stim"); err == nil {
		t.Error("a broken docker must be an error")
	}
}

func TestWaitReady(t *testing.T) {
	healthy := `{"Status":"running","Health":{"Status":"healthy"}}` + "\tnull"
	if err := (&Client{R: (&run.Fake{}).On("docker inspect", healthy, nil)}).WaitReady(ctx, "stim", time.Second); err != nil {
		t.Errorf("healthy: %v", err)
	}

	noHealth := `{"Status":"running","Health":null}` + "\tnull"
	if err := (&Client{R: (&run.Fake{}).On("docker inspect", noHealth, nil)}).WaitReady(ctx, "stim", time.Second); err != nil {
		t.Errorf("running without a health check: %v", err)
	}

	exited := `{"Status":"exited","Health":null}` + "\tnull"
	err := (&Client{R: (&run.Fake{}).On("docker inspect", exited, nil)}).WaitReady(ctx, "stim", time.Second)
	if err == nil || !strings.Contains(err.Error(), "остановился") {
		t.Errorf("exited: %v", err)
	}

	starting := `{"Status":"running","Health":{"Status":"unhealthy"}}` + "\tnull"
	err = (&Client{R: (&run.Fake{}).On("docker inspect", starting, nil)}).WaitReady(ctx, "stim", time.Second)
	if err == nil || !strings.Contains(err.Error(), "unhealthy") {
		t.Errorf("unhealthy: %v", err)
	}
}

func TestNetworks(t *testing.T) {
	f := (&run.Fake{}).Fail("docker network inspect", "Error: network sitectl-stim not found")
	c := &Client{R: f}
	if err := c.NetworkEnsure(ctx, "sitectl-stim"); err != nil {
		t.Fatal(err)
	}
	if !f.Ran("docker network create --label sitectl=1 sitectl-stim") {
		t.Errorf("network not created: %v", f.Calls)
	}

	f = &run.Fake{}
	if err := (&Client{R: f}).NetworkEnsure(ctx, "sitectl-stim"); err != nil || f.Ran("docker network create") {
		t.Errorf("an existing network must be kept: %v %v", err, f.Calls)
	}

	f = (&run.Fake{}).Fail("docker network connect", "Error response from daemon: endpoint with name traefik already exists in network sitectl-stim")
	if err := (&Client{R: f}).NetworkConnect(ctx, "sitectl-stim", "traefik"); err != nil {
		t.Errorf("a second connect is fine: %v", err)
	}

	f = &run.Fake{}
	_ = (&Client{R: f}).NetworkConnect(ctx, "sitectl-stim", "mysql", "mysql")
	if !f.Ran("docker network connect --alias mysql sitectl-stim mysql") {
		t.Errorf("alias: %v", f.Calls)
	}

	f = (&run.Fake{}).Fail("docker network disconnect", "Error: container traefik is not connected to network sitectl-stim")
	if err := (&Client{R: f}).NetworkDisconnect(ctx, "sitectl-stim", "traefik"); err != nil {
		t.Errorf("disconnect of a missing attachment is fine: %v", err)
	}

	f = (&run.Fake{}).Fail("docker network rm", "Error: No such network: sitectl-stim")
	if err := (&Client{R: f}).NetworkRemove(ctx, "sitectl-stim"); err != nil {
		t.Errorf("removing a missing network is fine: %v", err)
	}
	f = (&run.Fake{}).Fail("docker network rm", "Error: network has active endpoints")
	if err := (&Client{R: f}).NetworkRemove(ctx, "sitectl-stim"); err == nil {
		t.Error("a network in use must be an error")
	}
}
