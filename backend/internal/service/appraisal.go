package service

import (
	"context"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Appraisal: value a pasted list of items (inventory window, contract, EFT
// fitting, multibuy or plain "qty name" lines) at a trade hub or region.

// AppraisalLine is one parsed input line before name resolution.
type AppraisalLine struct {
	Name string
	Qty  int64
	Raw  string // the whole line, tried when Name doesn't resolve ("3 Example Item" is a name, not 3x)
}

const maxAppraisalLines = 1000

var (
	// "1,000 Tritanium" / "1000x Tritanium" / "Tritanium x1000" / "Tritanium 1000"
	qtyPrefix = regexp.MustCompile(`^(\d[\d,.' ]*)\s*x?\s+(.+)$`)
	qtySuffix = regexp.MustCompile(`^(.+?)\s+x?\s*(\d[\d,.' ]*)$`)
)

// parseQty reads EVE-formatted quantities ("1,000", "1.000", "1 000", "1'000").
func parseQty(s string) (int64, bool) {
	s = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		if r == ',' || r == '.' || r == ' ' || r == '\'' || r == '\u00a0' {
			return -1
		}
		return '!'
	}, strings.TrimSpace(s))
	if s == "" || strings.Contains(s, "!") {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

// ParseAppraisal turns pasted text into item names and quantities. Duplicate
// names are merged case-insensitively. Names are resolved by Appraise.
func ParseAppraisal(text string) []AppraisalLine {
	var out []AppraisalLine
	idx := map[string]int{}
	add := func(name, raw string, qty int64) {
		name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "*"))
		if name == "" || qty <= 0 {
			return
		}
		k := strings.ToLower(name)
		if i, ok := idx[k]; ok {
			out[i].Qty += qty
			return
		}
		if len(out) >= maxAppraisalLines {
			return
		}
		idx[k] = len(out)
		out = append(out, AppraisalLine{Name: name, Qty: qty, Raw: raw})
	}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// EFT header "[Rifter, My fit]" names the hull; "[Empty High slot]" is filler.
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inner := line[1 : len(line)-1]
			if !strings.HasPrefix(strings.ToLower(inner), "empty ") {
				hull, _, _ := strings.Cut(inner, ",")
				add(hull, "", 1)
			}
			continue
		}
		// Tab-separated inventory / contract windows: name, then quantity
		// (blank for unstackable items).
		if strings.Contains(line, "\t") {
			cols := strings.Split(line, "\t")
			qty := int64(1)
			if len(cols) > 1 {
				if n, ok := parseQty(cols[1]); ok {
					qty = n
				}
			}
			add(cols[0], "", qty)
			continue
		}
		if m := qtyPrefix.FindStringSubmatch(line); m != nil {
			if n, ok := parseQty(m[1]); ok {
				add(m[2], line, n)
				continue
			}
		}
		if m := qtySuffix.FindStringSubmatch(line); m != nil {
			if n, ok := parseQty(m[2]); ok {
				add(m[1], line, n)
				continue
			}
		}
		add(line, "", 1)
	}
	return out
}

// AppraisalItem is one priced line.
type AppraisalItem struct {
	TypeID    int      `json:"type_id"`
	Name      string   `json:"name"`
	Qty       int64    `json:"qty"`
	Volume    *float64 `json:"packaged_volume,omitempty"`
	SellP5    *float64 `json:"sell_p5"`
	SellMin   *float64 `json:"sell_min"`
	BuyMax    *float64 `json:"buy_max"`
	SellStock int64    `json:"sell_stock"`
	BuyDepth  int64    `json:"buy_depth"`
	// Best hub to sell into buy orders, by buy_max.
	BestBuyHub   int      `json:"best_buy_hub,omitempty"`
	BestBuyPrice *float64 `json:"best_buy_price,omitempty"`
	// Predicted values from the stored 30-day forecast, when one exists.
	PredictedSellP5       *float64 `json:"predicted_sell_p5,omitempty"`
	PredictedVsCurrentPct *float64 `json:"predicted_vs_current_pct,omitempty"`
	PredictedLow80        *float64 `json:"predicted_low_80,omitempty"`
	PredictedHigh80       *float64 `json:"predicted_high_80,omitempty"`
}

// AppraisalTotals sums a location's prices over all priced items.
type AppraisalTotals struct {
	LocationID      int     `json:"location_id"`
	Sell            float64 `json:"sell"`              // qty x sell_p5
	Buy             float64 `json:"buy"`               // qty x buy_max
	Missing         int     `json:"missing"`           // items without a sell price here
	PredictedSell   float64 `json:"predicted_sell"`    // qty x predicted sell p5
	PredictedBuy    float64 `json:"predicted_buy"`     // qty x predicted instant-sell value
	ForecastGainPct float64 `json:"forecast_gain_pct"` // predicted sell vs current sell
}

