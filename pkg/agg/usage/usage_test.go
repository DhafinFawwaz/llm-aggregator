package usage

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/proxy"
)

var day1 = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

func newAt(t *testing.T, now *time.Time) *Tracker {
	t.Helper()
	tr := New()
	tr.now = func() time.Time { return *now }
	return tr
}

func attempt(status int, outcome string) proxy.AttemptInfo {
	return proxy.AttemptInfo{
		Provider: "groq", Model: "m1", KeyFingerprint: "aaaa1111", NumKeys: 1,
		Status: status, Outcome: outcome,
	}
}

func TestObserve_CountsRequestsSuccessesFailuresTokens(t *testing.T) {
	now := day1
	tr := newAt(t, &now)

	ok := attempt(200, "success")
	ok.PromptTokens, ok.CompletionTokens, ok.TotalTokens = 7, 3, 10
	tr.Observe(ok)
	tr.Observe(attempt(429, "model_fail"))
	stream := attempt(200, "success")
	tr.Observe(stream) // streamed attempt: tokens come later
	done := stream
	done.StreamDone, done.PromptTokens, done.CompletionTokens, done.TotalTokens = true, 1, 2, 3
	tr.Observe(done)

	k, found := tr.Key("aaaa1111")
	if !found {
		t.Fatal("key not tracked")
	}
	d := k.Days["2026-12-05"]
	if d == nil || d.Requests != 3 || d.Successes != 2 || d.Failures != 1 {
		t.Fatalf("day = %+v, want 3 requests, 2 successes, 1 failure", d)
	}
	if d.PromptTokens != 8 || d.CompletionTokens != 5 || d.TotalTokens != 13 {
		t.Errorf("tokens = %d/%d/%d, want 8/5/13", d.PromptTokens, d.CompletionTokens, d.TotalTokens)
	}
	if k.Provider != "groq" || k.LastStatus != 200 || !k.LastUsedAt.Equal(day1) {
		t.Errorf("key = %+v", k)
	}
	if k.LastError != "HTTP 429 (model_fail)" || !k.LastErrorAt.Equal(day1) {
		t.Errorf("last error = %q at %v", k.LastError, k.LastErrorAt)
	}
}

func TestObserve_IgnoresKeylessAndSkippedAttempts(t *testing.T) {
	now := day1
	tr := newAt(t, &now)
	keyless := attempt(200, "success")
	keyless.KeyFingerprint = ""
	tr.Observe(keyless)
	tr.Observe(attempt(0, "skip_model")) // no call was made
	if len(tr.Snapshot()) != 0 {
		t.Errorf("tracked %+v, want nothing", tr.Snapshot())
	}
}

func TestObserve_ContextErrorIsAFailure(t *testing.T) {
	now := day1
	tr := newAt(t, &now)
	a := attempt(0, "provider_fail")
	a.Err = errors.New("context deadline exceeded")
	tr.Observe(a)
	k, _ := tr.Key("aaaa1111")
	if k.Days["2026-12-05"].Failures != 1 || k.LastError != "context deadline exceeded" {
		t.Errorf("key = %+v", k)
	}
}

func TestObserve_DaysRollOverInUTCAndOldDaysArePruned(t *testing.T) {
	now := day1
	tr := newAt(t, &now)
	tr.Observe(attempt(200, "success"))
	now = day1.Add(24 * time.Hour)
	tr.Observe(attempt(200, "success"))
	k, _ := tr.Key("aaaa1111")
	if len(k.Days) != 2 || k.Days["2026-12-06"].Requests != 1 {
		t.Errorf("days = %v", k.Days)
	}
	now = day1.Add(time.Duration(KeepDays+1) * 24 * time.Hour)
	tr.Observe(attempt(200, "success"))
	k, _ = tr.Key("aaaa1111")
	if _, still := k.Days["2026-12-05"]; still {
		t.Errorf("day older than %d days kept: %v", KeepDays, k.Days)
	}
}

func TestLimits_GroqHeadersPerModel(t *testing.T) {
	now := day1
	tr := newAt(t, &now)
	a := attempt(200, "success")
	a.Header = http.Header{}
	a.Header.Set("X-Ratelimit-Limit-Requests", "1000")
	a.Header.Set("X-Ratelimit-Remaining-Requests", "999")
	a.Header.Set("X-Ratelimit-Reset-Requests", "1m26.4s")
	a.Header.Set("X-Ratelimit-Limit-Tokens", "8000")
	a.Header.Set("X-Ratelimit-Remaining-Tokens", "7917")
	a.Header.Set("X-Ratelimit-Reset-Tokens", "622ms")
	a.Header.Set("X-Request-Id", "not a limit")
	tr.Observe(a)

	k, _ := tr.Key("aaaa1111")
	l := k.Limits["m1"]
	if l == nil {
		t.Fatal("no limits for m1")
	}
	if l.LimitRequests != 1000 || l.RemainingRequests != 999 || l.LimitTokens != 8000 || l.RemainingTokens != 7917 {
		t.Errorf("limit = %+v", l)
	}
	if l.ResetRequestsAt == nil || !l.ResetRequestsAt.Equal(day1.Add(86400*time.Millisecond)) {
		t.Errorf("reset requests at %v, want +1m26.4s", l.ResetRequestsAt)
	}
	if l.ResetTokensAt == nil || !l.ResetTokensAt.Equal(day1.Add(622*time.Millisecond)) {
		t.Errorf("reset tokens at %v", l.ResetTokensAt)
	}
	if _, leaked := l.Headers["X-Request-Id"]; leaked || l.Headers["X-Ratelimit-Limit-Requests"] != "1000" {
		t.Errorf("headers = %v, want rate-limit headers only", l.Headers)
	}
}

