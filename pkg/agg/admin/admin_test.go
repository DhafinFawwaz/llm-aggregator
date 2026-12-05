package admin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/keystore"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/usage"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
)

const goodSecret = "gsk_good_secret_0123456789"

// mockProvider accepts goodSecret only; it records the keys it saw.
type mockProvider struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string
}

func newMockProvider(t *testing.T) *mockProvider {
	m := &mockProvider{}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		m.mu.Lock()
		m.seen = append(m.seen, r.Method+" "+r.URL.Path+" "+key)
		m.mu.Unlock()
		if key != goodSecret {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"message":"Invalid API key `+key+`"}}`)
			return
		}
		w.Header().Set("X-Ratelimit-Remaining-Requests", "999")
		w.Header().Set("X-Other", "dropped")
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, `{"data":[{"id":"m1"}]}`)
		case "/chat/completions":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			io.WriteString(w, `{"model":"`+body["model"].(string)+`","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(m.Close)
	return m
}

type env struct {
	h       http.Handler
	keys    *keystore.Store
	token   string
	prov    *mockProvider
	cfg     *config.Config
	usage   *usage.Tracker
	limiter *fakeLimiter
}

type fakeLimiter struct {
	cooldowns map[string]time.Time
	snap      *ratelimit.UsageSnapshot
}

func (f *fakeLimiter) ActiveCooldowns() map[string]time.Time { return f.cooldowns }
func (f *fakeLimiter) Snapshot() *ratelimit.UsageSnapshot    { return f.snap }

// applyKeys points the config at the store, as agg.App does on every change.
func (e *env) applyKeys() { e.keys.Apply(e.cfg) }

