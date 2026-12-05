package admin

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
)

// TestUsage_OpenRouterAccountLimit is T20: OpenRouter sends no rate-limit
// headers, so /api/usage asks its key endpoint for the free-model daily
// counter and shows it as a Limit, cached for a minute.
func TestUsage_OpenRouterAccountLimit(t *testing.T) {
	const secret = "sk-or-v1-account_test_0123456789"
	var calls atomic.Int32
	or := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/key" || r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, `{"error":{"message":"no"}}`, http.StatusUnauthorized)
			return
		}
		calls.Add(1)
		io.WriteString(w, `{"data":{"label":"sk-or-v1-abc...xyz","limit":250,"limit_remaining":250,"is_free_tier":true,`+
			`"free_model_daily_requests":{"used":3,"limit":50,"remaining":47}}}`)
	}))
	defer or.Close()

	e := newEnv(t, "tok")
	e.cfg.Providers = append(e.cfg.Providers, config.ProviderConfig{ID: "openrouter", BaseURL: or.URL + "/api/v1", Enabled: true, APIKeyEnv: "TEST_OR_UNSET_KEY"})
	k, err := e.keys.Add("openrouter", secret, "or")
	if err != nil {
		t.Fatal(err)
	}

	limitOf := func() map[string]any {
		t.Helper()
		code, out, raw := e.do(t, "GET", "/api/usage", "")
		if code != 200 {
			t.Fatalf("GET /api/usage: %d %s", code, raw)
		}
		for _, kv := range out["keys"].([]any) {
			kv := kv.(map[string]any)
			if kv["id"] != k.ID {
				continue
			}
			u, _ := kv["usage"].(map[string]any)
			if u == nil {
				t.Fatalf("OpenRouter key has no usage view: %s", raw)
			}
			l, _ := u["limits"].(map[string]any)[AccountLimitName].(map[string]any)
			return l
		}
		t.Fatalf("key %s missing from /api/usage", k.ID)
		return nil
	}

	l := limitOf()
	if l == nil || l["remaining_requests"] != float64(47) || l["limit_requests"] != float64(50) {
		t.Fatalf("account limit = %v, want 47 of 50 requests", l)
	}
	if l["limit_tokens"] != float64(-1) {
		t.Errorf("tokens = %v, want -1 (unknown)", l["limit_tokens"])
	}
	limitOf()
	if n := calls.Load(); n != 1 {
		t.Errorf("OpenRouter key endpoint called %d times for two loads within a minute, want 1", n)
	}
}
