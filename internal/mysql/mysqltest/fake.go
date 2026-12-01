package mysqltest

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/shestakov2103/sitectl/internal/mysql"
)

// Fake is MySQL in memory, for unit tests of the app and the command line.
type Fake struct {
	Down      bool
	Databases map[string]string // name -> content
	Users     map[string]string // user -> password
	Grants    map[string][]string
}

// New returns an empty MySQL.
func New() *Fake {
	return &Fake{Databases: map[string]string{}, Users: map[string]string{}, Grants: map[string][]string{}}
}

// ErrDown is returned by every call while Down is set.
var ErrDown = errors.New("MySQL не отвечает")

func (m *Fake) Ping(context.Context) error {
	if m.Down {
		return ErrDown
	}
	return nil
}
func (m *Fake) DatabaseExists(_ context.Context, n string) (bool, error) {
	_, ok := m.Databases[n]
	return ok, nil
}
func (m *Fake) UserExists(_ context.Context, u string) (bool, error) {
	_, ok := m.Users[u]
	return ok, nil
}
func (m *Fake) CreateDatabase(_ context.Context, n string) error {
	if _, ok := m.Databases[n]; ok {
		return errors.New("database exists")
	}
	m.Databases[n] = ""
	return nil
}
func (m *Fake) DropDatabase(_ context.Context, n string) error {
	delete(m.Databases, n)
	return nil
}
func (m *Fake) CreateUser(_ context.Context, u, p, pattern string) error {
	if _, ok := m.Users[u]; ok {
		return errors.New("user exists")
	}
	m.Users[u] = p
	m.Grants[u] = []string{pattern}
	return nil
}
func (m *Fake) Grant(_ context.Context, u, pattern string) error {
	m.Grants[u] = append(m.Grants[u], pattern)
	return nil
}
func (m *Fake) SetPassword(_ context.Context, u, p string) error { m.Users[u] = p; return nil }
func (m *Fake) DropUser(_ context.Context, u string) error {
	delete(m.Users, u)
	delete(m.Grants, u)
	return nil
}
func (m *Fake) Sizes(_ context.Context, names []string) ([]mysql.Size, error) {
	var out []mysql.Size
	for _, n := range names {
		out = append(out, mysql.Size{Name: n, Bytes: int64(len(m.Databases[n])), Tables: strings.Count(m.Databases[n], "CREATE TABLE")})
	}
	return out, nil
}
func (m *Fake) Import(_ context.Context, n string, r io.Reader) error {
	data, err := io.ReadAll(r)
	m.Databases[n] += string(data)
	return err
}
func (m *Fake) Export(_ context.Context, n string, w io.Writer) error {
	_, err := io.WriteString(w, m.Databases[n])
	return err
}
