package naming

import (
	"regexp"
	"strings"
	"testing"
)

func TestValidateSlug(t *testing.T) {
	valid := []string{"stim", "s1", "stim-tricotage", "abcdefghijklmnop", "stim-tricotage", "a-b-c", "shop2-test"}
	for _, s := range valid {
		if err := ValidateSlug(s); err != nil {
			t.Errorf("ValidateSlug(%q) = %v, want nil", s, err)
		}
	}

	invalid := []string{"", "s", "1stim", "-stim", "stim-", "stim--tricotage", "stim_x", "stim.ru", "Stim",
		"abcdefghijklmnopq", "stim-tricotage-shop", "mysql", "root", "www-data", "a-", "ст-им"}
	for _, s := range invalid {
		if err := ValidateSlug(s); err == nil {
			t.Errorf("ValidateSlug(%q) = nil, want error", s)
		}
	}
}

func TestSuggestSlug(t *testing.T) {
	tests := map[string]string{
		"stim-tricotage.ru":              "stim-tricotage",
		"www.example.ru":                 "example",
		"new.stim-tricotage.ru":          "new-stim-tricota",
		"shop.example.co.uk":             "shop-example-co",
		"my--shop.example.com":           "my-shop-example",
		"123.ru":                         "site-123",
		"mail.ru":                        "mail-site",
		"Example.RU.":                    "example",
		"very-long-domain-name-here.com": "very-long-domain",
		"abcdefghijklmno-p.ru":           "abcdefghijklmno",
		"xn--80ak6aa92e.com":             "xn-80ak6aa92e",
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
	cases := []struct{ slug, user, db, pattern string }{
		{"stim", "stim", "stim__main", `stim\_\_%`},
		{"stim-tricotage", "stim_tricotage", "stim_tricotage__main", `stim\_tricotage\_\_%`},
	}
	for _, c := range cases {
		if got := MySQLName(c.slug); got != c.user {
			t.Errorf("MySQLName(%q) = %q", c.slug, got)
		}
		if got := Database(c.slug, "main"); got != c.db {
			t.Errorf("Database(%q) = %q", c.slug, got)
		}
		if got := GrantPattern(c.slug); got != c.pattern {
			t.Errorf("GrantPattern(%q) = %q", c.slug, got)
		}
		if got, ok := DatabaseSuffix(c.slug, c.db); !ok || got != "main" {
			t.Errorf("DatabaseSuffix(%q, %q) = %q, %v", c.slug, c.db, got, ok)
		}
	}
	// the databases of neighbours never belong to a site, in either direction
	for _, c := range []struct{ slug, db string }{
		{"stim", "stim_tricotage__main"}, {"stim", "stimx__shop"}, {"stim", "stim_shop"}, {"stim", "stim__"},
		{"stim-tricotage", "stim__main"}, {"stim-tricotage", "stim_tricotage_x__main"},
	} {
		if _, ok := DatabaseSuffix(c.slug, c.db); ok {
			t.Errorf("DatabaseSuffix(%q, %q) matched a database of another site", c.slug, c.db)
		}
		// "stim__" with an empty name can not be made (a name has at least one character) and is nobody else's
		if c.db != "stim__" && likeMatch(GrantPattern(c.slug), c.db) {
			t.Errorf("GrantPattern(%q) would give %q to the site", c.slug, c.db)
		}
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

// likeMatch is MySQL LIKE as GRANT uses it: % any run, _ any character, \_ a "_".
func likeMatch(pattern, s string) bool {
	var re strings.Builder
	re.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\' && i+1 < len(pattern):
			i++
			re.WriteString(regexp.QuoteMeta(string(pattern[i])))
		case c == '%':
			re.WriteString(".*")
		case c == '_':
			re.WriteString(".")
		default:
			re.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	re.WriteString("$")
	return regexp.MustCompile(re.String()).MatchString(s)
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
