package render

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/shestakov2103/sitectl/internal/registry"
)

// caBundle is where the PHP image keeps trusted CA certificates (Debian).
const caBundle = "/etc/ssl/certs/ca-certificates.crt"

// MailInput is what msmtprc of a site is built from. Passwords come from secrets.env of the site and from
// the password file of the server SMTP.
type MailInput struct {
	Site           *registry.Site
	Config         *registry.Config
	SitePassword   string
	ServerPassword string
}

// Msmtprc builds /srv/sites/<slug>/msmtprc, mounted to /etc/msmtprc of a PHP container. PHP mail() runs
// "msmtp -t -i" (sitectl.ini), msmtp sends through the SMTP of the site or of the server.
//
// When mail is off, or the site uses the server SMTP and the server has none, the file has no account: msmtp
// fails, mail() returns false and the reason is in the log of the site. Mail is never silently dropped.
func Msmtprc(in MailInput) ([]byte, error) {
	s := in.Site

	var smtp *registry.SMTP
	var password, reason string

	switch s.Mail.Mode {
	case registry.MailOff:
		reason = "отправка почты выключена (mail.mode: off)"
	case registry.MailSite:
		smtp, password = &s.Mail.SMTP, in.SitePassword
	case registry.MailServer:
		if in.Config.Mail == nil {
			reason = "SMTP сервера не настроен: sitectl mail server"
		} else {
			smtp, password = in.Config.Mail, in.ServerPassword
		}
	default:
		return nil, fmt.Errorf("%s: mail.mode %q", s.Slug, s.Mail.Mode)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# Сгенерировано sitectl: отправка PHP mail() сайта %s, руками не править\n", s.Slug)

	if smtp == nil {
		fmt.Fprintf(&b, "# %s\n", reason)
		return []byte(b.String()), nil
	}
	if smtp.User != "" && password == "" {
		return nil, fmt.Errorf("%s: нет пароля SMTP для %s", s.Slug, smtp.User)
	}

	values := []string{smtp.Host, smtp.User, smtp.From, password}
	for _, v := range values {
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("%s: настройки SMTP содержат перевод строки", s.Slug)
		}
	}

	b.WriteString("defaults\n")
	b.WriteString("logfile -\n")
	b.WriteString("syslog off\n")
	b.WriteString("timeout 30\n")
	b.WriteString("\naccount default\n")
	fmt.Fprintf(&b, "host %s\n", quote(smtp.Host))
	fmt.Fprintf(&b, "port %s\n", strconv.Itoa(smtp.Port))

	switch smtp.TLS {
	case "smtps":
		b.WriteString("tls on\ntls_starttls off\n")
	case "starttls":
		b.WriteString("tls on\ntls_starttls on\n")
	case "none":
		b.WriteString("tls off\n")
	default:
		return nil, fmt.Errorf("%s: mail.tls %q", s.Slug, smtp.TLS)
	}
	if smtp.TLS != "none" {
		fmt.Fprintf(&b, "tls_trust_file %s\n", caBundle)
	}

	if smtp.User != "" {
		// without TLS msmtp refuses to send a password unless the plain method is named; "tls: none" is a choice
		// made in the settings, e.g. for a relay on a private network
		if smtp.TLS == "none" {
			b.WriteString("auth plain\n")
		} else {
			b.WriteString("auth on\n")
		}
		fmt.Fprintf(&b, "user %s\n", quote(smtp.User))
		fmt.Fprintf(&b, "password %s\n", quote(password))
	} else {
		b.WriteString("auth off\n")
	}

	from := smtp.From
	if from == "" {
		from = smtp.User
	}
	if from != "" {
		fmt.Fprintf(&b, "from %s\n", quote(from))
	}

	return []byte(b.String()), nil
}

// quote writes a value for msmtprc: in double quotes, with " and \ escaped.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}
