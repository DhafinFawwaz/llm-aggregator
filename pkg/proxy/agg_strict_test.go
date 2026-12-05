package proxy

// Fork file (llm-aggregator): tests for agg_strict.go (X-Model-Fallback: none,
// Seam S6). See FORK.md.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/reliability"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/strategy"
)

// One Provider with a rate-limited "big" model and a working "small" one.
func bigLimitedServer(t *testing.T) (proxyURL string, served func() []string) {
	t.Helper()
	var mu sync.Mutex
	var models []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		models = append(models, body.Model)
		mu.Unlock()
		if body.Model == "big" {
			w.Header().Set("Retry-After", "30")
			http.Error(w, `{"error":{"message":"rate limited"}}`, http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, okBody)
	}))
	t.Cleanup(upstream.Close)

	cfg := &config.Config{
		Providers: []config.ProviderConfig{{ID: "groq", BaseURL: upstream.URL, Enabled: true}},
		Fallback:  config.FallbackConfig{MaxAttempts: 3},
	}
	cfg.Proxy.Strategy = "adaptive"
	cat := &catalog.Catalog{Entries: []catalog.CatalogEntry{
		{ProviderID: "groq", ModelID: "big", IsFree: true},
		{ProviderID: "groq", ModelID: "small", IsFree: true},
	}}
	rl, rel := ratelimit.NewGlobalTracker(), reliability.New()
	reg := strategy.NewRegistry(rel, rl, "", "", 3, 5, strategy.LongContextOptions{})
	s, err := NewServer(cfg, cat, reg, rl, nil, rel)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(s.aggHandler(http.HandlerFunc(s.handleChatCompletions)))
	t.Cleanup(proxy.Close)
	return proxy.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), models...)
	}
}

func postModel(t *testing.T, url, model, fallback string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url,
		strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	if fallback != "" {
		req.Header.Set(ModelFallbackHeader, fallback)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func TestModelFallback_DefaultFallsBackToAnyModel(t *testing.T) {
	url, served := bigLimitedServer(t)
	if resp := postModel(t, url, "groq/big", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 from the strategy chain", resp.StatusCode)
	}
	if got := served(); got[len(got)-1] != "small" {
		t.Fatalf("models called %v, want the chain to end on small", got)
	}
}

func TestModelFallback_NoneAnswers503AndNeverCallsAnotherModel(t *testing.T) {
	url, served := bigLimitedServer(t)
	resp := postModel(t, url, "groq/big", "None")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Error("a 503 without Retry-After: clients cannot tell when to try again")
	}
	for _, m := range served() {
		if m != "big" {
			t.Fatalf("models called %v, want only big", served())
		}
	}
}

func TestModelFallback_NoneStillAnswersWhenTheModelWorks(t *testing.T) {
	url, served := bigLimitedServer(t)
	if resp := postModel(t, url, "groq/small", "none"); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", resp.StatusCode)
	}
	if got := served(); len(got) != 1 || got[0] != "small" {
		t.Fatalf("models called %v, want [small]", got)
	}
}

func TestModelFallback_OtherValuesChangeNothing(t *testing.T) {
	url, _ := bigLimitedServer(t)
	if resp := postModel(t, url, "groq/big", "any"); resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200: only \"none\" turns the fallback off", resp.StatusCode)
	}
}

// A Provider whose stream starts after the first-token timeout (Cloudflare
// Workers AI queues gpt-oss-120b for up to 25 s before the first byte).
func slowStartServer(t *testing.T, delay time.Duration) (proxyURL string) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"model\":\"slow\",\"choices\":[{\"delta\":{\"content\":\"Halo\"}}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(upstream.Close)
	cfg := &config.Config{
		Providers: []config.ProviderConfig{{ID: "groq", BaseURL: upstream.URL, Enabled: true}},
		Fallback:  config.FallbackConfig{MaxAttempts: 3, FirstTokenTimeout: delay / 4},
	}
	cfg.Proxy.Strategy = "adaptive"
	cat := &catalog.Catalog{Entries: []catalog.CatalogEntry{{ProviderID: "groq", ModelID: "slow", IsFree: true}}}
	rl, rel := ratelimit.NewGlobalTracker(), reliability.New()
	reg := strategy.NewRegistry(rel, rl, "", "", 3, 5, strategy.LongContextOptions{})
	s, err := NewServer(cfg, cat, reg, rl, nil, rel)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(s.aggHandler(http.HandlerFunc(s.handleChatCompletions)))
	t.Cleanup(proxy.Close)
	return proxy.URL
}

func streamModel(t *testing.T, url, fallback string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url,
		strings.NewReader(`{"model":"groq/slow","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	if fallback != "" {
		req.Header.Set(ModelFallbackHeader, fallback)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestModelFallback_NoneWaitsPastTheFirstTokenTimeout(t *testing.T) {
	// No other model to walk on to: cutting the stream off would only turn
	// a slow answer into a failure and a five-minute cooldown.
	status, body := streamModel(t, slowStartServer(t, 400*time.Millisecond), "none")
	if status != http.StatusOK || !strings.Contains(body, "Halo") {
		t.Fatalf("status %d body %q, want the slow model's answer", status, body)
	}
}

func TestModelFallback_DefaultKeepsTheFirstTokenTimeout(t *testing.T) {
	status, body := streamModel(t, slowStartServer(t, 400*time.Millisecond), "")
	if status == http.StatusOK && strings.Contains(body, "Halo") {
		t.Fatalf("status %d body %q: the first-token timeout no longer applies without the header", status, body)
	}
}
