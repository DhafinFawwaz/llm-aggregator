package agg

import (
	"os"
	"strings"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/keystore"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
)

// applyBaseURLs sets a Provider's base URL from AGG_BASE_URL_<ID> (the ID as
// keystore.EnvName spells it, for example AGG_BASE_URL_CLOUDFLARE_WORKERS_AI)
// and enables it. Some base URLs hold an account ID (Cloudflare Workers AI);
// the config loader does not expand variables and config.example.yaml is
// public, so the URL comes from the deployment's environment instead.
func applyBaseURLs(cfg *config.Config) {
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		name := "AGG_BASE_URL_" + strings.TrimPrefix(keystore.EnvName(p.ID), "AGG_KEY_")
		if url := strings.TrimSpace(os.Getenv(name)); url != "" {
			p.BaseURL, p.Enabled = url, true
		}
	}
}
