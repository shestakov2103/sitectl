package registry

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"go.yaml.in/yaml/v3"
)

const siteHeader = "# Настройки сайта sitectl, формат: docs/site-yaml.md\n" +
	"# После правки: sitectl site apply <slug> (или sitectl site edit <slug> — проверит и применит сам)\n"

const configHeader = "# Настройки сервера sitectl, формат: docs/site-yaml.md\n"

// ErrNoSite means there is no site.yaml for a slug.
var ErrNoSite = errors.New("сайта нет")

// LoadConfig reads config.yaml. A missing file is not an error: a server before init has the defaults.
func LoadConfig(l Layout) (*Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(l.ConfigFile())
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}

	if err := decodeStrict(data, cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", l.ConfigFile(), err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s:\n%w", l.ConfigFile(), err)
	}
	return cfg, nil
}

// SaveConfig checks and writes config.yaml.
func SaveConfig(l Layout, cfg *Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	return writeYAML(l.ConfigFile(), configHeader, cfg)
}

// ParseSite decodes site.yaml, fills the defaults and checks it. Unknown fields are errors, so a typo in a field
// name is not silently ignored.
func ParseSite(data []byte, cfg *Config) (*Site, error) {
	s := NewSite()
	if err := decodeStrict(data, s); err != nil {
		return nil, err
	}
	s.applyDefaults(cfg)
	if err := s.Validate(cfg); err != nil {
		return nil, err
	}
	return s, nil
}

// LoadSite reads /srv/sites/<slug>/site.yaml.
func LoadSite(l Layout, cfg *Config, slug string) (*Site, error) {
	file := l.SiteFile(slug)
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", slug, ErrNoSite)
	}
	if err != nil {
		return nil, err
	}

	s, err := ParseSite(data, cfg)
	if err != nil {
		return nil, fmt.Errorf("%s:\n%w", file, err)
	}
	if s.Slug != slug {
		return nil, fmt.Errorf("%s: slug %q не совпадает с папкой %q", file, s.Slug, slug)
	}
	return s, nil
}

// SaveSite checks the site and writes its site.yaml (root only). Comments written by hand are not kept;
// "site edit" saves the edited file as it is.
func SaveSite(l Layout, cfg *Config, s *Site) error {
	if err := s.Validate(cfg); err != nil {
		return err
	}
	return writeYAML(l.SiteFile(s.Slug), siteHeader, s)
}

// ListSites returns the slugs of all sites, sorted.
func ListSites(l Layout) ([]string, error) {
	entries, err := os.ReadDir(l.SitesDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var slugs []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(l.SiteFile(e.Name())); err == nil {
			slugs = append(slugs, e.Name())
		}
	}
	sort.Strings(slugs)
	return slugs, nil
}

func decodeStrict(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func writeYAML(file, header string, v any) error {
	var buf bytes.Buffer
	buf.WriteString(header)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return WriteFileAtomic(file, buf.Bytes(), 0o600)
}

// WriteFileAtomic writes a file through a temporary one in the same folder and a rename, so a reader never sees
// a half-written file and a failed write leaves the old one in place.
func WriteFileAtomic(file string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename

	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