// RefinedOutput is one mineral or ice product produced by reprocessing.
type RefinedOutput struct {
	TypeID    int      `json:"type_id"`
	Name      string   `json:"name"`
	Qty       float64  `json:"qty"`
	UnitPrice *float64 `json:"unit_price,omitempty"`
	Value     float64  `json:"value"`
}

// RefiningLine compares an input ore or ice stack with its refined outputs.
type RefiningLine struct {
	TypeID      int             `json:"type_id"`
	Name        string          `json:"name"`
	Qty         int64           `json:"qty"`
	YieldPct    float64         `json:"yield_pct"`
	InputValue  float64         `json:"input_value"`
	OutputValue float64         `json:"output_value"`
	Profit      float64         `json:"profit"`
	ProfitPct   float64         `json:"profit_pct"`
	Outputs     []RefinedOutput `json:"outputs"`
}

// CompressionLine estimates the ore needed to produce a target mineral/ice
// product as compressed ore.
type CompressionLine struct {
	Kind             string   `json:"kind,omitempty"` // ore, ice or gas
	TargetTypeID     int      `json:"target_type_id"`
	TargetName       string   `json:"target_name"`
	TargetQty        float64  `json:"target_qty"`
	OreTypeID        int      `json:"ore_type_id"`
	OreName          string   `json:"ore_name"`
	OreUnits         float64  `json:"ore_units"`
	CompressedTypeID int      `json:"compressed_type_id"`
	CompressedName   string   `json:"compressed_name"`
	CompressedUnits  float64  `json:"compressed_units"`
	CompressedVolume *float64 `json:"compressed_volume,omitempty"`
	Cost             float64  `json:"cost"`
}

type Appraisal struct {
	LocationID   int               `json:"location_id"`
	Items        []AppraisalItem   `json:"items"`
	Unknown      []string          `json:"unknown"`
	Totals       AppraisalTotals   `json:"totals"`
	Hubs         []AppraisalTotals `json:"hubs"`
	VolumeM3     float64           `json:"volume_m3"`
	PricePercent float64           `json:"price_percent"`
	RefineYield  float64           `json:"refine_yield"`
	Refining     []RefiningLine    `json:"refining"`
	Compression  []CompressionLine `json:"compression"`
}

// AppraisalOptions controls how a basket is valued. Zero values mean 100%
// price and the standard 50% NPC-station refine yield.
type AppraisalOptions struct {
	PricePercent float64 `json:"price_percent"`
	RefineYield  float64 `json:"refine_yield"`
}

func normalizeAppraisalOptions(opt AppraisalOptions) AppraisalOptions {
	if math.IsNaN(opt.PricePercent) || opt.PricePercent <= 0 {
		opt.PricePercent = 100
	}
	opt.PricePercent = math.Max(1, math.Min(1000, opt.PricePercent))
	if math.IsNaN(opt.RefineYield) || opt.RefineYield <= 0 {
		opt.RefineYield = 50
	}
	opt.RefineYield = math.Max(1, math.Min(100, opt.RefineYield))
	return opt
}

// AppraisalHistoryPoint is the basket value on one day.
type AppraisalHistoryPoint struct {
	Day   string  `json:"day"`
	Sell  float64 `json:"sell"`
	Buy   float64 `json:"buy"`
	Items int     `json:"items"`
}

// AppraisalHistory is the daily value series for a pasted basket.
type AppraisalHistory struct {
	LocationID int                     `json:"location_id"`
	Days       int                     `json:"days"`
	Points     []AppraisalHistoryPoint `json:"points"`
}

// Appraise parses text and prices it at location (a region or hub station id).
// It uses 100% of the listed prices and a 50% refine yield.
func (a *Analysis) Appraise(ctx context.Context, text string, location int) (*Appraisal, error) {
	return a.AppraiseWithOptions(ctx, text, location, AppraisalOptions{})
}

