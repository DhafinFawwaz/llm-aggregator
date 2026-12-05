package proxy

// Fork file (llm-aggregator): tests for agg_extra.go (AGG_EXTRA_MODELS, Seam S7).

import (
	"testing"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
)

func TestExtraModels_AddedToTheLiveCatalogOnce(t *testing.T) {
	t.Setenv(ExtraModelsEnv, " cloudflare-workers-ai/@cf/openai/gpt-oss-120b , groq/openai/gpt-oss-20b,, bad-entry ")
	base := &catalog.Catalog{Entries: []catalog.CatalogEntry{{ProviderID: "groq", ModelID: "openai/gpt-oss-20b", IsFree: true, ContextWindow: 131072}}}
	s := newTestServer("http://unused", 0)
	s.UpdateCatalog(base)

	got := s.Catalog()
	if len(got.Entries) != 2 {
		t.Fatalf("entries %+v, want the existing one plus cloudflare", got.Entries)
	}
	cf := got.Find("cloudflare-workers-ai", "@cf/openai/gpt-oss-120b")
	if cf == nil || !cf.IsFree {
		t.Fatalf("cloudflare entry %+v", cf)
	}
	if g := got.Find("groq", "openai/gpt-oss-20b"); g == nil || g.ContextWindow != 131072 {
		t.Fatalf("an entry already in the catalog keeps its data: %+v", g)
	}
	if len(base.Entries) != 1 {
		t.Fatal("the loaded catalog must not be changed in place")
	}
	if !catalogHasModel(got, "cloudflare-workers-ai/@cf/openai/gpt-oss-120b") {
		t.Fatal("the direct route cannot find the extra model")
	}
}

func TestExtraModels_UnsetChangesNothing(t *testing.T) {
	t.Setenv(ExtraModelsEnv, "")
	base := &catalog.Catalog{Entries: []catalog.CatalogEntry{{ProviderID: "groq", ModelID: "m", IsFree: true}}}
	if got := withExtraModels(base); got != base {
		t.Fatal("no extra models: the same catalog")
	}
	if withExtraModels(nil) != nil {
		t.Fatal("nil stays nil")
	}
}
