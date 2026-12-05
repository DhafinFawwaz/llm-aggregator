// Package admin serves the fork's /api/* routes: Keys, Usage, Providers and
// Models (plan.md 3.3).
//
// Auth: every route needs "Authorization: Bearer <token>", where the token is
// AGG_ADMIN_TOKEN when set, else proxy.auth_token. Without either token, only direct loopback clients are served: the
// upstream image listens on 0.0.0.0 with --allow-no-auth, and a reverse proxy
// in front would otherwise open key management to anyone. In both modes the
// API refuses cross-site browser requests and writes without a JSON content
// type (CSRF), and without a token it answers only loopback Host names (DNS
// rebinding). Behind a reverse proxy the Host header must reach the proxy
// unchanged, or the admin page's own writes look cross-site.
package admin

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/keystore"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/usage"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
)

// Deps is what the handlers read; each func returns the live value.
type Deps struct {
	Keys    *keystore.Store
	Usage   *usage.Tracker // nil: no per-Key Usage
	Limiter Limiter        // nil: no cooldowns or upstream counts
	Config  func() *config.Config
	Catalog func() *catalog.Catalog
	Token   func() string // the proxy token (/v1 clients hold it)
	// Admin is an optional separate admin token (AGG_ADMIN_TOKEN): when it
	// returns non-empty, /api/* takes only it, so a /v1 client cannot manage
	// Keys. nil or "" means /api/* takes the proxy token.
	Admin func() string
	// Client calls Providers to check keys; nil means a 30s-timeout client.
	Client *http.Client
}

// Register adds the routes through handle (http.ServeMux.Handle or
// proxy.Server.Mount).
func Register(handle func(pattern string, h http.Handler), d Deps) {
	if d.Client == nil {
		d.Client = &http.Client{Timeout: 30 * time.Second}
	}
	a := &api{Deps: d, acct: &accountCache{m: map[string]accountEntry{}}}
	route := func(pattern string, f http.HandlerFunc) { handle(pattern, a.auth(f)) }
	route("GET /api/keys", a.listKeys)
	route("POST /api/keys", a.addKey)
	route("PATCH /api/keys/{id}", a.patchKey)
	route("DELETE /api/keys/{id}", a.deleteKey)
	route("POST /api/keys/{id}/test", a.testKey)
	route("GET /api/usage", a.getUsage)
	route("GET /api/providers", a.listProviders)
	route("GET /api/models", a.listModels)
	route("GET /api/session", a.session)
}

// adminToken is the token /api/* requires, or "" for loopback-only mode.
func (a *api) adminToken() string {
	if a.Admin != nil {
		if t := a.Admin(); t != "" {
			return t
		}
	}
	return a.Token()
}

// session gives the admin page the proxy token its Playground sends to /v1.
// Only an admin reaches it, and an admin already controls every Key.
func (a *api) session(w http.ResponseWriter, r *http.Request) {
	separate := a.Admin != nil && a.Admin() != ""
	writeJSON(w, http.StatusOK, map[string]any{"proxy_token": a.Token(), "separate_admin_token": separate})
}

type api struct {
	Deps
	acct *accountCache
}

// KeyView is a Key as the API shows it: the secret only ever masked.
type KeyView struct {
	ID       string    `json:"id"`
	Provider string    `json:"provider"`
	Label    string    `json:"label"`
	Secret   string    `json:"secret"` // masked
	Enabled  bool      `json:"enabled"`
	Position int       `json:"position"` // 0-based, among the Provider's Keys
	Active   bool      `json:"active"`   // enabled, within the first 9 enabled, Provider enabled
	AddedAt  time.Time `json:"added_at"`
	Check    *Check    `json:"check,omitempty"`
}

// Check is the result of one call to a Provider with one Key.
type Check struct {
	OK        bool              `json:"ok"`
	Status    int               `json:"status"` // 0 when no response arrived
	LatencyMS int64             `json:"latency_ms"`
	Model     string            `json:"model,omitempty"`
	Error     string            `json:"error,omitempty"`
	RateLimit map[string]string `json:"rate_limit,omitempty"`
}