// AppraiseWithOptions parses text and prices it at location, applying the
// requested price percentage and refine yield.
func (a *Analysis) AppraiseWithOptions(ctx context.Context, text string, location int, opt AppraisalOptions) (*Appraisal, error) {
	opt = normalizeAppraisalOptions(opt)
	factor := opt.PricePercent / 100
	basket, err := a.resolveBasket(ctx, text)
	if err != nil {
		return nil, err
	}
	out := &Appraisal{
		LocationID:   location,
		Items:        []AppraisalItem{},
		Unknown:      basket.unknown,
		PricePercent: opt.PricePercent,
		RefineYield:  opt.RefineYield,
		Refining:     []RefiningLine{},
		Compression:  []CompressionLine{},
	}
	if len(basket.order) == 0 {
		out.Totals.LocationID = location
		return out, nil
	}
	locs := []int{location}
	hasPlex := false
	for _, id := range basket.order {
		if IsPlexType(id) {
			hasPlex = true
			break
		}
	}
	for _, h := range Hubs {
		if h.StationID != location {
			locs = append(locs, h.StationID)
		}
	}
	if hasPlex && location != PlexRegion {
		locs = append(locs, PlexRegion)
	}
	snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, basket.order, locs)
	if err != nil {
		return nil, err
	}
	by := map[[2]int]*Snapshot{}
	for i := range snaps {
		by[[2]int{snaps[i].TypeID, snaps[i].RegionID}] = &snaps[i]
	}
	hubTotals := map[int]*AppraisalTotals{}
	for _, h := range Hubs {
		hubTotals[h.StationID] = &AppraisalTotals{LocationID: h.StationID}
	}
	out.Totals.LocationID = location
	for _, id := range basket.order {
		t := basket.types[id]
		q := basket.qty[id]
		it := AppraisalItem{TypeID: id, Name: t.Name, Qty: q, Volume: t.PackagedVolume}
		if t.PackagedVolume != nil {
			out.VolumeM3 += *t.PackagedVolume * float64(q)
		}
		if s := by[[2]int{id, location}]; s != nil {
			it.SellP5 = scalePrice(s.SellP5, factor)
			it.SellMin = scalePrice(s.SellMin, factor)
			it.BuyMax = scalePrice(s.BuyMax, factor)
			it.SellStock, it.BuyDepth = s.SellVolume, s.BuyVolume
		} else if s := by[[2]int{id, PlexRegion}]; IsPlexType(id) && s != nil {
			// PLEX has no regional book; always value it from the global
			// PLEX market regardless of the selected hub/region.
			it.SellP5 = scalePrice(s.SellP5, factor)
			it.SellMin = scalePrice(s.SellMin, factor)
			it.BuyMax = scalePrice(s.BuyMax, factor)
			it.SellStock, it.BuyDepth = s.SellVolume, s.BuyVolume
		}
		if it.SellP5 != nil {
			out.Totals.Sell += *it.SellP5 * float64(q)
		} else {
			out.Totals.Missing++
		}
		if it.BuyMax != nil {
			out.Totals.Buy += *it.BuyMax * float64(q)
		}
		for _, h := range Hubs {
			s := by[[2]int{id, h.StationID}]
			if s == nil && IsPlexType(id) {
				s = by[[2]int{id, PlexRegion}]
			}
			ht := hubTotals[h.StationID]
			if s == nil || s.SellP5 == nil {
				ht.Missing++
			} else {
				ht.Sell += *s.SellP5 * factor * float64(q)
			}
			if s != nil && s.BuyMax != nil {
				ht.Buy += *s.BuyMax * factor * float64(q)
				if it.BestBuyPrice == nil || *s.BuyMax*factor > *it.BestBuyPrice {
					it.BestBuyHub, it.BestBuyPrice = h.StationID, ptr(*s.BuyMax*factor)
				}
			}
		}
		out.Items = append(out.Items, it)
	}
	for _, h := range Hubs {
		out.Hubs = append(out.Hubs, *hubTotals[h.StationID])
	}

	if err := a.addPredictions(ctx, out, location, factor); err != nil {
		return nil, err
	}
	if err := a.addIndustrialCalculations(ctx, out, location, opt, factor); err != nil {
		return nil, err
	}

	sort.SliceStable(out.Items, func(i, j int) bool {
		return valueOr(out.Items[i].SellP5, 0)*float64(out.Items[i].Qty) > valueOr(out.Items[j].SellP5, 0)*float64(out.Items[j].Qty)
	})
	return out, nil
}

// appraisalBasket is the parsed and resolved input of an appraisal.
type appraisalBasket struct {
	order   []int
	types   map[int]Type
	qty     map[int]int64
	unknown []string
}

