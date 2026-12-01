// Package mysql manages databases and users of sites in the shared MySQL container. SQL runs inside the container
// as root; the root password is read there from its secret file, it never appears on a command line or in ps.
package mysql

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/shestakov2103/sitectl/internal/run"
)

// rootShell runs a MySQL client as root with the password from the secret file of the container.
const rootShell = `MYSQL_PWD="$(cat /run/secrets/root_password)" exec "$@"`

var (
	nameRe = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	userRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
)

// Client talks to the MySQL container.
type Client struct {
	R         run.Runner
	Container string
}

func (c *Client) cmd(stdin io.Reader, stdout io.Writer, args ...string) run.Cmd {
	return run.Cmd{
		Name:   "docker",
		Args:   append([]string{"exec", "-i", c.Container, "sh", "-c", rootShell, "sh"}, args...),
		Stdin:  stdin,
		Stdout: stdout,
	}
}

// exec runs SQL statements.
func (c *Client) exec(ctx context.Context, sql string) error {
	_, err := c.R.Run(ctx, c.cmd(strings.NewReader(sql), nil, "mysql", "-uroot", "--default-character-set=utf8mb4"))
	return err
}

// query runs a query and returns its rows, columns split.
func (c *Client) query(ctx context.Context, sql string) ([][]string, error) {
	out, err := c.R.Run(ctx, c.cmd(strings.NewReader(sql), nil, "mysql", "-uroot", "--default-character-set=utf8mb4", "--batch", "--skip-column-names"))
	if err != nil {
		return nil, err
	}
	var rows [][]string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		if sc.Text() != "" {
			rows = append(rows, strings.Split(sc.Text(), "\t"))
		}
	}
	return rows, nil
}

// Ping checks that MySQL answers.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.R.Run(ctx, c.cmd(nil, nil, "mysqladmin", "-uroot", "-h127.0.0.1", "ping", "--silent"))
	if err != nil {
		return fmt.Errorf("MySQL не отвечает (sitectl init, docker logs %s): %w", c.Container, err)
	}
	return nil
}

// DatabaseExists reports whether a database exists.
func (c *Client) DatabaseExists(ctx context.Context, name string) (bool, error) {
	if err := checkName(name); err != nil {
		return false, err
	}
	rows, err := c.query(ctx, "SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = "+quote(name)+";")
	return len(rows) > 0, err
}

// UserExists reports whether a MySQL user (any host) exists.
func (c *Client) UserExists(ctx context.Context, user string) (bool, error) {
	if err := checkUser(user); err != nil {
		return false, err
	}
	rows, err := c.query(ctx, "SELECT 1 FROM mysql.user WHERE User = "+quote(user)+";")
	return len(rows) > 0, err
}

// CreateDatabase creates a database in utf8mb4.
func (c *Client) CreateDatabase(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	return c.exec(ctx, "CREATE DATABASE `"+name+"` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;")
}

// DropDatabase removes a database; a missing one is fine.
func (c *Client) DropDatabase(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	return c.exec(ctx, "DROP DATABASE IF EXISTS `"+name+"`;")
}

// CreateUser creates a user that connects from the networks of containers, with all privileges on the databases
// matching pattern (a GRANT pattern: "stim\_%" or one database name).
func (c *Client) CreateUser(ctx context.Context, user, password, pattern string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	return c.exec(ctx, "CREATE USER "+account(user)+" IDENTIFIED BY "+quote(password)+";\n"+grant(user, pattern))
}

// Grant gives a user all privileges on the databases matching pattern.
func (c *Client) Grant(ctx context.Context, user, pattern string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	return c.exec(ctx, grant(user, pattern))
}

// SetPassword changes the password of a user.
func (c *Client) SetPassword(ctx context.Context, user, password string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	return c.exec(ctx, "ALTER USER "+account(user)+" IDENTIFIED BY "+quote(password)+";")
}

// DropUser removes a user; a missing one is fine.
func (c *Client) DropUser(ctx context.Context, user string) error {
	if err := checkUser(user); err != nil {
		return err
	}
	return c.exec(ctx, "DROP USER IF EXISTS "+account(user)+";")
}

// Size is the size of a database.
type Size struct {
	Name   string
	Bytes  int64
	Tables int
}

// Sizes returns the size and the number of tables of each database of the list (0 for an empty or missing one).
func (c *Client) Sizes(ctx context.Context, names []string) ([]Size, error) {
	if len(names) == 0 {
		return nil, nil
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		if err := checkName(n); err != nil {
			return nil, err
		}
		quoted[i] = quote(n)
	}
	rows, err := c.query(ctx, "SELECT TABLE_SCHEMA, COALESCE(SUM(DATA_LENGTH + INDEX_LENGTH), 0), COUNT(*) "+
		"FROM information_schema.TABLES WHERE TABLE_SCHEMA IN ("+strings.Join(quoted, ", ")+") GROUP BY TABLE_SCHEMA;")
	if err != nil {
		return nil, err
	}

	found := map[string]Size{}
	for _, r := range rows {
		if len(r) != 3 {
			continue
		}
		b, _ := strconv.ParseInt(r[1], 10, 64)
		t, _ := strconv.Atoi(r[2])
		found[r[0]] = Size{Name: r[0], Bytes: b, Tables: t}
	}
	out := make([]Size, 0, len(names))
	for _, n := range names {
		s := found[n]
		s.Name = n
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Import loads SQL into a database. The dump is filtered: GTID lines of another MySQL 8+/9 server can not be
// applied here (FilterDump).
func (c *Client) Import(ctx context.Context, name string, dump io.Reader) error {
	if err := checkName(name); err != nil {
		return err
	}
	_, err := c.R.Run(ctx, c.cmd(FilterDump(dump), io.Discard, "mysql", "-uroot", "--default-character-set=utf8mb4", name))
	return err
}

// Export writes a dump of a database: a consistent snapshot of InnoDB tables, with routines and triggers, without
// GTID lines, so it loads into any server.
func (c *Client) Export(ctx context.Context, name string, w io.Writer) error {
	if err := checkName(name); err != nil {
		return err
	}
	_, err := c.R.Run(ctx, c.cmd(nil, w, "mysqldump", "-uroot",
		"--single-transaction", "--routines", "--triggers", "--events",
		"--set-gtid-purged=OFF", "--no-tablespaces", "--default-character-set=utf8mb4",
		name))
	return err
}

func checkName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("имя базы %q", name)
	}
	return nil
}

func checkUser(user string) error {
	if !userRe.MatchString(user) {
		return fmt.Errorf("пользователь MySQL %q", user)
	}
	return nil
}

func account(user string) string {
	return quote(user) + "@'%'"
}

func grant(user, pattern string) string {
	// the pattern is "<slug>\_%" or a database name; both are checked names with an escaped "_"
	return "GRANT ALL PRIVILEGES ON `" + strings.ReplaceAll(pattern, "`", "") + "`.* TO " + account(user) + ";"
}

// quote writes a SQL string literal.
func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\x00", `\0`, "\n", `\n`, "\r", `\r`, "\x1a", `\Z`)
	return "'" + r.Replace(s) + "'"
}
