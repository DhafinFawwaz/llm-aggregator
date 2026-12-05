package proxy

// Fork file (llm-aggregator): models the deployment adds to the catalog. The
// catalog is a replica of upstream's scan, which does not list every Provider
// a deployment can reach (Cloudflare Workers AI is not scanned), and the
// direct-model route only serves a model the catalog holds. List them, comma
// separated, as provider/model:
//
//	AGG_EXTRA_MODELS=cloudflare-workers-ai/@cf/openai/gpt-oss-120b
//
// Each is added as a free entry when the catalog does not already hold it,
// every time a catalog is swapped in (Seam S7 in Server.UpdateCatalog). Unset,
// the catalog is used as loaded. See FORK.md.

import (
	"os"
	"strings"
	"time"

	"github.com/kaiser-data/free-llm-proxy-router/pkg/catalog"
)

// ExtraModelsEnv names the variable listing the extra provider/model entries.
const ExtraModelsEnv = "AGG_EXTRA_MODELS"

// withExtraModels returns cat with the extra models added, as a copy; cat itself is never changed.
func withExtraModels(cat *catalog.Catalog) *catalog.Catalog {
	raw := strings.TrimSpace(os.Getenv(ExtraModelsEnv))
	if cat == nil || raw == "" {
		return cat
	}
	out := *cat
	out.Entries = append([]catalog.CatalogEntry(nil), cat.Entries...)
	added := false
	for _, item := range strings.Split(raw, ",") {
		provider, model, ok := strings.Cut(strings.TrimSpace(item), "/")
		if !ok || provider == "" || model == "" || out.Find(provider, model) != nil {
			continue
		}
		out.Entries = append(out.Entries, catalog.CatalogEntry{
			ProviderID: provider, ModelID: model, IsFree: true, TierType: "credit", DiscoveredAt: time.Now(),
		})
		added = true
	}
	if !added {
		return cat
	}
	catalog.PrecomputeParams(out.Entries)
	return &out
}
