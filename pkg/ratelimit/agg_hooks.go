package ratelimit

// Fork file (llm-aggregator): read access the fork's /api/usage needs. Upstream
// files are untouched; see FORK.md.

import "time"

// ActiveCooldowns returns a copy of every cooldown still running, keyed as
// upstream stores them ("provider", "provider#keyN", "provider/model",
// "provider/model#N").
func (g *GlobalTracker) ActiveCooldowns() map[string]time.Time {
	g.mu.RLock()
	defer g.mu.RUnlock()
	now := time.Now()
	out := make(map[string]time.Time)
	for k, until := range g.cooldowns {
		if until.After(now) {
			out[k] = until
		}
	}
	return out
}
