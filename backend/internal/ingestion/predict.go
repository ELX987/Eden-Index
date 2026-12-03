package ingestion

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"eden-index/internal/service"
)

const (
	// maxPredictionCandidates bounds the work in one prediction run.
	maxPredictionCandidates = 5000
	// maxPredictionTypesPerRegion bounds work for one active region.
	maxPredictionTypesPerRegion = 1200
	// maxPredictionErrorReports caps the errors pushed to the job reporter.
	maxPredictionErrorReports = 50
)

// predictionCandidate is one type in one region worth forecasting.
type predictionCandidate struct {
	TypeID   int
	RegionID int
}

// runPredictionJob forecasts the active order books of every region with
// recent activity and persists the results. It reads only the database and
// never calls ESI.
func (w *Worker) runPredictionJob(ctx context.Context, rep JobReporter) error {
	an := service.NewAnalysis(w.DB)
	regions, err := w.DB.ListRegions(ctx)
	if err != nil {
		return fmt.Errorf("list regions: %w", err)
	}
	sort.Slice(regions, func(i, j int) bool {
		if regions[i].ActiveOrders != regions[j].ActiveOrders {
			return regions[i].ActiveOrders > regions[j].ActiveOrders
		}
		return regions[i].RegionID < regions[j].RegionID
	})

	candidates := make([]predictionCandidate, 0, 512)
	errCount := 0
	for _, region := range regions {
		if region.ActiveOrders <= 0 {
			continue
		}
		snapshots, err := w.DB.CurrentSnapshotsForRegion(ctx, region.RegionID)
		if err != nil {
			if rep != nil && errCount < maxPredictionErrorReports {
				rep.Error("prediction snapshots", err)
				errCount++
			}
			continue
		}
		seen := make(map[int]bool, len(snapshots))
		types := make([]int, 0, len(snapshots))
		for _, snap := range snapshots {
			if snap.TypeID <= 0 || snap.SellP5 == nil || *snap.SellP5 <= 0 {
				continue
			}
			if seen[snap.TypeID] {
				continue
			}
			seen[snap.TypeID] = true
			types = append(types, snap.TypeID)
		}
		sort.Ints(types)
		if len(types) > maxPredictionTypesPerRegion {
			types = types[:maxPredictionTypesPerRegion]
		}
		for _, typeID := range types {
			if len(candidates) >= maxPredictionCandidates {
				break
			}
			candidates = append(candidates, predictionCandidate{TypeID: typeID, RegionID: region.RegionID})
		}
		if len(candidates) >= maxPredictionCandidates {
			break
		}
	}

	if len(candidates) == 0 {
		if rep != nil {
			rep.Progress("no fresh order books yet")
		}
		return nil
	}

	successes, skipped := 0, 0
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p, err := an.PredictPrice(ctx, candidate.TypeID, candidate.RegionID)
		if err != nil {
			if errors.Is(err, service.ErrInsufficientHistory) || errors.Is(err, service.ErrNotFound) {
				skipped++
				if skipped%100 == 0 && rep != nil {
					rep.Progress(fmt.Sprintf("predictions: %d skipped", skipped))
				}
				continue
			}
			errCount++
			if rep != nil && errCount <= maxPredictionErrorReports {
				rep.Error("prediction", err)
			}
			continue
		}
		if err := w.DB.RecordPrediction(ctx, *p); err != nil {
			errCount++
			if rep != nil && errCount <= maxPredictionErrorReports {
				rep.Error("prediction store", err)
			}
			continue
		}
		successes++
		if successes%100 == 0 && rep != nil {
			rep.Progress(fmt.Sprintf("predictions: %d persisted", successes))
		}
	}
	if rep != nil {
		rep.Progress(fmt.Sprintf("predictions: %d persisted, %d skipped", successes, skipped))
	}
	return nil
}
