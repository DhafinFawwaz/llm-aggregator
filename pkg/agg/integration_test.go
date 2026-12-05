package agg

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/reliability"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/strategy"
)

// TestKeysAPI_ChangesReachTheRunningProxy is T07's acceptance: a key added
// through /api/keys serves the next chat completion without a restart, and a
// deleted key is no longer used.
func TestKeysAPI_ChangesReachTheRunningProxy(t *testing.T) {
	setup(t)
	t.Setenv("TESTPROV_UPSTREAM_KEY", "") // start with no key at all
	const secret = "sk_live_integration_0123456789"

	var mu sync.Mutex
	var chatKeys []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.URL.Path == "/chat/completions" {
			mu.Lock()
			chatKeys = append(chatKeys, key)
			mu.Unlock()
		}
		if key != secret {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"model":"m1","choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer provider.Close()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	cfg := &config.Config{
		Providers: []config.ProviderConfig{{ID: "testprov", BaseURL: provider.URL, Enabled: true, APIKeyEnv: "TESTPROV_UPSTREAM_KEY"}},
		Fallback:  config.FallbackConfig{MaxAttempts: 3},
	}
	cfg.Proxy.Host, cfg.Proxy.Port, cfg.Proxy.AuthToken, cfg.Proxy.Strategy = "127.0.0.1", port, "tok", "adaptive"

	app, err := Load(cfg) // as main.go does, before NewServer
	if err != nil {
		t.Fatal(err)
	}
	cat := &catalog.Catalog{Entries: []catalog.CatalogEntry{{ProviderID: "testprov", ModelID: "m1", IsFree: true}}}
	rl, rel := ratelimit.NewGlobalTracker(), reliability.New()
	srv, err := proxy.NewServer(cfg, cat, strategy.NewRegistry(rel, rl, "", "", 3, 5, strategy.LongContextOptions{}), rl, nil, rel)
	if err != nil {
		t.Fatal(err)
	}
	app.Attach(srv)
	defer proxy.SetAttemptObserver(nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Start(ctx) }()
	defer func() { cancel(); <-done }()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	call := func(method, path, body string) (int, string) {
		t.Helper()
		var resp *http.Response
		for i := 0; i < 50; i++ {
			req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer tok")
			req.Header.Set("Content-Type", "application/json")
			if resp, err = http.DefaultClient.Do(req); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	chat := func() int {
		code, _ := call("POST", "/v1/chat/completions", `{"model":"auto","messages":[{"role":"user","content":"ping"}]}`)
		return code
	}

	if code := chat(); code == http.StatusOK {
		t.Fatal("chat succeeded before any key was added")
	}

	code, body := call("POST", "/api/keys", `{"provider":"testprov","secret":"`+secret+`","validate":false}`)
	if code != http.StatusCreated {
		t.Fatalf("add key: %d %s", code, body)
	}
	var added struct{ ID string }
	json.Unmarshal([]byte(body), &added)
	id := added.ID

	if code := chat(); code != http.StatusOK {
		t.Fatalf("chat after adding a key through the API: %d, want 200 without a restart", code)
	}
	mu.Lock()
	if n := len(chatKeys); n == 0 || chatKeys[n-1] != secret {
		t.Errorf("provider saw keys %q, want the added key last", chatKeys)
	}
	mu.Unlock()

	if u, ok := app.Usage.Key(id); !ok || u.Days[time.Now().UTC().Format(time.DateOnly)].Successes != 1 {
		t.Errorf("per-key usage after one chat = %+v, want 1 success", u)
	}
	if u, _ := app.Usage.Key(id); u.Days[time.Now().UTC().Format(time.DateOnly)].TotalTokens != 2 {
		t.Errorf("per-key tokens = %+v, want 2", u.Days)
	}

	if code, body := call("DELETE", "/api/keys/"+id, ""); code != http.StatusNoContent {
		t.Fatalf("delete key: %d %s", code, body)
	}
	mu.Lock()
	before := len(chatKeys)
	mu.Unlock()
	if code := chat(); code == http.StatusOK {
		t.Error("chat still succeeds after its only key was deleted")
	}
	mu.Lock()
	for _, k := range chatKeys[before:] {
		if k == secret {
			t.Errorf("deleted key was sent to the provider again")
		}
	}
	mu.Unlock()
}
