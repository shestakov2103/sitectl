// Package i18n holds the texts sitectl shows to people, by key, in each language. The code asks for a key with T;
// the words live in the catalogs (ru.go). A new language is a new catalog: the code does not change.
//
// Russian is the language of the project and the fallback: a key missing in another language is shown in Russian,
// a key missing everywhere is shown as is, so a forgotten text is visible, not empty.
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

// Lang is a language code: "ru", "en".
type Lang string

const Default Lang = "ru"

var (
	mu       sync.RWMutex
	catalogs = map[Lang]map[string]string{}
	current  = Default
)

// Register adds or extends the catalog of a language; the catalogs call it from init.
func Register(lang Lang, messages map[string]string) {
	mu.Lock()
	defer mu.Unlock()
	if catalogs[lang] == nil {
		catalogs[lang] = map[string]string{}
	}
	for k, v := range messages {
		catalogs[lang][k] = v
	}
}

// SetLang chooses the language; one without a catalog falls back to Russian text by text.
func SetLang(lang Lang) {
	mu.Lock()
	defer mu.Unlock()
	current = lang
}

// Current is the chosen language.
func Current() Lang {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// FromEnv picks the language from SITECTL_LANG, else from LANG (ru_RU.UTF-8 → ru); without a catalog for it,
// Russian.
func FromEnv() Lang {
	for _, v := range []string{os.Getenv("SITECTL_LANG"), os.Getenv("LANG")} {
		code := strings.ToLower(v)
		if i := strings.IndexAny(code, "_.-"); i > 0 {
			code = code[:i]
		}
		mu.RLock()
		_, ok := catalogs[Lang(code)]
		mu.RUnlock()
		if ok {
			return Lang(code)
		}
	}
	return Default
}

func lookup(key string) (string, bool) {
	mu.RLock()
	defer mu.RUnlock()
	if s, ok := catalogs[current][key]; ok {
		return s, true
	}
	s, ok := catalogs[Default][key]
	return s, ok
}

// T returns the text of a key; with args it is a format (fmt.Sprintf).
func T(key string, args ...any) string {
	s, ok := lookup(key)
	if !ok {
		s = key
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// N returns the text of a key for the number n: the catalog has key.one, key.few, key.many (Russian: 1 сайт, 2 сайта,
// 5 сайтов; English: one and many). The text gets n as its first argument.
func N(key string, n int, args ...any) string {
	form := pluralForm(Current(), n)
	if _, ok := lookup(key + "." + form); !ok {
		form = pluralForm(Default, n)
	}
	return T(key+"."+form, append([]any{n}, args...)...)
}

func pluralForm(lang Lang, n int) string {
	if n < 0 {
		n = -n
	}
	if lang != "ru" {
		if n == 1 {
			return "one"
		}
		return "many"
	}
	n %= 100
	switch {
	case n >= 11 && n <= 14:
		return "many"
	case n%10 == 1:
		return "one"
	case n%10 >= 2 && n%10 <= 4:
		return "few"
	}
	return "many"
}

// Has reports whether a key (or, for N, its .one form) is in the Russian catalog.
func Has(key string) bool {
	mu.RLock()
	defer mu.RUnlock()
	_, ok := catalogs[Default][key]
	if !ok {
		_, ok = catalogs[Default][key+".one"]
	}
	return ok
}
