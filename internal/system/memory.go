package system

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// MemTotal returns the memory of the server in bytes from /proc/meminfo, 0 when it is unknown (not Linux).
func MemTotal() int64 {
	return memTotal("/proc/meminfo")
}

func memTotal(file string) int64 {
	f, err := os.Open(file)
	if err != nil {
		return 0
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "MemTotal:" {
			kb, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				return 0
			}
			return kb << 10
		}
	}
	return 0
}
