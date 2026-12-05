package proxy

// Fork file (llm-aggregator): tests for agg_hooks.go. See FORK.md.

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const okBodyWithUsage = `{"model":"m","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],` +
	`"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`

func TestObserver_SeesEachAttemptWithKeySlot(t *testing.T) {
	t.Setenv("FLPR_TEST_OBS_KEY", "k1")
	t.Setenv("FLPR_TEST_OBS_KEY_2", "k2")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer k1" {
			w.Header().Set("Retry-After", "60")
			w.Header().Set("X-Ratelimit-Remaining-Requests", "0")
			http.Error(w, `{"error":{"message":"rate limited"}}`, http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, okBodyWithUsage)
	}))
	defer srv.Close()

	var mu sync.Mutex
	var got []AttemptInfo
	SetAttemptObserver(func(a AttemptInfo) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, a)
	})
	defer SetAttemptObserver(nil)

	fc, _, _ := newTestChain(srv.URL, "testprovider", "only-model")
	fc.Cfg.Providers[0].APIKeyEnv = "FLPR_TEST_OBS_KEY"
	if _, err := fc.Execute(context.Background(), hiReq()); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("observed %d attempts, want 2: %+v", len(got), got)
	}
	first, second := got[0], got[1]
	if first.Provider != "testprovider" || first.Model != "only-model" {
		t.Errorf("first attempt = %s/%s", first.Provider, first.Model)
	}
	if first.KeySlot != 0 || first.NumKeys != 2 || first.Status != http.StatusTooManyRequests {
		t.Errorf("first attempt slot=%d keys=%d status=%d, want 0/2/429", first.KeySlot, first.NumKeys, first.Status)
	}
	if first.Header.Get("X-Ratelimit-Remaining-Requests") != "0" {
		t.Errorf("first attempt headers not passed through: %v", first.Header)
	}
	if second.KeySlot != 1 || second.Status != http.StatusOK || second.Outcome != "success" {
		t.Errorf("second attempt slot=%d status=%d outcome=%q, want 1/200/success", second.KeySlot, second.Status, second.Outcome)
	}
	if second.TotalTokens != 10 || second.PromptTokens != 7 || second.CompletionTokens != 3 {
		t.Errorf("second attempt tokens = %d/%d/%d, want 7/3/10", second.PromptTokens, second.CompletionTokens, second.TotalTokens)
	}
	if first.KeyFingerprint == "" || first.KeyFingerprint == second.KeyFingerprint {
		t.Errorf("fingerprints %q and %q must be set and differ", first.KeyFingerprint, second.KeyFingerprint)
	}
	if strings.Contains(first.KeyFingerprint, "k1") || len(first.KeyFingerprint) != 8 {
		t.Errorf("fingerprint %q must be an 8-hex hash, not the key", first.KeyFingerprint)
	}
	if first.KeyFingerprint != KeyFingerprint("k1") {
		t.Errorf("fingerprint %q != KeyFingerprint(k1) %q", first.KeyFingerprint, KeyFingerprint("k1"))
	}
}

func TestObserver_NilObserverChangesNothing(t *testing.T) {
	SetAttemptObserver(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, okBody)
	}))
	defer srv.Close()
	fc, _, _ := newTestChain(srv.URL, "testprovider", "only-model")
	if _, err := fc.Execute(context.Background(), hiReq()); err != nil {
		t.Fatal(err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestMount_ExtraRoutesBesideUpstreamRoutes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, okBody)
	}))
	defer upstream.Close()

	s := newTestServer(upstream.URL, 0)
	cfg := s.config()
	cfg.Proxy.Host = "127.0.0.1"
	cfg.Proxy.Port = freePort(t)
	cfg.Proxy.AuthToken = "secret-token"

	s.Mount("GET /agg-test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "mounted:"+s.AuthToken())
	}))
	s.Mount("GET /agg-items/{id}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "item:"+r.PathValue("id"))
	}))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx) }()
	defer func() { cancel(); <-done }()

	base := fmt.Sprintf("http://127.0.0.1:%d", cfg.Proxy.Port)
	get := func(path, token string) (int, string) {
		t.Helper()
		var resp *http.Response
		var err error
		for i := 0; i < 50; i++ { // wait for the listener
			req, _ := http.NewRequest(http.MethodGet, base+path, nil)
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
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

	// A mounted route is served by the fork handler, which does its own auth.
	if code, body := get("/agg-test", ""); code != http.StatusOK || body != "mounted:secret-token" {
		t.Errorf("mounted route: %d %q", code, body)
	}
	// Wildcards in mounted patterns reach the handler.
	if code, body := get("/agg-items/abc123", ""); code != http.StatusOK || body != "item:abc123" {
		t.Errorf("mounted wildcard route: %d %q, want item:abc123", code, body)
	}
	// Upstream routes keep upstream auth.
	if code, _ := get("/health", ""); code != http.StatusUnauthorized {
		t.Errorf("/health without token: %d, want 401", code)
	}
	if code, _ := get("/health", "secret-token"); code != http.StatusOK {
		t.Errorf("/health with token: %d, want 200", code)
	}
	if code, _ := get("/v1/models", "secret-token"); code != http.StatusOK {
		t.Errorf("/v1/models with token: %d, want 200", code)
	}
	// A method the mount does not cover falls through to upstream (404 from its mux).
	if code, _ := get("/agg-other", "secret-token"); code != http.StatusNotFound {
		t.Errorf("unmounted path: %d, want 404 from upstream", code)
	}
}

func TestObserver_StreamUsageReportedWhenStreamEnds(t *testing.T) {
	t.Setenv("FLPR_TEST_STREAM_KEY", "sk")
	usage := `data: {"model":"m","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}` + "\n\n"
	alpha := httptest.NewServer(sseHandler(sseRole, sseHello, sseWorld, usage, sseDone))
	defer alpha.Close()

	var mu sync.Mutex
	var got []AttemptInfo
	SetAttemptObserver(func(a AttemptInfo) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, a)
	})
	defer SetAttemptObserver(nil)

	fc := twoProviderChain(alpha.URL, "http://127.0.0.1:1")
	fc.Cfg.Providers[0].APIKeyEnv = "FLPR_TEST_STREAM_KEY"
	rec, resp := executeToClient(t, fc)
	resp.Close() // idempotent after writeUpstreamStream closed it

	if want := sseRole + sseHello + sseWorld + usage + sseDone; rec.Body.String() != want {
		t.Errorf("client stream changed by the usage scanner:\n%q", rec.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("observed %d events, want the attempt and its stream end: %+v", len(got), got)
	}
	if got[0].StreamDone || got[0].TotalTokens != 0 || got[0].Outcome != "success" {
		t.Errorf("attempt event = %+v", got[0])
	}
	end := got[1]
	if !end.StreamDone || end.Provider != "alpha" || end.KeyFingerprint != KeyFingerprint("sk") {
		t.Errorf("stream end event = %+v", end)
	}
	if end.PromptTokens != 7 || end.CompletionTokens != 3 || end.TotalTokens != 10 {
		t.Errorf("stream tokens = %d/%d/%d, want 7/3/10", end.PromptTokens, end.CompletionTokens, end.TotalTokens)
	}
}
