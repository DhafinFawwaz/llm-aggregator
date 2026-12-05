package agg

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
)

const testCatalog = `{"version":1,"entries":[{"provider_id":"groq","model_id":"m1","is_free":true}]}`

// TestCatalogURL_TurnsOnUpstreamReplica is T18: AGG_CATALOG_URL makes the
// deploy pull a fresh catalog through upstream's own replica loop, which
// writes cfg.Catalog.Path for catalog.Watch to hot-reload.
func TestCatalogURL_TurnsOnUpstreamReplica(t *testing.T) {
	setup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, testCatalog)
	}))
	defer srv.Close()
	t.Setenv("AGG_CATALOG_URL", srv.URL+"/catalog.json")
	t.Setenv("AGG_CATALOG_PULL_INTERVAL", "")

	cfg := &config.Config{}
	cfg.Catalog.Path = filepath.Join(t.TempDir(), "catalog.json")
	if _, err := Load(cfg); err != nil {
		t.Fatal(err)
	}
	gs := cfg.Catalog.GitSync
	if !gs.Enabled || gs.RemoteURL != srv.URL+"/catalog.json" || gs.PullInterval != "24h" {
		t.Fatalf("git_sync after Load = %+v, want replica of the URL every 24h", gs)
	}

	// The same call main.go makes; no catalog file yet, so it pulls at once.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	catalog.StartSync(ctx, cfg.Catalog.Path, catalog.GitSyncConfig(gs), nil)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, err := catalog.Load(cfg.Catalog.Path); err == nil && len(c.Entries) == 1 {
			break
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(cfg.Catalog.Path)
			t.Fatalf("catalog not pulled into %s (have %q)", cfg.Catalog.Path, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCatalogURL_LeavesConfiguredSyncAlone(t *testing.T) {
	setup(t)
	t.Setenv("AGG_CATALOG_URL", "https://example.invalid/catalog.json")
	t.Setenv("AGG_CATALOG_PULL_INTERVAL", "6h")

	cfg := &config.Config{}
	cfg.Catalog.GitSync.Enabled, cfg.Catalog.GitSync.AutoPush, cfg.Catalog.GitSync.ScanInterval = true, true, "168h"
	if _, err := Load(cfg); err != nil {
		t.Fatal(err)
	}
	if gs := cfg.Catalog.GitSync; gs.RemoteURL != "" || !gs.AutoPush {
		t.Errorf("git_sync from config.yaml was overridden: %+v", gs)
	}

	off := &config.Config{}
	t.Setenv("AGG_CATALOG_URL", "")
	if _, err := Load(off); err != nil {
		t.Fatal(err)
	}
	if off.Catalog.GitSync.Enabled {
		t.Errorf("git_sync enabled without AGG_CATALOG_URL")
	}

	custom := &config.Config{}
	t.Setenv("AGG_CATALOG_URL", "https://example.invalid/catalog.json")
	if _, err := Load(custom); err != nil {
		t.Fatal(err)
	}
	if custom.Catalog.GitSync.PullInterval != "6h" {
		t.Errorf("pull interval = %q, want AGG_CATALOG_PULL_INTERVAL", custom.Catalog.GitSync.PullInterval)
	}
}
