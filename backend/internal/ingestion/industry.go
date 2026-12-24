package ingestion

import (
	"context"
	"fmt"
	"time"

	"eden-index/internal/service"
)

// ESIIndustrySystem is one entry of ESI's /industry/systems/ endpoint.
type ESIIndustrySystem struct {
	SolarSystemID int `json:"solar_system_id"`
	CostIndices   []struct {
		Activity  string  `json:"activity"`
		CostIndex float64 `json:"cost_index"`
	} `json:"cost_indices"`
}

// IndustrySystems fetches per-system activity cost indices from ESI.
func (c *ESIClient) IndustrySystems(ctx context.Context) ([]ESIIndustrySystem, error) {
	var out []ESIIndustrySystem
	_, err := c.Get(ctx, "/industry/systems/", &out)
	return out, err
}

// RunIndustryIndices refreshes the system cost index table from ESI. SCI values
// are cached by ESI for about an hour, so this is safe to run daily.
func (i *Ingestor) RunIndustryIndices(ctx context.Context, rep JobReporter) error {
	systems, err := i.ESI.IndustrySystems(ctx)
	if err != nil {
		return fmt.Errorf("industry systems: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	entries := make([]service.IndustrySystemIndex, 0, len(systems)*5)
	for _, s := range systems {
		if s.SolarSystemID <= 0 {
			continue
		}
		for _, ci := range s.CostIndices {
			if ci.Activity == "" || ci.CostIndex < 0 {
				continue
			}
			entries = append(entries, service.IndustrySystemIndex{
				SystemID: s.SolarSystemID, Activity: ci.Activity, CostIndex: ci.CostIndex, FetchedAt: now,
			})
		}
	}
	if err := i.industryDB().ReplaceIndustrySystemIndex(ctx, entries); err != nil {
		return err
	}
	rep.AddItems(len(entries))
	rep.Progress(fmt.Sprintf("stored %d cost indices across %d systems", len(entries), len(systems)))
	return nil
}

// RunIndustryRankings computes precomputed build margin rankings for regions
// and profiles using the SDE graph and current order books.
func (i *Ingestor) RunIndustryRankings(ctx context.Context, rep JobReporter, regions []int, profiles []string) error {
	if len(regions) == 0 {
		regions = []int{service.ReferenceRegion}
	}
	if len(profiles) == 0 {
		profiles = []string{"npc-max", "engineering-t2"}
	}
	ind := service.NewIndustryWithStores(i.storeSet())
	for _, region := range regions {
		for _, profile := range profiles {
			n, err := ind.ComputeOpportunities(ctx, region, profile)
			if err != nil {
				rep.Error(fmt.Sprintf("rankings region %d profile %s", region, profile), err)
				continue
			}
			rep.AddItems(n)
			rep.Progress(fmt.Sprintf("ranked %d items for region %d (%s)", n, region, profile))
		}
	}
	return ctx.Err()
}
