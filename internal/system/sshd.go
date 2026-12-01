package system

import (
	"context"
	"os"
	"strings"
)

// Paths of the SSH access of site users.
const (
	// Binary is where install.sh puts sitectl; sudo allows exactly this path.
	Binary = "/usr/local/bin/sitectl"
	// AuthorizedKeysDir holds the keys of site users, one file per user, written by sitectl only.
	AuthorizedKeysDir = "/etc/ssh/sitectl/authorized_keys"
	sshdDropIn        = "/etc/ssh/sshd_config.d/sitectl.conf"
	sudoersFile       = "/etc/sudoers.d/sitectl"
)

// SSHD sends the users of sites into the containers of their sites: sshd runs "sudo sitectl gate" for them
// instead of any command (docs/security.md). Nothing else of sshd is touched: how root and the other users of the
// server log in (password, keys, port) stays as the administrator set it.
func (h *Host) SSHD(ctx context.Context) error {
	if err := os.MkdirAll(h.path(AuthorizedKeysDir), 0o755); err != nil {
		return err
	}

	sudoers := sudoersConf()
	sudoersPath := h.path(sudoersFile)
	if old, err := os.ReadFile(sudoersPath); err != nil || string(old) != sudoers {
		tmp := sudoersPath + ".sitectl-new"
		if err := writeFile(tmp, sudoers, 0o440); err != nil {
			return err
		}
		// a broken sudoers file would break sudo for everyone: it is checked before it is installed
		if _, err := h.run(ctx, "visudo", "-c", "-q", "-f", tmp); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, sudoersPath); err != nil {
			return err
		}
	}

	conf := sshdConf()
	confPath := h.path(sshdDropIn)
	old, readErr := os.ReadFile(confPath)
	if readErr == nil && string(old) == conf {
		h.say("SSH: настроен.")
		return nil
	}
	if err := writeFile(confPath, conf, 0o644); err != nil {
		return err
	}
	// a broken sshd config would lock everyone out at the next restart: checked, and rolled back when wrong
	if _, err := h.run(ctx, "sshd", "-t"); err != nil {
		if readErr == nil {
			_ = writeFile(confPath, string(old), 0o644)
		} else {
			_ = os.Remove(confPath)
		}
		return err
	}
	if h.systemd() {
		// reload keeps the open sessions, the current one included
		if _, err := h.run(ctx, "systemctl", "reload", "ssh"); err != nil {
			return err
		}
	}
	h.say("SSH: пользователи сайтов попадают в контейнер своего сайта; вход root и остальных не менялся.")
	return nil
}

func sshdConf() string {
	var b strings.Builder
	b.WriteString(Marker + " SSH access of site users, written by sitectl init. Do not edit: sitectl rewrites it.\n" +
		"# Only the users of sites (the group below) are concerned; root and the others log in as before.\n\n")
	b.WriteString(`# users of sites get SFTP or a shell inside the container of their site, nothing on this host
Match Group ` + UsersGroup + `
	ForceCommand sudo -n ` + Binary + ` gate
	AuthorizedKeysFile ` + AuthorizedKeysDir + `/%u
	PasswordAuthentication yes
	KbdInteractiveAuthentication no
	AllowTcpForwarding no
	AllowStreamLocalForwarding no
	AllowAgentForwarding no
	X11Forwarding no
	PermitTunnel no
	PermitUserRC no

# the rest of the configuration applies to everybody again
Match all
`)
	return b.String()
}

func sudoersConf() string {
	return Marker + ` users of sites may run only "sitectl gate" as root; it opens their session inside the container
# of their site. SSH_ORIGINAL_COMMAND carries what they asked for (sftp, a command).
Defaults!` + Binary + ` env_keep += "SSH_ORIGINAL_COMMAND"
%` + UsersGroup + ` ALL=(root) NOPASSWD: ` + Binary + ` gate
`
}
