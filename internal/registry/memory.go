package registry

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var memoryRe = regexp.MustCompile(`^([0-9]+)([kmg])$`)

// ParseMemory turns a memory size like 512m or 1g (the docker and compose notation) into bytes.
func ParseMemory(s string) (int64, error) {
	m := memoryRe.FindStringSubmatch(strings.ToLower(s))
	if m == nil {
		return 0, fmt.Errorf("%q, нужен размер вида 512m или 1g", s)
	}

	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("%q, нужен размер больше нуля", s)
	}

	shift := map[string]uint{"k": 10, "m": 20, "g": 30}[m[2]]
	if n > (1<<62)>>shift {
		return 0, fmt.Errorf("%q, слишком много", s)
	}
	return n << shift, nil
}
