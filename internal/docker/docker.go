// Package docker drives Docker through its command line: docker compose for the containers of sites and of the
// server stack, docker network for the networks of sites. The docker CLI comes with Docker Engine, so sitectl
// needs nothing else and every action can be repeated by hand.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/shestakov2103/sitectl/internal/run"
)

// Client runs docker commands.
type Client struct {
	R run.Runner
}

// New returns a client that runs docker on this machine.
func New() *Client {
	return &Client{R: run.Exec{}}
}

func (c *Client) docker(ctx context.Context, args ...string) (string, error) {
	return c.R.Run(ctx, run.Cmd{Name: "docker", Args: args})
}

// ComposeUp creates or updates the containers of a compose file and starts them. Unchanged containers are kept.
func (c *Client) ComposeUp(ctx context.Context, file string) error {
	_, err := c.docker(ctx, "compose", "-f", file, "up", "-d", "--remove-orphans", "--quiet-pull")
	return err
}

// ComposeDown stops and removes the containers of a compose file; volumes are kept.
func (c *Client) ComposeDown(ctx context.Context, file string) error {
	_, err := c.docker(ctx, "compose", "-f", file, "down", "--remove-orphans", "--timeout", "20")
	return err
}

// ComposeStop stops the containers of a compose file and keeps them.
func (c *Client) ComposeStop(ctx context.Context, file string) error {
	_, err := c.docker(ctx, "compose", "-f", file, "stop", "--timeout", "20")
	return err
}

// ComposeRestart restarts the containers of a compose file.
func (c *Client) ComposeRestart(ctx context.Context, file string) error {
	_, err := c.docker(ctx, "compose", "-f", file, "restart", "--timeout", "20")
	return err
}

// State is what sitectl needs to know about a container.
type State struct {
	Exists  bool
	Status  string // created, running, restarting, exited, ...
	Health  string // healthy, unhealthy, starting, "" without a health check
	Started time.Time
	Labels  map[string]string
}

// Running reports whether the container runs.
func (s State) Running() bool { return s.Status == "running" }

// Inspect returns the state of a container; a missing container is a State with Exists false, not an error.
func (c *Client) Inspect(ctx context.Context, name string) (State, error) {
	out, err := c.docker(ctx, "inspect", "--type", "container", "-f", "{{json .State}}\t{{json .Config.Labels}}", name)
	if err != nil {
		if notFound(err) {
			return State{}, nil
		}
		return State{}, err
	}

	stateJSON, labelsJSON, _ := strings.Cut(strings.TrimSpace(out), "\t")
	var st struct {
		Status    string
		StartedAt time.Time
		Health    *struct{ Status string }
	}
	if err := json.Unmarshal([]byte(stateJSON), &st); err != nil {
		return State{}, fmt.Errorf("docker inspect %s: %w", name, err)
	}

	s := State{Exists: true, Status: st.Status, Started: st.StartedAt}
	if st.Health != nil {
		s.Health = st.Health.Status
	}
	if labelsJSON != "" && labelsJSON != "null" {
		if err := json.Unmarshal([]byte(labelsJSON), &s.Labels); err != nil {
			return State{}, fmt.Errorf("docker inspect %s: %w", name, err)
		}
	}
	return s, nil
}

