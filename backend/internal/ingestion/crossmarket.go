package ingestion

import (
	"context"
	"fmt"
	"math"
	"sort"

	"eden-index/internal/service"
)

// runCrossMarketJob scans the live order books of every active region and
// records profitable region-to-hub gaps. It is a pure DB pass: snapshots are
// already in the market_snapshots table, so no ESI calls are made. The job is
// deliberately capped at CrossMarketRowCap rows so a busy market cannot turn
// the nightly run into a large write burst.
// RunCrossMarketJob runs one cross-market gap pass. It is the exported entry
// point used by CLI jobs and tests.
func (w *Worker) RunCrossMarketJob(ctx context.Context, rep JobReporter) error {
	return w.runCrossMarketJob(ctx, rep)
}

func (w *Worker) runCrossMarketJob(ctx context.Context, rep JobReporter) error {
	regions, err := w.DB.ListRegions(ctx)
	if err != nil {
		return err
	}
	live := 0
	for _, region := range regions {
		if region.ActiveOrders > 0 {
			live++
		}
	}
	if live == 0 {
		rep.Progress("no regions with live order books yet")
		return nil
	}

	an := service.NewAnalysisWithStores(w.storeSet())
	inserted := 0

processRegions:
	for _, region := range regions {
		if inserted >= service.CrossMarketRowCap || ctx.Err() != nil {
			break
		}
		if region.ActiveOrders <= 0 {
			continue
		}
		regionSnaps, err := w.DB.CurrentSnapshotsForRegion(ctx, region.RegionID)
		if err != nil {
			rep.Error(fmt.Sprintf("crossmarket region %d", region.RegionID), err)
			continue
		}
		if len(regionSnaps) == 0 {
			continue
		}
		sort.SliceStable(regionSnaps, func(i, j int) bool {
			vi := regionSnaps[i].SellVolume + regionSnaps[i].BuyVolume
			vj := regionSnaps[j].SellVolume + regionSnaps[j].BuyVolume
			if vi != vj {
				return vi > vj
			}
			return regionSnaps[i].TypeID < regionSnaps[j].TypeID
		})
		if len(regionSnaps) > 150 {
			regionSnaps = regionSnaps[:150]
		}
		typeIDs := make([]int, 0, len(regionSnaps))
		for _, s := range regionSnaps {
			typeIDs = append(typeIDs, s.TypeID)
		}

		for _, hub := range service.Hubs {
			if inserted >= service.CrossMarketRowCap || ctx.Err() != nil {
				break processRegions
			}
			hubSnaps, err := w.DB.CurrentSnapshotsForTypes(ctx, typeIDs, []int{hub.StationID})
			if err != nil {
				rep.Error(fmt.Sprintf("crossmarket hub %d", hub.StationID), err)
				continue
			}
			hubByType := make(map[int]service.Snapshot, len(hubSnaps))
			for _, s := range hubSnaps {
				hubByType[s.TypeID] = s
			}
			for _, regionSnap := range regionSnaps {
				if inserted >= service.CrossMarketRowCap {
					break processRegions
				}
				hubSnap, ok := hubByType[regionSnap.TypeID]
				if !ok {
					continue
				}
				// A missing or empty side is normal for thin markets: skip it
				// quietly rather than logging one error per missing type.
				if (regionSnap.SellP5 == nil && regionSnap.SellMin == nil) || (hubSnap.SellP5 == nil && hubSnap.SellMin == nil) {
					continue
				}
				gap, err := an.CrossMarketGapSnapshot(ctx, regionSnap.TypeID, region.RegionID, hub.StationID, regionSnap, hubSnap)
				if err != nil {
					rep.Error(fmt.Sprintf("crossmarket region %d type %d hub %d", region.RegionID, regionSnap.TypeID, hub.StationID), err)
					continue
				}
				if gap.ProfitUnit <= 0 || math.Abs(gap.GapPct) < service.CrossMarketMinGapPct || gap.Confidence < service.CrossMarketMinConfidence {
					continue
				}
				if err := w.DB.RecordCrossMarketGap(ctx, gap); err != nil {
					rep.Error(fmt.Sprintf("crossmarket store type %d region %d hub %d", regionSnap.TypeID, region.RegionID, hub.StationID), err)
					continue
				}
				inserted++
				if inserted%100 == 0 {
					rep.Progress(fmt.Sprintf("%d/%d cross-market gaps stored", inserted, service.CrossMarketRowCap))
					rep.AddItems(inserted)
				}
			}
		}
	}

	rep.Progress(fmt.Sprintf("%d cross-market gaps stored", inserted))
	rep.AddItems(inserted)
	return ctx.Err()
}
