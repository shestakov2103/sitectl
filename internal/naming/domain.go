package naming

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/idna"
)

var labelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeDomain lower-cases a domain, drops a trailing dot and converts an internationalized name to punycode
// (сайт.рф -> xn--80aswg.xn--p1ai), then checks it. Traefik, certificates and DNS work with the punycode form.
func NormalizeDomain(domain string) (string, error) {
	d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if d == "" {
		return "", fmt.Errorf("домен не указан")
	}

	ascii, err := idna.Lookup.ToASCII(d)
	if err != nil {
		return "", fmt.Errorf("домен %q: %w", domain, err)
	}
	if err := ValidateDomain(ascii); err != nil {
		return "", err
	}
	return ascii, nil
}

// ValidateDomain checks a domain in its ASCII (punycode) form: at least two labels, latin letters, digits and "-",
// up to 253 chars, the zone is not numeric.
func ValidateDomain(domain string) error {
	if len(domain) > 253 {
		return fmt.Errorf("домен %q длиннее 253 символов", domain)
	}

	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return fmt.Errorf("домен %q: нужно имя и зона, например example.com", domain)
	}
	for _, label := range labels {
		if !labelRe.MatchString(label) {
			return fmt.Errorf("домен %q: часть %q — латинские буквы, цифры и -, не длиннее 63 символов", domain, label)
		}
	}
	if zone := labels[len(labels)-1]; strings.Trim(zone, "0123456789") == "" {
		return fmt.Errorf("домен %q: зона не может состоять из цифр", domain)
	}
	return nil
}

// IsSecondLevel reports whether a domain is a second-level one (example.com), the kind that gets a www alias.
func IsSecondLevel(domain string) bool {
	return strings.Count(domain, ".") == 1
}