// WaitReady waits until a container runs and, if it has a health check, is healthy.
func (c *Client) WaitReady(ctx context.Context, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last State
	for {
		s, err := c.Inspect(ctx, name)
		if err != nil {
			return err
		}
		last = s
		if s.Running() && (s.Health == "" || s.Health == "healthy") {
			return nil
		}
		if s.Exists && s.Status == "exited" {
			return fmt.Errorf("контейнер %s остановился сразу после запуска (sitectl logs)", name)
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}

	state := last.Status
	if last.Health != "" {
		state += ", " + last.Health
	}
	if !last.Exists {
		state = "нет контейнера"
	}
	return fmt.Errorf("контейнер %s не готов за %s: %s", name, timeout, state)
}

// NetworkEnsure creates a network if there is none with that name.
func (c *Client) NetworkEnsure(ctx context.Context, name string) error {
	if _, err := c.docker(ctx, "network", "inspect", name); err == nil {
		return nil
	} else if !notFound(err) {
		return err
	}
	_, err := c.docker(ctx, "network", "create", "--label", "sitectl=1", name)
	return err
}

// NetworkRemove removes a network; a missing one is fine.
func (c *Client) NetworkRemove(ctx context.Context, name string) error {
	_, err := c.docker(ctx, "network", "rm", name)
	if err != nil && notFound(err) {
		return nil
	}
	return err
}

// NetworkConnect attaches a container to a network, with optional aliases; an existing attachment is fine.
func (c *Client) NetworkConnect(ctx context.Context, network, container string, aliases ...string) error {
	args := []string{"network", "connect"}
	for _, a := range aliases {
		args = append(args, "--alias", a)
	}
	args = append(args, network, container)

	_, err := c.docker(ctx, args...)
	if err != nil && strings.Contains(run.Output(err), "already exists") {
		return nil
	}
	return err
}

// NetworkDisconnect detaches a container from a network; a missing attachment is fine.
func (c *Client) NetworkDisconnect(ctx context.Context, network, container string) error {
	_, err := c.docker(ctx, "network", "disconnect", "--force", network, container)
	if err != nil && (notFound(err) || strings.Contains(run.Output(err), "is not connected")) {
		return nil
	}
	return err
}

// Run runs "docker <args>" and returns its output, for one-off containers (checks of a configuration).
func (c *Client) Run(ctx context.Context, args ...string) (string, error) {
	return c.docker(ctx, args...)
}

func notFound(err error) bool {
	out := strings.ToLower(run.Output(err))
	return strings.Contains(out, "no such") || strings.Contains(out, "not found")
}

// Stream runs "docker <args>" with its standard output going to w as it comes (long scripts).
func (c *Client) Stream(ctx context.Context, w io.Writer, args ...string) error {
	_, err := c.R.Run(ctx, run.Cmd{Name: "docker", Args: args, Stdout: w})
	return err
}

// Logs writes the log of a container to w, stdout and stderr together, each line with its time.
func (c *Client) Logs(ctx context.Context, w io.Writer, name string, tail int, since string, follow bool) error {
	args := []string{"logs", "--timestamps", "--tail", strconv.Itoa(tail)}
	if since != "" {
		args = append(args, "--since", since)
	}
	if follow {
		args = append(args, "--follow")
	}
	args = append(args, name)
	_, err := c.R.Run(ctx, run.Cmd{Name: "docker", Args: args, Stdout: w, Stderr: w})
	if err != nil && ctx.Err() != nil {
		return nil // stopped by the user (Ctrl+C on -f)
	}
	return err
}

// Stat is the use of resources by a running container.
type Stat struct {
	CPU      float64 // percent of one CPU
	MemUsed  int64   // bytes
	MemLimit int64   // bytes
}

// Stats returns the current use of resources of running containers; stopped ones are missing from the map.
func (c *Client) Stats(ctx context.Context, names ...string) (map[string]Stat, error) {
	if len(names) == 0 {
		return map[string]Stat{}, nil
	}
	args := append([]string{"stats", "--no-stream", "--format", "{{json .}}"}, names...)
	out, err := c.docker(ctx, args...)
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, err
	}
	stats := map[string]Stat{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var row struct{ Name, CPUPerc, MemUsage string }
		if json.Unmarshal([]byte(line), &row) != nil || row.Name == "" {
			continue
		}
		used, limit, _ := strings.Cut(row.MemUsage, "/")
		cpu, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(row.CPUPerc), "%"), 64)
		stats[row.Name] = Stat{CPU: cpu, MemUsed: ParseSize(used), MemLimit: ParseSize(limit)}
	}
	return stats, nil
}

// ParseSize reads sizes as docker prints them: "21.3MiB", "1GiB", "512kB", "0B".
func ParseSize(s string) int64 {
	s = strings.TrimSpace(s)
	units := []struct {
		suffix string
		mult   float64
	}{
		{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}, {"TiB", 1 << 40},
		{"kB", 1e3}, {"KB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"TB", 1e12}, {"B", 1},
	}
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, u.suffix)), 64)
			if err != nil {
				return 0
			}
			return int64(v * u.mult)
		}
	}
	return 0
}
