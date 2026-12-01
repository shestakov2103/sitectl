package registry

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Keys of secrets.env.
const (
	SecretDBPassword   = "DB_PASSWORD"
	SecretSMTPPassword = "SMTP_PASSWORD"
	// SecretSSHPasswordSet is the date of the last SSH/SFTP password; the password itself is kept only as a hash.
	SecretSSHPasswordSet = "SSH_PASSWORD_SET"
)

// Secrets is secrets.env of a site: KEY=VALUE lines, root only. Only sitectl writes it.
type Secrets map[string]string

// LoadSecrets reads secrets.env; a missing file is an empty set.
func LoadSecrets(file string) (Secrets, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return Secrets{}, nil
	}
	if err != nil {
		return nil, err
	}

	secrets := Secrets{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !envKeyRe.MatchString(key) {
			return nil, fmt.Errorf("%s:%d: нужна строка KEY=VALUE", file, n)
		}
		secrets[key] = value
	}
	return secrets, sc.Err()
}

// Save writes secrets.env (600).
func (s Secrets) Save(file string) error {
	keys := make([]string, 0, len(s))
	for k := range s {
		if !envKeyRe.MatchString(k) {
			return fmt.Errorf("secrets: имя %q", k)
		}
		if strings.ContainsAny(s[k], "\r\n") {
			return fmt.Errorf("secrets: %s содержит перевод строки", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var buf bytes.Buffer
	buf.WriteString("# Пароли сайта, пишет только sitectl\n")
	for _, k := range keys {
		fmt.Fprintf(&buf, "%s=%s\n", k, s[k])
	}
	return WriteFileAtomic(file, buf.Bytes(), 0o600)
}

// SystemMarker starts the files sitectl writes outside its own folders.
const SystemMarker = "# sitectl:"
