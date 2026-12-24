package service

import (
	"context"
	"math"
	"sort"
	"time"
)

// PredictionRegionGap is one region's current sell price for a forecast type,
// used to show the live cross-region spread alongside the forecast.
type PredictionRegionGap struct {
	RegionID     int     `json:"region_id"`
	RegionName   string  `json:"region_name"`
	SellP5       float64 `json:"sell_p5"`
	VsCurrentPct float64 `json:"vs_current_pct"`
}

// PricePrediction is a forward-looking price estimate for one type in one
// region. It is kept in memory by the API and persisted in type_predictions.
type PricePrediction struct {
	TypeID          int     `json:"type_id"`
	RegionID        int     `json:"region_id"`
	Method          string  `json:"method"`
	PredictedSellP5 float64 `json:"predicted_sell_p5"`
	PredictedBuyMax float64 `json:"predicted_buy_max"`
	PredictedAvg    float64 `json:"predicted_avg"`
	PredictedVolume float64 `json:"predicted_volume"`
	Low80           float64 `json:"low_80"`
	High80          float64 `json:"high_80"`
	Low95           float64 `json:"low_95"`
	High95          float64 `json:"high_95"`
	Confidence      float64 `json:"confidence"`
	HistoryDays     int     `json:"history_days"`
	CurrentSellP5   float64 `json:"current_sell_p5,omitempty"`
	VsCurrentPct    float64 `json:"vs_current_pct,omitempty"`
	AsOf            string  `json:"as_of"`
	ComputedAt      string  `json:"computed_at"`
	TypeName        string  `json:"type_name,omitempty"`

	BestBuyRegionID    int                   `json:"best_buy_region_id,omitempty"`
	BestBuyRegionName  string                `json:"best_buy_region_name,omitempty"`
	BestBuyPrice       float64               `json:"best_buy_price,omitempty"`
	BestSellRegionID   int                   `json:"best_sell_region_id,omitempty"`
	BestSellRegionName string                `json:"best_sell_region_name,omitempty"`
	BestSellPrice      float64               `json:"best_sell_price,omitempty"`
	CrossRegionGapPct  float64               `json:"cross_region_gap_pct"`
	PredictedGapPct    float64               `json:"predicted_gap_pct"`
	RegionalGaps       []PredictionRegionGap `json:"regional_gaps,omitempty"`
}

const (
	// predictionAlpha is the Holt level smoothing constant.
	predictionAlpha = 0.30
	// predictionBeta is the Holt trend smoothing constant.
	predictionBeta = 0.08
	// predictionPhi damps the trend each step.
	predictionPhi = 0.88
	// predictionMinHistory is the shortest history accepted for a forecast.
	predictionMinHistory = 14
	// predictionFullHistory is the history length at which the damped
	// trend replaces simple exponential smoothing.
	predictionFullHistory = 30
	// predictionHorizon is the number of days the model forecasts.
	predictionHorizon = 30
)

