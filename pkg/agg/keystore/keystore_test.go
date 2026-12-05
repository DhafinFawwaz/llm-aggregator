package keystore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
)

// managedSlots registers cleanup for every env var Apply may write for the
// given providers, so tests never leak keys into each other.
func managedSlots(t *testing.T, providers ...string) {
	t.Helper()
	for _, p := range providers {
		for _, n := range slotNames(EnvName(p)) {
			t.Setenv(n, "")
		}
	}
}

func testConfig(providers ...config.ProviderConfig) *config.Config {
	return &config.Config{Providers: providers}
}

func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agg", "keys.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestAdd_IDIsFingerprintAndDuplicatesAreRejected(t *testing.T) {
	s, _ := open(t)
	k, err := s.Add("groq", "gsk_secret_1", "personal")
	if err != nil {
		t.Fatal(err)
	}
	if k.ID != proxy.KeyFingerprint("gsk_secret_1") || k.Provider != "groq" || k.Label != "personal" || !k.Enabled {
		t.Errorf("added key = %+v", k)
	}
	if _, err := s.Add("groq", "gsk_secret_1", ""); !errors.Is(err, ErrDuplicate) {
		t.Errorf("second add err = %v, want ErrDuplicate", err)
	}
	if _, err := s.Add("groq", "  ", ""); err == nil {
		t.Error("blank secret accepted")
	}
	if _, err := s.Add("", "x", ""); err == nil {
		t.Error("blank provider accepted")
	}
}

func TestSave_AtomicPrivateFileThatRoundTrips(t *testing.T) {
	s, path := open(t)
	if _, err := s.Add("groq", "k1", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add("gemini", "k2", "b"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("keys file mode = %v, want 0600", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("data dir holds %d entries, want only keys.json (no temp files)", len(entries))
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Keys(), again.Keys()) {
		t.Errorf("reopened keys differ:\n%+v\n%+v", s.Keys(), again.Keys())
	}
}

func TestOpen_CorruptFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("corrupt keys file opened without error; deleted keys could come back")
	}
}

