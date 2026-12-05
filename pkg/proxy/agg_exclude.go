package proxy

// Fork file (llm-aggregator): per-request provider exclusion. A client that
// must keep its prompts away from some Providers (for example Gemini's free
// tier, which may train on prompts) sends
//
//	X-Exclude-Providers: gemini
//
// and the fallback chain skips those Providers for that request, on the
// strategy chain and on the direct-model route alike (Seam S5 in
// FallbackChain.attempt). A skip costs no attempt. See FORK.md.

import (
	"context"
	"net/http"
	"strings"
)

// ExcludeProvidersHeader lists Provider IDs, comma separated, case ignored.
const ExcludeProvidersHeader = "X-Exclude-Providers"

type excludedProvidersKey struct{}

// WithExcludedProviders returns ctx carrying the Provider IDs to skip.
func WithExcludedProviders(ctx context.Context, ids []string) context.Context {
	if len(ids) == 0 {
		return ctx
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[strings.ToLower(id)] = true
	}
	return context.WithValue(ctx, excludedProvidersKey{}, set)
}

// providerExcluded reports whether the request behind ctx asked to skip providerID.
func providerExcluded(ctx context.Context, providerID string) bool {
	set, _ := ctx.Value(excludedProvidersKey{}).(map[string]bool)
	return set[strings.ToLower(providerID)]
}

func parseExcludedProviders(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// withExcludeHeader moves the header into the request context.
func withExcludeHeader(r *http.Request) *http.Request {
	ids := parseExcludedProviders(r.Header.Get(ExcludeProvidersHeader))
	if len(ids) == 0 {
		return r
	}
	return r.WithContext(WithExcludedProviders(r.Context(), ids))
}
