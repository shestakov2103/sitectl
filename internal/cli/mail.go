package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/shestakov2103/sitectl/internal/app"
	"github.com/shestakov2103/sitectl/internal/registry"
)

// readPassword asks for a password on the terminal without echo; tests replace it.
var readPassword = func(prompt string, out io.Writer) (string, error) {
	fmt.Fprint(out, prompt)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(out)
	return string(b), err
}

func newMailCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mail",
		Short: "Отправка PHP mail(): SMTP сервера, свой SMTP сайта, тестовое письмо",
		Long: "Почтового сервера нет: PHP mail() отправляет письма через внешний SMTP (msmtp в контейнере сайта). " +
			"Общий SMTP сервера действует для всех сайтов, у которых не задан свой. SMTP из кода сайта " +
			"(PHPMailer, Laravel) работает без этих настроек.",
	}
	cmd.AddCommand(newMailServerCmd(), newMailSetCmd(), newMailTestCmd())
	return cmd
}

// smtpFlags are the flags of SMTP settings and how the password is given.
type smtpFlags struct {
	smtp          registry.SMTP
	passwordStdin bool
	noCheck       bool
}

func (f *smtpFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.smtp.Host, "host", "", "SMTP-сервер, например smtp.yandex.ru")
	cmd.Flags().IntVar(&f.smtp.Port, "port", 0, "порт (по умолчанию 465 для smtps, 587 для starttls)")
	cmd.Flags().StringVar(&f.smtp.TLS, "tls", "smtps", "шифрование: smtps, starttls, none")
	cmd.Flags().StringVar(&f.smtp.User, "user", "", "логин SMTP")
	cmd.Flags().StringVar(&f.smtp.From, "from", "", "отправитель по умолчанию (по умолчанию — логин)")
	cmd.Flags().BoolVar(&f.passwordStdin, "password-stdin", false, "прочитать пароль из stdin (для скриптов)")
	cmd.Flags().BoolVar(&f.noCheck, "no-check", false, "сохранить без проверки входа на SMTP")
}

// password reads the password: from stdin with --password-stdin, else asks on the terminal. Empty means "keep the
// saved one", which the app accepts only when the login did not change.
func (f *smtpFlags) password(cmd *cobra.Command) (string, error) {
	if f.passwordStdin {
		line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	if f.smtp.User == "" || !interactive() {
		return "", nil
	}
	return readPassword("Пароль SMTP для "+f.smtp.User+" (Enter — оставить сохранённый): ", cmd.OutOrStdout())
}

func newMailServerCmd() *cobra.Command {
	var f smtpFlags
	var off bool
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Общий SMTP сервера: показать, задать (--host ...) или удалить (--off)",
		Example: "  sitectl mail server\n" +
			"  sitectl mail server --host smtp.yandex.ru --user noreply@example.com\n" +
			"  sitectl mail server --off",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			switch {
			case off:
				return a.SetServerMail(cmd.Context(), nil, "", false)
			case f.smtp.Host == "":
				m, err := a.ServerMail()
				if err != nil {
					return err
				}
				if m == nil {
					fmt.Fprintln(out, "SMTP сервера не настроен. Задать: sitectl mail server --host smtp.example.com --user логин")
					return nil
				}
				printSMTP(out, *m)
				return nil
			}
			password, err := f.password(cmd)
			if err != nil {
				return err
			}
			return a.SetServerMail(cmd.Context(), &f.smtp, password, !f.noCheck)
		},
	}
	f.add(cmd)
	cmd.Flags().BoolVar(&off, "off", false, "удалить SMTP сервера")
	return cmd
}

func printSMTP(out io.Writer, m registry.SMTP) {
	fmt.Fprintf(out, "Сервер        %s:%d\n", m.Host, m.Port)
	fmt.Fprintf(out, "Шифрование    %s\n", m.TLS)
	fmt.Fprintf(out, "Логин         %s\n", m.User)
	fmt.Fprintf(out, "Отправитель   %s\n", m.From)
}

func newMailSetCmd() *cobra.Command {
	var f smtpFlags
	var server, off bool
	cmd := &cobra.Command{
		Use:   "set <сайт>",
		Short: "Почта сайта: --server (общий SMTP), --off, или свой SMTP (--host ...)",
		Example: "  sitectl mail set example --host smtp.yandex.ru --user noreply@example.com\n" +
			"  sitectl mail set example --server\n" +
			"  sitectl mail set shoptest --off",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			opt := app.SiteMailOptions{Check: !f.noCheck}
			switch {
			case server:
				opt.Mode = registry.MailServer
			case off:
				opt.Mode = registry.MailOff
			case f.smtp.Host != "":
				opt.Mode = registry.MailSite
				opt.SMTP = f.smtp
				if opt.Password, err = f.password(cmd); err != nil {
					return err
				}
			default:
				state, _, err := a.MailState(args[0])
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Сайт %s: %s.\n", args[0], state)
				return nil
			}
			return a.SetSiteMail(cmd.Context(), args[0], opt)
		},
	}
	f.add(cmd)
	cmd.Flags().BoolVar(&server, "server", false, "отправлять через SMTP сервера")
	cmd.Flags().BoolVar(&off, "off", false, "не отправлять (тестовые копии сайтов)")
	cmd.MarkFlagsMutuallyExclusive("server", "off", "host")
	return cmd
}

func newMailTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "test <сайт> <адрес>",
		Short: "Отправить тестовое письмо через mail() изнутри контейнера сайта",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			a, err := newApp(out)
			if err != nil {
				return err
			}
			log, err := a.TestMail(cmd.Context(), args[0], args[1])
			if log != "" {
				fmt.Fprintln(out, log)
			}
			if err != nil {
				state, _, _ := a.MailState(args[0])
				return fmt.Errorf("%w (%s)", err, state)
			}
			fmt.Fprintf(out, "Письмо на %s отправлено.\n", args[1])
			return nil
		},
	}
}
