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
// The direct route still tries every catalog entry of the named model. Any
// other value, or no header, changes nothing. See FORK.md.

import (
	"net/http"
	"strconv"
	"strings"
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