func (a *api) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Another web page in the user's browser must not drive this API:
		// a cross-site form or fetch (CSRF) is refused here, and requiring
		// JSON makes every write a CORS preflight, which is never answered.
		if crossSite(r) {
			writeError(w, http.StatusForbidden, "cross-site request refused")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !isJSON(r) {
			writeError(w, http.StatusUnsupportedMediaType, "send Content-Type: application/json")
			return
		}
		if token := a.adminToken(); token != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
				writeError(w, http.StatusUnauthorized, "missing or wrong bearer token")
				return
			}
		} else if !directLoopback(r) {
			writeError(w, http.StatusForbidden, "admin API is loopback-only while no auth token is set; set PROXY_AUTH_TOKEN or AGG_ADMIN_TOKEN")
			return
		} else if !loopbackHost(r.Host) {
			// A hostname rebound to 127.0.0.1 (DNS rebinding) makes a remote
			// page same-origin; only a loopback name or address is ours.
			writeError(w, http.StatusForbidden, "admin API answers only Host localhost, 127.0.0.1 or [::1] while no auth token is set")
			return
		}
		next(w, r)
	}
}

// crossSite reports a request a browser sent on behalf of another site.
func crossSite(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false // not from a browser page, or a same-origin GET
	}
	u, err := url.Parse(origin)
	return err != nil || u.Host != r.Host
}

func isJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func directLoopback(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" {
		return false // a reverse proxy on this host forwards remote clients from 127.0.0.1
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (a *api) listKeys(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"keys": a.views()})
}

func (a *api) addKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Secret   string `json:"secret"`
		Label    string `json:"label"`
		Validate *bool  `json:"validate"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Secret = strings.TrimSpace(req.Secret)
	p := a.provider(req.Provider)
	if p == nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("unknown provider %q", req.Provider))
		return
	}
	if req.Secret == "" {
		writeError(w, http.StatusBadRequest, "secret is required")
		return
	}
	if k, ok := a.Keys.Get(proxy.KeyFingerprint(req.Secret)); ok {
		writeError(w, http.StatusConflict, fmt.Sprintf("key already stored (id %s, provider %s)", k.ID, k.Provider))
		return
	}

	var check *Check
	if req.Validate == nil || *req.Validate {
		c, _ := a.call(r.Context(), *p, req.Secret, http.MethodGet, "/models", nil)
		if c.Status == http.StatusUnauthorized || c.Status == http.StatusForbidden {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": map[string]any{"message": fmt.Sprintf("%s rejected the key (HTTP %d)", p.ID, c.Status)},
				"check": c,
			})
			return
		}
		check = &c // other failures (404, timeouts) say nothing about the key: store it, report the check
	}

	k, err := a.Keys.Add(p.ID, req.Secret, req.Label)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	v := a.view(k.ID)
	v.Check = check
	writeJSON(w, http.StatusCreated, v)
}

func (a *api) patchKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label    *string `json:"label"`
		Enabled  *bool   `json:"enabled"`
		Position *int    `json:"position"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	if _, ok := a.Keys.Get(id); !ok {
		writeStoreError(w, keystore.ErrNotFound)
		return
	}
	if req.Label != nil || req.Enabled != nil {
		if _, err := a.Keys.Update(id, keystore.Patch{Label: req.Label, Enabled: req.Enabled}); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	if req.Position != nil {
		if *req.Position < 0 {
			writeError(w, http.StatusBadRequest, "position must be >= 0")
			return
		}
		if err := a.Keys.Move(id, *req.Position); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, a.view(id))
}

