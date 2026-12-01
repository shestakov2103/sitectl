// Package update replaces the sitectl binary with a release from GitHub: the binary and SHA256SUMS of the release
// are downloaded, the checksum is checked, and the new file takes the place of the old one in one rename.
package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Repo is where the releases are published.
const Repo = "shestakov2103/sitectl"

// Releases is the base of the release pages; tests point it to a local server (env SITECTL_RELEASES).
func Releases() string {
	if v := os.Getenv("SITECTL_RELEASES"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://github.com/" + Repo + "/releases"
}

var versionRe = regexp.MustCompile(`^v\d+\.\d+\.\d+([-.][0-9A-Za-z.-]+)?$`)

// Asset is the name of the binary of this platform in a release.
func Asset() string { return "sitectl-linux-" + runtime.GOARCH }

var client = &http.Client{
	Timeout: 2 * time.Minute,
	// the latest release is learned from the redirect, it is not followed
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if strings.HasSuffix(via[0].URL.Path, "/latest") {
			return http.ErrUseLastResponse
		}
		if len(via) > 10 {
			return errors.New("слишком много переадресаций")
		}
		return nil
	},
}

// Latest returns the tag of the latest release: GitHub answers /releases/latest with a redirect to /tag/<tag>.
func Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Releases()+"/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GitHub: %w", err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode/100 != 3 || loc == "" {
		return "", fmt.Errorf("GitHub: нет релизов (%s)", resp.Status)
	}
	tag := path.Base(loc)
	if !versionRe.MatchString(tag) {
		return "", fmt.Errorf("GitHub: последний релиз %q не похож на версию", tag)
	}
	return tag, nil
}

// Download fetches the binary of a release to a temporary file next to dest and checks its sha256. The caller
// renames it over dest.
func Download(ctx context.Context, version, dest string) (string, error) {
	if !versionRe.MatchString(version) {
		return "", fmt.Errorf("версия %q: нужен вид v1.2.3", version)
	}
	base := Releases() + "/download/" + version + "/"
	sums, err := fetch(ctx, base+"SHA256SUMS", 1<<20)
	if err != nil {
		return "", err
	}
	want, err := checksum(sums, Asset())
	if err != nil {
		return "", fmt.Errorf("релиз %s: %w", version, err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".sitectl-new-*")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+Asset(), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("загрузка %s: %w", Asset(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("загрузка %s %s: %s", Asset(), version, resp.Status)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 200<<20)); err != nil {
		return "", fmt.Errorf("загрузка %s: %w", Asset(), err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return "", fmt.Errorf("контрольная сумма %s не совпала: файл повреждён или подменён, ничего не заменено", Asset())
	}
	if err := tmp.Chmod(0o755); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	ok = true
	return tmp.Name(), nil
}

// Replace puts a downloaded binary in the place of dest in one rename: a running sitectl keeps its old file open.
func Replace(tmp, dest string) error {
	if err := os.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func fetch(ctx context.Context, url string, limit int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("загрузка %s: %w", path.Base(url), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("загрузка %s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return string(data), err
}

// checksum finds the sha256 of a file in a SHA256SUMS list ("<hash>  <name>").
func checksum(sums, name string) (string, error) {
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("в SHA256SUMS нет %s", name)
}

// Newer reports whether version a is newer than b (v1.2.3; "dev" is older than everything).
func Newer(a, b string) bool {
	pa, pb := parse(a), parse(b)
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) [3]int {
	var p [3]int
	if !versionRe.MatchString(v) {
		return p
	}
	core := strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	fmt.Sscanf(core, "%d.%d.%d", &p[0], &p[1], &p[2])
	return p
}
