// Package git holds what sitectl knows about git without running it: which repository addresses and branches are
// accepted, deploy keys, and how to read the answers of git. Git itself always runs inside a container as the
// user of the site (docs/security.md, section 6), never on the host as root.
package git

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Kind is how git reaches a repository.
type Kind string

const (
	KindSSH   Kind = "ssh"   // git@github.com:owner/repo.git, ssh://...: needs the deploy key
	KindHTTPS Kind = "https" // https://...: public repositories
)

var (
	// user@host:path, the short form GitHub and GitLab show
	scpRe  = regexp.MustCompile(`^([A-Za-z0-9._-]+)@([A-Za-z0-9.-]+):([A-Za-z0-9._~/-]+)$`)
	pathRe = regexp.MustCompile(`^/?[A-Za-z0-9._~/-]+$`)
	hostRe = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
)

// CheckURL accepts the address of a repository and tells how it is reached. Only plain SSH and HTTPS addresses
// pass: no local paths, no "ext::" helpers, no options in disguise, no passwords inside the address
// (site.yaml is not a secret).
func CheckURL(raw string) (Kind, error) {
	if raw == "" {
		return "", fmt.Errorf("адрес репозитория пуст")
	}
	if strings.ContainsAny(raw, " \t\r\n") || strings.HasPrefix(raw, "-") {
		return "", fmt.Errorf("адрес репозитория %q: недопустимые символы", raw)
	}

	if m := scpRe.FindStringSubmatch(raw); m != nil {
		if strings.HasPrefix(m[2], "-") || strings.HasPrefix(m[3], "-") || strings.Contains(m[3], "..") {
			return "", fmt.Errorf("адрес репозитория %q не подходит", raw)
		}
		return KindSSH, nil
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("адрес репозитория %q: нужен вид git@host:owner/repo.git, ssh://… или https://…", raw)
	}
	host := u.Hostname()
	if !hostRe.MatchString(host) || strings.HasPrefix(host, "-") {
		return "", fmt.Errorf("адрес репозитория %q: хост %q", raw, host)
	}
	if !pathRe.MatchString(u.Path) || strings.Contains(u.Path, "..") || u.Path == "/" || u.Path == "" {
		return "", fmt.Errorf("адрес репозитория %q: путь %q", raw, u.Path)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("адрес репозитория %q: без ? и #", raw)
	}

	switch u.Scheme {
	case "ssh":
		if _, hasPassword := u.User.Password(); hasPassword {
			return "", fmt.Errorf("адрес репозитория: пароль в адресе не нужен, доступ — по deploy key")
		}
		return KindSSH, nil
	case "https":
		if u.User != nil {
			return "", fmt.Errorf("адрес репозитория: логин и токен в адресе не храним (site.yaml не секрет); " +
				"для закрытого репозитория используйте SSH-адрес и deploy key")
		}
		return KindHTTPS, nil
	}
	return "", fmt.Errorf("адрес репозитория %q: поддерживаются SSH и HTTPS", raw)
}

var branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// CheckBranch accepts a branch name that git accepts and that can not be taken for an option.
func CheckBranch(b string) error {
	bad := b == "" || len(b) > 200 || !branchRe.MatchString(b) ||
		strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.HasPrefix(b, ".") || strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock") ||
		strings.Contains(b, "..") || strings.Contains(b, "//") || strings.Contains(b, "/.") || b == "HEAD"
	if bad {
		return fmt.Errorf("ветка %q: недопустимое имя", b)
	}
	return nil
}

// NewDeployKey returns a new ed25519 key pair: the private key in OpenSSH format and the public key as one
// authorized_keys line with the comment.
func NewDeployKey(comment string) (private, public []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return nil, nil, err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	if comment != "" {
		line += " " + comment
	}
	return pem.EncodeToMemory(block), []byte(line + "\n"), nil
}

// Change is one file of the working copy that differs from the last commit.
type Change struct {
	Status string // two letters of git status: " M", "D ", "MM", ...
	Path   string
}

func (c Change) String() string { return strings.TrimSpace(c.Status) + " " + c.Path }

// ParseStatus reads "git status --porcelain=v1 -z": the changed files of the working copy.
func ParseStatus(out string) []Change {
	var changes []Change
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		if len(f) < 4 {
			continue
		}
		c := Change{Status: f[:2], Path: f[3:]}
		// a rename or copy is followed by its old path
		if c.Status[0] == 'R' || c.Status[0] == 'C' {
			i++
		}
		changes = append(changes, c)
	}
	return changes
}
