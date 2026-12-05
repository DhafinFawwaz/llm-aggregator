package web

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func serve(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux.Handle)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestIndex_ServedAtRootOnly(t *testing.T) {
	rec := serve(t, "/")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("/: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	for _, tab := range []string{"Playground", "Keys", "Usage", "Models"} {
		if !strings.Contains(rec.Body.String(), ">"+tab+"<") {
			t.Errorf("page has no %s tab", tab)
		}
	}
	if rec := serve(t, "/other"); rec.Code != http.StatusNotFound {
		t.Errorf("/other: %d, want 404 (only / is the UI; the rest belongs to upstream)", rec.Code)
	}
}

func TestIndex_SizeBudget(t *testing.T) {
	if n := len(indexHTML); n >= 40*1024 {
		t.Errorf("index.html is %d bytes, budget 40 KB", n)
	}
}

func TestIndex_SelfContainedWithScriptHashCSP(t *testing.T) {
	rec := serve(t, "/")
	csp := rec.Header().Get("Content-Security-Policy")
	scripts := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindAllStringSubmatch(string(indexHTML), -1)
	if len(scripts) != 1 {
		t.Fatalf("want exactly one inline script, found %d", len(scripts))
	}
	sum := sha256.Sum256([]byte(scripts[0][1]))
	if want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(csp, want) {
		t.Errorf("CSP %q does not allow the page's script %s", csp, want)
	}
	for _, d := range []string{"default-src 'none'", "connect-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, d) {
			t.Errorf("CSP %q lacks %q", csp, d)
		}
	}
	if regexp.MustCompile(`(src|href)="https?://`).Match(indexHTML) {
		t.Error("page loads an external resource; it must work offline and behind the CSP")
	}
	if strings.Contains(string(indexHTML), ".innerHTML") {
		t.Error("page uses innerHTML; build DOM nodes so provider text can never inject markup")
	}
}

// The proxy token grants Key management and every quota; the page keeps it
// for the tab session only, so it never outlives the tab on a shared machine.
func TestIndex_TokenNotPersisted(t *testing.T) {
	if strings.Contains(string(indexHTML), "localStorage.setItem") {
		t.Error("page writes to localStorage; keep the token in sessionStorage")
	}
}
