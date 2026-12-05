package proxy

// Fork file (llm-aggregator): hooks the fork's pkg/agg packages use to observe
// and extend the proxy. Upstream files call into this file at the Seams listed
// in FORK.md; everything else lives here so upstream merges never touch it.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/config"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
)

// AttemptInfo describes one upstream call made by the fallback chain for one
// model on one key slot.
type AttemptInfo struct {
	Provider string
	Model    string
	// KeySlot is the 0-based position of the key in the provider's key list
	// (ENV, ENV_2, ...). NumKeys is 0 for a keyless call.
	KeySlot int
	NumKeys int
	// KeyFingerprint identifies the key without revealing it (see
	// KeyFingerprint); empty for a keyless call.
	KeyFingerprint string
	// Status is the upstream HTTP status, 0 when no response arrived.
	Status  int
	Latency time.Duration
	// Header holds the upstream response headers (rate-limit headers
	// included); nil when no response arrived. Read-only.
	Header http.Header
	// Token counts come from the "usage" object of a buffered response.
	// They are 0 for streamed responses and when the provider sent none.
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	// Outcome is what the chain made of the attempt: "success", "empty",
	// "model_fail", "provider_fail", "skip_model" or "skip_provider".
	Outcome string
	// Err is set when the request context ended during the attempt.
	Err error
	// StreamDone marks a second event for a streamed attempt, sent when its
	// stream closes: it carries the token counts from the stream's "usage"
	// chunk (zero if the provider sent none) and is not a new request.
	StreamDone bool
}

// AttemptObserver receives every upstream attempt. It runs on the request
// goroutine, so it must be fast and must not block.
type AttemptObserver func(AttemptInfo)

var attemptObserver atomic.Pointer[AttemptObserver]

// SetAttemptObserver installs the observer; nil removes it.
func SetAttemptObserver(o AttemptObserver) {
	if o == nil {
		attemptObserver.Store(nil)
		return
	}
	attemptObserver.Store(&o)
}

// KeyFingerprint returns a stable, non-reversible 8-hex-digit id for a key.
func KeyFingerprint(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:4])
}

// observeAttempt reports one attempt to the installed observer, if any.
// Called from FallbackChain.attempt (Seam S1).
func observeAttempt(providerID, modelID string, slot int, keys []string, started time.Time, res attemptResult) {
	p := attemptObserver.Load()
	if p == nil {
		return
	}
	info := AttemptInfo{
		Provider: providerID,
		Model:    modelID,
		KeySlot:  slot,
		NumKeys:  len(keys),
		Latency:  time.Since(started),
		Outcome:  res.outcome.String(),
		Err:      res.err,
	}
	if slot < len(keys) {
		info.KeyFingerprint = KeyFingerprint(keys[slot])
	}
	if r := res.resp; r != nil {
		info.Status = r.StatusCode
		info.Header = r.Header
		if r.StatusCode == http.StatusOK && r.stream == nil && len(r.Body) > 0 {
			info.PromptTokens, info.CompletionTokens, info.TotalTokens = usageTokens(r.Body)
		}
		if r.stream != nil {
			watchStreamUsage(r.stream, info, p)
		}
	}
	(*p)(info)
}

// watchStreamUsage scans the SSE bytes the client receives for the last
// "usage" object and reports it once the stream is closed. The client's
// bytes are untouched: the scanner only sees a copy of them.
func watchStreamUsage(st *upstreamStream, attempt AttemptInfo, obs *AttemptObserver) {
	sc := &sseUsageScanner{}
	sc.Write(st.prefix)
	st.rest = bufio.NewReaderSize(io.TeeReader(st.rest, sc), streamReadBuffer)
	st.onClose(func() {
		sc.flush()
		(*obs)(AttemptInfo{
			Provider:         attempt.Provider,
			Model:            attempt.Model,
			KeySlot:          attempt.KeySlot,
			NumKeys:          attempt.NumKeys,
			KeyFingerprint:   attempt.KeyFingerprint,
			Status:           attempt.Status,
			Outcome:          attempt.Outcome,
			StreamDone:       true,
			PromptTokens:     sc.prompt,
			CompletionTokens: sc.completion,
			TotalTokens:      sc.total,
		})
	})
}

