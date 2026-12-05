package proxy

// Fork file (llm-aggregator): per-request provider exclusion. A client that
// must keep its prompts away from some Providers (for example Gemini's free
// tier, which may train on prompts) sends
//
//	X-Exclude-Providers: gemini
//
// and the fallback chain skips those Providers for that request, on the
// strategy chain and on the direct-model route alike (Seam S5 in
// FallbackChain.attempt). A skip costs no attempt. For stricter privacy a
// client names the only Providers it trusts instead, so a Provider added to
// the proxy later never sees its prompts:
//
//	X-Only-Providers: groq,cerebras
//
// Both headers may be sent; a Provider must be allowed and not excluded.
// See FORK.md.

import (
	"context"
	"net/http"
	"strings"
)

// ExcludeProvidersHeader and OnlyProvidersHeader list Provider IDs, comma
// separated, case ignored.
const (
	ExcludeProvidersHeader = "X-Exclude-Providers"
	OnlyProvidersHeader    = "X-Only-Providers"
)

type (
	excludedProvidersKey struct{}
	onlyProvidersKey     struct{}
)

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[strings.ToLower(id)] = true
	}
	return set
}

// WithExcludedProviders returns ctx carrying the Provider IDs to skip.
func WithExcludedProviders(ctx context.Context, ids []string) context.Context {
	if len(ids) == 0 {
		return ctx
	}
	return context.WithValue(ctx, excludedProvidersKey{}, idSet(ids))
}

// WithOnlyProviders returns ctx carrying the only Provider IDs allowed.
func WithOnlyProviders(ctx context.Context, ids []string) context.Context {
	if len(ids) == 0 {
		return ctx
	}
	return context.WithValue(ctx, onlyProvidersKey{}, idSet(ids))
}

// providerExcluded reports whether the request behind ctx must not reach providerID.
func providerExcluded(ctx context.Context, providerID string) bool {
	id := strings.ToLower(providerID)
	if only, ok := ctx.Value(onlyProvidersKey{}).(map[string]bool); ok && !only[id] {
		return true
	}
	excluded, _ := ctx.Value(excludedProvidersKey{}).(map[string]bool)
	return excluded[id]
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

// withExcludeHeader moves both headers into the request context.
func withExcludeHeader(r *http.Request) *http.Request {
	excluded := parseExcludedProviders(r.Header.Get(ExcludeProvidersHeader))
	only := parseExcludedProviders(r.Header.Get(OnlyProvidersHeader))
	if len(excluded) == 0 && len(only) == 0 {
		return r
	}
	ctx := WithOnlyProviders(WithExcludedProviders(r.Context(), excluded), only)
	return r.WithContext(ctx)
}
