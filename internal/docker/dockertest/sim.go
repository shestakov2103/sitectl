// Package dockertest simulates the docker commands sitectl runs, for unit tests of the app and the command line:
// containers come and go with "compose up/down", networks with "network create/rm". The real behaviour is
// checked by the integration tests.
package dockertest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/shestakov2103/sitectl/internal/run"
)

// Sim is a run.Runner that answers docker commands from an in-memory state.
type Sim struct {
	mu         sync.Mutex
	Containers map[string]*Container
	Networks   map[string]map[string]bool // network -> attached containers
	// Calls are all commands, as "docker ...".
	Calls []string
	// FailRun makes "docker run" (the checks of .config/) fail with this output.
	FailRun string
	// FailUp makes "compose up" fail with this output.
	FailUp string
	// Hook, when set, answers every docker command first; handled false falls through to the simulation.
	// Tests of git and deploys run the real git and scripts here, on the host folders the command mounts.
	Hook func(c run.Cmd) (out string, err error, handled bool)
}

// Container is a simulated container.
type Container struct {
	Status string
	Health string
	Labels map[string]string
}

// New returns an empty simulation.
func New() *Sim {
	return &Sim{Containers: map[string]*Container{}, Networks: map[string]map[string]bool{}}
}

// Add puts a container into the simulation, e.g. one made by hand.
func (s *Sim) Add(name string, c *Container) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Containers[name] = c
}

// Attached reports whether a container is attached to a network.
func (s *Sim) Attached(network, container string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Networks[network][container]
}

// Ran reports whether a command starting with prefix ("docker compose -f /x stop") was run.
func (s *Sim) Ran(prefix string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.Calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func fail(output string) error {
	return &run.Error{Cmd: "docker", Err: fmt.Errorf("exit status 1"), Output: output}
}

func (s *Sim) Run(_ context.Context, c run.Cmd) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls = append(s.Calls, c.String())

	if c.Name != "docker" || len(c.Args) == 0 {
		return "", nil
	}
	a := c.Args
	if s.Hook != nil {
		if out, err, handled := s.Hook(c); handled {
			return out, err
		}
	}

	switch a[0] {
	case "inspect":
		name := a[len(a)-1]
		ct, ok := s.Containers[name]
		if !ok {
			return "", fail("Error: No such container: " + name)
		}
		state := map[string]any{"Status": ct.Status, "StartedAt": "2026-12-01T10:00:00Z"}
		if ct.Health != "" {
			state["Health"] = map[string]string{"Status": ct.Health}
		}
		sj, _ := json.Marshal(state)
		lj, _ := json.Marshal(ct.Labels)
		return string(sj) + "\t" + string(lj) + "\n", nil

	case "compose":
		file, verb := a[2], a[3]
		names, labels, err := composeContainers(file)
		if err != nil {
			return "", fail(err.Error())
		}
		switch verb {
		case "up":
			if s.FailUp != "" {
				return "", fail(s.FailUp)
			}
			for _, n := range names {
				s.Containers[n] = &Container{Status: "running", Health: "healthy", Labels: labels[n]}
			}
		case "down":
			for _, n := range names {
				delete(s.Containers, n)
				for _, members := range s.Networks {
					delete(members, n)
				}
			}
		case "stop":
			for _, n := range names {
				if ct, ok := s.Containers[n]; ok {
					ct.Status = "exited"
				}
			}
		case "restart":
			for _, n := range names {
				if ct, ok := s.Containers[n]; ok {
					ct.Status = "running"
				}
			}
		}
		return "", nil

	case "network":
		switch a[1] {
		case "inspect":
			if _, ok := s.Networks[a[2]]; !ok {
				return "", fail("Error: network " + a[2] + " not found")
			}
		case "create":
			s.Networks[a[len(a)-1]] = map[string]bool{}
		case "rm":
			members, ok := s.Networks[a[2]]
			if !ok {
				return "", fail("Error: No such network: " + a[2])
			}
			if len(members) > 0 {
				return "", fail("Error: network " + a[2] + " has active endpoints")
			}
			delete(s.Networks, a[2])
		case "connect":
			network, container := a[len(a)-2], a[len(a)-1]
			if _, ok := s.Containers[container]; !ok {
				return "", fail("Error: No such container: " + container)
			}
			if s.Networks[network] == nil {
				return "", fail("Error: network " + network + " not found")
			}
			if s.Networks[network][container] {
				return "", fail("Error: endpoint with name " + container + " already exists in network " + network)
			}
			s.Networks[network][container] = true
		case "disconnect":
			network, container := a[len(a)-2], a[len(a)-1]
			if !s.Networks[network][container] {
				return "", fail("Error: container " + container + " is not connected to network " + network)
			}
			delete(s.Networks[network], container)
		}
		return "", nil

	case "rm":
		// docker rm --force <name>: a missing container is an error without --force only
		name := a[len(a)-1]
		if _, ok := s.Containers[name]; !ok && a[1] != "--force" && a[1] != "-f" {
			return "", fail("Error: No such container: " + name)
		}
		delete(s.Containers, name)
		return "", nil

	case "run":
		if s.FailRun != "" {
			return "", fail(s.FailRun)
		}
		return "", nil
	}
	return "", nil
}

// composeContainers reads the container names and labels of a compose file.
func composeContainers(file string) ([]string, map[string]map[string]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	var f struct {
		Services map[string]struct {
			ContainerName string            `yaml:"container_name"`
			Labels        map[string]string `yaml:"labels"`
		}
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, nil, err
	}
	var names []string
	labels := map[string]map[string]string{}
	for _, svc := range f.Services {
		names = append(names, svc.ContainerName)
		labels[svc.ContainerName] = svc.Labels
	}
	return names, labels, nil
}

// SetHook sets Hook safely while commands may run (the menu reads the simulation from its own goroutines).
func (s *Sim) SetHook(h func(c run.Cmd) (string, error, bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Hook = h
}
