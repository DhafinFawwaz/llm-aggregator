// Package agg wires the fork's features (runtime Key management, per-Key
// Usage, the web UI) into upstream's proxy. cmd/free-llm-proxy/main.go calls
// it at Seam S3 (FORK.md): Load after config.Load, Attach after
// proxy.NewServer, Reloaded in the config.Watch callback.
package agg

import (
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/admin"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/keystore"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/usage"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/web"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
)

// Server is the part of *proxy.Server the fork uses.
type Server interface {
	Config() *config.Config
	Catalog() *catalog.Catalog
	RateLimiter() *ratelimit.GlobalTracker
	UpdateConfig(*config.Config) error
	Mount(pattern string, h http.Handler)
	AuthToken() string
}

var _ Server = (*proxy.Server)(nil)

// App holds the fork's state for one running proxy.
type App struct {
	Keys  *keystore.Store
	Usage *usage.Tracker
	srv   Server
}

// DataDir is where the fork keeps its files: $AGG_DATA_DIR, or
// ~/.free-llm-proxy-router/agg beside upstream's usage.json, so one volume
// keeps both.
func DataDir() string {
	if d := os.Getenv("AGG_DATA_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".free-llm-proxy-router", "agg")
	}
	return filepath.Join(home, ".free-llm-proxy-router", "agg")
}

// Load opens the keystore and makes it the source of keys for cfg.
func Load(cfg *config.Config) (*App, error) {
	ks, err := keystore.Open(filepath.Join(DataDir(), "keys.json"))
	if err != nil {
		return nil, err
	}
	u, err := usage.Load(usagePath())
	if err != nil {
		log.Printf("key usage unreadable (starting fresh): %v", err)
	}
	a := &App{Keys: ks, Usage: u}
	a.Reloaded(cfg)
	catalogReplica(cfg)
	return a, nil
}

// catalogReplica turns on upstream's git-sync replica role from the
// environment, so a deploy without config.yaml still pulls a fresh catalog
// (T18): AGG_CATALOG_URL is the raw catalog URL (upstream commits a refreshed
// configs/catalog.json weekly), AGG_CATALOG_PULL_INTERVAL how often (24h).
// main.go starts the sync after Load, and catalog.Watch hot-reloads what it
// writes. A git_sync already set in config.yaml wins.
func catalogReplica(cfg *config.Config) {
	url := os.Getenv("AGG_CATALOG_URL")
	if url == "" || cfg.Catalog.GitSync.Enabled {
		return
	}
	interval := os.Getenv("AGG_CATALOG_PULL_INTERVAL")
	if interval == "" {
		interval = "24h"
	}
	gs := &cfg.Catalog.GitSync
	gs.Enabled, gs.RemoteURL, gs.PullInterval = true, url, interval
	log.Printf("llm-aggregator: catalog replica of %s every %s", url, interval)
}

func usagePath() string { return filepath.Join(DataDir(), "key-usage.json") }

// SaveState persists per-Key Usage. Called from upstream's saveState in
// main.go (every 5 minutes and on shutdown).
func (a *App) SaveState() {
	if err := a.Usage.Save(usagePath()); err != nil {
		log.Printf("saving key usage: %v", err)
	}
}

// Reloaded prepares a freshly loaded config (config.Watch) before upstream
// swaps it in: keys new to the environment join the store, then the store's
// keys replace the environment's.
func (a *App) Reloaded(cfg *config.Config) {
	if n, err := a.Keys.Import(cfg); err != nil {
		log.Printf("keystore: import: %v", err)
	} else if n > 0 {
		log.Printf("keystore: imported %d key(s) from the environment into %s", n, DataDir())
	}
	a.Keys.Apply(cfg)
	applyBaseURLs(cfg)
}

// Attach connects the App to the running server: it mounts the /api/*
// routes, and every keystore change swaps in a config that carries the new
// keys, without a restart.
func (a *App) Attach(srv Server) {
	a.srv = srv
	a.Keys.OnChange(a.applyKeys)
	proxy.SetAttemptObserver(a.Usage.Observe)
	var limiter admin.Limiter
	if rl := srv.RateLimiter(); rl != nil {
		limiter = rl
	}
	admin.Register(srv.Mount, admin.Deps{
		Keys:    a.Keys,
		Usage:   a.Usage,
		Limiter: limiter,
		Config:  srv.Config,
		Catalog: srv.Catalog,
		Token:   srv.AuthToken,
		Admin:   func() string { return os.Getenv("AGG_ADMIN_TOKEN") },
	})
	web.Register(srv.Mount)
}

func (a *App) applyKeys() {
	cur := a.srv.Config()
	if cur == nil {
		return
	}
	next := *cur
	next.Providers = append([]config.ProviderConfig(nil), cur.Providers...)
	a.Keys.Apply(&next)
	if err := a.srv.UpdateConfig(&next); err != nil {
		log.Printf("keystore: applying keys rejected: %v", err)
	}
}
