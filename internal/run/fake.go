package run

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Fake records commands and answers them from rules, for tests. A command without a matching rule succeeds with
// empty output.
type Fake struct {
	mu    sync.Mutex
	rules []fakeRule
	// Calls are the commands run so far, as "name arg1 arg2".
	Calls []string
	// Stdin keeps what was written to the standard input of each call, by index of Calls.
	Stdin map[int]string
}

type fakeRule struct {
	prefix string
	out    string
	err    error
}

// On answers commands that start with prefix ("docker network inspect") with out and err.
// Later rules win over earlier ones.
func (f *Fake) On(prefix, out string, err error) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rules = append(f.rules, fakeRule{prefix: prefix, out: out, err: err})
	return f
}

// Fail answers commands that start with prefix with an error carrying output, as a real failed command does.
func (f *Fake) Fail(prefix, output string) *Fake {
	return f.On(prefix, "", &Error{Cmd: prefix, Err: fmt.Errorf("exit status 1"), Output: output})
}

func (f *Fake) Run(_ context.Context, c Cmd) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	line := c.String()
	f.Calls = append(f.Calls, line)
	if c.Stdin != nil {
		data, _ := io.ReadAll(c.Stdin)
		if f.Stdin == nil {
			f.Stdin = map[int]string{}
		}
		f.Stdin[len(f.Calls)-1] = string(data)
	}

	for i := len(f.rules) - 1; i >= 0; i-- {
		if strings.HasPrefix(line, f.rules[i].prefix) {
			if c.Stdout != nil {
				_, _ = io.WriteString(c.Stdout, f.rules[i].out)
				return "", f.rules[i].err
			}
			return f.rules[i].out, f.rules[i].err
		}
	}
	return "", nil
}

// Ran reports whether a command starting with prefix was run.
func (f *Fake) Ran(prefix string) bool {
	return f.Index(prefix) >= 0
}

// Index is the position of the first command starting with prefix, or -1.
func (f *Fake) Index(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, c := range f.Calls {
		if strings.HasPrefix(c, prefix) {
			return i
		}
	}
	return -1
}
