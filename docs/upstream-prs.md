# Upstream PR drafts (T13)

Drafts for kaiser-data/free-llm-proxy-router. **Not opened: the user declined on 2026-12-05** (kept for later). Each needs the user's go-ahead (CLAUDE.md → Git and GitHub). Each PR branch starts from `upstream/main`, carries only its change and tests (no `pkg/agg`, no harness files), and its commits are signed as usual. When one merges, its Seam row in `FORK.md` gets the link and the fork drops its copy on the next sync.

---

## PR 1: Attempt observer hook

Title: `feat(proxy): optional observer for every provider attempt`

### Summary

One callback after each provider call, so embedders can record per-key usage and rate-limit headers without patching `attempt()`. Nil by default: no cost, no behaviour change.

```diff
 FallbackChain.attempt
   for slot in keys
+    started := now
     res := callOnce(...)
+    if observer != nil: observer(AttemptInfo{provider, model, slot, numKeys,
+                                             status, latency, header, usage, outcome})
     ...
```

```go
type AttemptInfo struct {
	Provider, Model     string
	KeySlot, NumKeys    int
	Status              int           // 0 when no response arrived
	Latency             time.Duration
	Header              http.Header   // rate-limit headers as sent
	PromptTokens, CompletionTokens, TotalTokens int
	Outcome             string
	Err                 error
}
func SetAttemptObserver(func(AttemptInfo))
```

The key itself never reaches the observer; `KeySlot` and a short fingerprint identify it.

### Evidence

- **Before:** per-key usage needs a fork edit inside `attempt()`.
  **After:** `TestObserver_SeesEachAttemptWithKeySlot`: slot 1 answers 429, slot 2 answers 200, and the observer sees both with status, headers and token counts. `TestObserver_NilObserverChangesNothing`: the existing suite passes unchanged with no observer.

### Merge Danger

**Door:** two-way. **Blast Radius:** none when unused (a nil check per attempt).

---

## PR 2: Mount extra routes

Title: `feat(proxy): Server.Mount for embedder routes`

### Summary

Embedders can serve their own routes (an admin page, a key API) next to `/v1`, from one listener, with the same `Server` lifecycle.

```diff
 Server.Start
   handler = recoveryMiddleware(handler)
   handler = authMiddleware(token, handler)
+  handler = mounted(handler)   // registered patterns first, everything else unchanged
```

Mounted handlers sit in front of `authMiddleware` so a public page (a UI shell) can load; each mounted handler does its own auth (`Server.AuthToken()` is exported for that). Unmatched paths fall through untouched.

### Evidence

- **Before:** a second listener or a fork edit in `Start()`.
  **After:** `TestMount_ExtraRoutesBesideUpstreamRoutes` (including a wildcard `/x/{id}` route served through the real `Start`, which caught an empty `PathValue` bug in a mux-only test).

### Merge Danger

**Door:** two-way. **Blast Radius:** routing for mounted patterns only; none when nothing is mounted.

---

## PR 3: Refuse cross-site requests when no token is set

Title: `fix(proxy): no-token mode refuses cross-site and rebound-host requests`

### Summary

With no `auth_token`, `/v1/*` serves anything that reaches `127.0.0.1`, including a web page in the user's browser: a `text/plain` POST needs no CORS preflight (CSRF), and a hostname rebound to 127.0.0.1 makes the page same-origin (DNS rebinding). Both spend the user's free quotas; rebinding can also read replies.

```diff
 authMiddleware(token, next)
   if token != "": check bearer
+  else:
+    refuse Sec-Fetch-Site: cross-site, or an Origin whose host != Host   -> 403
+    refuse a Host that is not localhost / 127.0.0.1 / [::1]              -> 403
+  refuse a POST without Content-Type: application/json                   -> 415
```

### Evidence

- **Before:** `curl -X POST -H 'Content-Type: text/plain' -H 'Origin: https://evil.example' localhost:8080/v1/chat/completions -d '{...}'` → 200 and a spent request.
  **After:** 403; `Host: evil.example` → 403; SDK calls (JSON, no Origin) unchanged. The same checks run in this fork's `/api/*` (`TestAuth_RefusesOtherSites`), where the CSRF case had stored an attacker's key.

### Merge Danger

**Door:** two-way. **Blast Radius:** clients that POST without `Content-Type: application/json` get 415 (OpenAI SDKs and curl with `-H` are fine); browser apps on another origin calling a token-less local proxy stop working (setting a token restores them).
