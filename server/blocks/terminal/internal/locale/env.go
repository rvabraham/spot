package locale

import (
	"strings"
	"sync"
)

func Env(env []string) []string {
	env = dropUnsupportedCategories(env)
	i := -1
	for j := len(env) - 1; j >= 0; j-- {
		if value, ok := strings.CutPrefix(env[j], "LANG="); ok {
			if value != "" {
				return env
			}
			i = j
			break
		}
	}
	for _, candidate := range localeCandidates() {
		if supportsLocale(candidate) {
			if i >= 0 {
				env = append([]string(nil), env...)
				env[i] = "LANG=" + candidate
				return env
			}
			return append(env, "LANG="+candidate)
		}
	}
	return env
}

func dropUnsupportedCategories(env []string) []string {
	var filtered []string
	for i, entry := range env {
		category, name, ok := strings.Cut(entry, "=")
		if ok && name != "" && !supportsCategory(category, name) {
			if filtered == nil {
				filtered = append(make([]string, 0, len(env)-1), env[:i]...)
			}
			continue
		}
		if filtered != nil {
			filtered = append(filtered, entry)
		}
	}
	if filtered == nil {
		return env
	}
	return filtered
}

var (
	mu      sync.Mutex
	answers = newCache()
)

func newCache() map[[2]string]bool { return make(map[[2]string]bool) }

func askCLocale(category, name string, probe func() bool) bool {
	mu.Lock()
	defer mu.Unlock()
	key := [2]string{category, name}
	if supported, ok := answers[key]; ok {
		return supported
	}
	supported := probe()
	answers[key] = supported
	return supported
}

func supportsLocale(name string) bool {
	return askCLocale("LC_ALL", name, func() bool { return probeLocale("LC_ALL", name) })
}

func supportsCategory(category, name string) bool {
	switch category {
	case "LC_ALL", "LC_COLLATE", "LC_CTYPE", "LC_MESSAGES", "LC_MONETARY", "LC_NUMERIC", "LC_TIME":
		return askCLocale(category, name, func() bool { return probeLocale(category, name) })
	default:
		return true
	}
}
