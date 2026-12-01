package system

import (
	"os"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
)

func TestSSHD(t *testing.T) {
	f := &run.Fake{}
	h := newHost(t, f)
	h.write(t, "/root/.ssh/authorized_keys", "# comment\nssh-ed25519 AAAA admin@mac\n")

	if err := h.SSHD(bg); err != nil {
		t.Fatal(err)
	}
	conf := h.read(t, sshdDropIn)
	for _, want := range []string{
		"Match Group sitectl-users",
		"ForceCommand sudo -n /usr/local/bin/sitectl gate",
		"AuthorizedKeysFile /etc/ssh/sitectl/authorized_keys/%u",
		"AllowTcpForwarding no",
		"X11Forwarding no",
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("sshd config has no %q:\n%s", want, conf)
		}
	}
	// "Match all" ends the block: the main sshd_config after the include stays global
	if !strings.HasSuffix(strings.TrimSpace(conf), "Match all") {
		t.Errorf("the block must be closed with Match all:\n%s", conf)
	}
	// nothing outside the block of site users: root and the others log in as the admin set it
	before := conf[:strings.Index(conf, "Match Group")]
	for _, line := range strings.Split(before, "\n") {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
			t.Errorf("a global sshd setting %q: root login must not be touched", l)
		}
	}

	sudoers := h.read(t, sudoersFile)
	if !strings.Contains(sudoers, "%sitectl-users ALL=(root) NOPASSWD: /usr/local/bin/sitectl gate") ||
		!strings.Contains(sudoers, `env_keep += "SSH_ORIGINAL_COMMAND"`) {
		t.Errorf("sudoers:\n%s", sudoers)
	}
	if info, _ := os.Stat(h.path(sudoersFile)); info.Mode().Perm() != 0o440 {
		t.Errorf("sudoers mode %o", info.Mode().Perm())
	}
	if f.Index("visudo -c") < 0 || f.Index("sshd -t") < 0 {
		t.Errorf("both files must be checked: %v", f.Calls)
	}
	if _, err := os.Stat(h.path(AuthorizedKeysDir)); err != nil {
		t.Error("keys folder")
	}

	f.Calls = nil
	if err := h.SSHD(bg); err != nil || f.Ran("sshd -t") || f.Ran("visudo") {
		t.Errorf("a second run changes nothing: %v %v", err, f.Calls)
	}
}

// The login of root is never touched, with or without keys: the admin decides how to log in to the server.
func TestSSHDNeverTouchesRootLogin(t *testing.T) {
	for _, keys := range []string{"", "ssh-ed25519 AAAA admin@mac\n", "\n# only comments\n"} {
		var out strings.Builder
		h := newHost(t, &run.Fake{})
		h.Out = &out
		if keys != "" {
			h.write(t, "/root/.ssh/authorized_keys", keys)
		}
		if err := h.SSHD(bg); err != nil {
			t.Fatal(err)
		}
		conf := h.read(t, sshdDropIn)
		for _, word := range []string{"PermitRootLogin", "PasswordAuthentication yes\nMatch", "Port "} {
			if strings.Contains(conf[:strings.Index(conf, "Match Group")], word) {
				t.Errorf("keys %q: the config touches %q:\n%s", keys, word, conf)
			}
		}
		if !strings.Contains(out.String(), "вход root и остальных не менялся") {
			t.Errorf("keys %q: output %q", keys, out.String())
		}
	}
}

func TestSSHDRollsBackBrokenConfig(t *testing.T) {
	f := (&run.Fake{}).Fail("sshd -t", "/etc/ssh/sshd_config line 3: Bad configuration option")
	h := newHost(t, f)
	h.write(t, sshdDropIn, "# previous good config\n")

	if err := h.SSHD(bg); err == nil {
		t.Fatal("a config that fails sshd -t must be an error")
	}
	if got := h.read(t, sshdDropIn); got != "# previous good config\n" {
		t.Errorf("the previous config must be restored: %q", got)
	}
	if f.Ran("systemctl reload") {
		t.Error("sshd reloaded with a broken config")
	}

	f = (&run.Fake{}).Fail("sshd -t", "error")
	h = newHost(t, f)
	_ = h.SSHD(bg)
	if _, err := os.Stat(h.path(sshdDropIn)); err == nil {
		t.Error("a new broken config must be removed")
	}
}

func TestSSHDBrokenSudoers(t *testing.T) {
	f := (&run.Fake{}).Fail("visudo", "parse error")
	h := newHost(t, f)
	if err := h.SSHD(bg); err == nil {
		t.Fatal("a sudoers file that fails visudo must be an error")
	}
	if _, err := os.Stat(h.path(sudoersFile)); err == nil {
		t.Error("a broken sudoers file must never be installed")
	}
	if _, err := os.Stat(h.path(sudoersFile + ".sitectl-new")); err == nil {
		t.Error("temporary file left")
	}
}
