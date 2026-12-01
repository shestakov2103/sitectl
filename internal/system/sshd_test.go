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
		"PermitRootLogin prohibit-password",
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
	if strings.Index(conf, "PermitRootLogin") > strings.Index(conf, "Match Group") {
		t.Error("PermitRootLogin must be global, before Match")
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

func TestSSHDKeepsRootPasswordWithoutKey(t *testing.T) {
	var out strings.Builder
	h := newHost(t, &run.Fake{})
	h.Out = &out
	if err := h.SSHD(bg); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h.read(t, sshdDropIn), "PermitRootLogin") {
		t.Error("without a key of root its password login must stay, or the server is lost")
	}
	if !strings.Contains(out.String(), "вход root по паролю оставлен") {
		t.Errorf("the admin must be told: %s", out.String())
	}

	h.write(t, "/root/.ssh/authorized_keys", "\n# only comments\n")
	_ = h.SSHD(bg)
	if strings.Contains(h.read(t, sshdDropIn), "PermitRootLogin") {
		t.Error("a file with only comments is no key")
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
