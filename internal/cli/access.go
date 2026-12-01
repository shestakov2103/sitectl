package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/shestakov2103/sitectl/internal/app"
)

func newAccessCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "access",
		Short: "SFTP и shell для сайта: вход по паролю или ключу, внутрь контейнера сайта",
		Long: "Пользователь сайта входит по SSH и попадает внутрь контейнера своего сайта: видит файлы сайта (/app), " +
			"работает от их владельца, на сервере ничего не видит. SFTP и shell включаются отдельно.",
	}
	key := &cobra.Command{Use: "key", Short: "SSH-ключи пользователя сайта"}
	key.AddCommand(newAccessKeyAddCmd(), newAccessKeyRemoveCmd())

	cmd.AddCommand(
		newAccessShowCmd(),
		newAccessToggleCmd(app.AccessSFTP, "SFTP: загрузка и правка файлов сайта (FileZilla, WinSCP, PhpStorm)"),
		newAccessToggleCmd(app.AccessShell, "shell: командная строка в контейнере сайта (composer, php, git)"),
		newAccessPasswordCmd(),
		key,
	)
	return cmd
}

func newAccessShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <сайт>",
		Short: "Кто и как может войти",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			info, err := a.Access(args[0])
			if err != nil {
				return err
			}
			printAccess(cmd.OutOrStdout(), info)
			return nil
		},
	}
}

func printAccess(out io.Writer, info app.AccessInfo) {
	onOff := map[bool]string{true: "включён", false: "выключен"}
	fmt.Fprintf(out, "Пользователь  %s\n", info.User)
	fmt.Fprintf(out, "SFTP          %s\n", onOff[info.SFTP])
	fmt.Fprintf(out, "Shell         %s\n", onOff[info.Shell])
	if info.PasswordSet != "" {
		fmt.Fprintf(out, "Пароль        задан %s\n", info.PasswordSet)
	} else {
		fmt.Fprintf(out, "Пароль        не задан (sitectl access password)\n")
	}
	if len(info.Keys) == 0 {
		fmt.Fprintf(out, "Ключи         нет\n")
	}
	for i, k := range info.Keys {
		fmt.Fprintf(out, "Ключ %d        %s\n", i+1, k)
	}
	if info.SFTP || info.Shell {
		fmt.Fprintf(out, "\nПодключение:  ")
		if info.SFTP {
			fmt.Fprintf(out, "sftp %s@<адрес сервера>   ", info.User)
		}
		if info.Shell {
			fmt.Fprintf(out, "ssh %s@<адрес сервера>", info.User)
		}
		fmt.Fprintln(out)
	}
}

func newAccessToggleCmd(kind, short string) *cobra.Command {
	return &cobra.Command{
		Use:       kind + " on|off <сайт>",
		Short:     short,
		Args:      cobra.ExactArgs(2),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "on" && args[0] != "off" {
				return fmt.Errorf("%s on или %s off", kind, kind)
			}
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if err := a.SetAccess(cmd.Context(), args[1], kind, args[0] == "on"); err != nil {
				return err
			}
			info, err := a.Access(args[1])
			if err != nil {
				return err
			}
			if args[0] == "on" && info.PasswordSet == "" && len(info.Keys) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "Чтобы войти, задайте пароль (sitectl access password %s) или ключ (sitectl access key add %s ...).\n",
					args[1], args[1])
			}
			return nil
		},
	}
}

func newAccessPasswordCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "password <сайт>",
		Short: "Новый пароль для SFTP и shell (показывается один раз)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			password, err := a.SetSSHPassword(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			info, err := a.Access(args[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Пользователь  %s\nПароль        %s\n", info.User, password)
			fmt.Fprintln(cmd.OutOrStdout(), "Пароль больше нигде не показывается: сохраните его сейчас.")
			if !info.SFTP && !info.Shell {
				fmt.Fprintf(cmd.OutOrStdout(), "Вход пока выключен: sitectl access sftp on %s\n", args[0])
			}
			return nil
		},
	}
}

func newAccessKeyAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <сайт> <ключ | файл.pub | ->",
		Short: "Добавить публичный SSH-ключ: строкой, файлом или из ввода (-)",
		Example: "  sitectl access key add example ~/ivan.pub\n" +
			"  sitectl access key add example \"ssh-ed25519 AAAA... ivan@laptop\"",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[1]
			switch {
			case key == "-":
				data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 16<<10))
				if err != nil {
					return err
				}
				key = string(data)
			case !strings.HasPrefix(key, "ssh-") && !strings.HasPrefix(key, "ecdsa-") && !strings.HasPrefix(key, "sk-"):
				data, err := os.ReadFile(key)
				if err != nil {
					return fmt.Errorf("не ключ и не файл с ключом: %w", err)
				}
				key = string(data)
			}
			if strings.Contains(strings.TrimSpace(key), "PRIVATE KEY") {
				return errors.New("это закрытый ключ: нужен публичный, файл .pub")
			}

			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if err := a.AddKey(cmd.Context(), args[0], key); err != nil {
				return err
			}
			info, err := a.Access(args[0])
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Ключ добавлен, ключей у сайта: %d.\n", len(info.Keys))
			if !info.SFTP && !info.Shell {
				fmt.Fprintf(cmd.OutOrStdout(), "Вход пока выключен: sitectl access sftp on %s\n", args[0])
			}
			return nil
		},
	}
}

func newAccessKeyRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <сайт> <номер | часть комментария>",
		Short: "Удалить ключ (номер — из sitectl access show)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp(cmd.OutOrStdout())
			if err != nil {
				return err
			}
			if err := a.RemoveKey(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Ключ удалён.")
			return nil
		},
	}
}

// execGate replaces sitectl with the docker command of the session, so the terminal, signals and the SFTP stream
// go straight between sshd and the container. Tests replace it.
var execGate = func(argv []string) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	return syscall.Exec(path, argv, env)
}

// gateEnv reads what sudo and sshd pass to gate; tests replace it.
var gateEnv = func() (uid string, command string, tty bool, termName string, euid int) {
	return os.Getenv("SUDO_UID"), os.Getenv("SSH_ORIGINAL_COMMAND"), term.IsTerminal(int(os.Stdin.Fd())),
		os.Getenv("TERM"), os.Geteuid()
}

// lookupUID finds the name of a user; tests replace it.
var lookupUID = func(uid string) (string, error) {
	u, err := user.LookupId(uid)
	if err != nil {
		return "", err
	}
	return u.Username, nil
}

func newGateCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "gate",
		Short:  "Вход пользователя сайта по SSH: запускается sshd через sudo, не вручную",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sudoUID, command, tty, termName, euid := gateEnv()
			uid, err := strconv.Atoi(sudoUID)
			if euid != 0 || err != nil {
				return errors.New("gate запускает sshd для пользователей сайтов (через sudo), не вручную")
			}
			name, err := lookupUID(sudoUID)
			if err != nil {
				return err
			}

			// stdout belongs to the session (the SFTP stream): messages go to stderr only
			a, err := newApp(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			a.Out = nil
			session, err := a.Gate(cmd.Context(), app.GateRequest{User: name, UID: uid, Command: command, TTY: tty, Term: termName})
			if err != nil {
				return err
			}
			return execGate(session.Argv)
		},
	}
}