func TestLimits_ResetFormatsAndRetryAfter(t *testing.T) {
	now := day1
	cases := map[string]time.Time{
		"7.66":          day1.Add(7660 * time.Millisecond), // seconds, as Cerebras sends
		"30":            day1.Add(30 * time.Second),
		"1796441284":    time.Unix(1796441284, 0),      // unix seconds
		"1795219200000": time.UnixMilli(1795219200000), // unix millis (OpenRouter)
		"14h12m":        day1.Add(14*time.Hour + 12*time.Minute),
	}
	for in, want := range cases {
		got, ok := parseReset(in, now)
		if !ok || !got.Equal(want) {
			t.Errorf("parseReset(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
	if _, ok := parseReset("soon", now); ok {
		t.Error("parseReset accepted garbage")
	}

	tr := newAt(t, &now)
	a := attempt(429, "model_fail")
	a.Header = http.Header{}
	a.Header.Set("Retry-After", "60")
	a.Header.Set("X-Ratelimit-Remaining", "0")
	tr.Observe(a)
	k, _ := tr.Key("aaaa1111")
	l := k.Limits["m1"]
	if l == nil || l.RetryAfterUntil == nil || !l.RetryAfterUntil.Equal(day1.Add(time.Minute)) || l.RemainingRequests != 0 {
		t.Errorf("limit after 429 = %+v", l)
	}
	if l.LimitRequests != -1 || l.LimitTokens != -1 || l.RemainingTokens != -1 {
		t.Errorf("unknown values must be -1: %+v", l)
	}
}

func TestLimits_NoRateLimitHeadersKeepsPreviousLimits(t *testing.T) {
	now := day1
	tr := newAt(t, &now)
	a := attempt(200, "success")
	a.Header = http.Header{"X-Ratelimit-Remaining-Requests": {"5"}}
	tr.Observe(a)
	b := attempt(200, "success")
	b.Header = http.Header{"Content-Type": {"application/json"}}
	tr.Observe(b)
	k, _ := tr.Key("aaaa1111")
	if k.Limits["m1"] == nil || k.Limits["m1"].RemainingRequests != 5 {
		t.Errorf("limits = %+v", k.Limits["m1"])
	}
}

func TestSaveLoad_RoundTripPrivateFile(t *testing.T) {
	now := day1
	tr := newAt(t, &now)
	a := attempt(200, "success")
	a.TotalTokens = 4
	a.Header = http.Header{"X-Ratelimit-Remaining-Requests": {"5"}}
	tr.Observe(a)

	path := filepath.Join(t.TempDir(), "agg", "key-usage.json")
	if err := tr.Save(path); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	k, ok := back.Key("aaaa1111")
	if !ok || k.Days["2026-12-05"].TotalTokens != 4 || k.Limits["m1"].RemainingRequests != 5 {
		t.Errorf("loaded = %+v", k)
	}

	missing, err := Load(filepath.Join(t.TempDir(), "none.json"))
	if err != nil || len(missing.Snapshot()) != 0 {
		t.Errorf("missing file: %v %v", missing, err)
	}
}

func TestSnapshotIsACopy(t *testing.T) {
	now := day1
	tr := newAt(t, &now)
	tr.Observe(attempt(200, "success"))
	snap := tr.Snapshot()
	snap[0].Days["2026-12-05"].Requests = 99
	k, _ := tr.Key("aaaa1111")
	if k.Days["2026-12-05"].Requests != 1 {
		t.Error("Snapshot shares state with the tracker")
	}
}

func TestConcurrentObserveAndSave(t *testing.T) {
	tr := New()
	path := filepath.Join(t.TempDir(), "key-usage.json")
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tr.Observe(attempt(200, "success"))
			_ = tr.Snapshot()
		}()
	}
	wg.Add(1)
	go func() { defer wg.Done(); _ = tr.Save(path) }()
	wg.Wait()
	k, _ := tr.Key("aaaa1111")
	total := 0
	for _, d := range k.Days {
		total += d.Requests
	}
	if total != 50 {
		t.Errorf("requests = %d, want 50", total)
	}
}
