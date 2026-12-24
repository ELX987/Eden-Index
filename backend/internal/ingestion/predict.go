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
	maxPredictionCandidates = 250000
	// maxPredictionErrorReports caps the errors pushed to the job reporter.
	maxPredictionErrorReports = 50
)

// predictionCandidate is one type in one region worth forecasting.
type predictionCandidate struct {
	TypeID   int
	RegionID int
}

// runPredictionJob forecasts every region that has a current order book or
// stored trade history and persists the results. It reads only the database
// and never calls ESI.
func (w *Worker) runPredictionJob(ctx context.Context, rep JobReporter) error {
	an := service.NewAnalysisWithStores(w.storeSet())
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
	seen := make(map[predictionCandidate]bool)
	errCount := 0
	reportProgress := func() {
		if rep != nil && len(candidates) > 0 && len(candidates)%10000 == 0 {
			rep.Progress(fmt.Sprintf("prediction candidates: %d", len(candidates)))
		}
	}
	for _, region := range regions {
		// Every type with a current order book in the region that has any
		// positive price side is a candidate. No confidence filter here: the
		// forecast model decides later whether it has enough history.
		snapshots, err := w.DB.CurrentSnapshotsForRegion(ctx, region.RegionID)
		if err != nil {
			if rep != nil && errCount < maxPredictionErrorReports {
				rep.Error("prediction snapshots", err)
				errCount++
			}
			continue
		}
		for _, snap := range snapshots {
			if snap.TypeID <= 0 {
				continue
			}
			if !positivePrice(snap.SellP5) && !positivePrice(snap.SellMin) &&
				!positivePrice(snap.BuyMax) && !positivePrice(snap.BuyP5) {
				continue
			}
			c := predictionCandidate{TypeID: snap.TypeID, RegionID: region.RegionID}
			if seen[c] {
				continue
			}
			seen[c] = true
			candidates = append(candidates, c)
			reportProgress()
			if len(candidates) >= maxPredictionCandidates {
				break
			}
		}
		if len(candidates) >= maxPredictionCandidates {
			break
		}
		// Union with every type that has stored trade history in the region,
		// even when its current book is not in the latest snapshot.
		typeIDs, err := w.DB.TypesWithHistory(ctx, region.RegionID)
		if err != nil {
			if rep != nil && errCount < maxPredictionErrorReports {
				rep.Error("prediction history types", err)
				errCount++
			}
			continue
		}
		for _, typeID := range typeIDs {
			if typeID <= 0 {
				continue
			}
			c := predictionCandidate{TypeID: typeID, RegionID: region.RegionID}
			if seen[c] {
				continue
			}
			seen[c] = true
			candidates = append(candidates, c)
			reportProgress()
			if len(candidates) >= maxPredictionCandidates {
				break
			}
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

// positivePrice reports whether a snapshot price field is present and positive.
func positivePrice(v *float64) bool {
	return v != nil && *v > 0
}
