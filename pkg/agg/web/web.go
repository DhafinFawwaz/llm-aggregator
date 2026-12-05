// Package web serves the fork's admin page (plan.md 3.4): one self-contained
// index.html, embedded in the binary, at GET /. The page loads without auth;
// every call it makes carries the proxy token the user enters, which the API
// checks.
package web

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"net/http"
	"regexp"
)

//go:embed index.html
var indexHTML []byte

// csp allows exactly the page's own inline script (by hash), its inline
// styles and calls back to this origin; nothing else loads.
var csp = func() string {
	m := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindSubmatch(indexHTML)
	if m == nil {
		panic("web: index.html has no inline script")
	}
	sum := sha256.Sum256(m[1])
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; " +
		"style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}()

// Register adds GET / (the root only; every other path stays upstream's).
func Register(handle func(pattern string, h http.Handler)) {
	handle("GET /{$}", http.HandlerFunc(serveIndex))
}

func serveIndex(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", csp)
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	w.Write(indexHTML)
}
