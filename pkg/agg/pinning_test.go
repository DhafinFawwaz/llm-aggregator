package agg

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/reliability"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/strategy"
)

// TestModelPinning pins down how upstream routes an explicit model id (T14),
// which is what the Playground's model picker relies on:
//   - "provider/model" pins the first try to that Provider;
//   - a bare model id tries every Provider serving it, in catalog order;
//   - when every pinned try fails, the request silently goes to the whole
//     strategy chain, so another Provider answers.
func TestModelPinning(t *testing.T) {
	setup(t)
	const model = "shared/m" // same id at two Providers, like openai/gpt-oss-20b

	var alphaHits, betaHits atomic.Int32
	var betaDown atomic.Bool
	mock := func(hits *atomic.Int32, down *atomic.Bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/chat/completions" {
				http.NotFound(w, r)
				return
			}
			hits.Add(1)
			if down != nil && down.Load() {
				http.Error(w, `{"error":{"message":"overloaded"}}`, http.StatusInternalServerError)
				return
			}
			io.WriteString(w, `{"model":"`+model+`","choices":[{"message":{"content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
		}))
	}
	alpha, beta := mock(&alphaHits, nil), mock(&betaHits, &betaDown)
	defer alpha.Close()
	defer beta.Close()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	cfg := &config.Config{
		Providers: []config.ProviderConfig{
			{ID: "alpha", BaseURL: alpha.URL, Enabled: true},
			{ID: "beta", BaseURL: beta.URL, Enabled: true},
		},
		Fallback: config.FallbackConfig{MaxAttempts: 3},
	}
	cfg.Proxy.Host, cfg.Proxy.Port, cfg.Proxy.AuthToken, cfg.Proxy.Strategy = "127.0.0.1", port, "tok", "adaptive"
	cat := &catalog.Catalog{Entries: []catalog.CatalogEntry{
		{ProviderID: "alpha", ModelID: model, IsFree: true},
		{ProviderID: "beta", ModelID: model, IsFree: true},
	}}
	rl, rel := ratelimit.NewGlobalTracker(), reliability.New()
	srv, err := proxy.NewServer(cfg, cat, strategy.NewRegistry(rel, rl, "", "", 3, 5, strategy.LongContextOptions{}), rl, nil, rel)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Start(ctx) }()
	defer func() { cancel(); <-done }()

	var n atomic.Int32 // a new prompt per call, so upstream's cache never answers
	chat := func(m string) int {
		t.Helper()
		body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping %d"}]}`, m, n.Add(1))
		var resp *http.Response
		for i := 0; i < 50; i++ {
			req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", port), strings.NewReader(body))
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
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}
	hits := func() (int32, int32) { return alphaHits.Load(), betaHits.Load() }
	reset := func() { alphaHits.Store(0); betaHits.Store(0) }

	if code := chat("beta/" + model); code != http.StatusOK {
		t.Fatalf("pinned chat: %d", code)
	}
	if a, b := hits(); a != 0 || b != 1 {
		t.Errorf(`"beta/%s": alpha %d, beta %d calls; want only beta`, model, a, b)
	}

	reset()
	if code := chat(model); code != http.StatusOK {
		t.Fatalf("bare chat: %d", code)
	}
	if a, b := hits(); a != 1 || b != 0 {
		t.Errorf(`bare %q: alpha %d, beta %d calls; want the first catalog entry (alpha)`, model, a, b)
	}

	reset()
	betaDown.Store(true)
	if code := chat("beta/other"); code != http.StatusNotFound {
		t.Errorf("an id the catalog lacks answers %d, want 404", code)
	}
	if code := chat("beta/" + model); code != http.StatusOK {
		t.Fatalf("pinned chat with beta down: %d, want 200 from the fallback", code)
	}
	if a, b := hits(); b == 0 || a != 1 {
		t.Errorf("beta down: alpha %d, beta %d calls; want beta tried, then alpha via the strategy chain", a, b)
	}
}
