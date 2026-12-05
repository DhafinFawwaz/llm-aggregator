// Package usage counts Usage per Key per UTC day and keeps each Key's latest
// Limits, from the attempts the proxy reports (proxy.SetAttemptObserver).
//
// Upstream counts requests per Provider per model per day; this package adds
// the per-Key view. A Key is identified by proxy.KeyFingerprint, which is
// also the keystore's Key id, so no slot mapping is needed.
package usage

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/agg/internal/atomicfile"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
	"github.com/kaiser-data/free-llm-proxy-router/pkg/ratelimit"
)

// KeepDays is how many UTC days of Usage are kept per Key (today included).
const KeepDays = 8

// Day is one Key's Usage on one UTC day.
type Day struct {
	Requests         int `json:"requests"`
	Successes        int `json:"successes"`
	Failures         int `json:"failures"`
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Limit is the latest rate-limit state a Provider reported for one Key on
// one model. Counts are -1 when the Provider did not send them.
type Limit struct {
	At                time.Time         `json:"at"`
	LimitRequests     int               `json:"limit_requests"`
	RemainingRequests int               `json:"remaining_requests"`
	ResetRequestsAt   *time.Time        `json:"reset_requests_at,omitempty"`
	LimitTokens       int               `json:"limit_tokens"`
	RemainingTokens   int               `json:"remaining_tokens"`
	ResetTokensAt     *time.Time        `json:"reset_tokens_at,omitempty"`
	RetryAfterUntil   *time.Time        `json:"retry_after_until,omitempty"`
	Headers           map[string]string `json:"headers"` // the rate-limit headers as sent
}

// KeyUsage is everything tracked for one Key.
type KeyUsage struct {
	ID          string            `json:"id"`
	Provider    string            `json:"provider"`
	Days        map[string]*Day   `json:"days"` // "2006-01-02" (UTC) -> Usage
	LastUsedAt  time.Time         `json:"last_used_at"`
	LastStatus  int               `json:"last_status"`
	LastError   string            `json:"last_error,omitempty"`
	LastErrorAt time.Time         `json:"last_error_at,omitempty"`
	Limits      map[string]*Limit `json:"limits,omitempty"` // by model
}

// Tracker holds KeyUsage for every Key seen. Safe for concurrent use.
type Tracker struct {
	mu   sync.Mutex
	keys map[string]*KeyUsage
	now  func() time.Time
}

// New returns an empty Tracker.
func New() *Tracker {
	return &Tracker{keys: map[string]*KeyUsage{}, now: time.Now}
}

type fileData struct {
	Version int                  `json:"version"`
	Keys    map[string]*KeyUsage `json:"keys"`
}

// Load reads a Tracker saved by Save; a missing file is an empty Tracker.
func Load(path string) (*Tracker, error) {
	t := New()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return t, err
	}
	var d fileData
	if err := json.Unmarshal(b, &d); err != nil {
		return t, fmt.Errorf("usage %s: %w", path, err)
	}
	for id, k := range d.Keys {
		if k.Days == nil {
			k.Days = map[string]*Day{}
		}
		t.keys[id] = k
	}
	return t, nil
}

// Save writes the Tracker atomically to path (mode 0600).
func (t *Tracker) Save(path string) error {
	t.mu.Lock()
	b, err := json.Marshal(fileData{Version: 1, Keys: t.keys})
	t.mu.Unlock()
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b)
}

// Observe records one attempt; install it with proxy.SetAttemptObserver.
// Keyless attempts and attempts that made no call are ignored. A StreamDone
// event adds its tokens to the attempt counted earlier.
func (t *Tracker) Observe(a proxy.AttemptInfo) {
	if a.KeyFingerprint == "" {
		return
	}
	if !a.StreamDone && a.Status == 0 && a.Err == nil && strings.HasPrefix(a.Outcome, "skip") {
		return
	}
	now := t.now().UTC()
	today := now.Format(time.DateOnly)

	t.mu.Lock()
	defer t.mu.Unlock()
	k := t.keys[a.KeyFingerprint]
	if k == nil {
		k = &KeyUsage{ID: a.KeyFingerprint, Days: map[string]*Day{}}
		t.keys[a.KeyFingerprint] = k
	}
	k.Provider = a.Provider
	d := k.Days[today]
	if d == nil {
		d = &Day{}
		k.Days[today] = d
		prune(k.Days, now)
	}
	d.PromptTokens += a.PromptTokens
	d.CompletionTokens += a.CompletionTokens
	d.TotalTokens += a.TotalTokens
	if a.StreamDone {
		return
	}

	d.Requests++
	k.LastUsedAt, k.LastStatus = now, a.Status
	if a.Status == http.StatusOK && a.Outcome == "success" {
		d.Successes++
	} else {
		d.Failures++
		k.LastErrorAt = now
		switch {
		case a.Err != nil:
			k.LastError = a.Err.Error()
		case a.Status != 0:
			k.LastError = fmt.Sprintf("HTTP %d (%s)", a.Status, a.Outcome)
		default:
			k.LastError = a.Outcome
		}
	}
	if l := parseLimit(a.Provider, a.Header, now); l != nil {
		if k.Limits == nil {
			k.Limits = map[string]*Limit{}
		}
		k.Limits[a.Model] = l
	}
}