// resolveBasket parses text and resolves its names exactly as Appraise does.
func (a *Analysis) resolveBasket(ctx context.Context, text string) (*appraisalBasket, error) {
	lines := ParseAppraisal(text)
	b := &appraisalBasket{types: map[int]Type{}, qty: map[int]int64{}, unknown: []string{}}
	if len(lines) == 0 {
		return b, nil
	}
	// Resolve names: the parsed name, else the whole line (qty 1), else an
	// EFT "Module, Charge" pair as two items.
	var names []string
	for _, l := range lines {
		names = append(names, l.Name)
		if l.Raw != "" {
			names = append(names, l.Raw)
		}
		if x, y, ok := strings.Cut(l.Name, ","); ok {
			names = append(names, x, y)
		}
	}
	types, err := a.DB.TypesByNames(ctx, names)
	if err != nil {
		return nil, err
	}
	lookup := func(n string) (Type, bool) {
		t, ok := types[strings.ToLower(strings.TrimSpace(n))]
		return t, ok
	}
	take := func(t Type, q int64) {
		if _, seen := b.qty[t.TypeID]; !seen {
			b.order = append(b.order, t.TypeID)
			b.types[t.TypeID] = t
		}
		b.qty[t.TypeID] += q
	}
	for _, l := range lines {
		if t, ok := lookup(l.Name); ok {
			take(t, l.Qty)
			continue
		}
		if t, ok := lookup(l.Raw); ok && l.Raw != "" {
			take(t, 1)
			continue
		}
		if x, y, ok := strings.Cut(l.Name, ","); ok {
			tx, okX := lookup(x)
			ty, okY := lookup(y)
			if okX {
				take(tx, l.Qty)
			}
			if okY {
				take(ty, l.Qty)
			}
			if okX || okY {
				continue
			}
		}
		b.unknown = append(b.unknown, l.Name)
	}
	return b, nil
}

func scalePrice(p *float64, factor float64) *float64 {
	if p == nil {
		return nil
	}
	return ptr(*p * factor)
}

// predictionRegions returns the region ids a stored forecast may use for a
// location. Hub stations accept forecasts stored for the hub's region too.
func predictionRegions(location int) []int {
	out := []int{location}
	if hub, ok := HubByID(location); ok {
		if hub.RegionID != location {
			out = append(out, hub.RegionID)
		}
	}
	// PLEX forecasts live in the global market region, not the requested hub.
	if location != PlexRegion {
		out = append(out, PlexRegion)
	}
	return out
}