// newEnv builds the API with proxy token `token` and, if given, a separate
// admin token.
func newEnv(t *testing.T, token string, admin ...string) *env {
	t.Helper()
	adminToken := ""
	if len(admin) > 0 {
		adminToken = admin[0]
	}
	for _, n := range []string{"AGG_KEY_TESTPROV", "AGG_KEY_TESTPROV_2", "AGG_KEY_TESTPROV_3", "AGG_KEY_GROQ"} {
		t.Setenv(n, "")
	}
	ks, err := keystore.Open(filepath.Join(t.TempDir(), "keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	prov := newMockProvider(t)
	cfg := &config.Config{Providers: []config.ProviderConfig{
		{ID: "testprov", Name: "Test", BaseURL: prov.URL, Enabled: true, APIKeyEnv: "TESTPROV_KEY"},
		{ID: "groq", BaseURL: "http://127.0.0.1:1", Enabled: false, APIKeyEnv: "TEST_GROQ_UNSET_KEY", RateLimitNotes: "upstream note"},
	}}
	// "gone" is a stale catalog entry the provider no longer lists.
	cat := &catalog.Catalog{Entries: []catalog.CatalogEntry{
		{ProviderID: "testprov", ModelID: "gone", IsFree: true},
		{ProviderID: "testprov", ModelID: "m1", IsFree: true},
	}}
	u := usage.New()
	lim := &fakeLimiter{cooldowns: map[string]time.Time{}, snap: &ratelimit.UsageSnapshot{Providers: map[string]ratelimit.ProviderUsage{}}}
	mux := http.NewServeMux()
	Register(mux.Handle, Deps{
		Keys:    ks,
		Usage:   u,
		Limiter: lim,
		Config:  func() *config.Config { return cfg },
		Catalog: func() *catalog.Catalog { return cat },
		Token:   func() string { return token },
		Admin:   func() string { return adminToken },
	})
	return &env{h: mux, keys: ks, token: token, prov: prov, cfg: cfg, usage: u, limiter: lim}
}

// do sends a request from a remote address, with the env's token.
func (e *env) do(t *testing.T, method, path, body string) (int, map[string]any, string) {
	t.Helper()
	return e.doFrom(t, "203.0.113.9:5555", e.token, method, path, body)
}

func (e *env) doFrom(t *testing.T, remote, token, method, path, body string) (int, map[string]any, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = remote
	r.Host = "127.0.0.1:18080" // as a browser on this machine sends it
	if method != "GET" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	raw := w.Body.String()
	var out map[string]any
	json.Unmarshal([]byte(raw), &out)
	return w.Code, out, raw
}

func TestAuth(t *testing.T) {
	e := newEnv(t, "tok")
	if code, _, _ := e.doFrom(t, "203.0.113.9:1", "", "GET", "/api/keys", ""); code != 401 {
		t.Errorf("no token: %d, want 401", code)
	}
	if code, _, _ := e.doFrom(t, "203.0.113.9:1", "wrong", "GET", "/api/keys", ""); code != 401 {
		t.Errorf("wrong token: %d, want 401", code)
	}
	if code, _, _ := e.doFrom(t, "203.0.113.9:1", "tok", "GET", "/api/keys", ""); code != 200 {
		t.Errorf("right token: %d, want 200", code)
	}

	open := newEnv(t, "")
	if code, _, _ := open.doFrom(t, "127.0.0.1:1", "", "GET", "/api/keys", ""); code != 200 {
		t.Errorf("no token configured, loopback client: %d, want 200", code)
	}
	if code, _, _ := open.doFrom(t, "[::1]:1", "", "GET", "/api/keys", ""); code != 200 {
		t.Errorf("no token configured, ::1 client: %d, want 200", code)
	}
	fwd := httptest.NewRequest("GET", "/api/keys", nil)
	fwd.RemoteAddr = "127.0.0.1:1"
	fwd.Header.Set("X-Forwarded-For", "198.51.100.4")
	rec := httptest.NewRecorder()
	open.h.ServeHTTP(rec, fwd)
	if rec.Code != 403 {
		t.Errorf("no token configured, loopback but forwarded by a reverse proxy: %d, want 403", rec.Code)
	}
	if code, _, _ := open.doFrom(t, "10.0.0.7:1", "", "GET", "/api/keys", ""); code != 403 {
		t.Errorf("no token configured, remote client (e.g. behind a reverse proxy): %d, want 403", code)
	}
}

// TestAuth_RefusesOtherSites covers a web page in the user's browser calling
// the admin API: a cross-site "simple" POST (CSRF) and a hostname rebound to
// 127.0.0.1 (DNS rebinding) must not reach a handler.
func TestAuth_RefusesOtherSites(t *testing.T) {
	send := func(e *env, method, host string, hdr map[string]string, body string) int {
		t.Helper()
		r := httptest.NewRequest(method, "/api/keys", strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:1", host
		if e.token != "" {
			r.Header.Set("Authorization", "Bearer "+e.token)
		}
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	const add = `{"provider":"testprov","secret":"sk_attacker_0123456789","validate":false}`
	const local = "127.0.0.1:18080"
	json := map[string]string{"Content-Type": "application/json"}

	for _, token := range []string{"", "tok"} {
		e := newEnv(t, token)
		before := len(e.keys.Keys())
		cases := []struct {
			name   string
			method string
			host   string
			hdr    map[string]string
			want   int
		}{
			{"cross-site text/plain POST (CSRF)", "POST", local, map[string]string{"Content-Type": "text/plain", "Origin": "https://evil.example"}, 403},
			{"POST without a JSON content type", "POST", local, map[string]string{"Content-Type": "text/plain"}, 415},
			{"Origin of another site", "POST", local, map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"}, 403},
			{"Sec-Fetch-Site cross-site", "POST", local, map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "cross-site"}, 403},
		}
		if token == "" {
			cases = append(cases, struct {
				name   string
				method string
				host   string
				hdr    map[string]string
				want   int
			}{"rebound hostname (DNS rebinding)", "GET", "evil.example:18080", nil, 403})
		}
		for _, c := range cases {
			if code := send(e, c.method, c.host, c.hdr, add); code != c.want {
				t.Errorf("token %q, %s: %d, want %d", token, c.name, code, c.want)
			}
		}
		if n := len(e.keys.Keys()); n != before {
			t.Errorf("token %q: refused requests changed the store (%d -> %d keys)", token, before, n)
		}

		same := map[string]string{"Content-Type": "application/json", "Origin": "http://" + local, "Sec-Fetch-Site": "same-origin"}
		if code := send(e, "POST", local, same, add); code != http.StatusCreated {
			t.Errorf("token %q, the admin page itself: %d, want 201", token, code)
		}
		for _, host := range []string{"localhost:18080", "[::1]:18080", "127.0.0.1"} {
			if code := send(e, "GET", host, json, ""); code != 200 {
				t.Errorf("token %q, GET with Host %s: %d, want 200", token, host, code)
			}
		}
	}
}

// TestAdminToken is T17: with a separate admin token, the proxy token that
// /v1 clients hold no longer manages Keys, and the admin page gets the proxy
// token for its Playground from /api/session.
func TestAdminToken(t *testing.T) {
	e := newEnv(t, "proxy-tok", "admin-tok")
	add := `{"provider":"testprov","secret":"sk_live_admin_test_0123456789","validate":false}`
	if code, _, _ := e.doFrom(t, "203.0.113.9:1", "proxy-tok", "POST", "/api/keys", add); code != 401 {
		t.Errorf("proxy token on POST /api/keys: %d, want 401", code)
	}
	if code, _, _ := e.doFrom(t, "203.0.113.9:1", "proxy-tok", "GET", "/api/session", ""); code != 401 {
		t.Errorf("proxy token on GET /api/session: %d, want 401", code)
	}
	if code, _, raw := e.doFrom(t, "203.0.113.9:1", "admin-tok", "POST", "/api/keys", add); code != http.StatusCreated {
		t.Errorf("admin token on POST /api/keys: %d %s, want 201", code, raw)
	}
	code, out, _ := e.doFrom(t, "203.0.113.9:1", "admin-tok", "GET", "/api/session", "")
	if code != 200 || out["proxy_token"] != "proxy-tok" || out["separate_admin_token"] != true {
		t.Errorf("GET /api/session = %d %v, want the proxy token and separate_admin_token", code, out)
	}

	same := newEnv(t, "proxy-tok")
	code, out, _ = same.doFrom(t, "203.0.113.9:1", "proxy-tok", "GET", "/api/session", "")
	if code != 200 || out["proxy_token"] != "proxy-tok" || out["separate_admin_token"] != false {
		t.Errorf("one token: GET /api/session = %d %v", code, out)
	}
}

func TestAddKey_ValidatesAndNeverEchoesTheSecret(t *testing.T) {
	e := newEnv(t, "tok")

	code, out, raw := e.do(t, "POST", "/api/keys", `{"provider":"testprov","secret":"bad_secret_0123456789","label":"x"}`)
	if code != http.StatusUnprocessableEntity {
		t.Errorf("rejected key: %d %s, want 422", code, raw)
	}
	if strings.Contains(raw, "bad_secret_0123456789") {
		t.Errorf("response leaks the secret: %s", raw)
	}
	if len(e.keys.Keys()) != 0 {
		t.Error("a key the provider rejected was stored")
	}

	code, out, raw = e.do(t, "POST", "/api/keys", `{"provider":"testprov","secret":"`+goodSecret+`","label":"main"}`)
	if code != http.StatusCreated {
		t.Fatalf("good key: %d %s", code, raw)
	}
	if strings.Contains(raw, goodSecret) {
		t.Errorf("response leaks the secret: %s", raw)
	}
	if out["secret"] != keystore.Mask(goodSecret) || out["label"] != "main" || out["provider"] != "testprov" || out["active"] != true {
		t.Errorf("created key view = %v", out)
	}

	if code, _, _ := e.do(t, "POST", "/api/keys", `{"provider":"testprov","secret":"`+goodSecret+`"}`); code != http.StatusConflict {
		t.Errorf("duplicate: %d, want 409", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/keys", `{"provider":"nope","secret":"abc"}`); code != http.StatusBadRequest {
		t.Errorf("unknown provider: %d, want 400", code)
	}
	if code, _, _ := e.do(t, "POST", "/api/keys", `not json`); code != http.StatusBadRequest {
		t.Errorf("bad json: %d, want 400", code)
	}
}

func TestAddKey_ValidateFalseSkipsTheCall(t *testing.T) {
	e := newEnv(t, "tok")
	code, out, raw := e.do(t, "POST", "/api/keys", `{"provider":"testprov","secret":"offline_secret_123","validate":false}`)
	if code != http.StatusCreated || out["id"] == "" {
		t.Fatalf("add without validation: %d %s", code, raw)
	}
	if len(e.prov.seen) != 0 {
		t.Errorf("provider was called: %v", e.prov.seen)
	}
}

func TestListPatchDelete(t *testing.T) {
	e := newEnv(t, "tok")
	a, _ := e.keys.Add("testprov", "secret-a-0123456789", "a")
	b, _ := e.keys.Add("testprov", "secret-b-0123456789", "b")

	code, out, raw := e.do(t, "GET", "/api/keys", "")
	if code != 200 || strings.Contains(raw, "secret-a-0123456789") {
		t.Fatalf("list: %d %s", code, raw)
	}
	list := out["keys"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["id"] != a.ID || list[1].(map[string]any)["position"] != float64(1) {
		t.Errorf("list = %v", list)
	}

	code, out, _ = e.do(t, "PATCH", "/api/keys/"+b.ID, `{"label":"renamed","enabled":false,"position":0}`)
	if code != 200 || out["label"] != "renamed" || out["enabled"] != false || out["position"] != float64(0) || out["active"] != false {
		t.Errorf("patch: %d %v", code, out)
	}
	if ks := e.keys.Keys(); ks[0].ID != b.ID {
		t.Errorf("position not applied: first key is %s", ks[0].ID)
	}
	if code, _, _ := e.do(t, "PATCH", "/api/keys/ffffffff", `{"label":"x"}`); code != 404 {
		t.Errorf("patch unknown: %d, want 404", code)
	}

	if code, _, _ := e.do(t, "DELETE", "/api/keys/"+a.ID, ""); code != http.StatusNoContent {
		t.Errorf("delete: %d, want 204", code)
	}
	if code, _, _ := e.do(t, "DELETE", "/api/keys/"+a.ID, ""); code != 404 {
		t.Errorf("delete again: %d, want 404", code)
	}
}

func TestTestKey_OneChatCallWithThatKeyOnly(t *testing.T) {
	e := newEnv(t, "tok")
	good, _ := e.keys.Add("testprov", goodSecret, "")
	bad, _ := e.keys.Add("testprov", "bad_secret_0123456789", "")

	code, out, raw := e.do(t, "POST", "/api/keys/"+good.ID+"/test", "")
	if code != 200 || out["ok"] != true || out["status"] != float64(200) || out["model"] != "m1" {
		t.Fatalf("test good key: %d %s", code, raw)
	}
	rl, _ := out["rate_limit"].(map[string]any)
	if rl["X-Ratelimit-Remaining-Requests"] != "999" || rl["X-Other"] != nil {
		t.Errorf("rate_limit headers = %v, want only rate-limit headers", rl)
	}
	last := e.prov.seen[len(e.prov.seen)-1]
	if last != "POST /chat/completions "+goodSecret {
		t.Errorf("provider saw %q", last)
	}

	code, out, raw = e.do(t, "POST", "/api/keys/"+bad.ID+"/test", `{"model":"m-other"}`)
	if code != 200 || out["ok"] != false || out["status"] != float64(401) || out["model"] != "m-other" {
		t.Errorf("test bad key: %d %s", code, raw)
	}
	if strings.Contains(raw, "bad_secret_0123456789") {
		t.Errorf("provider error echoed the secret back to the client: %s", raw)
	}
	if code, _, _ := e.do(t, "POST", "/api/keys/ffffffff/test", ""); code != 404 {
		t.Errorf("test unknown key: %d, want 404", code)
	}
}