// Key returns a copy of one Key's Usage.
func (t *Tracker) Key(id string) (KeyUsage, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k, ok := t.keys[id]
	if !ok {
		return KeyUsage{}, false
	}
	return k.clone(), true
}

// Snapshot returns a copy of every Key's Usage.
func (t *Tracker) Snapshot() []KeyUsage {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]KeyUsage, 0, len(t.keys))
	for _, k := range t.keys {
		out = append(out, k.clone())
	}
	return out
}

func (k *KeyUsage) clone() KeyUsage {
	c := *k
	c.Days = make(map[string]*Day, len(k.Days))
	for day, d := range k.Days {
		dd := *d
		c.Days[day] = &dd
	}
	if k.Limits != nil {
		c.Limits = make(map[string]*Limit, len(k.Limits))
		for m, l := range k.Limits {
			ll := *l
			c.Limits[m] = &ll // Headers and times are never mutated after creation
		}
	}
	return c
}

func prune(days map[string]*Day, now time.Time) {
	oldest := now.AddDate(0, 0, -(KeepDays - 1)).Format(time.DateOnly)
	for day := range days {
		if day < oldest {
			delete(days, day)
		}
	}
}

// parseLimit reads the rate-limit headers of one response; nil when there
// are none. Names follow the OpenAI convention most Providers use
// (x-ratelimit-{limit,remaining,reset}-{requests,tokens}), with the
// unsuffixed x-ratelimit-* as the request counters, plus Retry-After.
func parseLimit(provider string, h http.Header, now time.Time) *Limit {
	headers := map[string]string{}
	for name, vals := range h {
		n := strings.ToLower(name)
		if len(vals) > 0 && (strings.HasPrefix(n, "x-ratelimit") || strings.HasPrefix(n, "ratelimit") ||
			strings.HasPrefix(n, "x-rate-limit") || n == "retry-after") {
			headers[http.CanonicalHeaderKey(name)] = vals[0]
		}
	}
	if len(headers) == 0 {
		return nil
	}
	l := &Limit{
		At:                now,
		Headers:           headers,
		LimitRequests:     intHeader(h, "x-ratelimit-limit-requests", "x-ratelimit-limit"),
		RemainingRequests: intHeader(h, "x-ratelimit-remaining-requests", "x-ratelimit-remaining"),
		LimitTokens:       intHeader(h, "x-ratelimit-limit-tokens"),
		RemainingTokens:   intHeader(h, "x-ratelimit-remaining-tokens"),
	}
	if at, ok := parseReset(firstHeader(h, "x-ratelimit-reset-requests", "x-ratelimit-reset"), now); ok {
		l.ResetRequestsAt = &at
	}
	if at, ok := parseReset(h.Get("x-ratelimit-reset-tokens"), now); ok {
		l.ResetTokensAt = &at
	}
	// Retry-After via upstream's parser, which knows each Provider's quirks.
	if ms := ratelimit.ExtractRateLimitInfo(provider, retryAfterOnly(h), nil).RetryAfterMs; ms > 0 {
		at := now.Add(time.Duration(ms) * time.Millisecond)
		l.RetryAfterUntil = &at
	}
	return l
}

func retryAfterOnly(h http.Header) http.Header {
	out := http.Header{}
	if v := h.Get("Retry-After"); v != "" {
		out.Set("Retry-After", v)
	}
	return out
}

func firstHeader(h http.Header, names ...string) string {
	for _, n := range names {
		if v := h.Get(n); v != "" {
			return v
		}
	}
	return ""
}

func intHeader(h http.Header, names ...string) int {
	if v := firstHeader(h, names...); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return -1
}

// parseReset turns a reset header into a time. Providers send a Go duration
// ("1m26.4s", Groq), seconds from now ("7.66", Cerebras), a unix timestamp in
// seconds (Gemini) or in milliseconds (OpenRouter).
func parseReset(v string, now time.Time) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, false
	}
	if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
		switch {
		case f >= 1e12:
			return time.UnixMilli(int64(f)), true
		case f >= 1e9:
			return time.Unix(int64(f), 0), true
		default:
			return now.Add(time.Duration(f * float64(time.Second))), true
		}
	}
	if d, err := time.ParseDuration(v); err == nil && d >= 0 {
		return now.Add(d), true
	}
	return time.Time{}, false
}
