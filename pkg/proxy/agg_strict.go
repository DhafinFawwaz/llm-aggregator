package proxy

// Fork file (llm-aggregator): per-request opt-out of the direct route's
// strategy fallback. A request naming a model normally falls back to the
// whole strategy chain when every attempt at that model fails, so the answer
// may come from any model, a far weaker one included, with nothing in the
// reply but its "model" field to say so. A client that would rather wait for
// its model sends
//
//	X-Model-Fallback: none
//
// and gets a 503 with Retry-After instead (Seam S6 in Server.serveDirectModel).
// The direct route still tries every catalog entry of the named model, and
// waits for each one's first token without fallback.first_token_timeout
// (Seam S8): with no other model to move on to, that cut-off only turns a
// slow start into a failure and a cooldown. The provider timeout and the
// request timeout still bound the wait. Any other value, or no header,
// changes nothing. See FORK.md.

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
)

// ModelFallbackHeader turns the direct route's strategy fallback off when it is "none".
const ModelFallbackHeader = "X-Model-Fallback"

func noModelFallback(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get(ModelFallbackHeader)), "none")
}

// writeModelUnavailable answers a direct-route request whose model failed on every entry.
func (s *Server) writeModelUnavailable(w http.ResponseWriter, model string) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds(s.rateLimiter.EarliestRecovery())))
	w.Header().Set("X-Proxy-Exhausted", "true")
	writeError(w, http.StatusServiceUnavailable, "server_error", "model_unavailable",
		"Model "+model+" is rate-limited or failing and "+ModelFallbackHeader+" is none. Retry after the Retry-After interval.")
}

// strictConfig is cfg without the first-token timeout for a request that
// sends X-Model-Fallback: none, and cfg itself otherwise.
func strictConfig(r *http.Request, cfg *config.Config) *config.Config {
	if !noModelFallback(r) || cfg.Fallback.FirstTokenTimeout == 0 {
		return cfg
	}
	c := *cfg
	c.Fallback.FirstTokenTimeout = 0
	return &c
}
