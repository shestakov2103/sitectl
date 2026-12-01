package run

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestExec(t *testing.T) {
	out, err := Exec{}.Run(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "echo out; echo $X"}, Env: []string{"X=env"}})
	if err != nil || out != "out\nenv\n" {
		t.Errorf("success: %q %v", out, err)
	}

	out, err = Exec{}.Run(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "cat"}, Stdin: strings.NewReader("in")})
	if err != nil || out != "in" {
		t.Errorf("stdin: %q %v", out, err)
	}

	_, err = Exec{}.Run(context.Background(), Cmd{Name: "sh", Args: []string{"-c", "echo reason >&2; exit 3"}})
	var e *Error
	if !errors.As(err, &e) || ExitCode(err) != 3 || !strings.Contains(Output(err), "reason") {
		t.Fatalf("failure: %v", err)
	}
	if !strings.Contains(err.Error(), "sh -c") || !strings.Contains(err.Error(), "reason") {
		t.Errorf("the error must name the command and show its output: %v", err)
	}

	if _, err := (Exec{}).Run(context.Background(), Cmd{Name: "sitectl-no-such-command"}); err == nil || ExitCode(err) != -1 {
		t.Errorf("missing command: %v", err)
	}
	if Output(errors.New("plain")) != "" {
		t.Error("Output of a plain error")
	}
}

func TestFake(t *testing.T) {
	f := (&Fake{}).On("docker", "any", nil).On("docker inspect", "specific", nil).Fail("docker rm", "No such container")

	if out, _ := f.Run(context.Background(), Cmd{Name: "docker", Args: []string{"inspect", "x"}}); out != "specific" {
		t.Errorf("the later, more specific rule wins: %q", out)
	}
	if out, _ := f.Run(context.Background(), Cmd{Name: "docker", Args: []string{"ps"}}); out != "any" {
		t.Errorf("general rule: %q", out)
	}
	if _, err := f.Run(context.Background(), Cmd{Name: "docker", Args: []string{"rm", "x"}}); !strings.Contains(Output(err), "No such") {
		t.Errorf("fail rule: %v", err)
	}
	if out, err := f.Run(context.Background(), Cmd{Name: "ls", Stdin: strings.NewReader("data")}); out != "" || err != nil {
		t.Errorf("no rule: %q %v", out, err)
	}
	if !f.Ran("docker ps") || f.Ran("docker pull") || f.Index("ls") != 3 || f.Stdin[3] != "data" {
		t.Errorf("records: %v %v", f.Calls, f.Stdin)
	}
	if (Cmd{Name: "a", Args: []string{"b", "c"}}).String() != "a b c" {
		t.Error("Cmd.String")
	}
}