// PredictPrice fits a damped Holt linear trend to the type's non-outlier
// history and returns the 30-day forecast with 80% and 95% intervals. The
// caller persists the result with RecordPrediction.
func (a *Analysis) PredictPrice(ctx context.Context, typeID, regionID int) (*PricePrediction, error) {
	now := time.Now().UTC()
	historyRegion := regionID
	if hub, ok := HubByID(regionID); ok {
		historyRegion = hub.RegionID
	}
	fromDay := now.AddDate(0, 0, -90).Format("2006-01-02")
	rows, err := a.DB.History(ctx, typeID, []int{historyRegion}, fromDay)
	if err != nil {
		return nil, err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Day < rows[j].Day })

	valid := make([]HistoryRow, 0, len(rows))
	logs := make([]float64, 0, len(rows))
	for _, row := range rows {
		if row.Average <= 0 {
			continue
		}
		valid = append(valid, row)
		logs = append(logs, math.Log(row.Average))
	}
	if len(logs) < predictionMinHistory {
		return nil, ErrInsufficientHistory
	}

	level, trend, sigma, constant := dampedHoltForecast(logs)
	forecast := level
	if !constant {
		forecast = level + sumDampedPhi(predictionHorizon)*trend
	}
	minY, maxY := logs[0], logs[0]
	for _, y := range logs[1:] {
		if y < minY {
			minY = y
		}
		if y > maxY {
			maxY = y
		}
	}
	if forecast < 0.5*minY {
		forecast = 0.5 * minY
	}
	if forecast > 1.5*maxY {
		forecast = 1.5 * maxY
	}
	predictedAvg := math.Exp(forecast)
	if !(predictedAvg > 0) || math.IsNaN(predictedAvg) || math.IsInf(predictedAvg, 0) {
		predictedAvg = math.Exp(mean(logs[len(logs)-min(7, len(logs)):]))
	}

	half80 := 1.28 * sigma * math.Sqrt2
	half95 := 1.96 * sigma * math.Sqrt2
	low80 := math.Max(predictedAvg*math.Exp(-half80), 1e-12)
	high80 := math.Max(predictedAvg*math.Exp(half80), 1e-12)
	low95 := math.Max(predictedAvg*math.Exp(-half95), 1e-12)
	high95 := math.Max(predictedAvg*math.Exp(half95), 1e-12)

	snapshots, err := a.DB.CurrentSnapshotsForTypes(ctx, []int{typeID}, []int{regionID})
	if err != nil {
		return nil, err
	}
	spread := 0.10
	currentSellP5 := 0.0
	if len(snapshots) > 0 {
		snap := snapshots[0]
		if snap.SellP5 != nil {
			currentSellP5 = *snap.SellP5
		}
		if currentSellP5 > 0 && snap.BuyP5 != nil {
			spread = math.Max(0.03, math.Min(0.35, 1-*snap.BuyP5/currentSellP5))
		}
	}
	if math.IsNaN(spread) || math.IsInf(spread, 0) {
		spread = 0.10
	}
	predictedSellP5 := predictedAvg * (1 - spread/2)
	predictedBuyMax := predictedSellP5 * 0.80

	volume := 0.0
	if len(valid) > 0 {
		var volumeSum int64
		for _, row := range valid {
			volumeSum += row.Volume
		}
		volume = float64(volumeSum) / float64(len(valid))
	}
	if volume < 1 {
		volume = 1
	}
	// Daily volume is intentionally not capped: high-volume commodities can
	// trade well over a million units a day, and the forecast should say so.
	// It is averaged over every valid row in the 90-day window.

	vsCurrent := 0.0
	if currentSellP5 > 0 {
		vsCurrent = (predictedAvg/currentSellP5 - 1) * 100
	}

	// Cross-region spread from the live regional order books. Missing data
	// simply leaves the gap fields at zero.
	var regionalGaps []PredictionRegionGap
	var bestBuyID, bestSellID int
	var bestBuyName, bestSellName string
	var bestBuyPrice, bestSellPrice float64
	regionSnaps, err := a.DB.CurrentSnapshotsForTypes(ctx, []int{typeID}, nil)
	if err != nil {
		return nil, err
	}
	regions := make(map[int]Region)
	if len(regionSnaps) > 0 {
		regions, err = a.Regions(ctx)
		if err != nil {
			return nil, err
		}
	}
	type gapCandidate struct {
		id    int
		name  string
		price float64
	}
	seenRegion := make(map[int]bool, len(regionSnaps))
	byRegion := make([]gapCandidate, 0, len(regionSnaps))
	for i := range regionSnaps {
		snap := &regionSnaps[i]
		if seenRegion[snap.RegionID] {
			continue
		}
		price := 0.0
		if snap.SellP5 != nil {
			if *snap.SellP5 > 0 {
				price = *snap.SellP5
			}
		} else if snap.SellMin != nil && *snap.SellMin > 0 {
			price = *snap.SellMin
		}
		if price <= 0 {
			continue
		}
		seenRegion[snap.RegionID] = true
		byRegion = append(byRegion, gapCandidate{id: snap.RegionID, name: regions[snap.RegionID].Name, price: price})
	}
	if len(byRegion) > 0 {
		sort.Slice(byRegion, func(i, j int) bool { return byRegion[i].price < byRegion[j].price })
		cheapest, priciest := byRegion[0], byRegion[len(byRegion)-1]
		bestBuyID, bestBuyName, bestBuyPrice = cheapest.id, cheapest.name, cheapest.price
		bestSellID, bestSellName, bestSellPrice = priciest.id, priciest.name, priciest.price
		for _, gap := range byRegion {
			if len(regionalGaps) >= 8 {
				break
			}
			g := PredictionRegionGap{RegionID: gap.id, RegionName: gap.name, SellP5: gap.price}
			if currentSellP5 > 0 {
				g.VsCurrentPct = (gap.price/currentSellP5 - 1) * 100
			}
			regionalGaps = append(regionalGaps, g)
		}
	}
	crossRegionGap := 0.0
	if bestBuyPrice > 0 && bestSellPrice > 0 {
		crossRegionGap = (bestSellPrice/bestBuyPrice - 1) * 100
	}
	predictedGap := 0.0
	if bestBuyPrice > 0 && predictedSellP5 > 0 {
		predictedGap = (predictedSellP5/bestBuyPrice - 1) * 100
	}

	historyDays := len(valid)
	confidence := 100 - 250*sigma - 25*(1-math.Min(1, float64(historyDays)/60))
	confidence = math.Max(0, math.Min(100, confidence))
	if sigma > 0.2 {
		confidence = math.Min(confidence, 40)
	}
	confidence = math.Round(confidence*10) / 10

	return &PricePrediction{
		TypeID:          typeID,
		RegionID:        regionID,
		Method:          "damped-holt",
		PredictedSellP5: predictedSellP5,
		PredictedBuyMax: predictedBuyMax,
		PredictedAvg:    predictedAvg,
		PredictedVolume: volume,
		Low80:           low80,
		High80:          high80,
		Low95:           low95,
		High95:          high95,
		Confidence:      confidence,
		HistoryDays:     historyDays,
		CurrentSellP5:   currentSellP5,
		VsCurrentPct:    vsCurrent,
		AsOf:            now.Format(time.RFC3339),
		ComputedAt:      now.Format(time.RFC3339),

		BestBuyRegionID:    bestBuyID,
		BestBuyRegionName:  bestBuyName,
		BestBuyPrice:       bestBuyPrice,
		BestSellRegionID:   bestSellID,
		BestSellRegionName: bestSellName,
		BestSellPrice:      bestSellPrice,
		CrossRegionGapPct:  crossRegionGap,
		PredictedGapPct:    predictedGap,
		RegionalGaps:       regionalGaps,
	}, nil
}

