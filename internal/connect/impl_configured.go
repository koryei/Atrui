package connect

import (
	"os"
	"path/filepath"

	"github.com/koryei/atrui/internal/pool"
)

func configured(dir string) bool {
	roster, err := pool.Load(filepath.Join(dir, rosterFile))
	if err != nil {
		return false
	}
	env, _ := readEnv(filepath.Join(dir, envFile))
	for _, a := range roster.ListAccounts() {
		if a.APIKeyEnv == "" && a.ProviderType == pool.ProviderOpenAICompatible && isLoopbackAddress(a.BaseURL) {
			return true
		}
		// A key exported in the shell counts as much as one in .env.
		if isReal(env[a.APIKeyEnv]) || isReal(os.Getenv(a.APIKeyEnv)) {
			return true
		}
	}
	for _, s := range roster.ListSeats() {
		if entries, err := os.ReadDir(s.Home); err == nil && len(entries) > 0 {
			return true
		}
	}
	return false
}
