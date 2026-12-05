package admin

// Account Limits (T20, plan.md 2 Goals): quota that a Provider reports
// through an account API instead of rate-limit headers. OpenRouter sends no
// headers on a 200, but GET <base_url>/key reports the free-model daily
// counter: data.free_model_daily_requests {used, limit, remaining} (verified
// 2026-12-05). It costs no quota; answers are cached per Key for a minute.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/usage"
)

// AccountLimitName is the Limits entry the account API fills.
const AccountLimitName = "free models today (OpenRouter account)"

const accountTTL = time.Minute

type accountCache struct {
	mu sync.Mutex
	m  map[string]accountEntry // Key id -> last answer
}

type accountEntry struct {
	at  time.Time
	lim *usage.Limit // nil: the Provider gave no usable answer
}

// accountLimits returns the account-API Limit for each Key that has one,
// fetching stale entries in parallel.
func (a *api) accountLimits(ctx context.Context, keys []KeyView) map[string]*usage.Limit {
	bases := map[string]string{}
	if cfg := a.Config(); cfg != nil {
		for i := range cfg.Providers {
			if p := &cfg.Providers[i]; p.ID == "openrouter" {
				bases[p.ID] = strings.TrimRight(p.BaseURL, "/")
			}
		}
	}
	out := map[string]*usage.Limit{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, kv := range keys {
		base, ok := bases[kv.Provider]
		if !ok {
			continue
		}
		a.acct.mu.Lock()
		e, fresh := a.acct.m[kv.ID]
		a.acct.mu.Unlock()
		if fresh && time.Since(e.at) < accountTTL {
			if e.lim != nil {
				out[kv.ID] = e.lim
			}
			continue
		}
		k, ok := a.Keys.Get(kv.ID)
		if !ok {
			continue
		}
		wg.Add(1)
		go func(id, secret string) {
			defer wg.Done()
			lim := a.fetchOpenRouterKey(ctx, base, secret)
			a.acct.mu.Lock()
			a.acct.m[id] = accountEntry{at: time.Now(), lim: lim}
			a.acct.mu.Unlock()
			if lim != nil {
				mu.Lock()
				out[id] = lim
				mu.Unlock()
			}
		}(kv.ID, k.Secret)
	}
	wg.Wait()
	return out
}

func (a *api) fetchOpenRouterKey(ctx context.Context, base, secret string) *usage.Limit {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/key", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var body struct {
		Data struct {
			Free *struct {
				Used      int `json:"used"`
				Limit     int `json:"limit"`
				Remaining int `json:"remaining"`
			} `json:"free_model_daily_requests"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil || body.Data.Free == nil {
		return nil
	}
	f := body.Data.Free
	return &usage.Limit{At: time.Now().UTC(), LimitRequests: f.Limit, RemainingRequests: f.Remaining,
		LimitTokens: -1, RemainingTokens: -1}
}
