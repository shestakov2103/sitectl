package system

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/shestakov2103/sitectl/internal/run"
)

// HostStats is the state of the machine for "sitectl status".
type HostStats struct {
	MemTotal, MemAvailable   int64 // bytes
	SwapTotal, SwapFree      int64
	Load1, Load5, Load15     float64
	DiskTotal, DiskAvailable int64 // of the folder with the sites
	CPUs                     int
}

// ReadHostStats reads /proc (procDir, "/proc" on a server) and the file system of disk.
func ReadHostStats(procDir, disk string) (HostStats, error) {
	var st HostStats
	mem, err := readKV(filepath.Join(procDir, "meminfo"))
	if err != nil {
		return st, err
	}
	kb := func(k string) int64 {
		v, _ := strconv.ParseInt(strings.Fields(mem[k] + " 0")[0], 10, 64)
		return v * 1024
	}
	st.MemTotal, st.MemAvailable = kb("MemTotal"), kb("MemAvailable")
	st.SwapTotal, st.SwapFree = kb("SwapTotal"), kb("SwapFree")

	load, err := os.ReadFile(filepath.Join(procDir, "loadavg"))
	if err != nil {
		return st, err
	}
	if f := strings.Fields(string(load)); len(f) >= 3 {
		st.Load1, _ = strconv.ParseFloat(f[0], 64)
		st.Load5, _ = strconv.ParseFloat(f[1], 64)
		st.Load15, _ = strconv.ParseFloat(f[2], 64)
	}
	if cpu, err := os.ReadFile(filepath.Join(procDir, "cpuinfo")); err == nil {
		for _, line := range strings.Split(string(cpu), "\n") {
			if strings.HasPrefix(line, "processor") {
				st.CPUs++
			}
		}
	}

	var fs syscall.Statfs_t
	if err := syscall.Statfs(disk, &fs); err == nil {
		st.DiskTotal = int64(fs.Blocks) * int64(fs.Bsize)
		st.DiskAvailable = int64(fs.Bavail) * int64(fs.Bsize)
	}
	return st, nil
}

// readKV reads "Key:   value" lines.
func readKV(file string) (map[string]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, sc.Err()
}

// Banned returns how many addresses fail2ban blocks for SSH now.
func Banned(ctx context.Context, r run.Runner) (int, error) {
	out, err := r.Run(ctx, run.Cmd{Name: "fail2ban-client", Args: []string{"status", "sshd"}})
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		if _, v, ok := strings.Cut(line, "Currently banned:"); ok {
			return strconv.Atoi(strings.TrimSpace(v))
		}
	}
	return 0, fmt.Errorf("fail2ban: нет строки Currently banned")
}

// SecurityUpdates counts the packages with pending security updates (unattended-upgrades installs them daily).
func SecurityUpdates(ctx context.Context, r run.Runner) (int, error) {
	out, err := r.Run(ctx, run.Cmd{Name: "apt-get", Args: []string{"-s", "-o", "Debug::NoLocking=1", "upgrade"}})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "Inst ") && strings.Contains(strings.ToLower(line), "security") {
			n++
		}
	}
	return n, nil
}
