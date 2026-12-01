package naming

import "testing"

func TestValidateSlug(t *testing.T) {
	valid := []string{"stim", "s1", "stimtricotage", "abcdefghijklmnop"}
	for _, s := range valid {
		if err := ValidateSlug(s); err != nil {
			t.Errorf("ValidateSlug(%q) = %v, want nil", s, err)
		}
	}

	invalid := []string{"", "s", "1stim", "stim-tricotage", "stim_x", "Stim", "abcdefghijklmnopq", "mysql", "root"}
	for _, s := range invalid {
		if err := ValidateSlug(s); err == nil {
			t.Errorf("ValidateSlug(%q) = nil, want error", s)
		}
	}
}

func TestSuggestSlug(t *testing.T) {
	tests := map[string]string{
		"stim-tricotage.ru":              "stimtricotage",
		"www.example.ru":                 "example",
		"new.stim-tricotage.ru":          "newstimtricotage",
		"shop.example.co.uk":             "shopexampleco",
		"123.ru":                         "site123",
		"mail.ru":                        "mailsite",
		"Example.RU.":                    "example",
		"very-long-domain-name-here.com": "verylongdomainna",
	}
	for domain, want := range tests {
		got := SuggestSlug(domain)
		if got != want {
			t.Errorf("SuggestSlug(%q) = %q, want %q", domain, got, want)
		}
		if err := ValidateSlug(got); err != nil {
			t.Errorf("SuggestSlug(%q) = %q is not valid: %v", domain, got, err)
		}
	}
}

func TestDatabaseNames(t *testing.T) {
	if got := Database("stim", "main"); got != "stim_main" {
		t.Errorf("Database = %q", got)
	}
	if got, ok := DatabaseSuffix("stim", "stim_shop"); !ok || got != "shop" {
		t.Errorf("DatabaseSuffix = %q, %v", got, ok)
	}
	if _, ok := DatabaseSuffix("stim", "stimx_shop"); ok {
		t.Error("DatabaseSuffix matched a database of another site")
	}
	if got := GrantPattern("stim"); got != `stim\_%` {
		t.Errorf("GrantPattern = %q", got)
	}
	for _, s := range []string{"main", "shop2", "a"} {
		if err := ValidateDBSuffix(s); err != nil {
			t.Errorf("ValidateDBSuffix(%q) = %v", s, err)
		}
	}
	for _, s := range []string{"", "Main", "my_db", "my-db", "abcdefghijklmnopq"} {
		if err := ValidateDBSuffix(s); err == nil {
			t.Errorf("ValidateDBSuffix(%q) = nil, want error", s)
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	tests := map[string]string{
		"Stim-Tricotage.RU":   "stim-tricotage.ru",
		"example.ru.":         "example.ru",
		" new.example.ru ":    "new.example.ru",
		"сайт.рф":             "xn--80aswg.xn--p1ai",
		"xn--80aswg.xn--p1ai": "xn--80aswg.xn--p1ai",
	}
	for in, want := range tests {
		got, err := NormalizeDomain(in)
		if err != nil || got != want {
			t.Errorf("NormalizeDomain(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	for _, in := range []string{"", "localhost", "-a.ru", "a_b.ru", "example.123", "a..ru", "http://a.ru"} {
		if got, err := NormalizeDomain(in); err == nil {
			t.Errorf("NormalizeDomain(%q) = %q, want error", in, got)
		}
	}
}

func TestIsSecondLevel(t *testing.T) {
	if !IsSecondLevel("example.ru") || IsSecondLevel("new.example.ru") {
		t.Error("IsSecondLevel")
	}
}
