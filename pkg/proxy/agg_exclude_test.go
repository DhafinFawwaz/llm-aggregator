package proxy

// Fork file (llm-aggregator): tests for agg_exclude.go (per-request provider
// exclusion, Seam S5). See FORK.md.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseExcludedProviders(t *testing.T) {
	cases := map[string][]string{
		"":                  nil,
		"   ":               nil,
		"gemini":            {"gemini"},
		" Gemini , groq ,,": {"gemini", "groq"},
	}
	for in, want := range cases {
		got := parseExcludedProviders(in)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("parseExcludedProviders(%q) = %v, want %v", in, got, want)
		}
	}
}

func countingUpstream(hits *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		io.WriteString(w, okBody)
	}))
}

func TestExclude_ChainSkipsExcludedProviderWithoutUsingAnAttempt(t *testing.T) {
	var alphaHits, betaHits atomic.Int32
	alpha, beta := countingUpstream(&alphaHits), countingUpstream(&betaHits)
	defer alpha.Close()
	defer beta.Close()

	fc := twoProviderChain(alpha.URL, beta.URL)
	fc.Stream = false
	fc.Cfg.Fallback.MaxAttempts = 1 // the skip must not use up the only attempt

	ctx := WithExcludedProviders(context.Background(), []string{"alpha"})
	resp, err := fc.Execute(ctx, hiReq())
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", resp.StatusCode)
	}
	if alphaHits.Load() != 0 || betaHits.Load() != 1 {
		t.Fatalf("alpha hit %d, beta hit %d; want 0 and 1", alphaHits.Load(), betaHits.Load())
	}
}

func TestExclude_NoExclusionChangesNothing(t *testing.T) {
	var alphaHits, betaHits atomic.Int32
	alpha, beta := countingUpstream(&alphaHits), countingUpstream(&betaHits)
	defer alpha.Close()
	defer beta.Close()

	fc := twoProviderChain(alpha.URL, beta.URL)
	fc.Stream = false
	if _, err := fc.Execute(context.Background(), hiReq()); err != nil {
		t.Fatal(err)
	}
	if alphaHits.Load() != 1 || betaHits.Load() != 0 {
		t.Fatalf("alpha hit %d, beta hit %d; want 1 and 0", alphaHits.Load(), betaHits.Load())
	}
}

// Through the real front handler: the header reaches the strategy chain and
// the direct-model route, and the excluded provider is never called.
func TestExclude_HeaderOnChatRequests(t *testing.T) {
	var hits atomic.Int32
	upstream := countingUpstream(&hits)
	defer upstream.Close()

	s := newTestServer(upstream.URL, 0) // one provider, id "gemini"
	proxy := httptest.NewServer(s.aggHandler(http.HandlerFunc(s.handleChatCompletions)))
	defer proxy.Close()

	post := func(model, exclude string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, proxy.URL,
			strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		if exclude != "" {
			req.Header.Set(ExcludeProvidersHeader, exclude)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}

	for _, model := range []string{"auto", "gemini/gemma"} {
		hits.Store(0)
		if code := post(model, "Gemini"); code == http.StatusOK || hits.Load() != 0 {
			t.Fatalf("model %q excluded: status %d, upstream hit %d times; want no 200 and 0 hits", model, code, hits.Load())
		}
		if code := post(model, ""); code != http.StatusOK || hits.Load() != 1 {
			t.Fatalf("model %q not excluded: status %d, upstream hit %d times; want 200 and 1 hit", model, code, hits.Load())
		}
	}
}

func TestOnlyProviders_AllowlistSkipsEveryOtherProvider(t *testing.T) {
	var alphaHits, betaHits atomic.Int32
	alpha, beta := countingUpstream(&alphaHits), countingUpstream(&betaHits)
	defer alpha.Close()
	defer beta.Close()

	fc := twoProviderChain(alpha.URL, beta.URL)
	fc.Stream = false
	ctx := WithOnlyProviders(context.Background(), []string{"Beta"})
	if _, err := fc.Execute(ctx, hiReq()); err != nil {
		t.Fatal(err)
	}
	if alphaHits.Load() != 0 || betaHits.Load() != 1 {
		t.Fatalf("alpha hit %d, beta hit %d; want 0 and 1", alphaHits.Load(), betaHits.Load())
	}
}

// A provider must pass both lists: allowed and not excluded.
func TestOnlyProviders_CombinesWithExclusion(t *testing.T) {
	ctx := WithOnlyProviders(context.Background(), []string{"alpha", "beta"})
	ctx = WithExcludedProviders(ctx, []string{"beta"})
	for id, want := range map[string]bool{"alpha": false, "beta": true, "gamma": true} {
		if got := providerExcluded(ctx, id); got != want {
			t.Errorf("providerExcluded(%q) = %v, want %v", id, got, want)
		}
	}
	if providerExcluded(context.Background(), "alpha") {
		t.Error("no lists: nothing is skipped")
	}
}

func TestOnlyProviders_HeaderThroughFrontHandler(t *testing.T) {
	var hits atomic.Int32
	upstream := countingUpstream(&hits)
	defer upstream.Close()

	s := newTestServer(upstream.URL, 0) // one provider, id "gemini"
	proxy := httptest.NewServer(s.aggHandler(http.HandlerFunc(s.handleChatCompletions)))
	defer proxy.Close()

	for only, wantHits := range map[string]int32{"groq,cerebras": 0, "gemini": 1} {
		hits.Store(0)
		req, _ := http.NewRequest(http.MethodPost, proxy.URL,
			strings.NewReader(`{"model":"auto","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(OnlyProvidersHeader, only)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if hits.Load() != wantHits {
			t.Fatalf("only %q: upstream hit %d times, want %d", only, hits.Load(), wantHits)
		}
	}
}
