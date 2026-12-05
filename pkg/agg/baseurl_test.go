package agg

import (
	"testing"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
)

// A provider whose base URL holds an account ID (Cloudflare Workers AI) gets it
// from AGG_BASE_URL_<ID>, which also enables it, so the ID stays out of the
// public repo.
func TestBaseURLOverride_SetsTheURLAndEnablesTheProvider(t *testing.T) {
	t.Setenv("AGG_BASE_URL_CLOUDFLARE_WORKERS_AI", " https://api.example/accounts/abc/ai/v1 ")
	cfg := &config.Config{Providers: []config.ProviderConfig{
		{ID: "cloudflare-workers-ai", BaseURL: "https://api.example/accounts/YOUR_ACCOUNT_ID/ai/v1", Enabled: false},
		{ID: "groq", BaseURL: "https://groq.example/v1", Enabled: true},
		{ID: "mistral", BaseURL: "https://mistral.example/v1", Enabled: false},
	}}
	applyBaseURLs(cfg)
	cf, groq, mistral := cfg.Providers[0], cfg.Providers[1], cfg.Providers[2]
	if cf.BaseURL != "https://api.example/accounts/abc/ai/v1" || !cf.Enabled {
		t.Fatalf("cloudflare %q enabled %v", cf.BaseURL, cf.Enabled)
	}
	if groq.BaseURL != "https://groq.example/v1" || !groq.Enabled || mistral.Enabled {
		t.Fatalf("providers without an override changed: %+v %+v", groq, mistral)
	}
}

func TestBaseURLOverride_EmptyChangesNothing(t *testing.T) {
	t.Setenv("AGG_BASE_URL_GROQ", "  ")
	cfg := &config.Config{Providers: []config.ProviderConfig{{ID: "groq", BaseURL: "https://groq.example/v1"}}}
	applyBaseURLs(cfg)
	if cfg.Providers[0].BaseURL != "https://groq.example/v1" || cfg.Providers[0].Enabled {
		t.Fatalf("got %+v", cfg.Providers[0])
	}
}

func TestReloaded_AppliesBaseURLOverrides(t *testing.T) {
	setup(t)
	t.Setenv("AGG_BASE_URL_OTHER", "https://other.example/v1")
	cfg := loadedConfig()
	cfg.Providers[1].Enabled = false
	a, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Reloaded(cfg)
	if cfg.Providers[1].BaseURL != "https://other.example/v1" || !cfg.Providers[1].Enabled {
		t.Fatalf("got %+v", cfg.Providers[1])
	}
}
