package i18n

import "testing"

func TestTAndFallback(t *testing.T) {
	Register("ru", map[string]string{"test.hello": "Привет, %s", "test.only_ru": "только по-русски"})
	Register("en", map[string]string{"test.hello": "Hello, %s"})
	defer SetLang(Default)

	if got := T("test.hello", "мир"); got != "Привет, мир" {
		t.Errorf("ru: %q", got)
	}
	SetLang("en")
	if got := T("test.hello", "world"); got != "Hello, world" {
		t.Errorf("en: %q", got)
	}
	if got := T("test.only_ru"); got != "только по-русски" {
		t.Errorf("fallback to ru: %q", got)
	}
	if got := T("test.missing"); got != "test.missing" {
		t.Errorf("missing key: %q", got)
	}
}

func TestN(t *testing.T) {
	Register("ru", map[string]string{"test.sites.one": "%d сайт", "test.sites.few": "%d сайта", "test.sites.many": "%d сайтов"})
	Register("en", map[string]string{"test.sites.one": "%d site", "test.sites.many": "%d sites"})
	defer SetLang(Default)
	for n, want := range map[int]string{0: "0 сайтов", 1: "1 сайт", 2: "2 сайта", 5: "5 сайтов", 11: "11 сайтов",
		21: "21 сайт", 22: "22 сайта", 112: "112 сайтов"} {
		if got := N("test.sites", n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
	SetLang("en")
	if N("test.sites", 1) != "1 site" || N("test.sites", 3) != "3 sites" {
		t.Errorf("en: %q %q", N("test.sites", 1), N("test.sites", 3))
	}
}

func TestFromEnv(t *testing.T) {
	Register("en", map[string]string{"x": "x"})
	t.Setenv("SITECTL_LANG", "")
	t.Setenv("LANG", "en_US.UTF-8")
	if FromEnv() != "en" {
		t.Error("LANG en_US")
	}
	t.Setenv("LANG", "de_DE.UTF-8")
	if FromEnv() != "ru" {
		t.Error("a language without a catalog must fall back to ru")
	}
	t.Setenv("SITECTL_LANG", "ru")
	t.Setenv("LANG", "en_US.UTF-8")
	if FromEnv() != "ru" {
		t.Error("SITECTL_LANG wins over LANG")
	}
}