func (a *api) deleteKey(w http.ResponseWriter, r *http.Request) {
	if err := a.Keys.Delete(r.PathValue("id")); err != nil {
		writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testKey sends one tiny chat completion through this Key only.
func (a *api) testKey(w http.ResponseWriter, r *http.Request) {
	k, ok := a.Keys.Get(r.PathValue("id"))
	if !ok {
		writeStoreError(w, keystore.ErrNotFound)
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &req) {
		return
	}
	p := a.provider(k.Provider)
	if p == nil {
		writeError(w, http.StatusConflict, fmt.Sprintf("provider %q is not in the config", k.Provider))
		return
	}
	model := req.Model
	if model == "" {
		model = a.defaultModel(r.Context(), p, k.Secret)
	}
	if model == "" {
		writeError(w, http.StatusBadRequest, "no model given and none known for "+p.ID)
		return
	}
	body := map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": "Reply with OK."}},
		"max_tokens": 8,
	}
	c, _ := a.call(r.Context(), *p, k.Secret, http.MethodPost, "/chat/completions", body)
	c.Model = model
	writeJSON(w, http.StatusOK, c)
}

// call sends one request to the Provider with exactly this key, the way
// upstream's FallbackChain authenticates a slot.
// It returns the check and the response body (at most 1 MiB).
func (a *api) call(ctx context.Context, p config.ProviderConfig, secret, method, path string, body any) (Check, []byte) {
	p.APIKey, p.APIKeyEnv = secret, ""
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(p.BaseURL, "/")+path, rd)
	if err != nil {
		return Check{Error: err.Error()}, nil
	}
	req.Header.Set("Content-Type", "application/json")
	if h, v := p.ResolvedAuth(); v != "" && v != "Bearer " {
		req.Header.Set(h, v)
	}
	for k, v := range p.ExtraHeaders {
		req.Header.Set(k, v)
	}

	start := time.Now()
	resp, err := a.Client.Do(req)
	c := Check{LatencyMS: time.Since(start).Milliseconds()}
	if err != nil {
		c.Error = redact(err.Error(), secret)
		return c, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	c.LatencyMS = time.Since(start).Milliseconds()
	c.Status = resp.StatusCode
	c.OK = resp.StatusCode == http.StatusOK
	c.RateLimit = rateLimitHeaders(resp.Header)
	if !c.OK {
		c.Error = redact(snippet(raw, 300), secret)
	}
	return c, raw
}

// defaultModel picks a model the Provider serves now: the bundled catalog
// goes stale (a Groq model in it already 404s), so candidates from config
// and catalog are checked against the Provider's live /models list.
func (a *api) defaultModel(ctx context.Context, p *config.ProviderConfig, secret string) string {
	var candidates []string
	if p.PreferredVolumeModel != "" {
		candidates = append(candidates, p.PreferredVolumeModel)
	}
	if cat := a.Catalog(); cat != nil {
		for _, e := range cat.ByProvider(p.ID) {
			if e.IsFree {
				candidates = append(candidates, e.ModelID)
			}
		}
	}
	var live []string
	if c, raw := a.call(ctx, *p, secret, http.MethodGet, "/models", nil); c.OK {
		var list struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &list) == nil {
			for _, m := range list.Data {
				live = append(live, m.ID)
			}
		}
	}
	for _, m := range candidates {
		for _, l := range live {
			if m == l {
				return m
			}
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	if len(live) > 0 {
		return live[0]
	}
	return ""
}

func (a *api) provider(id string) *config.ProviderConfig {
	cfg := a.Config()
	if cfg == nil {
		return nil
	}
	for i := range cfg.Providers {
		if cfg.Providers[i].ID == id {
			p := cfg.Providers[i]
			return &p
		}
	}
	return nil
}

func (a *api) views() []KeyView {
	enabledProvider := map[string]bool{}
	if cfg := a.Config(); cfg != nil {
		for _, p := range cfg.Providers {
			enabledProvider[p.ID] = p.Enabled
		}
	}
	pos, rank := map[string]int{}, map[string]int{}
	views := []KeyView{}
	for _, k := range a.Keys.Keys() {
		v := KeyView{
			ID: k.ID, Provider: k.Provider, Label: k.Label, Secret: keystore.Mask(k.Secret),
			Enabled: k.Enabled, Position: pos[k.Provider], AddedAt: k.AddedAt,
		}
		pos[k.Provider]++
		if k.Enabled {
			v.Active = enabledProvider[k.Provider] && rank[k.Provider] < keystore.MaxKeysPerProvider
			rank[k.Provider]++
		}
		views = append(views, v)
	}
	return views
}

func (a *api) view(id string) KeyView {
	for _, v := range a.views() {
		if v.ID == id {
			return v
		}
	}
	return KeyView{ID: id}
}

func rateLimitHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for name, vals := range h {
		n := strings.ToLower(name)
		if strings.HasPrefix(n, "x-ratelimit") || strings.HasPrefix(n, "ratelimit") ||
			strings.HasPrefix(n, "x-rate-limit") || n == "retry-after" {
			out[name] = vals[0]
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// redact replaces the secret wherever a Provider echoed it back.
func redact(s, secret string) string {
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, keystore.Mask(secret))
}

func snippet(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, keystore.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, keystore.ErrDuplicate):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]any{"message": msg}})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
