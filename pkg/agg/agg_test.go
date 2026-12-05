package agg

import (
	"net/http"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/keystore"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
)

type fakeServer struct {
	mu      sync.Mutex
	cfg     *config.Config
	updates int
}

func (f *fakeServer) Config() *config.Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

func (f *fakeServer) UpdateConfig(c *config.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfg = c
	f.updates++
	return nil
}

func (f *fakeServer) Catalog() *catalog.Catalog             { return nil }
func (f *fakeServer) RateLimiter() *ratelimit.GlobalTracker { return nil }
func (f *fakeServer) Mount(string, http.Handler)            {}
func (f *fakeServer) AuthToken() string                     { return "" }

func setup(t *testing.T) (dataDir string) {
	t.Helper()
	dataDir = t.TempDir()
	t.Setenv("AGG_DATA_DIR", dataDir)
	for _, p := range []string{"testprov", "other"} {
		env := keystore.EnvName(p)
		t.Setenv(env, "")
		for i := 2; i <= keystore.MaxKeysPerProvider; i++ {
			t.Setenv(env+"_"+string(rune('0'+i)), "")
		}
	}
	t.Setenv("TESTPROV_UPSTREAM_KEY", "env-k1")
	return dataDir
}

func loadedConfig() *config.Config {
	return &config.Config{Providers: []config.ProviderConfig{
		{ID: "testprov", Enabled: true, APIKeyEnv: "TESTPROV_UPSTREAM_KEY"},
		{ID: "other", Enabled: true, APIKeyEnv: "OTHER_UPSTREAM_KEY"},
	}}
}

func TestLoad_ImportsEnvKeysAndAppliesThem(t *testing.T) {
	dataDir := setup(t)
	cfg := loadedConfig()
	app, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Providers[0].AllKeys(); !reflect.DeepEqual(got, []string{"env-k1"}) {
		t.Errorf("AllKeys after Load = %v, want [env-k1]", got)
	}
	if !cfg.Providers[1].MissingKey() {
		t.Errorf("provider without keys got %v", cfg.Providers[1].AllKeys())
	}
	if app.Keys == nil || len(app.Keys.Keys()) != 1 {
		t.Fatalf("store holds %v", app.Keys)
	}
	if _, err := keystore.Open(filepath.Join(dataDir, "keys.json")); err != nil {
		t.Errorf("keys file not under AGG_DATA_DIR: %v", err)
	}
}

func TestStoreChange_ReachesTheRunningServer(t *testing.T) {
	setup(t)
	cfg := loadedConfig()
	app, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := &fakeServer{cfg: cfg}
	app.Attach(srv)
	defer proxy.SetAttemptObserver(nil)

	k, err := app.Keys.Add("other", "new-key", "")
	if err != nil {
		t.Fatal(err)
	}
	live := srv.Config()
	if srv.updates != 1 || live == cfg {
		t.Fatalf("store change did not swap in a new config (updates=%d)", srv.updates)
	}
	if got := live.Providers[1].AllKeys(); !reflect.DeepEqual(got, []string{"new-key"}) {
		t.Errorf("live AllKeys = %v, want [new-key]", got)
	}

	if err := app.Keys.Delete(k.ID); err != nil {
		t.Fatal(err)
	}
	if !srv.Config().Providers[1].MissingKey() {
		t.Errorf("deleted key still served: %v", srv.Config().Providers[1].AllKeys())
	}
}

func TestReloaded_ConfigFileReloadKeepsStoreKeys(t *testing.T) {
	setup(t)
	app, err := Load(loadedConfig())
	if err != nil {
		t.Fatal(err)
	}
	ids := app.Keys.Keys()
	if err := app.Keys.Delete(ids[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Keys.Add("testprov", "ui-key", ""); err != nil {
		t.Fatal(err)
	}

	// config.Watch hands over a freshly loaded config, env names and all.
	reloaded := loadedConfig()
	app.Reloaded(reloaded)
	if got := reloaded.Providers[0].AllKeys(); !reflect.DeepEqual(got, []string{"ui-key"}) {
		t.Errorf("AllKeys after config reload = %v, want [ui-key] (env-k1 was deleted)", got)
	}
}

func TestDataDir(t *testing.T) {
	t.Setenv("AGG_DATA_DIR", "/srv/agg")
	if DataDir() != "/srv/agg" {
		t.Errorf("DataDir = %q", DataDir())
	}
	t.Setenv("AGG_DATA_DIR", "")
	t.Setenv("HOME", "/home/u")
	if want := "/home/u/.free-llm-proxy-router/agg"; DataDir() != want {
		t.Errorf("default DataDir = %q, want %q", DataDir(), want)
	}
}

func TestSaveState_PersistsUsageUnderTheDataDir(t *testing.T) {
	setup(t)
	app, err := Load(loadedConfig())
	if err != nil {
		t.Fatal(err)
	}
	app.Usage.Observe(proxy.AttemptInfo{Provider: "testprov", Model: "m", KeyFingerprint: "abcd1234", Status: 200, Outcome: "success"})
	app.SaveState()
	again, err := Load(loadedConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Usage.Key("abcd1234"); !ok {
		t.Error("usage not reloaded from the data dir")
	}
}
