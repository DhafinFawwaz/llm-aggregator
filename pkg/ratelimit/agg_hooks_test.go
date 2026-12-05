package ratelimit

// Fork file (llm-aggregator): tests for agg_hooks.go. See FORK.md.

import (
	"testing"
	"time"
)

func TestActiveCooldowns_OnlyRunningOnesAsACopy(t *testing.T) {
	g := NewGlobalTracker()
	g.SetCooldown("groq/m1#2", time.Now().Add(time.Minute))
	g.SetCooldown("gemini", time.Now().Add(-time.Second)) // expired
	got := g.ActiveCooldowns()
	if len(got) != 1 || got["groq/m1#2"].IsZero() {
		t.Fatalf("ActiveCooldowns = %v, want only groq/m1#2", got)
	}
	delete(got, "groq/m1#2")
	if len(g.ActiveCooldowns()) != 1 {
		t.Error("ActiveCooldowns returned the tracker's own map")
	}
}