func TestApply_EnabledKeysInUserOrder(t *testing.T) {
	managedSlots(t, "testprov")
	s, _ := open(t)
	a, _ := s.Add("testprov", "ka", "")
	b, _ := s.Add("testprov", "kb", "")
	c, _ := s.Add("testprov", "kc", "")
	if err := s.Move(c.ID, 0); err != nil { // user order: c, a, b
		t.Fatal(err)
	}
	off := false
	if _, err := s.Update(a.ID, Patch{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	_ = b

	cfg := testConfig(config.ProviderConfig{ID: "testprov", APIKeyEnv: "TESTPROV_UPSTREAM_KEY", APIKey: "literal"})
	s.Apply(cfg)

	p := cfg.Providers[0]
	if p.APIKeyEnv != EnvName("testprov") || p.APIKey != "" {
		t.Errorf("provider auth = env %q key %q, want managed env and no literal", p.APIKeyEnv, p.APIKey)
	}
	if got := p.AllKeys(); !reflect.DeepEqual(got, []string{"kc", "kb"}) {
		t.Errorf("AllKeys = %v, want [kc kb] (c moved first, a disabled)", got)
	}
}

func TestApply_RemovingKeysClearsTheirSlots(t *testing.T) {
	managedSlots(t, "testprov")
	s, _ := open(t)
	a, _ := s.Add("testprov", "ka", "")
	b, _ := s.Add("testprov", "kb", "")
	cfg := testConfig(config.ProviderConfig{ID: "testprov", APIKeyEnv: "TESTPROV_UPSTREAM_KEY"})
	s.Apply(cfg)
	if n := cfg.Providers[0].NumKeys(); n != 2 {
		t.Fatalf("NumKeys = %d, want 2", n)
	}
	if err := s.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(a.ID); err != nil {
		t.Fatal(err)
	}
	s.Apply(cfg)
	if !cfg.Providers[0].MissingKey() {
		t.Errorf("after deleting every key, AllKeys = %v; the provider must be skipped", cfg.Providers[0].AllKeys())
	}
}

func TestApply_AtMostNineKeysReachAProvider(t *testing.T) {
	managedSlots(t, "testprov")
	s, _ := open(t)
	for i := 0; i < 11; i++ {
		if _, err := s.Add("testprov", string(rune('a'+i))+"-key", ""); err != nil {
			t.Fatal(err)
		}
	}
	cfg := testConfig(config.ProviderConfig{ID: "testprov", APIKeyEnv: "X"})
	s.Apply(cfg)
	if n := cfg.Providers[0].NumKeys(); n != MaxKeysPerProvider {
		t.Errorf("NumKeys = %d, want %d (upstream reads ENV, ENV_2..ENV_9)", n, MaxKeysPerProvider)
	}
}

func TestApply_KeylessProviderStaysKeylessUnlessKeysAreAdded(t *testing.T) {
	managedSlots(t, "ollama", "llm7")
	s, _ := open(t)
	if _, err := s.Add("llm7", "tok", ""); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(
		config.ProviderConfig{ID: "ollama"},
		config.ProviderConfig{ID: "llm7"},
	)
	s.Apply(cfg)
	if cfg.Providers[0].APIKeyEnv != "" {
		t.Errorf("keyless provider got APIKeyEnv %q", cfg.Providers[0].APIKeyEnv)
	}
	if got := cfg.Providers[1].AllKeys(); !reflect.DeepEqual(got, []string{"tok"}) {
		t.Errorf("llm7 AllKeys = %v, want [tok]", got)
	}
}

func TestImport_SeedsFromEnvAndDeletedKeysStayDeleted(t *testing.T) {
	managedSlots(t, "testprov")
	t.Setenv("TESTPROV_UPSTREAM_KEY", "env-k1")
	t.Setenv("TESTPROV_UPSTREAM_KEY_2", "env-k2")
	fresh := func() *config.Config { // what config.Load returns on every (re)load
		return testConfig(config.ProviderConfig{ID: "testprov", APIKeyEnv: "TESTPROV_UPSTREAM_KEY"})
	}
	s, path := open(t)

	n, err := s.Import(fresh())
	if err != nil || n != 2 {
		t.Fatalf("first import = %d, %v; want 2 keys", n, err)
	}
	if n, _ := s.Import(fresh()); n != 0 {
		t.Errorf("second import added %d keys, want 0 (already known)", n)
	}
	keys := s.Keys()
	if keys[0].Secret != "env-k1" || keys[1].Secret != "env-k2" || keys[0].Label != "TESTPROV_UPSTREAM_KEY" {
		t.Errorf("imported keys = %+v, want env order and env-name labels", keys)
	}

	if err := s.Delete(keys[0].ID); err != nil {
		t.Fatal(err)
	}
	// Restart: reopen from disk, reload config, import again.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := fresh()
	if n, _ := s2.Import(cfg); n != 0 {
		t.Errorf("import after delete added %d keys; a deleted env key must not come back", n)
	}
	s2.Apply(cfg)
	if got := cfg.Providers[0].AllKeys(); !reflect.DeepEqual(got, []string{"env-k2"}) {
		t.Errorf("AllKeys after delete+restart = %v, want [env-k2]", got)
	}

	// Adding the deleted secret again by hand brings it back.
	if _, err := s2.Add("testprov", "env-k1", ""); err != nil {
		t.Fatalf("re-adding a deleted key: %v", err)
	}
}

func TestImport_OfAnAppliedConfigIsANoOp(t *testing.T) {
	managedSlots(t, "testprov")
	s, _ := open(t)
	if _, err := s.Add("testprov", "k1", ""); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(config.ProviderConfig{ID: "testprov", APIKeyEnv: "TESTPROV_UPSTREAM_KEY"})
	s.Apply(cfg)
	if n, err := s.Import(cfg); n != 0 || err != nil {
		t.Errorf("import of an applied config = %d, %v; want 0, nil", n, err)
	}
}

func TestChanges_NotifyOnChangeAfterSaving(t *testing.T) {
	s, path := open(t)
	calls := 0
	s.OnChange(func() {
		calls++
		if _, err := os.Stat(path); err != nil {
			t.Errorf("OnChange ran before the file was saved: %v", err)
		}
	})
	k, _ := s.Add("groq", "k1", "")
	label := "renamed"
	_, _ = s.Update(k.ID, Patch{Label: &label})
	_ = s.Move(k.ID, 0)
	_ = s.Delete(k.ID)
	if calls != 4 {
		t.Errorf("OnChange calls = %d, want 4", calls)
	}
	if err := s.Delete("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete unknown err = %v, want ErrNotFound", err)
	}
	if calls != 4 {
		t.Errorf("a failed change notified OnChange")
	}
}

func TestConcurrentChanges(t *testing.T) {
	s, path := open(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := s.Add("groq", "key-"+string(rune('A'+i)), ""); err != nil {
				t.Error(err)
			}
			_ = s.Keys()
		}(i)
	}
	wg.Wait()
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Keys()) != 20 {
		t.Errorf("saved %d keys, want 20", len(again.Keys()))
	}
}

func TestEnvName(t *testing.T) {
	if got := EnvName("github-models"); got != "AGG_KEY_GITHUB_MODELS" {
		t.Errorf("EnvName = %q", got)
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{
		"gsk_abcdefghijklmnop": "gsk_…mnop",
		"short":                "…",
		"":                     "",
	} {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLiteralAPIKey_IsConfigNotAManagedKey(t *testing.T) {
	managedSlots(t, "lm-studio", "jan")
	s, _ := open(t)
	cfg := testConfig(
		config.ProviderConfig{ID: "lm-studio", APIKey: "placeholder"},
		config.ProviderConfig{ID: "jan", APIKey: "placeholder"},
	)
	if n, _ := s.Import(cfg); n != 0 {
		t.Errorf("imported %d literal api_key placeholders, want 0", n)
	}
	s.Apply(cfg)
	for _, p := range cfg.Providers {
		if p.APIKeyEnv != "" || !reflect.DeepEqual(p.AllKeys(), []string{"placeholder"}) {
			t.Errorf("%s: env %q keys %v, want its literal untouched", p.ID, p.APIKeyEnv, p.AllKeys())
		}
	}
}