// storedPredictions loads stored forecasts for the given types and regions,
// preferring a row stored for the first (requested) region.
func (a *Analysis) storedPredictions(ctx context.Context, typeIDs, regionIDs []int) (map[int]PricePrediction, error) {
	out := map[int]PricePrediction{}
	if len(typeIDs) == 0 || len(regionIDs) == 0 {
		return out, nil
	}
	preferred := regionIDs[0]
	for start := 0; start < len(typeIDs); start += 500 {
		chunk := typeIDs[start:min(start+500, len(typeIDs))]
		q := `SELECT type_id, region_id, method, predicted_sell_p5, predicted_buy_max, predicted_avg,
			predicted_volume, low_80, high_80, low_95, high_95, confidence, history_days, as_of, computed_at
			FROM type_predictions WHERE type_id IN (` + placeholders(len(chunk)) + `) AND region_id IN (` + placeholders(len(regionIDs)) + `)`
		args := append(intsToArgs(chunk), intsToArgs(regionIDs)...)
		rows, err := a.DB.query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p PricePrediction
			if err := rows.Scan(&p.TypeID, &p.RegionID, &p.Method, &p.PredictedSellP5, &p.PredictedBuyMax,
				&p.PredictedAvg, &p.PredictedVolume, &p.Low80, &p.High80, &p.Low95, &p.High95,
				&p.Confidence, &p.HistoryDays, &p.AsOf, &p.ComputedAt); err != nil {
				rows.Close()
				return nil, err
			}
			prev, ok := out[p.TypeID]
			if !ok || (p.RegionID == preferred && prev.RegionID != preferred) {
				out[p.TypeID] = p
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// addPredictions fills per-item forecast fields and the predicted totals from
// stored forecasts. It never computes a new forecast.
func (a *Analysis) addPredictions(ctx context.Context, out *Appraisal, location int, factor float64) error {
	ids := make([]int, 0, len(out.Items))
	for _, it := range out.Items {
		ids = append(ids, it.TypeID)
	}
	preds, err := a.storedPredictions(ctx, ids, predictionRegions(location))
	if err != nil {
		return err
	}
	predSellTotal, predBuyTotal := 0.0, 0.0
	predictedCount := 0
	for i := range out.Items {
		it := &out.Items[i]
		qty := float64(it.Qty)
		sellUnit, buyUnit := 0.0, 0.0
		if it.SellP5 != nil {
			sellUnit = *it.SellP5
		}
		if it.BuyMax != nil {
			buyUnit = *it.BuyMax
		}
		p, ok := preds[it.TypeID]
		if !ok {
			// Items without a forecast keep their current price so the
			// predicted total covers the same basket as the current total.
			predSellTotal += sellUnit * qty
			predBuyTotal += buyUnit * qty
			continue
		}
		predSell := p.PredictedSellP5 * factor
		if predSell <= 0 {
			predSellTotal += sellUnit * qty
			predBuyTotal += buyUnit * qty
			continue
		}
		predictedCount++
		it.PredictedSellP5 = ptr(predSell)
		it.PredictedLow80 = ptr(p.Low80 * factor)
		it.PredictedHigh80 = ptr(p.High80 * factor)
		vs := 0.0
		if it.SellP5 != nil && *it.SellP5 > 0 {
			vs = (predSell/(*it.SellP5) - 1) * 100
		}
		it.PredictedVsCurrentPct = ptr(vs)
		predBuy := p.PredictedBuyMax * factor
		if predBuy <= 0 {
			ratio := 0.95
			if it.SellP5 != nil && *it.SellP5 > 0 && it.BuyMax != nil {
				ratio = *it.BuyMax / *it.SellP5
			}
			predBuy = predSell * ratio
		}
		predSellTotal += predSell * qty
		predBuyTotal += predBuy * qty
	}
	if predictedCount == 0 {
		predSellTotal, predBuyTotal = 0, 0
	}
	out.Totals.PredictedSell = predSellTotal
	out.Totals.PredictedBuy = predBuyTotal
	if out.Totals.Sell > 0 && out.Totals.PredictedSell > 0 {
		out.Totals.ForecastGainPct = (out.Totals.PredictedSell/out.Totals.Sell - 1) * 100
	}
	return nil
}

// AppraisalHistory values the basket over the last days using the location's
// region trade history. The sell and buy series are scaled by pricePercent.
func (a *Analysis) AppraisalHistory(ctx context.Context, text string, location, days int, pricePercent float64) (*AppraisalHistory, error) {
	if math.IsNaN(pricePercent) || pricePercent <= 0 {
		pricePercent = 100
	}
	pricePercent = math.Max(1, math.Min(1000, pricePercent))
	if days <= 0 {
		days = 90
	}
	days = max(7, min(730, days))
	basket, err := a.resolveBasket(ctx, text)
	if err != nil {
		return nil, err
	}
	out := &AppraisalHistory{LocationID: location, Days: days, Points: []AppraisalHistoryPoint{}}
	if len(basket.order) == 0 {
		return out, nil
	}
	regionID := location
	if hub, ok := HubByID(location); ok {
		regionID = hub.RegionID
	}
	normal, plex := []int{}, []int{}
	for _, id := range basket.order {
		if IsPlexType(id) {
			plex = append(plex, id)
		} else {
			normal = append(normal, id)
		}
	}
	curLocs := []int{location}
	if len(plex) > 0 && location != PlexRegion {
		curLocs = append(curLocs, PlexRegion)
	}
	cur, err := a.DB.CurrentSnapshotsForTypes(ctx, basket.order, curLocs)
	if err != nil {
		return nil, err
	}
	ratio := map[int]float64{}
	for i := range cur {
		s := &cur[i]
		if s.SellP5 != nil && *s.SellP5 > 0 && s.BuyMax != nil {
			ratio[s.TypeID] = *s.BuyMax / *s.SellP5
		}
	}
	fromDay := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	series := map[int][]HistoryRow{}
	if len(normal) > 0 {
		rows, err := a.DB.HistorySeries(ctx, regionID, normal, fromDay)
		if err != nil {
			return nil, err
		}
		for id, r := range rows {
			series[id] = r
		}
	}
	if len(plex) > 0 {
		rows, err := a.DB.HistorySeries(ctx, PlexRegion, plex, fromDay)
		if err != nil {
			return nil, err
		}
		for id, r := range rows {
			series[id] = r
		}
	}
	sell := map[string]float64{}
	buy := map[string]float64{}
	items := map[string]int{}
	daySet := map[string]bool{}
	for _, rows := range series {
		for _, row := range rows {
			if row.Average > 0 {
				daySet[row.Day] = true
			}
		}
	}
	dayList := make([]string, 0, len(daySet))
	for day := range daySet {
		dayList = append(dayList, day)
	}
	sort.Strings(dayList)
	// Forward-fill each item's last known price so a day without a trade does
	// not make the basket look like it lost the whole item.
	for typeID, rows := range series {
		q := float64(basket.qty[typeID])
		r, ok := ratio[typeID]
		if !ok || r <= 0 {
			r = 1 // no current spread: fall back to the sell series
		}
		byDay := make(map[string]float64, len(rows))
		for _, row := range rows {
			if row.Average > 0 {
				byDay[row.Day] = row.Average
			}
		}
		var last float64
		for _, day := range dayList {
			if v, ok := byDay[day]; ok {
				last = v
			}
			if last > 0 {
				sell[day] += last * q
				buy[day] += last * r * q
				items[day]++
			}
		}
	}
	factor := pricePercent / 100
	for _, day := range dayList {
		out.Points = append(out.Points, AppraisalHistoryPoint{
			Day:   day,
			Sell:  sell[day] * factor,
			Buy:   buy[day] * factor,
			Items: items[day],
		})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Refining and compression.
//
// baseOreYields holds the standard base asteroid ore and ice reprocessing
// estimates at 100% yield: units of each mineral/ice product per reprocessing
// batch. One batch is 100 units for asteroid ore and 1 unit for ice.
// Compression is 1:1 by quantity for every resource: 100 Compressed Veldspar
// refines exactly like 100 Veldspar, and only the volume is smaller (1% for
// asteroid/moon ore, 10% for ice and gas).

var baseOreYields = map[string]map[string]float64{
	"Veldspar":     {"Tritanium": 400},
	"Scordite":     {"Tritanium": 150, "Pyerite": 110},
	"Pyroxeres":    {"Pyerite": 90, "Mexallon": 30},
	"Plagioclase":  {"Tritanium": 175, "Mexallon": 70},
	"Omber":        {"Pyerite": 90, "Isogen": 75},
	"Kernite":      {"Mexallon": 60, "Isogen": 120},
	"Jaspet":       {"Mexallon": 150, "Nocxium": 50},
	"Hemorphite":   {"Isogen": 240, "Nocxium": 90},
	"Hedbergite":   {"Pyerite": 450, "Nocxium": 120},
	"Gneiss":       {"Pyerite": 2000, "Mexallon": 1500, "Isogen": 800},
	"Dark Ochre":   {"Mexallon": 1360, "Isogen": 1200, "Nocxium": 320},
	"Spodumain":    {"Tritanium": 48000, "Isogen": 1000, "Nocxium": 160, "Zydrine": 80, "Megacyte": 40},
	"Crokite":      {"Pyerite": 800, "Mexallon": 2000, "Nocxium": 800},
	"Bistot":       {"Pyerite": 3200, "Mexallon": 1200, "Zydrine": 160},
	"Arkonor":      {"Pyerite": 3200, "Mexallon": 1200, "Megacyte": 120},
	"Mercoxit":     {"Morphite": 140},
	"Blue Ice":     {"Heavy Water": 69, "Liquid Ozone": 35, "Strontium Clathrates": 1, "Oxygen Isotopes": 414},
	"Clear Icicle": {"Heavy Water": 69, "Liquid Ozone": 35, "Strontium Clathrates": 1, "Helium Isotopes": 414},
	"Glacial Mass": {"Heavy Water": 69, "Liquid Ozone": 35, "Strontium Clathrates": 1, "Hydrogen Isotopes": 414},
	"White Glaze":  {"Heavy Water": 69, "Liquid Ozone": 35, "Strontium Clathrates": 1, "Nitrogen Isotopes": 414},
}

// oreNamesSorted keeps the compression source search deterministic.
var oreNamesSorted = []string{
	"Arkonor", "Bistot", "Blue Ice", "Clear Icicle", "Crokite", "Dark Ochre",
	"Glacial Mass", "Gneiss", "Hedbergite", "Hemorphite", "Jaspet", "Kernite",
	"Mercoxit", "Omber", "Plagioclase", "Pyroxeres", "Scordite", "Spodumain",
	"Veldspar", "White Glaze",
}

// compressionTargets are the mineral and ice byproducts a compressed ore
// purchase can aim to produce.
var compressionTargets = []string{
	"Tritanium", "Pyerite", "Mexallon", "Isogen", "Nocxium", "Zydrine",
	"Megacyte", "Morphite", "Heavy Water", "Liquid Ozone", "Strontium Clathrates",
	"Helium Isotopes", "Hydrogen Isotopes", "Nitrogen Isotopes", "Oxygen Isotopes",
}

// oreBaseName strips a leading "Compressed " and returns the canonical base
// ore/ice name from the yield table.
func oreBaseName(name string) (string, bool) {
	base := name
	const prefix = "Compressed "
	if len(name) > len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
		base = name[len(prefix):]
	}
	for ore := range baseOreYields {
		if strings.EqualFold(ore, base) {
			return ore, true
		}
	}
	return "", false
}

// oreBatchSize is 100 for asteroid ore and 1 for ice.
func oreBatchSize(base string) float64 {
	switch strings.ToLower(base) {
	case "blue ice", "clear icicle", "glacial mass", "white glaze":
		return 1
	default:
		return 100
	}
}

// isCompressedName reports whether an item name is a compressed variant.
func isCompressedName(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "compressed ")
}

// isGasName recognises the harvestable gas families (Fullerites, Cytoserocin
// and Mykoserocin) that have compressed equivalents.
func isGasName(name string) bool {
	lower := strings.TrimPrefix(strings.ToLower(name), "compressed ")
	return strings.HasPrefix(lower, "fullerite-") ||
		strings.HasSuffix(lower, "cytoserocin") ||
		strings.HasSuffix(lower, "mykoserocin")
}

// oreYieldForName resolves an ore or ice name, including a "Compressed "
// prefix, to its base yields and whether the input is compressed.
func oreYieldForName(name string) (map[string]float64, bool, bool) {
	base, ok := oreBaseName(name)
	if !ok {
		return nil, false, false
	}
	compressed := strings.HasPrefix(strings.ToLower(name), "compressed ")
	return baseOreYields[base], compressed, true
}

func compressionTargetForName(name string) (string, bool) {
	for _, target := range compressionTargets {
		if strings.EqualFold(target, name) {
			return target, true
		}
	}
	return "", false
}

func priceFromBook(prices map[int]float64, typeID int) (float64, bool) {
	p, ok := prices[typeID]
	return p, ok
}

// addIndustrialCalculations fills the refining and compression sections of an
// appraisal from the current order book at the location.
func (a *Analysis) addIndustrialCalculations(ctx context.Context, out *Appraisal, location int, opt AppraisalOptions, factor float64) error {
	needRefine, needComp := false, false
	for _, it := range out.Items {
		if _, _, ok := oreYieldForName(it.Name); ok {
			needRefine = true
		}
		if _, ok := compressionTargetForName(it.Name); ok {
			needComp = true
		}
		if isGasName(it.Name) && !isCompressedName(it.Name) {
			needComp = true
		}
	}
	if !needRefine && !needComp {
		return nil
	}
	nameSet := map[string]bool{}
	if needRefine {
		for _, y := range baseOreYields {
			for name := range y {
				nameSet[name] = true
			}
		}
	}
	if needComp {
		for ore, y := range baseOreYields {
			nameSet[ore] = true
			nameSet["Compressed "+ore] = true
			for name := range y {
				nameSet[name] = true
			}
		}
		for _, it := range out.Items {
			if isGasName(it.Name) {
				nameSet[it.Name] = true
				nameSet["Compressed "+strings.TrimPrefix(it.Name, "Compressed ")] = true
			}
		}
	}
	names := make([]string, 0, len(nameSet))
	for name := range nameSet {
		names = append(names, name)
	}
	types, err := a.DB.TypesByNames(ctx, names)
	if err != nil {
		return err
	}
	typeIDs := make([]int, 0, len(types))
	for _, t := range types {
		typeIDs = append(typeIDs, t.TypeID)
	}
	prices := map[int]float64{}
	if len(typeIDs) > 0 {
		snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, typeIDs, []int{location})
		if err != nil {
			return err
		}
		for i := range snaps {
			s := &snaps[i]
			p := s.SellP5
			if p == nil {
				p = s.SellMin
			}
			if p != nil {
				prices[s.TypeID] = *p * factor
			}
		}
	}

	if needRefine {
		eff := opt.RefineYield / 100
		for i := range out.Items {
			it := &out.Items[i]
			yields, _, ok := oreYieldForName(it.Name)
			if !ok {
				continue
			}
			baseName, _ := oreBaseName(it.Name)
			batch := oreBatchSize(baseName)
			baseUnits := float64(it.Qty)
			scale := baseUnits / batch * eff
			line := RefiningLine{
				TypeID:     it.TypeID,
				Name:       it.Name,
				Qty:        it.Qty,
				YieldPct:   opt.RefineYield,
				InputValue: valueOr(it.SellP5, 0) * float64(it.Qty),
				Outputs:    []RefinedOutput{},
			}
			for name, perBatch := range yields {
				qty := perBatch * scale
				ro := RefinedOutput{Name: name, Qty: qty}
				if t, ok := types[strings.ToLower(name)]; ok {
					ro.TypeID = t.TypeID
					if p, ok := priceFromBook(prices, t.TypeID); ok {
						ro.UnitPrice = ptr(p)
						ro.Value = qty * p
					}
				}
				line.OutputValue += ro.Value
				line.Outputs = append(line.Outputs, ro)
			}
			sort.Slice(line.Outputs, func(x, z int) bool {
				if line.Outputs[x].Value != line.Outputs[z].Value {
					return line.Outputs[x].Value > line.Outputs[z].Value
				}
				return line.Outputs[x].Name < line.Outputs[z].Name
			})
			line.Profit = line.OutputValue - line.InputValue
			if line.InputValue > 0 {
				line.ProfitPct = line.Profit / line.InputValue * 100
			}
			out.Refining = append(out.Refining, line)
		}
		sort.SliceStable(out.Refining, func(i, j int) bool {
			return out.Refining[i].Profit > out.Refining[j].Profit
		})
	}

	if needComp {
		eff := opt.RefineYield / 100
		for i := range out.Items {
			it := &out.Items[i]
			target, ok := compressionTargetForName(it.Name)
			if !ok {
				continue
			}
			var best *CompressionLine
			bestPriced := false
			for _, oreName := range oreNamesSorted {
				perBatch := baseOreYields[oreName][target]
				if perBatch <= 0 {
					continue
				}
				batch := oreBatchSize(oreName)
				oreUnits := float64(it.Qty) / (perBatch / batch) / eff
				compUnits := oreUnits // compression is 1:1 by quantity
				kind := "ore"
				if batch == 1 {
					kind = "ice"
				}
				compType, hasComp := types[strings.ToLower("Compressed "+oreName)]
				baseType, hasBase := types[strings.ToLower(oreName)]
				cost := 0.0
				priced := false
				if hasComp {
					if p, ok := priceFromBook(prices, compType.TypeID); ok {
						cost = compUnits * p
						priced = true
					}
				}
				if !priced && hasBase {
					if p, ok := priceFromBook(prices, baseType.TypeID); ok {
						cost = oreUnits * p
						priced = true
					}
				}
				better := best == nil
				if best != nil {
					switch {
					case priced && !bestPriced:
						better = true
					case priced && bestPriced && cost < best.Cost:
						better = true
					case !priced && !bestPriced && oreName < best.OreName:
						better = true
					}
				}
				if !better {
					continue
				}
				line := CompressionLine{
					Kind:            kind,
					TargetTypeID:    it.TypeID,
					TargetName:      target,
					TargetQty:       float64(it.Qty),
					OreName:         oreName,
					OreUnits:        oreUnits,
					CompressedUnits: compUnits,
					Cost:            cost,
				}
				if hasBase {
					line.OreTypeID = baseType.TypeID
				}
				if hasComp {
					line.CompressedTypeID = compType.TypeID
					line.CompressedName = compType.Name
					if compType.PackagedVolume != nil {
						line.CompressedVolume = ptr(*compType.PackagedVolume * compUnits)
					}
				}
				best = &line
				bestPriced = priced
			}
			if best != nil {
				out.Compression = append(out.Compression, *best)
			}
		}
		// Gas is compressed 1:1 by quantity and 10:1 by volume, and cannot be
		// refined, so it gets a compression line rather than a refining line.
		for i := range out.Items {
			it := &out.Items[i]
			if !isGasName(it.Name) || isCompressedName(it.Name) {
				continue
			}
			qty := float64(it.Qty)
			compName := "Compressed " + it.Name
			compType, hasComp := types[strings.ToLower(compName)]
			rawType, hasRaw := types[strings.ToLower(it.Name)]
			line := CompressionLine{
				Kind:            "gas",
				TargetTypeID:    it.TypeID,
				TargetName:      it.Name,
				TargetQty:       qty,
				OreTypeID:       it.TypeID,
				OreName:         it.Name,
				OreUnits:        qty,
				CompressedName:  compName,
				CompressedUnits: qty,
			}
			if hasComp {
				line.CompressedTypeID = compType.TypeID
				line.CompressedName = compType.Name
				if compType.PackagedVolume != nil {
					line.CompressedVolume = ptr(*compType.PackagedVolume * qty)
				}
			}
			price := 0.0
			if hasComp {
				if p, ok := priceFromBook(prices, compType.TypeID); ok {
					price = p
				}
			}
			if price == 0 && hasRaw {
				if p, ok := priceFromBook(prices, rawType.TypeID); ok {
					price = p
				}
			}
			line.Cost = price * qty
			out.Compression = append(out.Compression, line)
		}
		sort.SliceStable(out.Compression, func(i, j int) bool {
			return out.Compression[i].TargetName < out.Compression[j].TargetName
		})
	}
	return nil
}
