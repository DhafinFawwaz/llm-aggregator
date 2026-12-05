package admin

// Read-only views: /api/usage, /api/providers, /api/models (plan.md 3.3).

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/keystore"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/usage"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
)

// Limiter is the part of upstream's *ratelimit.GlobalTracker the views read.
type Limiter interface {
	ActiveCooldowns() map[string]time.Time
	Snapshot() *ratelimit.UsageSnapshot
}

var _ Limiter = (*ratelimit.GlobalTracker)(nil)

// ProviderNotes is what the UI shows to help get a key for a Provider,
// generated from the freellm library by scripts/gen-provider-notes.py.
type ProviderNotes struct {
	Name      string   `json:"name,omitempty"`
	SignupURL string   `json:"signup_url,omitempty"`
	Steps     []string `json:"steps,omitempty"`
	Limits    string   `json:"limits,omitempty"`
}

//go:embed provider_notes.json
var providerNotesJSON []byte

var providerNotes = func() map[string]ProviderNotes {
	m := map[string]ProviderNotes{}
	if err := json.Unmarshal(providerNotesJSON, &m); err != nil {
		panic("admin: provider_notes.json: " + err.Error())
	}
	return m
}()

// Cooldown is one running upstream cooldown, resolved to a Key where the
// cooldown names a key slot (or the Provider has a single key).
type Cooldown struct {
	Key      string    `json:"key"` // as upstream stores it
	Scope    string    `json:"scope"`
	Provider string    `json:"provider"`
	Model    string    `json:"model,omitempty"`
	Slot     int       `json:"slot,omitempty"` // 1-based key slot
	KeyID    string    `json:"key_id,omitempty"`
	Until    time.Time `json:"until"`
}

// KeyUsageView is a stored Key with its Usage and running cooldowns.
type KeyUsageView struct {
	KeyView
	Usage     *UsageView `json:"usage"`
	Cooldowns []Cooldown `json:"cooldowns"`
}

// UsageView is a Key's Usage with today's counters pulled out.
type UsageView struct {
	Today       usage.Day               `json:"today"`
	Days        map[string]*usage.Day   `json:"days"`
	LastUsedAt  time.Time               `json:"last_used_at"`
	LastStatus  int                     `json:"last_status"`
	LastError   string                  `json:"last_error,omitempty"`
	LastErrorAt time.Time               `json:"last_error_at,omitempty"`
	Limits      map[string]*usage.Limit `json:"limits,omitempty"`
}

func usageView(k usage.KeyUsage, today string) *UsageView {
	v := &UsageView{Days: k.Days, LastUsedAt: k.LastUsedAt, LastStatus: k.LastStatus,
		LastError: k.LastError, LastErrorAt: k.LastErrorAt, Limits: k.Limits}
	if d := k.Days[today]; d != nil {
		v.Today = *d
	}
	return v
}

