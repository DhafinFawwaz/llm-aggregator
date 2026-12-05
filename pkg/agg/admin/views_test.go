package admin

import (
	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/keystore"
	"net/http"
	"testing"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
)

func TestUsage_PerKeyCountersLimitsCooldownsAndUpstreamCounts(t *testing.T) {
	e := newEnv(t, "tok")
	k1, _ := e.keys.Add("testprov", "secret-one-0123456789", "one")
	k2, _ := e.keys.Add("testprov", "secret-two-0123456789", "two")
	e.applyKeys()

	hdr := http.Header{"X-Ratelimit-Remaining-Requests": {"41"}}
	e.usage.Observe(proxy.AttemptInfo{Provider: "testprov", Model: "m1", KeyFingerprint: k1.ID, Status: 200, Outcome: "success", TotalTokens: 9, Header: hdr})
	e.usage.Observe(proxy.AttemptInfo{Provider: "testprov", Model: "m1", KeyFingerprint: "dead0000", Status: 200, Outcome: "success"})

	until := time.Now().Add(time.Minute).UTC().Truncate(time.Second)
	e.limiter.cooldowns = map[string]time.Time{
		"testprov/m1#2":       until, // model on key slot 2
		"testprov#key1":       until, // key slot 1 rejected (auth)
		"testprov/org/model2": until, // model with a slash, all keys
		"testprov":            until, // whole provider
	}
	e.limiter.snap.Providers["testprov"] = ratelimit.ProviderUsage{ModelDayCounts: map[string]int{"m1": 3}}

	code, out, raw := e.do(t, "GET", "/api/usage", "")
	if code != 200 {
		t.Fatalf("usage: %d %s", code, raw)
	}
	keys := out["keys"].([]any)
	if len(keys) != 2 {
		t.Fatalf("keys = %v", keys)
	}
	first := keys[0].(map[string]any)
	if first["id"] != k1.ID || first["secret"] == "secret-one-0123456789" {
		t.Errorf("first key = %v", first)
	}
	u := first["usage"].(map[string]any)
	today := u["today"].(map[string]any)
	if today["requests"] != float64(1) || today["total_tokens"] != float64(9) {
		t.Errorf("today = %v", today)
	}
	if l := u["limits"].(map[string]any)["m1"].(map[string]any); l["remaining_requests"] != float64(41) {
		t.Errorf("limits = %v", l)
	}
	if cds := first["cooldowns"].([]any); len(cds) != 1 || cds[0].(map[string]any)["scope"] != "key" {
		t.Errorf("key 1 cooldowns = %v, want its auth cooldown", cds)
	}
	second := keys[1].(map[string]any)
	cds := second["cooldowns"].([]any)
	if len(cds) != 1 || cds[0].(map[string]any)["model"] != "m1" || cds[0].(map[string]any)["scope"] != "model_key" {
		t.Errorf("key 2 cooldowns = %v, want m1 on slot 2", cds)
	}
	if second["usage"] != nil {
		t.Errorf("unused key has usage %v", second["usage"])
	}

	all := map[string]map[string]any{}
	for _, c := range out["cooldowns"].([]any) {
		m := c.(map[string]any)
		all[m["key"].(string)] = m
	}
	if c := all["testprov/m1#2"]; c["key_id"] != k2.ID || c["slot"] != float64(2) {
		t.Errorf("slot cooldown = %v", c)
	}
	if c := all["testprov/org/model2"]; c["model"] != "org/model2" || c["scope"] != "model" || c["key_id"] != nil {
		t.Errorf("model cooldown = %v", c)
	}
	if c := all["testprov"]; c["scope"] != "provider" || c["provider"] != "testprov" {
		t.Errorf("provider cooldown = %v", c)
	}

	untracked := out["untracked_keys"].([]any)
	if len(untracked) != 1 || untracked[0].(map[string]any)["id"] != "dead0000" {
		t.Errorf("untracked = %v", untracked)
	}
	up := out["upstream"].(map[string]any)["testprov"].(map[string]any)
	if up["m1"] != float64(3) {
		t.Errorf("upstream day counts = %v", up)
	}
}

func TestProviders_ConfigKeysNotesAndCatalog(t *testing.T) {
	e := newEnv(t, "tok")
	e.keys.Add("testprov", "secret-one-0123456789", "")
	k2, _ := e.keys.Add("testprov", "secret-two-0123456789", "")
	off := false
	e.keys.Update(k2.ID, keystorePatchEnabled(off))
	e.applyKeys()

	code, out, raw := e.do(t, "GET", "/api/providers", "")
	if code != 200 {
		t.Fatalf("providers: %d %s", code, raw)
	}
	byID := map[string]map[string]any{}
	for _, p := range out["providers"].([]any) {
		m := p.(map[string]any)
		byID[m["id"].(string)] = m
	}
	tp := byID["testprov"]
	if tp["name"] != "Test" || tp["enabled"] != true || tp["keys"] != float64(2) || tp["active_keys"] != float64(1) || tp["free_models"] != float64(2) {
		t.Errorf("testprov = %v", tp)
	}
	g := byID["groq"]
	notes, _ := g["notes"].(map[string]any)
	if g["name"] != "Groq" || notes["signup_url"] != "https://console.groq.com/keys" || g["rate_limit_notes"] != "upstream note" {
		t.Errorf("groq = %v (name and signup notes come from the embedded freellm notes)", g)
	}
	if g["enabled"] != false || g["keys"] != float64(0) {
		t.Errorf("groq state = %v", g)
	}
}

func TestModels_CatalogFilteredByProvider(t *testing.T) {
	e := newEnv(t, "tok")
	code, out, raw := e.do(t, "GET", "/api/models?provider=testprov", "")
	if code != 200 {
		t.Fatalf("models: %d %s", code, raw)
	}
	models := out["models"].([]any)
	if len(models) != 2 {
		t.Fatalf("models = %v", models)
	}
	m := models[1].(map[string]any)
	if m["provider"] != "testprov" || m["model"] != "m1" || m["provider_enabled"] != true {
		t.Errorf("model = %v", m)
	}
	if _, ok := m["capabilities"]; !ok {
		t.Errorf("model has no capabilities field: %v", m)
	}
	_, out, _ = e.do(t, "GET", "/api/models?provider=nope", "")
	if got := out["models"].([]any); len(got) != 0 {
		t.Errorf("unknown provider: %v", got)
	}
	if code, _, _ := e.doFrom(t, "203.0.113.9:1", "", "GET", "/api/models", ""); code != 401 {
		t.Errorf("models without token: %d, want 401", code)
	}
}

func keystorePatchEnabled(on bool) keystore.Patch { return keystore.Patch{Enabled: &on} }
