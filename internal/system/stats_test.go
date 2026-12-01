package system

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/shestakov2103/sitectl/internal/run"
)

func TestReadHostStats(t *testing.T) {
	proc := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(proc, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("meminfo", "MemTotal:        4028580 kB\nMemFree:          212340 kB\nMemAvailable:    2014290 kB\n"+
		"SwapTotal:       2097148 kB\nSwapFree:        2097148 kB\n")
	write("loadavg", "0.52 0.41 0.30 1/389 12345\n")
	write("cpuinfo", "processor\t: 0\nmodel name\t: x\n\nprocessor\t: 1\nmodel name\t: x\n")

	st, err := ReadHostStats(proc, proc)
	if err != nil {
		t.Fatal(err)
	}
	if st.MemTotal != 4028580*1024 || st.MemAvailable != 2014290*1024 || st.SwapTotal != 2097148*1024 ||
		st.SwapFree != st.SwapTotal || st.Load1 != 0.52 || st.Load15 != 0.30 || st.CPUs != 2 {
		t.Errorf("%+v", st)
	}
	if st.DiskTotal <= 0 || st.DiskAvailable <= 0 || st.DiskAvailable > st.DiskTotal {
		t.Errorf("disk: %d of %d", st.DiskAvailable, st.DiskTotal)
	}
	if _, err := ReadHostStats(filepath.Join(proc, "none"), proc); err == nil {
		t.Error("missing /proc must be an error")
	}
}

func TestBannedAndUpdates(t *testing.T) {
	f := (&run.Fake{}).
		On("fail2ban-client status sshd", "Status for the jail: sshd\n|- Filter\n|  |- Currently failed:\t2\n"+
			"`- Actions\n   |- Currently banned:\t3\n   `- Banned IP list:\t1.2.3.4 5.6.7.8 9.9.9.9\n", nil).
		On("apt-get -s", "Inst libssl3 [3.0.15-1] (3.0.16-1~deb12u1 Debian-Security:12/stable-security [amd64])\n"+
			"Inst tzdata [2024a] (2025b Debian:12.11/stable [all])\n"+
			"Inst openssl [3.0.15-1] (3.0.16-1~deb12u1 Debian-Security:12/stable-security [amd64])\nConf libssl3\n", nil)
	if n, err := Banned(context.Background(), f); err != nil || n != 3 {
		t.Errorf("banned %d %v", n, err)
	}
	if n, err := SecurityUpdates(context.Background(), f); err != nil || n != 2 {
		t.Errorf("updates %d %v", n, err)
	}
	if _, err := Banned(context.Background(), (&run.Fake{}).On("fail2ban-client", "nonsense", nil)); err == nil {
		t.Error("unreadable fail2ban output accepted")
	}
}
