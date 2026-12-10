package sandbox

import (
	"os"
	"strings"
	"sync"
)

var (
	sensitiveEnvMu sync.RWMutex
	sensitiveEnv   = map[string]bool{}
)

func markSensitiveEnv(names ...string) {
	sensitiveEnvMu.Lock()
	defer sensitiveEnvMu.Unlock()
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			sensitiveEnv[strings.ToUpper(n)] = true
		}
	}
}

func isSensitiveEnv(name string) bool {
	upper := strings.ToUpper(name)
	for _, prefix := range []string{
		"AGENTRUN_",
		"MISTRAL_",
		"OPENAI_",
		"ANTHROPIC_",
		"DISCORD_",
		"TELEGRAM_",
	} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	switch upper {
	case "RELAY_KEY", "ATRUI_RELAY_KEY", "ATRUI_LOG_WEBHOOK_URL":
		return true
	}
	sensitiveEnvMu.RLock()
	marked := sensitiveEnv[upper]
	sensitiveEnvMu.RUnlock()
	return marked
}

func scrubbedEnv(extra ...string) []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+len(extra))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if isSensitiveEnv(name) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, extra...)
}