// PredictTop returns stored predictions for a region, optionally restricted
// to a minimum confidence. A region id of zero returns every region.
func (a *Analysis) PredictTop(ctx context.Context, regionID int, minConfidence float64, limit int) ([]PricePrediction, error) {
	if limit < 0 {
		limit = 0
	}
	q := `SELECT tp.type_id, tp.region_id, tp.method, tp.predicted_sell_p5, tp.predicted_buy_max,
		tp.predicted_avg, tp.predicted_volume, tp.low_80, tp.high_80, tp.low_95, tp.high_95,
		tp.confidence, tp.history_days, tp.as_of, tp.computed_at, COALESCE(t.name, '') AS type_name,
		tp.best_buy_region_id, tp.best_buy_region_name, tp.best_buy_price,
		tp.best_sell_region_id, tp.best_sell_region_name, tp.best_sell_price,
		tp.cross_region_gap_pct, tp.predicted_gap_pct
		FROM type_predictions tp
		LEFT JOIN types t ON t.type_id = tp.type_id`
	args := make([]any, 0, 3)
	if regionID > 0 {
		q += ` WHERE tp.region_id = ?`
		args = append(args, regionID)
	}
	if minConfidence > 0 {
		if len(args) > 0 {
			q += ` AND`
		} else {
			q += ` WHERE`
		}
		q += ` tp.confidence >= ?`
		args = append(args, minConfidence)
	}
	q += ` ORDER BY tp.confidence DESC, tp.predicted_avg DESC LIMIT ?`
	args = append(args, limit)
	rows, err := a.DB.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PricePrediction, 0, limit)
	for rows.Next() {
		var p PricePrediction
		if err := rows.Scan(&p.TypeID, &p.RegionID, &p.Method, &p.PredictedSellP5, &p.PredictedBuyMax,
			&p.PredictedAvg, &p.PredictedVolume, &p.Low80, &p.High80, &p.Low95, &p.High95,
			&p.Confidence, &p.HistoryDays, &p.AsOf, &p.ComputedAt, &p.TypeName,
			&p.BestBuyRegionID, &p.BestBuyRegionName, &p.BestBuyPrice,
			&p.BestSellRegionID, &p.BestSellRegionName, &p.BestSellPrice,
			&p.CrossRegionGapPct, &p.PredictedGapPct); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecordPrediction upserts a prediction into type_predictions, replacing any
// previous estimate for the same type and region.
func (d *Database) RecordPrediction(ctx context.Context, p PricePrediction) error {
	const q = `INSERT INTO type_predictions
		(type_id, region_id, as_of, method, predicted_sell_p5, predicted_buy_max, predicted_avg,
		predicted_volume, low_80, high_80, low_95, high_95, confidence, history_days, computed_at,
		best_buy_region_id, best_buy_region_name, best_buy_price,
		best_sell_region_id, best_sell_region_name, best_sell_price,
		cross_region_gap_pct, predicted_gap_pct)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (type_id, region_id) DO UPDATE SET
		as_of=excluded.as_of, method=excluded.method, predicted_sell_p5=excluded.predicted_sell_p5,
		predicted_buy_max=excluded.predicted_buy_max, predicted_avg=excluded.predicted_avg,
		predicted_volume=excluded.predicted_volume, low_80=excluded.low_80, high_80=excluded.high_80,
		low_95=excluded.low_95, high_95=excluded.high_95, confidence=excluded.confidence,
		history_days=excluded.history_days, computed_at=excluded.computed_at,
		best_buy_region_id=excluded.best_buy_region_id, best_buy_region_name=excluded.best_buy_region_name,
		best_buy_price=excluded.best_buy_price, best_sell_region_id=excluded.best_sell_region_id,
		best_sell_region_name=excluded.best_sell_region_name, best_sell_price=excluded.best_sell_price,
		cross_region_gap_pct=excluded.cross_region_gap_pct, predicted_gap_pct=excluded.predicted_gap_pct`
	_, err := d.exec(ctx, q, p.TypeID, p.RegionID, p.AsOf, p.Method, p.PredictedSellP5,
		p.PredictedBuyMax, p.PredictedAvg, p.PredictedVolume, p.Low80, p.High80, p.Low95,
		p.High95, p.Confidence, p.HistoryDays, p.ComputedAt,
		p.BestBuyRegionID, p.BestBuyRegionName, p.BestBuyPrice,
		p.BestSellRegionID, p.BestSellRegionName, p.BestSellPrice,
		p.CrossRegionGapPct, p.PredictedGapPct)
	return err
}

// PredictionCount returns the number of stored predictions in a region.
func (d *Database) PredictionCount(ctx context.Context, regionID int) (int, error) {
	var n int
	err := d.queryRow(ctx, `SELECT COUNT(*) FROM type_predictions WHERE region_id=?`, regionID).Scan(&n)
	return n, err
}

// dampedHoltForecast fits the Holt model to log prices. It returns the final
// level and trend, the residual standard deviation, and whether the shorter
// exponential-smoothing path was used.
func dampedHoltForecast(y []float64) (level, trend, sigma float64, constant bool) {
	n := len(y)
	level = mean(y[:min(7, n)])
	// The first and last 7-day windows are centred 3 days from each end, so
	// their centres are (n-7) days apart (not 7).
	span := math.Max(1, float64(n-7))
	trend = (mean(y[n-7:]) - level) / span
	if trend > 0.15 {
		trend = 0.15
	}
	if trend < -0.15 {
		trend = -0.15
	}
	errors := make([]float64, 0, n)
	if n < predictionFullHistory {
		for t := 1; t < n; t++ {
			errors = append(errors, y[t]-level)
			level = predictionAlpha*y[t] + (1-predictionAlpha)*(level+trend)
		}
		return level, trend, stddevOrDefault(errors), true
	}
	for t := 1; t < n; t++ {
		prevLevel, prevTrend := level, trend
		errors = append(errors, y[t]-(prevLevel+predictionPhi*prevTrend))
		level = predictionAlpha*y[t] + (1-predictionAlpha)*(prevLevel+predictionPhi*prevTrend)
		trend = predictionBeta*(level-prevLevel) + (1-predictionBeta)*predictionPhi*prevTrend
		if trend > 0.15 {
			trend = 0.15
		}
		if trend < -0.15 {
			trend = -0.15
		}
	}
	return level, trend, stddevOrDefault(errors), false
}

func stddevOrDefault(v []float64) float64 {
	s := stddev(v)
	if s < 1e-6 {
		return 0.01
	}
	return s
}

// sumDampedPhi returns phi + phi^2 + ... + phi^n.
func sumDampedPhi(n int) float64 {
	var sum float64
	term := predictionPhi
	for i := 0; i < n; i++ {
		sum += term
		term *= predictionPhi
	}
	return sum
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	var sum float64
	for _, x := range v {
		sum += x
	}
	return sum / float64(len(v))
}

func stddev(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	avg := mean(v)
	var sum float64
	for _, x := range v {
		sum += (x - avg) * (x - avg)
	}
	return math.Sqrt(sum / float64(len(v)))
}