// sseUsageScanner keeps the token counts of the last SSE "data:" line that
// carries a usage object. Lines longer than maxSSEUsageLine are skipped.
type sseUsageScanner struct {
	line                      []byte
	skip                      bool
	prompt, completion, total int
}

const maxSSEUsageLine = 64 << 10

func (s *sseUsageScanner) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' {
			s.flush()
			continue
		}
		if s.skip {
			continue
		}
		if len(s.line) >= maxSSEUsageLine {
			s.line, s.skip = s.line[:0], true
			continue
		}
		s.line = append(s.line, b)
	}
	return len(p), nil
}

func (s *sseUsageScanner) flush() {
	line := bytes.TrimSpace(s.line)
	s.line, s.skip = s.line[:0], false
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok || !bytes.Contains(data, []byte(`"usage"`)) {
		return
	}
	if p, c, t := usageTokens(bytes.TrimSpace(data)); t > 0 {
		s.prompt, s.completion, s.total = p, c, t
	}
}

// usageTokens reads the OpenAI "usage" object of a chat-completions body.
func usageTokens(body []byte) (prompt, completion, total int) {
	var b struct {
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &b) != nil {
		return 0, 0, 0
	}
	u := b.Usage
	if u.TotalTokens == 0 {
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	return u.PromptTokens, u.CompletionTokens, u.TotalTokens
}

func (o outcome) String() string {
	switch o {
	case outSkipModel:
		return "skip_model"
	case outSkipProvider:
		return "skip_provider"
	case outSuccess:
		return "success"
	case outEmpty:
		return "empty"
	case outModelFail:
		return "model_fail"
	case outProviderFail:
		return "provider_fail"
	}
	return "unknown"
}

// mounts holds each Server's fork routes. A package-level map keyed by the
// Server keeps the Server struct (an upstream type) unchanged.
var mounts sync.Map // *Server -> *http.ServeMux

// Mount registers a fork route (Go 1.22 pattern, e.g. "GET /api/keys") that
// is served before upstream's auth middleware: the handler does its own auth
// (see AuthToken). Paths it does not match fall through to upstream.
// Safe to call before or after Start.
func (s *Server) Mount(pattern string, h http.Handler) {
	m, _ := mounts.LoadOrStore(s, http.NewServeMux())
	m.(*http.ServeMux).Handle(pattern, h)
}

// Config is the live config (what upstream reads per request). Treat it as
// read-only: to change it, copy it and call UpdateConfig.
func (s *Server) Config() *config.Config { return s.config() }

// Catalog is the live model catalog (read-only).
func (s *Server) Catalog() *catalog.Catalog {
	if snap := s.catalog.Load(); snap != nil {
		return snap.cat
	}
	return nil
}

// RateLimiter is upstream's tracker of per-model day counts and cooldowns.
func (s *Server) RateLimiter() *ratelimit.GlobalTracker { return s.rateLimiter }

// AuthToken is the proxy's current auth token (proxy.auth_token), which fork
// routes also require. Empty means no auth, as upstream treats it.
func (s *Server) AuthToken() string {
	if cfg := s.config(); cfg != nil {
		return cfg.Proxy.AuthToken
	}
	return ""
}

// aggHandler puts the fork routes in front of upstream's handler chain.
// Called from Server.Start (Seam S2).
func (s *Server) aggHandler(upstream http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = withExcludeHeader(r)
		if m, ok := mounts.Load(s); ok {
			mux := m.(*http.ServeMux)
			// Handler only finds the match; ServeHTTP also sets r.PathValue.
			if _, pattern := mux.Handler(r); pattern != "" {
				mux.ServeHTTP(w, r)
				return
			}
		}
		upstream.ServeHTTP(w, r)
	})
}
