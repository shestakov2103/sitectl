package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/shestakov2103/sitectl/internal/i18n"
)

// Every key the menu asks for is in the Russian catalog: a missing one would show up as "tui.something" on screen.
func TestCatalogHasEveryKey(t *testing.T) {
	keyRe := regexp.MustCompile(`"((?:tui|app)\.[a-z_.]+)"`)
	files, _ := filepath.Glob("*.go")
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range keyRe.FindAllStringSubmatch(string(data), -1) {
			seen++
			if !i18n.Has(m[1]) {
				t.Errorf("%s: key %q is not in the catalog", f, m[1])
			}
		}
	}
	if seen < 100 {
		t.Errorf("only %d keys found: the pattern is wrong", seen)
	}
}