func (a *api) getUsage(w http.ResponseWriter, r *http.Request) {
	today := time.Now().UTC().Format(time.DateOnly)
	cooldowns := a.cooldowns()

	tracked := map[string]usage.KeyUsage{}
	if a.Usage != nil {
		for _, k := range a.Usage.Snapshot() {
			tracked[k.ID] = k
		}
	}
	keys := []KeyUsageView{}
	views := a.views()
	account := a.accountLimits(r.Context(), views)
	for _, kv := range views {
		v := KeyUsageView{KeyView: kv, Cooldowns: []Cooldown{}}
		if k, ok := tracked[kv.ID]; ok {
			v.Usage = usageView(k, today)
			delete(tracked, kv.ID)
		}
		if lim := account[kv.ID]; lim != nil {
			if v.Usage == nil {
				v.Usage = &UsageView{Days: map[string]*usage.Day{}}
			}
			limits := map[string]*usage.Limit{AccountLimitName: lim}
			for m, l := range v.Usage.Limits { // copy: the snapshot's map is not ours to change
				limits[m] = l
			}
			v.Usage.Limits = limits
		}
		for _, c := range cooldowns {
			if c.KeyID == kv.ID {
				v.Cooldowns = append(v.Cooldowns, c)
			}
		}
		keys = append(keys, v)
	}

	// Usage of keys the store does not hold (deleted, or set outside it).
	type untracked struct {
		ID       string     `json:"id"`
		Provider string     `json:"provider"`
		Usage    *UsageView `json:"usage"`
	}
	others := []untracked{}
	for id, k := range tracked {
		others = append(others, untracked{ID: id, Provider: k.Provider, Usage: usageView(k, today)})
	}
	sort.Slice(others, func(i, j int) bool { return others[i].ID < others[j].ID })

	upstream := map[string]map[string]int{}
	if a.Limiter != nil {
		if snap := a.Limiter.Snapshot(); snap != nil {
			for id, p := range snap.Providers {
				if len(p.ModelDayCounts) > 0 {
					upstream[id] = p.ModelDayCounts
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"day":            today,
		"keys":           keys,
		"untracked_keys": others,
		"cooldowns":      cooldowns,
		"upstream":       upstream, // upstream's own per-provider per-model request counts for its day window
	})
}

// cooldowns lists upstream's running cooldowns, resolving key slots to Key
// ids with the same key list upstream uses (ProviderConfig.AllKeys).
func (a *api) cooldowns() []Cooldown {
	out := []Cooldown{}
	if a.Limiter == nil {
		return out
	}
	keysOf := map[string][]string{}
	if cfg := a.Config(); cfg != nil {
		for i := range cfg.Providers {
			keysOf[cfg.Providers[i].ID] = cfg.Providers[i].AllKeys()
		}
	}
	for raw, until := range a.Limiter.ActiveCooldowns() {
		c := parseCooldownKey(raw)
		c.Until = until
		keys := keysOf[c.Provider]
		switch {
		case c.Slot > 0 && c.Slot <= len(keys):
			c.KeyID = proxy.KeyFingerprint(keys[c.Slot-1])
		case c.Slot == 0 && c.Scope == "model" && len(keys) == 1:
			c.KeyID = proxy.KeyFingerprint(keys[0]) // single-key providers use the slot-less form
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// parseCooldownKey reads upstream's cooldown keys: "provider",
// "provider#keyN", "provider/model" and "provider/model#N" (proxy.cooldownKey,
// proxy.authCooldownKey). Model ids may contain "/".
func parseCooldownKey(raw string) Cooldown {
	c := Cooldown{Key: raw}
	provider, model, hasModel := strings.Cut(raw, "/")
	if !hasModel {
		c.Provider, c.Scope = provider, "provider"
		if p, n, ok := strings.Cut(provider, "#key"); ok {
			if slot, err := strconv.Atoi(n); err == nil {
				c.Provider, c.Slot, c.Scope = p, slot, "key"
			}
		}
		return c
	}
	c.Provider, c.Model, c.Scope = provider, model, "model"
	if i := strings.LastIndex(model, "#"); i >= 0 {
		if slot, err := strconv.Atoi(model[i+1:]); err == nil {
			c.Model, c.Slot, c.Scope = model[:i], slot, "model_key"
		}
	}
	return c
}

// ProviderView is one configured Provider for the UI.
type ProviderView struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Enabled        bool           `json:"enabled"`
	BaseURL        string         `json:"base_url"`
	TierType       string         `json:"tier_type,omitempty"`
	RateLimitNotes string         `json:"rate_limit_notes,omitempty"`
	Keyless        bool           `json:"keyless"`     // needs no key (local server, or literal api_key)
	Keys           int            `json:"keys"`        // Keys in the store
	ActiveKeys     int            `json:"active_keys"` // keys upstream will use now
	FreeModels     int            `json:"free_models"` // free chat models in the catalog
	Notes          *ProviderNotes `json:"notes,omitempty"`
}

func (a *api) listProviders(w http.ResponseWriter, r *http.Request) {
	stored := map[string]int{}
	for _, k := range a.Keys.Keys() {
		stored[k.Provider]++
	}
	free := map[string]int{}
	if cat := a.Catalog(); cat != nil {
		for _, e := range cat.FreeEntries() {
			free[e.ProviderID]++
		}
	}
	out := []ProviderView{}
	if cfg := a.Config(); cfg != nil {
		for i := range cfg.Providers {
			p := &cfg.Providers[i]
			v := ProviderView{
				ID: p.ID, Name: p.Name, Enabled: p.Enabled, BaseURL: p.BaseURL, TierType: p.TierType,
				RateLimitNotes: p.RateLimitNotes, Keys: stored[p.ID], FreeModels: free[p.ID],
				Keyless: p.APIKeyEnv == "" && stored[p.ID] == 0,
			}
			if !v.Keyless {
				v.ActiveKeys = min(len(p.AllKeys()), keystore.MaxKeysPerProvider)
			}
			if n, ok := providerNotes[p.ID]; ok {
				n := n
				v.Notes = &n
				if v.Name == "" {
					v.Name = n.Name
				}
			}
			if v.Name == "" {
				v.Name = p.ID
			}
			out = append(out, v)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": out})
}

// ModelView is one free catalog model.
type ModelView struct {
	Provider            string   `json:"provider"`
	Model               string   `json:"model"`
	ContextWindow       int      `json:"context_window,omitempty"`
	TierType            string   `json:"tier_type,omitempty"`
	ParamsB             float64  `json:"params_b,omitempty"` // billions, parsed from the model id
	Capabilities        []string `json:"capabilities"`
	NeedsReverification bool     `json:"needs_reverification,omitempty"`
	ProviderEnabled     bool     `json:"provider_enabled"`
	ProviderHasKey      bool     `json:"provider_has_key"`
}

func (a *api) listModels(w http.ResponseWriter, r *http.Request) {
	only := r.URL.Query().Get("provider")
	enabled, hasKey := map[string]bool{}, map[string]bool{}
	if cfg := a.Config(); cfg != nil {
		for i := range cfg.Providers {
			p := &cfg.Providers[i]
			enabled[p.ID] = p.Enabled
			hasKey[p.ID] = !p.MissingKey()
		}
	}
	out := []ModelView{}
	if cat := a.Catalog(); cat != nil {
		for _, e := range cat.FreeEntries() {
			if only != "" && e.ProviderID != only {
				continue
			}
			caps := []string{}
			for _, c := range e.Capabilities() {
				caps = append(caps, string(c))
			}
			out = append(out, ModelView{
				Provider: e.ProviderID, Model: e.ModelID, ContextWindow: e.ContextWindow, TierType: e.TierType,
				ParamsB: e.ParamScale().Billions, Capabilities: caps, NeedsReverification: e.NeedsReverification,
				ProviderEnabled: enabled[e.ProviderID], ProviderHasKey: hasKey[e.ProviderID],
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": out})
}
