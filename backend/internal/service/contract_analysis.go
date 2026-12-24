package service

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Contract analysis: values public contracts against Eden Index's own order
// books (Jita 4-4), estimates how long their items take to sell on the
// market from The Forge trade history, scores them as opportunities (a Go
// port of EVE Contract Radar's risk and opportunity services) and builds the
// contract indexes.

const (
	// LiquidityRegion is the market whose trade history drives the
	// time-to-liquidate model. Contracts are valued at Jita 4-4, so the items
	// are assumed to be sold in The Forge.
	LiquidityRegion = ReferenceRegion
	// LiquidityWindowDays is the trade-history window for velocity and volatility.
	LiquidityWindowDays = 30
	// LiquidationShare is the share of an item's daily traded volume a single
	// seller can expect to capture without crashing the price.
	LiquidationShare = 0.20
	// MaxTTLDays caps time-to-liquidate (items that never trade).
	MaxTTLDays = 365.0

	highProfitISK = 100e6
	highMarginPct = 15.0
)

var suspiciousTitleTerms = []string{"cheap", "firesale", "fire sale", "bargain", "urgent", "mistake", "scam", "bpc?", "read", "details", "plex", "free"}
var scammyItemTerms = []string{"blueprint copy", "abyssal", "officer", "mutaplasmid", "mutated"}

// ---------------------------------------------------------------------------
// Liquidity (time to liquidate)

// Liquidity summarises how fast and how steadily a type trades.
type Liquidity struct {
	TypeID      int      `json:"type_id"`
	DailyVolume float64  `json:"daily_volume"` // units/day over the window; days without trades count as 0
	DailyISK    float64  `json:"daily_isk"`
	TradeDays   int      `json:"trade_days"`
	AvgPrice    *float64 `json:"avg_price,omitempty"`
	Volatility  *float64 `json:"volatility,omitempty"` // σ of daily log returns, %
	Trend       *float64 `json:"trend,omitempty"`      // last 7 vs first 7 trading days, %
}

// ComputeLiquidity derives velocity and volatility from daily history rows
// (sorted by day) inside the window ending at now.
func ComputeLiquidity(typeID int, rows []HistoryRow, windowDays int, now time.Time) Liquidity {
	l := Liquidity{TypeID: typeID}
	from := now.UTC().AddDate(0, 0, -windowDays).Format("2006-01-02")
	var vol int64
	var isk float64
	var prices []float64
	for _, r := range rows {
		if r.Day < from || r.Average <= 0 {
			continue
		}
		vol += r.Volume
		isk += r.Average * float64(r.Volume)
		l.TradeDays++
		prices = append(prices, r.Average)
	}
	l.DailyVolume = float64(vol) / float64(windowDays)
	l.DailyISK = isk / float64(windowDays)
	if vol > 0 {
		l.AvgPrice = ptr(isk / float64(vol))
	}
	l.Volatility, l.Trend = Volatility(prices), Trend(prices)
	return l
}

// TimeToLiquidate estimates the days needed to sell qty units listed at the
// best price: the first unit goes to the next buyer (1/V days), the rest at
// LiquidationShare of the daily traded volume V so the price holds. nil means
// unknown (history not fetched); items that never trade return MaxTTLDays.
func TimeToLiquidate(qty int64, l *Liquidity) *float64 {
	if l == nil {
		return nil
	}
	if l.DailyVolume <= 0 {
		return ptr(MaxTTLDays)
	}
	q := math.Max(float64(qty), 1)
	return ptr(math.Min((q-1)/(LiquidationShare*l.DailyVolume)+1/l.DailyVolume, MaxTTLDays))
}

// thinMarketCap is how far above its 30-day traded average a Jita ask may be
// before the valuation caps it (thin markets list absurd asks).
const thinMarketCap = 1.5

// PriceRisk is the one-sigma price move over the holding period, in percent:
// daily volatility scaled by √days (capped at 60%).
func PriceRisk(volatility, ttl *float64) *float64 {
	if volatility == nil || ttl == nil {
		return nil
	}
	return ptr(math.Min(*volatility*math.Sqrt(math.Max(*ttl, 1)), 60))
}

// LiquidityScore maps time to liquidate onto 0-100: one day or less is 100,
// every doubling costs 20 points (32 days = 0). Unknown is 25.
func LiquidityScore(ttl *float64) float64 {
	if ttl == nil {
		return 25
	}
	if *ttl <= 1 {
		return 100
	}
	return clamp(100-20*math.Log2(*ttl), 0, 100)
}

// LiquidityBand labels a time to liquidate for display.
func LiquidityBand(ttl *float64) string {
	switch {
	case ttl == nil:
		return "unknown"
	case *ttl <= 1:
		return "instant"
	case *ttl <= 7:
		return "fast"
	case *ttl <= 30:
		return "normal"
	case *ttl < MaxTTLDays:
		return "slow"
	default:
		return "illiquid"
	}
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// ---------------------------------------------------------------------------
// Valuation

// Quote is the Jita price of a type used for contract valuation.
type Quote struct {
	Sell   *float64 `json:"sell"`   // robust sell (p5), Jita 4-4, falling back to The Forge
	Buy    *float64 `json:"buy"`    // robust buy (p5 of buy volume), what dumping into buy orders yields
	Source string   `json:"source"` // "Jita 4-4" | "The Forge"
}

// ValuedLine is one contract line with its market value and liquidity.
type ValuedLine struct {
	ContractItem
	Name                  string     `json:"name"`
	UnitSell              *float64   `json:"unit_sell"`
	UnitBuy               *float64   `json:"unit_buy"`
	LineSell              float64    `json:"line_sell"`
	LineBuy               float64    `json:"line_buy"`
	CCPAvg                *float64   `json:"ccp_avg,omitempty"`
	Priced                bool       `json:"priced"`
	Note                  string     `json:"note,omitempty"`
	Flagged               bool       `json:"flagged,omitempty"`
	Share                 float64    `json:"share"` // of the contract's sell value
	TTLDays               *float64   `json:"ttl_days"`
	PriceRisk             *float64   `json:"price_risk_pct"`
	Liquidity             *Liquidity `json:"liquidity,omitempty"`
	BPCModelledValue      *float64   `json:"bpc_modelled_value,omitempty"`
	BPCModelledConfidence *float64   `json:"bpc_modelled_confidence,omitempty"`
	BPCModelledNote       string     `json:"bpc_modelled_note,omitempty"`
	BPCResearchPremium    *float64   `json:"bpc_research_premium,omitempty"`
}

// FairPrice turns a Jita quote into the unit prices used for valuation.
// Thin markets list absurd asks, so an ask far above recent trades is capped
// at thinMarketCap x the 30-day average, and an item that did not trade at
// Jita at all is valued at what a buyer actually bids (or CCP's average
// price) instead of the ask. note explains any adjustment ("" = none).
func FairPrice(q Quote, l *Liquidity, t Type) (sell, buy *float64, note string) {
	sell, buy = q.Sell, q.Buy
	if sell == nil && buy != nil {
		sell = buy
	}
	if l == nil || sell == nil {
		return sell, buy, ""
	}
	switch {
	case l.AvgPrice != nil && *sell > *l.AvgPrice*thinMarketCap:
		sell = ptr(*l.AvgPrice * thinMarketCap)
		note = fmt.Sprintf("Jita ask is far above recent trades; valued at %.1fx the 30-day average", thinMarketCap)
	case l.DailyVolume <= 0:
		alt := buy
		if alt == nil {
			alt = t.AveragePrice
		}
		if alt != nil && *alt < *sell {
			sell = alt
		}
		note = "no Jita trades in 30 days; valued at the best bid or CCP's average price"
	}
	if buy != nil && *buy > *sell {
		buy = sell
	}
	return sell, buy, note
}

func containsAny(s string, terms []string) bool {
	s = strings.ToLower(s)
	for _, t := range terms {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

// ValueContract values a contract's items. Blueprint copies have no market
// price (valuing them at the original's price is the classic contract trap),
// and items the issuer asks for (is_included=false) add to the cost.
func ValueContract(c *Contract, items []ContractItem, quotes map[int]Quote, liq map[int]*Liquidity, types map[int]Type, now time.Time) (ContractValue, []ValuedLine) {
	v := ContractValue{ContractID: c.ContractID, ValuedAt: now.UTC().Format(time.RFC3339)}
	lines := make([]ValuedLine, 0, len(items))
	qtyByType := map[int]int64{}
	sellByType := map[int]float64{}
	distinct := map[int]bool{}
	for _, it := range items {
		t := types[it.TypeID]
		ln := ValuedLine{ContractItem: it, Name: t.Name, CCPAvg: t.AveragePrice}
		if ln.Name == "" {
			ln.Name = fmt.Sprintf("Type %d", it.TypeID)
		}
		sell, buy, capNote := FairPrice(quotes[it.TypeID], liq[it.TypeID], t)
		capped := capNote != ""
		ln.Flagged = containsAny(ln.Name, scammyItemTerms)
		switch {
		case !it.Included:
			v.WantedItems++
			ln.Note = "requested by the issuer"
			if sell != nil {
				v.ValueWanted += float64(it.Quantity) * *sell
				ln.UnitSell, ln.LineSell = sell, float64(it.Quantity)**sell
			} else if t.AveragePrice != nil {
				v.ValueWanted += float64(it.Quantity) * *t.AveragePrice
			}
		case it.BPC:
			v.ItemsTotal++
			v.BPCs++
			distinct[it.TypeID] = true
			ln.Note = "blueprint copy: no market price"
		default:
			v.ItemsTotal++
			distinct[it.TypeID] = true
			if it.Singleton {
				v.Singletons++
			}
			if (it.ME != nil && *it.ME > 0) || (it.TE != nil && *it.TE > 0) {
				v.Researched++
				ln.Note = "researched original: the market price is for unresearched blueprints"
			}
			if ln.Flagged {
				v.Flagged++
			}
			if sell == nil {
				ln.Note = "no Jita price"
				if t.AveragePrice != nil {
					v.UnpricedEst += float64(it.Quantity) * *t.AveragePrice
				}
				break
			}
			v.ItemsPriced++
			ln.Priced = true
			if capped {
				v.Capped++
				ln.Note = capNote
			}
			ln.UnitSell, ln.UnitBuy = sell, buy
			ln.LineSell = float64(it.Quantity) * *sell
			if buy != nil {
				ln.LineBuy = float64(it.Quantity) * *buy
			}
			v.ValueSell += ln.LineSell
			v.ValueBuy += ln.LineBuy
			qtyByType[it.TypeID] += it.Quantity
			sellByType[it.TypeID] += ln.LineSell
		}
		lines = append(lines, ln)
	}
	v.DistinctTypes = len(distinct)
	v.SingleType = len(distinct) == 1 && v.WantedItems == 0
	// The top type carries the most value (or, unpriced, is the first line).
	best := -1.0
	for id, val := range sellByType {
		if val > best || (val == best && id < v.TopTypeID) {
			best, v.TopTypeID = val, id
		}
	}
	if v.TopTypeID == 0 {
		for _, it := range items {
			if it.Included {
				v.TopTypeID = it.TypeID
				break
			}
		}
	}
	for _, it := range items {
		if it.Included && it.TypeID == v.TopTypeID {
			v.TopQty += it.Quantity
		}
	}
	if v.ValueSell > 0 {
		v.TopShare = sellByType[v.TopTypeID] / v.ValueSell
	}

	// Liquidity: items of one type are sold together; different types sell in
	// parallel, so the contract is liquidated when its slowest material
	// (>=2% of value) type is.
	ttlByType := map[int]*float64{}
	var wTTL, wVol, wVolW, known, liquid7 float64
	for id, qty := range qtyByType {
		l := liq[id]
		ttl := TimeToLiquidate(qty, l)
		ttlByType[id] = ttl
		val := sellByType[id]
		if ttl == nil {
			continue
		}
		known += val
		wTTL += val * *ttl
		liquid7 += val * math.Min(1, 7/math.Max(*ttl, 1e-9))
		if l.Volatility != nil {
			wVol += val * *l.Volatility
			wVolW += val
			// One-sigma move of each type over its own time to sell.
			v.RiskISK += val * *PriceRisk(l.Volatility, ttl) / 100
		}
		if v.ValueSell > 0 && val/v.ValueSell >= 0.02 && (v.TTLDays == nil || *ttl > *v.TTLDays) {
			v.TTLDays = ptr(*ttl)
		}
	}
	if known > 0 {
		v.TTLWeighted = ptr(wTTL / known)
	}
	if wVolW > 0 {
		v.Volatility = ptr(wVol / wVolW)
	}
	if v.ValueSell > 0 {
		v.RiskCover = wVolW / v.ValueSell
	}
	if v.ValueSell > 0 {
		v.HistoryCover = known / v.ValueSell
		v.Liquid7d = liquid7 / v.ValueSell
	}
	for i := range lines {
		ln := &lines[i]
		if !ln.Priced {
			continue
		}
		if v.ValueSell > 0 {
			ln.Share = ln.LineSell / v.ValueSell
		}
		ln.Liquidity = liq[ln.TypeID]
		ln.TTLDays = ttlByType[ln.TypeID]
		if ln.Liquidity != nil {
			ln.PriceRisk = PriceRisk(ln.Liquidity.Volatility, ln.TTLDays)
		}
	}
	v.ValueSellWithBPC = v.ValueSell
	return v, lines
}

// ---------------------------------------------------------------------------
// Opportunity scoring

// ContractParams are the user's trading assumptions.
type ContractParams struct {
	Mode        string  `json:"mode"` // "list": sell orders at Jita 4-4; "instant": dump into buy orders
	SalesTaxPct float64 `json:"sales_tax_pct"`
	BrokerPct   float64 `json:"broker_pct"`
}

func DefaultContractParams() ContractParams {
	return ContractParams{Mode: "list", SalesTaxPct: 3.37, BrokerPct: 1.5}
}

// Opportunity is a scored contract.
type Opportunity struct {
	ContractID       int64    `json:"contract_id"`
	RegionID         int      `json:"region_id"`
	RegionName       string   `json:"region_name"`
	Type             string   `json:"type"`
	Title            string   `json:"title,omitempty"`
	Cost             float64  `json:"cost"` // price/buyout plus requested items
	Price            float64  `json:"price"`
	Buyout           *float64 `json:"buyout,omitempty"`
	Reward           float64  `json:"reward,omitempty"`
	Collateral       float64  `json:"collateral,omitempty"`
	Volume           float64  `json:"volume"`
	DateIssued       string   `json:"date_issued"`
	DateExpired      string   `json:"date_expired"`
	HoursLeft        float64  `json:"hours_left"`
	TopTypeID        int      `json:"top_type_id,omitempty"`
	TopTypeName      string   `json:"top_type_name,omitempty"`
	Category         string   `json:"category,omitempty"`
	Items            int      `json:"items"`
	DistinctTypes    int      `json:"distinct_types"`
	Valued           bool     `json:"valued"`
	Value            *float64 `json:"value"` // per mode
	ValueSell        *float64 `json:"value_sell"`
	ValueBuy         *float64 `json:"value_buy"`
	NetProfit        *float64 `json:"net_profit"`
	MarginPct        *float64 `json:"margin_pct"`
	Profit1Sigma     *float64 `json:"profit_1sigma"` // net profit after a one-sigma adverse price move while liquidating
	TTLDays          *float64 `json:"ttl_days"`
	TTLWeighted      *float64 `json:"ttl_weighted"`
	HistoryCover     *float64 `json:"history_cover"` // share of value with Jita trade history
	Volatility       *float64 `json:"volatility"`
	Liquid7d         *float64 `json:"liquid_7d"`
	Risk             float64  `json:"risk"`
	Confidence       float64  `json:"confidence"`
	LiquidityScore   float64  `json:"liquidity"`
	Score            float64  `json:"score"`
	Classification   string   `json:"classification"`
	Tags             []string `json:"tags"`
	Warnings         []string `json:"warnings"`
	Why              string   `json:"why"`
	Jumps            *int     `json:"jumps,omitempty"`
	ISKPerJump       *float64 `json:"isk_per_jump,omitempty"`
	ISKPerM3         *float64 `json:"isk_per_m3,omitempty"`
	RewardCollPct    *float64 `json:"reward_collateral_pct,omitempty"`
	StartName        string   `json:"start_name,omitempty"`
	EndName          string   `json:"end_name,omitempty"`
	IssuerName       string   `json:"issuer_name,omitempty"`
	BPCModelledValue *float64 `json:"bpc_modelled_value,omitempty"`
	ValueSellWithBPC *float64 `json:"value_sell_with_bpc,omitempty"`
	NetProfitWithBPC *float64 `json:"net_profit_with_bpc,omitempty"`
	MarginPctWithBPC *float64 `json:"margin_pct_with_bpc,omitempty"`
}

func hoursUntil(ts string, now time.Time) float64 {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return 0
	}
	return t.Sub(now).Hours()
}

// EvaluateContract scores a contract (v may be nil for unvalued contracts).
func EvaluateContract(c *Contract, v *ContractValue, p ContractParams, watched bool, now time.Time) Opportunity {
	o := Opportunity{ContractID: c.ContractID, RegionID: c.RegionID, Type: c.Type, Title: c.Title, Price: c.Price, Buyout: c.Buyout,
		Reward: c.Reward, Collateral: c.Collateral, Volume: c.Volume, DateIssued: c.DateIssued, DateExpired: c.DateExpired,
		HoursLeft: hoursUntil(c.DateExpired, now), Jumps: c.Jumps, Cost: c.Cost()}
	var tags, warns []string
	tag := func(t string) { tags = append(tags, t) }
	warn := func(w string) { warns = append(warns, w) }
	risk, confidence, liquidity := 0.0, 55.0, 50.0

	if containsAny(c.Title, suspiciousTitleTerms) {
		risk += 12
		tag("POSSIBLE_BAIT")
		warn("Contract title contains a suspicious marketing/scam keyword.")
	}

	var margin *float64
	switch c.Type {
	case "courier":
		o.NetProfit = ptr(c.Reward)
		liquidity, confidence = 60, 60
		if c.Collateral > 0 {
			margin = ptr(c.Reward / c.Collateral * 100)
			o.RewardCollPct = margin
		}
		if c.Volume > 0 {
			o.ISKPerM3 = ptr(c.Reward / c.Volume)
		}
		if c.Jumps != nil && *c.Jumps > 0 {
			o.ISKPerJump = ptr(c.Reward / float64(*c.Jumps))
			if *c.Jumps > 25 {
				risk += 6
				warn(fmt.Sprintf("Long route: %d high-sec jumps.", *c.Jumps))
			}
		}
		if c.Collateral >= 1e9 {
			risk += 12
			warn("Courier collateral is high; verify route and collateral before accepting.")
		}
		if c.Reward > 0 && c.Collateral > 0 && c.Reward/c.Collateral < 0.015 {
			risk += 16
			tag("COURIER_LOW_REWARD")
			warn("Reward-to-collateral ratio is low.")
		}
		if c.Volume > 60000 {
			risk += 8
			warn("Courier volume is above 60,000 m³ and may restrict ship choice.")
		}
		if c.Reward >= 20e6 {
			tag("HIGH_REWARD")
		}
	case "item_exchange", "auction":
		if c.Type == "auction" {
			tag("AUCTION")
		}
		if v == nil {
			confidence = 20
			warn("Items have not been loaded yet.")
			break
		}
		o.Valued = true
		o.Items, o.DistinctTypes, o.TopTypeID = v.ItemsTotal, v.DistinctTypes, v.TopTypeID
		o.Cost += v.ValueWanted
		o.ValueSell, o.ValueBuy = ptr(v.ValueSell), ptr(v.ValueBuy)
		o.TTLDays, o.TTLWeighted, o.Volatility, o.Liquid7d = v.TTLDays, v.TTLWeighted, v.Volatility, ptr(v.Liquid7d)
		o.HistoryCover = ptr(v.HistoryCover)
		value, fees := v.ValueSell, (p.SalesTaxPct+p.BrokerPct)/100
		if p.Mode == "instant" {
			value, fees = v.ValueBuy, p.SalesTaxPct/100
		}
		o.Value = ptr(value)
		if v.ItemsPriced > 0 {
			net := value*(1-fees) - o.Cost
			o.NetProfit = ptr(net)
			if o.Cost > 0 {
				margin = ptr(net / o.Cost * 100)
			} else if net > 0 {
				tag("FREE")
			}
			if p.Mode == "instant" {
				o.Profit1Sigma = o.NetProfit
			} else if v.RiskCover >= 0.5 && v.ValueSell > 0 {
				// Scale the measured ISK risk up to the whole value.
				o.Profit1Sigma = ptr(net - v.RiskISK/v.RiskCover)
			}
			if net >= highProfitISK {
				tag("HIGH_PROFIT")
			}
			if margin != nil && *margin >= highMarginPct {
				tag("HIGH_MARGIN")
			}
			if margin != nil && *margin > 150 {
				risk += 15
				tag("POSSIBLE_BAIT")
				warn("Margin looks too good to be true: check every line (item variants, BPC vs BPO, damaged or assembled items).")
			}
		}
		if o.Cost >= 5e9 {
			risk += 6
			warn("Large ISK outlay; verify all line items manually before acting.")
		}
		if v.Singletons > 0 {
			risk += math.Min(16, 4*float64(v.Singletons))
			tag("SINGLETON_ITEM")
			warn("Contract contains singleton/assembled items, which can be harder to value cleanly.")
		}
		if v.BPCs > 0 {
			risk += math.Min(16, 4*float64(v.BPCs))
			tag("BPC")
			if v.BPCModelledLines > 0 {
				warn(fmt.Sprintf("%d blueprint copy line(s) have no direct market price; their modelled value (%s ISK) is shown separately and excluded from the canonical value.", v.BPCs, fmtISK(v.BPCModelledTotal)))
			} else {
				warn(fmt.Sprintf("%d blueprint copy line(s) have no market price and are excluded from the value.", v.BPCs))
			}
		}
		if v.BPCModelledLines > 0 {
			modelled := v.BPCModelledTotal
			o.BPCModelledValue = ptr(modelled)
			o.ValueSellWithBPC = ptr(v.ValueSell + modelled)
			valueWithBPC := value + modelled
			netWithBPC := valueWithBPC*(1-fees) - o.Cost
			o.NetProfitWithBPC = ptr(netWithBPC)
			if o.Cost > 0 {
				o.MarginPctWithBPC = ptr(netWithBPC / o.Cost * 100)
			}
		}
		if missing := v.ItemsTotal - v.ItemsPriced - v.BPCs; missing > 0 {
			risk += math.Min(20, 3*float64(missing))
			tag("LOW_CONFIDENCE")
			warn(fmt.Sprintf("%d item row(s) had no usable Jita price.", missing))
			confidence -= math.Min(35, 8*float64(missing))
		}
		if v.Capped > 0 {
			risk += math.Min(12, 4*float64(v.Capped))
			tag("THIN_MARKET")
			warn(fmt.Sprintf("%d line(s) trade thinly at Jita; their absurd asks were replaced by recent trade prices or the best bid.", v.Capped))
		}
		if v.WantedItems > 0 {
			tag("WANTS_ITEMS")
			warn(fmt.Sprintf("The issuer also asks for %d item line(s); their Jita value is added to the cost.", v.WantedItems))
		}
		if v.Flagged > 0 {
			risk += math.Min(18, 6*float64(v.Flagged))
			warn("Contains items (abyssal, officer, mutated, BPC) that often need manual value checks.")
		}
		switch {
		case v.ValueSell <= 0:
		case v.HistoryCover < 0.5:
			confidence -= 15
			risk += 8
			tag("NO_HISTORY")
			warn("Less than half of the value has Jita trade history yet; time to liquidate is incomplete.")
		case v.TTLDays != nil && *v.TTLDays > 30:
			risk += math.Min(30, *v.TTLDays/12)
			tag("LOW_LIQUIDITY")
			warn(fmt.Sprintf("Selling everything at Jita would take about %s at a %d%% share of daily volume.", fmtDays(*v.TTLDays), int(LiquidationShare*100)))
		case v.TTLDays != nil && *v.TTLDays <= 1:
			tag("FAST_SELL")
		}
		if v.Volatility != nil && *v.Volatility > 8 {
			risk += 6
			tag("VOLATILE")
			warn(fmt.Sprintf("Prices of the main items swing %.1f%% a day.", *v.Volatility))
		}
		liquidity = LiquidityScore(v.TTLDays)
		confidence += 10 * (v.HistoryCover - 0.5)
		if c.RegionID != ReferenceRegion {
			tag("NEEDS_HAULING")
		}
	}
	o.MarginPct = margin

	if watched {
		tag("WATCHLIST_ITEM")
		confidence += 8
	}
	if o.HoursLeft < 6 {
		if c.Type == "auction" {
			tag("AUCTION_ENDING_SOON")
		} else {
			tag("ENDING_SOON")
		}
		confidence += 3
	}

	o.Risk = clamp(risk, 0, 100)
	o.Confidence = clamp(confidence-o.Risk*0.25, 0, 100)
	o.LiquidityScore = clamp(liquidity, 0, 100)
	o.Score = opportunityScore(o.NetProfit, margin, o.Confidence, o.LiquidityScore, o.Risk, watched, o.HoursLeft)

	switch c.Type {
	case "courier":
		o.Classification = "low_reward"
		if c.Reward >= 20e6 && o.Risk < 40 {
			o.Classification = "worth_checking"
		}
	default:
		o.Classification = "unknown"
		if o.NetProfit != nil && o.Valued {
			switch {
			case *o.NetProfit > 0 && margin != nil && *margin >= 15:
				o.Classification = "underpriced"
			case *o.NetProfit > 0:
				o.Classification = "fair_positive"
			case *o.NetProfit < 0:
				o.Classification = "overpriced"
			}
		}
	}
	o.Tags = dedupe(tags)
	if o.Tags == nil {
		o.Tags = []string{}
	}
	o.Warnings = warns
	if o.Warnings == nil {
		o.Warnings = []string{}
	}
	o.Why = explain(&o, p)
	return o
}

// opportunityScore is EVE Contract Radar's 0-100 rollup: 35% margin, 25% net
// profit, 15% confidence, 10% liquidity, 10% time remaining, 5% watchlist,
// minus risk penalties.
func opportunityScore(net, margin *float64, confidence, liquidity, risk float64, watched bool, hoursLeft float64) float64 {
	m, n := 0.0, 0.0
	if margin != nil {
		m = clamp(*margin/50*100, 0, 100)
	}
	if net != nil {
		n = clamp(*net/1e9*100, 0, 100)
	}
	timeScore := 50.0
	switch {
	case hoursLeft < 1:
		timeScore = 25
	case hoursLeft <= 24:
		timeScore = 85
	case hoursLeft <= 72:
		timeScore = 65
	}
	w := 0.0
	if watched {
		w = 100
	}
	s := 0.35*m + 0.25*n + 0.15*confidence + 0.10*liquidity + 0.10*timeScore + 0.05*w - 0.45*risk
	return math.Round(clamp(s, 0, 100)*100) / 100
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func fmtDays(d float64) string {
	switch {
	case d >= MaxTTLDays:
		return "a year or more"
	case d*24 < 1.5:
		return "under 2 hours"
	case d < 1:
		return fmt.Sprintf("%.0f hours", d*24)
	default:
		return fmt.Sprintf("%.1f days", d)
	}
}

func fmtISK(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1e9:
		return fmt.Sprintf("%.2fB", v/1e9)
	case a >= 1e6:
		return fmt.Sprintf("%.1fM", v/1e6)
	case a >= 1e3:
		return fmt.Sprintf("%.0fK", v/1e3)
	}
	return fmt.Sprintf("%.0f", v)
}

func explain(o *Opportunity, p ContractParams) string {
	var parts []string
	if o.Type == "courier" {
		parts = append(parts, fmt.Sprintf("Reward is %s ISK", fmtISK(o.Reward)))
		if o.RewardCollPct != nil {
			parts[0] += fmt.Sprintf(" (%.1f%% of collateral)", *o.RewardCollPct)
		}
		if o.ISKPerJump != nil {
			parts[0] += fmt.Sprintf(", %s ISK per jump", fmtISK(*o.ISKPerJump))
		}
		parts[0] += "."
	} else if o.NetProfit != nil && o.Value != nil {
		how := "listing at the Jita 4-4 sell price after sales tax and broker fee"
		if p.Mode == "instant" {
			how = "selling into Jita 4-4 buy orders after sales tax"
		}
		parts = append(parts, fmt.Sprintf("Estimated net profit is %s ISK %s.", fmtISK(*o.NetProfit), how))
		if o.Cost > 0 {
			parts = append(parts, fmt.Sprintf("The asking price is %.1f%% of the market value.", o.Cost / *o.Value * 100))
		}
		if o.TTLDays != nil {
			parts = append(parts, fmt.Sprintf("Liquidating takes about %s.", fmtDays(*o.TTLDays)))
		}
	}
	parts = append(parts, fmt.Sprintf("Confidence %.0f/100, risk %.0f/100.", o.Confidence, o.Risk))
	if len(o.Tags) > 0 {
		parts = append(parts, "Tags: "+strings.Join(o.Tags, ", ")+".")
	}
	return strings.Join(parts, " ")
}

// ---------------------------------------------------------------------------
// In-memory contract state

// contractState is every active contract, valued with the latest prices.
type contractState struct {
	at        time.Time
	contracts []Contract
	items     map[int64][]ContractItem
	types     map[int]Type
	quotes    map[int]Quote
	liq       map[int]*Liquidity
	values    map[int64]ContractValue
	names     map[int64]EveName
	tracked   map[int]bool
	regions   map[int]Region
	category  map[int]string // type id -> root market group name
}

type bpcModel struct {
	res *BPCValueResult
}

type contractCache struct {
	mu    sync.Mutex
	state *contractState
	// BPC modelled values are cached by blueprint/ME/TE/runs so repeated
	// contract scans and detail views do not recompute the same build cost.
	bpcMu    sync.Mutex
	industry *Industry
	bpc      map[string]*bpcModel
}

const maxContractBPCCache = 500

// bpcValue computes (and caches) the modelled value of one blueprint copy.
func (a *Analysis) bpcValue(ctx context.Context, blueprintID, me, te, runs int) *BPCValueResult {
	if blueprintID <= 0 {
		return nil
	}
	if runs <= 0 {
		runs = 1
	}
	if runs > 1000 {
		runs = 1000
	}
	if me < 0 {
		me = 0
	} else if me > 10 {
		me = 10
	}
	if te < 0 {
		te = 0
	} else if te > 20 {
		te = 20
	}
	key := fmt.Sprintf("%d:%d:%d:%d", blueprintID, me, te, runs)
	a.cc.bpcMu.Lock()
	if a.cc.bpc == nil {
		a.cc.bpc = map[string]*bpcModel{}
	}
	if m, ok := a.cc.bpc[key]; ok {
		a.cc.bpcMu.Unlock()
		if m == nil {
			return nil
		}
		return m.res
	}
	if len(a.cc.bpc) >= maxContractBPCCache {
		a.cc.bpcMu.Unlock()
		return nil
	}
	if a.cc.industry == nil {
		a.cc.industry = NewIndustryWithStores(a.stores)
	}
	ind := a.cc.industry
	a.cc.bpcMu.Unlock()
	res, err := ind.BPCValue(ctx, blueprintID, me, te, runs, ReferenceRegion)
	if err != nil {
		res = nil
	}
	a.cc.bpcMu.Lock()
	a.cc.bpc[key] = &bpcModel{res: res}
	a.cc.bpcMu.Unlock()
	return res
}

// enrichBPC adds the modelled BPC value to blueprint-copy lines and the
// contract totals without changing the canonical market value fields.
func (a *Analysis) enrichBPC(ctx context.Context, v *ContractValue, lines []ValuedLine) {
	if v == nil {
		return
	}
	v.BPCModelledTotal = 0
	v.BPCModelledLines = 0
	for i := range lines {
		ln := &lines[i]
		if !ln.BPC || !ln.Included {
			continue
		}
		me, te, runs := 0, 0, 1
		if ln.ME != nil {
			me = *ln.ME
		}
		if ln.TE != nil {
			te = *ln.TE
		}
		if ln.Runs != nil && *ln.Runs > 0 {
			runs = *ln.Runs
		}
		res := a.bpcValue(ctx, ln.TypeID, me, te, runs)
		if res == nil {
			continue
		}
		qty := float64(ln.Quantity)
		if qty < 1 {
			qty = 1
		}
		val := res.ModeledValue * qty
		ln.BPCModelledValue = ptr(val)
		ln.BPCModelledConfidence = ptr(res.Confidence)
		ln.BPCResearchPremium = ptr(res.ResearchPremium * qty)
		ln.BPCModelledNote = "modelled blueprint-copy value; shown separately from market value"
		v.BPCModelledLines++
		v.BPCModelledTotal += val
	}
	v.ValueSellWithBPC = v.ValueSell + v.BPCModelledTotal
}

const contractStateTTL = 2 * time.Minute

// contracts returns the cached contract state, rebuilding it when stale.
func (a *Analysis) contractState(ctx context.Context) (*contractState, error) {
	a.cc.mu.Lock()
	defer a.cc.mu.Unlock()
	if a.cc.state != nil && time.Since(a.cc.state.at) < contractStateTTL {
		return a.cc.state, nil
	}
	st, err := a.loadContractState(ctx)
	if err != nil {
		return nil, err
	}
	a.cc.state = st
	return st, nil
}

// InvalidateContracts drops the cached contract state.
func (a *Analysis) InvalidateContracts() {
	a.cc.mu.Lock()
	a.cc.state = nil
	a.cc.mu.Unlock()
	a.cc.bpcMu.Lock()
	a.cc.bpc = nil
	a.cc.bpcMu.Unlock()
}

func (a *Analysis) loadContractState(ctx context.Context) (*contractState, error) {
	now := time.Now()
	st := &contractState{at: now}
	var err error
	if st.contracts, err = a.contracts.ActiveContracts(ctx); err != nil {
		return nil, err
	}
	if st.items, err = a.contracts.ActiveContractItems(ctx); err != nil {
		return nil, err
	}
	typeSet := map[int]bool{}
	for _, list := range st.items {
		for _, it := range list {
			typeSet[it.TypeID] = true
		}
	}
	typeIDs := make([]int, 0, len(typeSet))
	for id := range typeSet {
		typeIDs = append(typeIDs, id)
	}
	sort.Ints(typeIDs)
	if st.types, err = a.DB.GetTypes(ctx, typeIDs); err != nil {
		return nil, err
	}
	if st.quotes, err = a.contractQuotes(ctx, typeIDs); err != nil {
		return nil, err
	}
	if st.liq, err = a.liquidityFor(ctx, typeIDs, now); err != nil {
		return nil, err
	}
	st.values = make(map[int64]ContractValue, len(st.contracts))
	var nameIDs []int64
	for i := range st.contracts {
		c := &st.contracts[i]
		nameIDs = append(nameIDs, c.StartLocationID, c.EndLocationID, c.IssuerID)
		if c.ItemsStatus != "ok" {
			continue
		}
		v, lines := ValueContract(c, st.items[c.ContractID], st.quotes, st.liq, st.types, now)
		a.enrichBPC(ctx, &v, lines)
		st.values[c.ContractID] = v
	}
	if st.names, err = a.DB.Names(ctx, uniq64(nameIDs)); err != nil {
		return nil, err
	}
	tracked, err := a.DB.TrackedTypes(ctx)
	if err != nil {
		return nil, err
	}
	st.tracked = map[int]bool{}
	for _, t := range tracked {
		st.tracked[t.TypeID] = true
	}
	if st.regions, err = a.Regions(ctx); err != nil {
		return nil, err
	}
	st.category = map[int]string{}
	byGroup := map[int]string{}
	for id, t := range st.types {
		if t.MarketGroupID == nil {
			continue
		}
		g := *t.MarketGroupID
		name, ok := byGroup[g]
		if !ok {
			if path, err := a.GroupPath(ctx, g); err == nil && len(path) > 0 {
				name = path[0].Name
			}
			byGroup[g] = name
		}
		if name != "" {
			st.category[id] = name
		}
	}
	return st, nil
}

func uniq64(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := ids[:0:0]
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// contractQuotes returns Jita 4-4 prices, falling back to The Forge.
func (a *Analysis) contractQuotes(ctx context.Context, typeIDs []int) (map[int]Quote, error) {
	out := make(map[int]Quote, len(typeIDs))
	if len(typeIDs) == 0 {
		return out, nil
	}
	set := func(s Snapshot, src string) {
		q := Quote{Sell: refPrice(&s), Buy: s.BuyP5, Source: src}
		if q.Buy == nil {
			q.Buy = s.BuyMax
		}
		if q.Sell == nil && q.Buy == nil {
			return
		}
		out[s.TypeID] = q
	}
	hub, err := a.DB.CurrentSnapshotsForTypes(ctx, typeIDs, []int{ReferenceHub})
	if err != nil {
		return nil, err
	}
	for _, s := range hub {
		set(s, "Jita 4-4")
	}
	var missing []int
	for _, id := range typeIDs {
		if q, ok := out[id]; !ok || q.Sell == nil {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		reg, err := a.DB.CurrentSnapshotsForTypes(ctx, missing, []int{ReferenceRegion})
		if err != nil {
			return nil, err
		}
		for _, s := range reg {
			if q, ok := out[s.TypeID]; ok && q.Sell == nil {
				q.Sell, q.Source = refPrice(&s), "The Forge"
				out[s.TypeID] = q
			} else if !ok {
				set(s, "The Forge")
			}
		}
	}
	return out, nil
}

// liquidityFor computes liquidity from The Forge history. Types whose history
// was fetched but never trades get zero velocity (illiquid); types never
// fetched are absent (unknown).
func (a *Analysis) liquidityFor(ctx context.Context, typeIDs []int, now time.Time) (map[int]*Liquidity, error) {
	out := map[int]*Liquidity{}
	if len(typeIDs) == 0 {
		return out, nil
	}
	fetched, err := a.DB.HistoryFetchedAtRegion(ctx, LiquidityRegion, typeIDs)
	if err != nil {
		return nil, err
	}
	from := now.UTC().AddDate(0, 0, -LiquidityWindowDays).Format("2006-01-02")
	series, err := a.DB.HistorySeries(ctx, LiquidityRegion, typeIDs, from)
	if err != nil {
		return nil, err
	}
	for _, id := range typeIDs {
		rows, ok := series[id]
		if _, f := fetched[id]; !ok && !f {
			continue
		}
		l := ComputeLiquidity(id, rows, LiquidityWindowDays, now)
		out[id] = &l
	}
	return out, nil
}

// RevalueContracts values every active contract and stores the results.
func (a *Analysis) RevalueContracts(ctx context.Context) (int, error) {
	a.InvalidateContracts()
	st, err := a.contractState(ctx)
	if err != nil {
		return 0, err
	}
	vals := make([]ContractValue, 0, len(st.values))
	for _, v := range st.values {
		vals = append(vals, v)
	}
	return len(vals), a.contracts.SaveContractValues(ctx, vals)
}

// ContractTypesByValue lists item types on active contracts, most ISK first.
func (a *Analysis) ContractTypesByValue(ctx context.Context, limit int) ([]int, error) {
	st, err := a.contractState(ctx)
	if err != nil {
		return nil, err
	}
	val := map[int]float64{}
	for _, list := range st.items {
		for _, it := range list {
			if !it.Included || it.BPC {
				continue
			}
			p := 1.0
			if q := st.quotes[it.TypeID]; q.Sell != nil {
				p = *q.Sell
			} else if t := st.types[it.TypeID]; t.AveragePrice != nil {
				p = *t.AveragePrice
			}
			val[it.TypeID] += p * float64(it.Quantity)
		}
	}
	ids := make([]int, 0, len(val))
	for id := range val {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return val[ids[i]] > val[ids[j]] })
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}

// opportunity evaluates a contract of the state and fills display names.
func (st *contractState) opportunity(c *Contract, p ContractParams, now time.Time) Opportunity {
	var v *ContractValue
	if val, ok := st.values[c.ContractID]; ok {
		v = &val
	}
	watched := false
	for _, it := range st.items[c.ContractID] {
		if it.Included && st.tracked[it.TypeID] {
			watched = true
			break
		}
	}
	o := EvaluateContract(c, v, p, watched, now)
	o.RegionName = st.regions[c.RegionID].Name
	if o.TopTypeID != 0 {
		o.TopTypeName = st.types[o.TopTypeID].Name
		o.Category = st.category[o.TopTypeID]
	}
	o.StartName = st.locationName(c.StartLocationID)
	if c.Type == "courier" {
		o.EndName = st.locationName(c.EndLocationID)
	}
	o.IssuerName = st.names[c.IssuerID].Name
	return o
}

func (st *contractState) locationName(id int64) string {
	if n, ok := st.names[id]; ok && n.Name != "" {
		return n.Name
	}
	if id >= 1_000_000_000_000 {
		return fmt.Sprintf("Structure %d", id)
	}
	if id > 0 {
		return fmt.Sprintf("Location %d", id)
	}
	return ""
}

// ---------------------------------------------------------------------------
// Opportunities

// OpportunityFilter selects and sorts opportunities.
type OpportunityFilter struct {
	ContractParams
	Regions   []int    `json:"regions,omitempty"`
	Types     []string `json:"types,omitempty"`
	MinProfit float64  `json:"min_profit"`
	MinMargin float64  `json:"min_margin"`
	MaxMargin float64  `json:"max_margin"` // 0 = no cap
	MaxTTL    float64  `json:"max_ttl"`    // days, 0 = any
	MaxRisk   float64  `json:"max_risk"`   // 0 = any
	MaxCost   float64  `json:"max_cost"`   // 0 = any
	Query     string   `json:"q,omitempty"`
	Sort      string   `json:"sort"`
	Limit     int      `json:"limit"`
	Unvalued  bool     `json:"include_unvalued"`
}

// ContractOpportunities returns matching opportunities and the match count.
func (a *Analysis) ContractOpportunities(ctx context.Context, f OpportunityFilter) ([]Opportunity, int, error) {
	st, err := a.contractState(ctx)
	if err != nil {
		return nil, 0, err
	}
	now := time.Now()
	regionOK := setOf(f.Regions)
	typeOK := map[string]bool{}
	for _, t := range f.Types {
		typeOK[t] = true
	}
	q := strings.ToLower(strings.TrimSpace(f.Query))
	var out []Opportunity
	for i := range st.contracts {
		c := &st.contracts[i]
		if len(regionOK) > 0 && !regionOK[c.RegionID] {
			continue
		}
		if len(typeOK) > 0 && !typeOK[c.Type] {
			continue
		}
		if c.Type != "courier" && c.Type != "item_exchange" && c.Type != "auction" {
			continue
		}
		o := st.opportunity(c, f.ContractParams, now)
		if !o.Valued && c.Type != "courier" && !f.Unvalued {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(o.Title+" "+o.TopTypeName+" "+o.RegionName+" "+o.StartName+" "+o.EndName), q) {
			continue
		}
		if f.MinProfit != 0 && (o.NetProfit == nil || *o.NetProfit < f.MinProfit) {
			continue
		}
		if f.MinMargin != 0 && (o.MarginPct == nil || *o.MarginPct < f.MinMargin) {
			continue
		}
		if f.MaxMargin > 0 && o.MarginPct != nil && *o.MarginPct > f.MaxMargin {
			continue
		}
		if f.MaxTTL > 0 && c.Type != "courier" && (o.TTLDays == nil || *o.TTLDays > f.MaxTTL) {
			continue
		}
		if f.MaxRisk > 0 && o.Risk > f.MaxRisk {
			continue
		}
		if f.MaxCost > 0 && o.Cost > f.MaxCost {
			continue
		}
		out = append(out, o)
	}
	sortOpportunities(out, f.Sort)
	total := len(out)
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, total, nil
}

func setOf(ids []int) map[int]bool {
	m := map[int]bool{}
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func val(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}

func sortOpportunities(out []Opportunity, by string) {
	key := func(o *Opportunity) float64 {
		switch by {
		case "profit":
			return val(o.NetProfit, math.Inf(-1))
		case "margin":
			return val(o.MarginPct, math.Inf(-1))
		case "ttl":
			return -val(o.TTLDays, math.Inf(1))
		case "expires":
			return -o.HoursLeft
		case "value":
			return val(o.ValueSell, 0)
		case "risk_adjusted":
			return val(o.Profit1Sigma, math.Inf(-1))
		case "isk_per_jump":
			return val(o.ISKPerJump, math.Inf(-1))
		default:
			return o.Score
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		ki, kj := key(&out[i]), key(&out[j])
		if ki != kj {
			return ki > kj
		}
		return val(out[i].NetProfit, 0) > val(out[j].NetProfit, 0)
	})
}

// ---------------------------------------------------------------------------
// Contract detail

// ContractDetail is one contract with valued lines and its liquidation curve.
type ContractDetail struct {
	Contract    Contract           `json:"contract"`
	Opportunity Opportunity        `json:"opportunity"`
	Value       *ContractValue     `json:"value,omitempty"`
	Lines       []ValuedLine       `json:"lines"`
	Curve       []LiquidationPoint `json:"liquidation_curve"`
	Params      ContractParams     `json:"params"`
	SpaceClass  string             `json:"space_class"`
}

// LiquidationPoint is the share of a contract's value sold after Day days.
type LiquidationPoint struct {
	Day   float64 `json:"day"`
	Value float64 `json:"value"`
	Share float64 `json:"share"`
}

// ContractDetail values one contract (active or not) with the latest prices.
func (a *Analysis) ContractDetail(ctx context.Context, id int64, p ContractParams) (*ContractDetail, error) {
	c, err := a.contracts.GetContract(ctx, id)
	if err != nil || c == nil {
		return nil, err
	}
	items, err := a.contracts.ContractItems(ctx, id)
	if err != nil {
		return nil, err
	}
	typeSet := map[int]bool{}
	for _, it := range items {
		typeSet[it.TypeID] = true
	}
	var typeIDs []int
	for t := range typeSet {
		typeIDs = append(typeIDs, t)
	}
	sort.Ints(typeIDs)
	now := time.Now()
	st := &contractState{at: now, items: map[int64][]ContractItem{id: items}, tracked: map[int]bool{}, values: map[int64]ContractValue{}, category: map[int]string{}}
	if st.types, err = a.DB.GetTypes(ctx, typeIDs); err != nil {
		return nil, err
	}
	if st.quotes, err = a.contractQuotes(ctx, typeIDs); err != nil {
		return nil, err
	}
	if st.liq, err = a.liquidityFor(ctx, typeIDs, now); err != nil {
		return nil, err
	}
	if st.names, err = a.DB.Names(ctx, []int64{c.StartLocationID, c.EndLocationID, c.IssuerID}); err != nil {
		return nil, err
	}
	if st.regions, err = a.Regions(ctx); err != nil {
		return nil, err
	}
	if tracked, err := a.DB.TrackedTypes(ctx); err == nil {
		for _, t := range tracked {
			st.tracked[t.TypeID] = true
		}
	}
	out := &ContractDetail{Contract: *c, Params: p, SpaceClass: st.regions[c.RegionID].SpaceClass, Lines: []ValuedLine{}, Curve: []LiquidationPoint{}}
	if c.ItemsStatus == "ok" {
		v, lines := ValueContract(c, items, st.quotes, st.liq, st.types, now)
		a.enrichBPC(ctx, &v, lines)
		st.values[id] = v
		out.Value, out.Lines = &v, lines
		out.Curve = liquidationCurve(lines, v.ValueSell)
	}
	for _, t := range typeIDs {
		if tt, ok := st.types[t]; ok && tt.MarketGroupID != nil {
			if path, err := a.GroupPath(ctx, *tt.MarketGroupID); err == nil && len(path) > 0 {
				st.category[t] = path[0].Name
			}
		}
	}
	out.Opportunity = st.opportunity(c, p, now)
	sort.SliceStable(out.Lines, func(i, j int) bool { return out.Lines[i].LineSell > out.Lines[j].LineSell })
	return out, nil
}

// liquidationCurve sums, per day, the value sold when every type sells at
// LiquidationShare of its daily volume in parallel.
func liquidationCurve(lines []ValuedLine, total float64) []LiquidationPoint {
	if total <= 0 {
		return []LiquidationPoint{}
	}
	type tv struct{ ttl, val float64 }
	byType := map[int]*tv{}
	horizon := 1.0
	for _, ln := range lines {
		if !ln.Priced || ln.TTLDays == nil {
			continue
		}
		t := byType[ln.TypeID]
		if t == nil {
			t = &tv{ttl: *ln.TTLDays}
			byType[ln.TypeID] = t
		}
		t.val += ln.LineSell
		if *ln.TTLDays < MaxTTLDays {
			horizon = math.Max(horizon, *ln.TTLDays)
		}
	}
	horizon = math.Min(math.Ceil(horizon), 90)
	steps := 30.0
	var out []LiquidationPoint
	for i := 0.0; i <= steps; i++ {
		d := horizon * i / steps
		sold := 0.0
		for _, t := range byType {
			if t.ttl <= 0 {
				sold += t.val
			} else {
				sold += t.val * math.Min(1, d/t.ttl)
			}
		}
		out = append(out, LiquidationPoint{Day: math.Round(d*100) / 100, Value: sold, Share: sold / total})
	}
	return out
}

// ---------------------------------------------------------------------------
// Indexes and overview

// RegionContractStats aggregates the contracts of a region (RegionID 0 = all).
type RegionContractStats struct {
	RegionID     int      `json:"region_id"`
	RegionName   string   `json:"region_name"`
	SpaceClass   string   `json:"space_class,omitempty"`
	Active       int      `json:"active"`
	ItemExchange int      `json:"item_exchange"`
	Auctions     int      `json:"auctions"`
	Couriers     int      `json:"couriers"`
	Valued       int      `json:"valued"`
	Indexed      int      `json:"indexed"`
	ListedISK    float64  `json:"listed_isk"`
	ValueSell    float64  `json:"value_sell"`
	PriceIndex   *float64 `json:"price_index"`  // asking price vs Jita value, x100 (geometric, √value weighted)
	LiquidIndex  *float64 `json:"liquid_index"` // % of contract value sellable at Jita within 7 days
	MedianTTL    *float64 `json:"median_ttl"`
	Profitable   int      `json:"profitable"`
	ProfitTotal  float64  `json:"profit_total"`
	CourierISK   float64  `json:"courier_rewards"`
}

type indexAcc struct {
	lw, w     float64
	n         int
	liq, liqW float64
	ttls      []float64
}

// addPrice adds a contract to the price index. Asks above 4x or below a
// quarter of the market value are trolls or bait, not prices, and are skipped.
func (x *indexAcc) addPrice(cost, value float64) {
	r := cost / value
	if r > 4 || r < 0.25 {
		return
	}
	w := math.Sqrt(value)
	x.lw += w * math.Log(r)
	x.w += w
	x.n++
}

func (x *indexAcc) price() *float64 {
	if x.n < 5 || x.w == 0 {
		return nil
	}
	return ptr(math.Exp(x.lw/x.w) * 100)
}

func (x *indexAcc) liquid() *float64 {
	if x.liqW == 0 {
		return nil
	}
	return ptr(x.liq / x.liqW * 100)
}

// indexable reports whether a contract enters the price index: a fully
// priced item exchange worth at least 1M with nothing requested in return
// and no researched blueprints (those rightly sell above the market price of
// unresearched originals).
func indexable(c *Contract, v *ContractValue) bool {
	return c.Type == "item_exchange" && v.ItemsTotal > 0 && v.ItemsPriced == v.ItemsTotal && v.BPCs == 0 && v.Researched == 0 &&
		v.WantedItems == 0 && v.ValueSell >= 1e6 && c.Cost() > 0
}

// profitable counts an opportunity as real profit: positive, not bait-like,
// and (for items) mostly backed by Jita trade history.
func profitable(o *Opportunity) bool {
	if o.Type != "courier" && (o.HistoryCover == nil || *o.HistoryCover < 0.5 || (o.TTLDays != nil && *o.TTLDays >= 180)) {
		return false
	}
	return o.NetProfit != nil && *o.NetProfit > 0 && o.Risk < 50 && (o.MarginPct == nil || *o.MarginPct <= 300)
}

func (st *contractState) regionStats(p ContractParams, now time.Time) (map[int]*RegionContractStats, map[int]*indexAcc) {
	stats := map[int]*RegionContractStats{0: {RegionID: 0, RegionName: "All scanned regions"}}
	accs := map[int]*indexAcc{0: {}}
	get := func(id int) (*RegionContractStats, *indexAcc) {
		s, ok := stats[id]
		if !ok {
			r := st.regions[id]
			s = &RegionContractStats{RegionID: id, RegionName: r.Name, SpaceClass: r.SpaceClass}
			stats[id] = s
			accs[id] = &indexAcc{}
		}
		return s, accs[id]
	}
	for i := range st.contracts {
		c := &st.contracts[i]
		rs, ra := get(c.RegionID)
		all, aa := stats[0], accs[0]
		for _, s := range []*RegionContractStats{rs, all} {
			s.Active++
			switch c.Type {
			case "item_exchange":
				s.ItemExchange++
				s.ListedISK += c.Cost()
			case "auction":
				s.Auctions++
				s.ListedISK += c.Cost()
			case "courier":
				s.Couriers++
				s.CourierISK += c.Reward
			}
		}
		v, ok := st.values[c.ContractID]
		if !ok {
			continue
		}
		o := st.opportunity(c, p, now)
		for _, s := range []*RegionContractStats{rs, all} {
			s.Valued++
			s.ValueSell += v.ValueSell
			if profitable(&o) {
				s.Profitable++
				s.ProfitTotal += *o.NetProfit
			}
		}
		for _, a := range []*indexAcc{ra, aa} {
			if indexable(c, &v) {
				a.addPrice(c.Cost(), v.ValueSell)
			}
			if v.ValueSell > 0 && v.HistoryCover >= 0.5 {
				a.liq += v.ValueSell * v.Liquid7d
				a.liqW += v.ValueSell
				if v.TTLDays != nil {
					a.ttls = append(a.ttls, *v.TTLDays)
				}
			}
		}
	}
	for id, s := range stats {
		a := accs[id]
		s.Indexed = a.n
		s.PriceIndex, s.LiquidIndex, s.MedianTTL = a.price(), a.liquid(), median(a.ttls)
	}
	return stats, accs
}

// CategoryIndex is the price index of contracts whose main item belongs to a
// root market category.
type CategoryIndex struct {
	Category   string   `json:"category"`
	PriceIndex *float64 `json:"price_index"`
	Contracts  int      `json:"contracts"`
	ValueSell  float64  `json:"value_sell"`
	MedianTTL  *float64 `json:"median_ttl"`
}

// Bucket is a histogram bin.
type Bucket struct {
	Label string  `json:"label"`
	Count int     `json:"count"`
	Value float64 `json:"value"`
}

// ScatterPoint is one contract on the risk/reward chart.
type ScatterPoint struct {
	ContractID int64    `json:"contract_id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Risk       float64  `json:"risk"`
	NetProfit  float64  `json:"net_profit"`
	MarginPct  *float64 `json:"margin_pct"`
	TTLDays    *float64 `json:"ttl_days"`
	Score      float64  `json:"score"`
}

// ContractOverview feeds the contracts dashboard.
type ContractOverview struct {
	Params     ContractParams        `json:"params"`
	LastScan   string                `json:"last_scan"`
	ComputedAt string                `json:"computed_at"`
	Totals     RegionContractStats   `json:"totals"`
	Regions    []RegionContractStats `json:"regions"`
	Categories []CategoryIndex       `json:"categories"`
	Margins    []Bucket              `json:"margin_distribution"`
	TTL        []Bucket              `json:"ttl_distribution"`
	Scatter    []ScatterPoint        `json:"risk_reward"`
	Top        []Opportunity         `json:"top"`
	TypeMix    []Bucket              `json:"type_mix"`
	Pending    int                   `json:"items_pending"`
}

var marginEdges = []struct {
	label string
	hi    float64
}{{"< -25%", -25}, {"-25–0%", 0}, {"0–10%", 10}, {"10–25%", 25}, {"25–50%", 50}, {"50–100%", 100}, {"100%+", math.Inf(1)}}

var ttlEdges = []struct {
	label string
	hi    float64
}{{"< 1 day", 1}, {"1–3 days", 3}, {"3–7 days", 7}, {"1–2 weeks", 14}, {"2–4 weeks", 30}, {"1–3 months", 90}, {"3+ months", math.Inf(1)}}

// ContractOverview summarises the contract market for the dashboard.
func (a *Analysis) ContractOverview(ctx context.Context, p ContractParams, regionID int) (*ContractOverview, error) {
	st, err := a.contractState(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := &ContractOverview{Params: p, ComputedAt: st.at.UTC().Format(time.RFC3339)}
	out.LastScan, _ = a.contracts.LastContractScan(ctx)
	stats, _ := st.regionStats(p, now)
	out.Totals = *stats[0]
	if regionID > 0 {
		if s, ok := stats[regionID]; ok {
			out.Totals = *s
		} else {
			out.Totals = RegionContractStats{RegionID: regionID, RegionName: st.regions[regionID].Name}
		}
	}
	for id, s := range stats {
		if id != 0 {
			out.Regions = append(out.Regions, *s)
		}
	}
	sort.Slice(out.Regions, func(i, j int) bool { return out.Regions[i].Active > out.Regions[j].Active })

	out.Margins = make([]Bucket, len(marginEdges))
	for i, e := range marginEdges {
		out.Margins[i].Label = e.label
	}
	out.TTL = make([]Bucket, len(ttlEdges))
	for i, e := range ttlEdges {
		out.TTL[i].Label = e.label
	}
	cats := map[string]*indexAcc{}
	catStats := map[string]*CategoryIndex{}
	mix := map[string]*Bucket{}
	var opps []Opportunity
	for i := range st.contracts {
		c := &st.contracts[i]
		if regionID > 0 && c.RegionID != regionID {
			continue
		}
		if c.ItemsStatus == "pending" {
			out.Pending++
		}
		m := mix[c.Type]
		if m == nil {
			m = &Bucket{Label: c.Type}
			mix[c.Type] = m
		}
		m.Count++
		m.Value += c.Cost() + c.Reward
		v, ok := st.values[c.ContractID]
		if c.Type != "courier" && !ok {
			continue
		}
		o := st.opportunity(c, p, now)
		if o.Valued || c.Type == "courier" {
			opps = append(opps, o)
		}
		if !ok {
			continue
		}
		if o.MarginPct != nil {
			for i, e := range marginEdges {
				if *o.MarginPct < e.hi {
					out.Margins[i].Count++
					out.Margins[i].Value += v.ValueSell
					break
				}
			}
		}
		if v.TTLDays != nil && v.HistoryCover >= 0.5 {
			for i, e := range ttlEdges {
				if *v.TTLDays < e.hi {
					out.TTL[i].Count++
					out.TTL[i].Value += v.ValueSell
					break
				}
			}
		}
		if cat := o.Category; cat != "" {
			ca := cats[cat]
			if ca == nil {
				ca = &indexAcc{}
				cats[cat] = ca
				catStats[cat] = &CategoryIndex{Category: cat}
			}
			cs := catStats[cat]
			cs.Contracts++
			cs.ValueSell += v.ValueSell
			if indexable(c, &v) {
				ca.addPrice(c.Cost(), v.ValueSell)
			}
			if v.TTLDays != nil && v.HistoryCover >= 0.5 {
				ca.ttls = append(ca.ttls, *v.TTLDays)
			}
		}
	}
	for cat, cs := range catStats {
		cs.PriceIndex, cs.MedianTTL = cats[cat].price(), median(cats[cat].ttls)
		out.Categories = append(out.Categories, *cs)
	}
	sort.Slice(out.Categories, func(i, j int) bool { return out.Categories[i].ValueSell > out.Categories[j].ValueSell })
	for _, m := range mix {
		out.TypeMix = append(out.TypeMix, *m)
	}
	sort.Slice(out.TypeMix, func(i, j int) bool { return out.TypeMix[i].Count > out.TypeMix[j].Count })

	sortOpportunities(opps, "score")
	for i := range opps {
		o := &opps[i]
		if len(out.Top) < 12 && o.Type != "courier" && profitable(o) {
			out.Top = append(out.Top, *o)
		}
		if len(out.Scatter) < 400 && o.NetProfit != nil && o.Type != "courier" && *o.NetProfit > 0 {
			name := o.TopTypeName
			if o.Title != "" {
				name = o.Title
			}
			out.Scatter = append(out.Scatter, ScatterPoint{ContractID: o.ContractID, Name: name, Type: o.Type, Risk: o.Risk,
				NetProfit: *o.NetProfit, MarginPct: o.MarginPct, TTLDays: o.TTLDays, Score: o.Score})
		}
	}
	if out.Top == nil {
		out.Top = []Opportunity{}
	}
	if out.Scatter == nil {
		out.Scatter = []ScatterPoint{}
	}
	return out, nil
}

// RecordContractIndex stores today's index rows (regions and overall).
func (a *Analysis) RecordContractIndex(ctx context.Context) error {
	st, err := a.contractState(ctx)
	if err != nil {
		return err
	}
	stats, _ := st.regionStats(DefaultContractParams(), time.Now())
	day := time.Now().UTC().Format("2006-01-02")
	rows := make([]ContractIndexDay, 0, len(stats))
	for id, s := range stats {
		rows = append(rows, ContractIndexDay{Day: day, RegionID: id, PriceIndex: s.PriceIndex, LiquidIndex: s.LiquidIndex,
			MedianTTL: s.MedianTTL, Contracts: s.Active, Indexed: s.Indexed, ValueSell: s.ValueSell, Profitable: s.Profitable,
			ProfitTotal: s.ProfitTotal})
	}
	return a.contracts.UpsertContractIndexDays(ctx, rows)
}

// IndexSeries is the daily contract index of one region.
type IndexSeries struct {
	RegionID   int                `json:"region_id"`
	RegionName string             `json:"region_name"`
	Points     []ContractIndexDay `json:"points"`
}

// ContractIndexHistory returns the recorded daily indexes since `days` ago.
func (a *Analysis) ContractIndexHistory(ctx context.Context, days int) ([]IndexSeries, error) {
	rows, err := a.contracts.ContractIndexSeries(ctx, time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	regions, err := a.Regions(ctx)
	if err != nil {
		return nil, err
	}
	by := map[int]*IndexSeries{}
	var order []int
	for _, r := range rows {
		s := by[r.RegionID]
		if s == nil {
			name := regions[r.RegionID].Name
			if r.RegionID == 0 {
				name = "All scanned regions"
			}
			s = &IndexSeries{RegionID: r.RegionID, RegionName: name}
			by[r.RegionID] = s
			order = append(order, r.RegionID)
		}
		s.Points = append(s.Points, r)
	}
	sort.Ints(order)
	out := make([]IndexSeries, 0, len(order))
	for _, id := range order {
		out = append(out, *by[id])
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Items on contracts vs the market

// ContractItemStat compares single-item contracts of a type with the market.
type ContractItemStat struct {
	TypeID          int      `json:"type_id"`
	Name            string   `json:"name"`
	Category        string   `json:"category,omitempty"`
	Contracts       int      `json:"contracts"`
	Regions         int      `json:"regions"`
	Units           int64    `json:"units"`
	ListedISK       float64  `json:"listed_isk"`
	MinUnit         *float64 `json:"min_unit"` // Contract Price: cheapest unit price on single-type contracts
	MedianUnit      *float64 `json:"median_unit"`
	BestContractID  int64    `json:"best_contract_id"`
	MarketPrice     *float64 `json:"market_price"`     // cheapest live sell order in the region (all regions: anywhere)
	MarketRegionID  int      `json:"market_region_id"` // where MarketPrice was found
	ICWPrice        *float64 `json:"icw_price"`        // cheapest inferred contract-weighted unit price on multi-item contracts
	ICWMedian       *float64 `json:"icw_median"`
	ICWContracts    int      `json:"icw_contracts"`
	ICWContractID   int64    `json:"icw_contract_id"`
	ICWDiscountPct  *float64 `json:"icw_discount_pct"` // cheapest ICW price vs Jita sell
	JitaSell        *float64 `json:"jita_sell"`
	JitaBuy         *float64 `json:"jita_buy"`
	PriceNote       string   `json:"price_note,omitempty"` // why the Jita price was adjusted (thin market)
	DiscountPct     *float64 `json:"discount_pct"`         // median unit price vs Jita sell
	BestDiscountPct *float64 `json:"best_discount_pct"`    // cheapest unit price vs Jita sell
	Sales30         int      `json:"sales_30d"`            // single-item contracts that vanished before expiry
	SalesUnits30    int64    `json:"sales_units_30d"`
	DailyVolume     *float64 `json:"daily_volume"` // Jita market units/day
	Volatility      *float64 `json:"volatility"`
	TTLMedian       *float64 `json:"ttl_median"` // days to sell the median contract quantity at Jita
}

// InferredUnitPrices splits a multi-item contract's price across its types in
// proportion to their market value (the "ICW" price): a type worth 30% of the
// items' combined market value is taken to cost 30% of the contract price.
// unitSell holds the market unit price used for valuation. Contracts whose
// value cannot be fully attributed (unpriced items, blueprint copies,
// researched blueprints, items the issuer asks for) return nil, since their
// unknown share would inflate every other item's inferred price.
func InferredUnitPrices(c *Contract, v *ContractValue, items []ContractItem, unitSell map[int]float64) map[int]float64 {
	if c.Type != "item_exchange" || c.Cost() <= 0 || v.ValueSell <= 0 || v.DistinctTypes < 2 ||
		v.ItemsPriced != v.ItemsTotal || v.BPCs > 0 || v.Researched > 0 || v.WantedItems > 0 {
		return nil
	}
	out := map[int]float64{}
	for _, it := range items {
		u, ok := unitSell[it.TypeID]
		if !it.Included || !ok || u <= 0 {
			continue
		}
		// cost x (line value / total value) / quantity simplifies to this.
		out[it.TypeID] = c.Cost() * u / v.ValueSell
	}
	return out
}

// ContractItems aggregates single-type item exchange contracts per type.
func (a *Analysis) ContractItems(ctx context.Context, regionID, groupID int, q string, limit int) ([]ContractItemStat, error) {
	st, err := a.contractState(ctx)
	if err != nil {
		return nil, err
	}
	var groupOK map[int]bool
	if groupID > 0 {
		ids, err := a.Descendants(ctx, groupID)
		if err != nil {
			return nil, err
		}
		groupOK = setOf(ids)
	}
	q = strings.ToLower(strings.TrimSpace(q))
	type acc struct {
		units   []float64
		qtys    []float64
		total   int64
		listed  float64
		regions map[int]bool
		best    int64
		min     float64
		icw     []float64
		icwMin  float64
		icwBest int64
	}
	by := map[int]*acc{}
	get := func(id int) *acc {
		x := by[id]
		if x == nil {
			x = &acc{regions: map[int]bool{}, min: math.Inf(1), icwMin: math.Inf(1)}
			by[id] = x
		}
		return x
	}
	keep := func(id int) bool {
		t := st.types[id]
		if groupOK != nil && (t.MarketGroupID == nil || !groupOK[*t.MarketGroupID]) {
			return false
		}
		return q == "" || strings.Contains(strings.ToLower(t.Name), q)
	}
	// Market unit prices that weight multi-item contracts, as in ValueContract.
	unitSell := map[int]float64{}
	for i := range st.contracts {
		c := &st.contracts[i]
		if c.Type != "item_exchange" || (regionID > 0 && c.RegionID != regionID) {
			continue
		}
		v, ok := st.values[c.ContractID]
		if !ok {
			continue
		}
		if v.DistinctTypes > 1 {
			for _, it := range st.items[c.ContractID] {
				if _, seen := unitSell[it.TypeID]; !seen {
					sell, _, _ := FairPrice(st.quotes[it.TypeID], st.liq[it.TypeID], st.types[it.TypeID])
					unitSell[it.TypeID] = val(sell, 0)
				}
			}
			for id, unit := range InferredUnitPrices(c, &v, st.items[c.ContractID], unitSell) {
				if !keep(id) {
					continue
				}
				x := get(id)
				x.icw = append(x.icw, unit)
				if unit < x.icwMin {
					x.icwMin, x.icwBest = unit, c.ContractID
				}
			}
			continue
		}
		if !v.SingleType || v.BPCs > 0 || v.Researched > 0 || v.TopQty <= 0 || c.Cost() <= 0 || !keep(v.TopTypeID) {
			continue
		}
		x := get(v.TopTypeID)
		unit := c.Cost() / float64(v.TopQty)
		x.units = append(x.units, unit)
		x.qtys = append(x.qtys, float64(v.TopQty))
		x.total += v.TopQty
		x.listed += c.Cost()
		x.regions[c.RegionID] = true
		if unit < x.min {
			x.min, x.best = unit, c.ContractID
		}
	}
	sales, err := a.contracts.ContractSales(ctx, time.Now().UTC().AddDate(0, 0, -30).Format(time.RFC3339), regionID)
	if err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var marketRegions []int
	if regionID > 0 {
		marketRegions = []int{regionID}
	}
	snaps, err := a.DB.CurrentSnapshotsForTypes(ctx, ids, marketRegions)
	if err != nil {
		return nil, err
	}
	type mkt struct {
		price  float64
		region int
	}
	market := map[int]mkt{}
	for _, sn := range snaps {
		if sn.SellMin == nil || *sn.SellMin <= 0 {
			continue
		}
		if m, ok := market[sn.TypeID]; !ok || *sn.SellMin < m.price {
			market[sn.TypeID] = mkt{*sn.SellMin, sn.RegionID}
		}
	}
	out := make([]ContractItemStat, 0, len(by))
	for id, x := range by {
		s := ContractItemStat{TypeID: id, Name: st.types[id].Name, Category: st.category[id], Contracts: len(x.units),
			Regions: len(x.regions), Units: x.total, ListedISK: x.listed, BestContractID: x.best, ICWContracts: len(x.icw)}
		if s.Name == "" {
			s.Name = fmt.Sprintf("Type %d", id)
		}
		if m, ok := market[id]; ok {
			s.MarketPrice, s.MarketRegionID = ptr(m.price), m.region
		}
		if len(x.units) > 0 {
			s.MinUnit, s.MedianUnit = ptr(x.min), median(x.units)
		}
		if len(x.icw) > 0 {
			s.ICWPrice, s.ICWMedian, s.ICWContractID = ptr(x.icwMin), median(x.icw), x.icwBest
		}
		s.JitaSell, s.JitaBuy, s.PriceNote = FairPrice(st.quotes[id], st.liq[id], st.types[id])
		if s.JitaSell != nil && *s.JitaSell > 0 {
			if s.MinUnit != nil {
				s.DiscountPct = ptr((*s.MedianUnit / *s.JitaSell - 1) * 100)
				s.BestDiscountPct = ptr((*s.MinUnit / *s.JitaSell - 1) * 100)
			}
			if s.ICWPrice != nil {
				s.ICWDiscountPct = ptr((*s.ICWPrice / *s.JitaSell - 1) * 100)
			}
		}
		if sl, ok := sales[id]; ok {
			s.Sales30, s.SalesUnits30 = sl.Contracts, sl.Units
		}
		if l := st.liq[id]; l != nil {
			s.DailyVolume, s.Volatility = ptr(l.DailyVolume), l.Volatility
			if len(x.qtys) > 0 {
				s.TTLMedian = TimeToLiquidate(int64(*median(x.qtys)), l)
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].JitaSell == nil) != (out[j].JitaSell == nil) {
			return out[i].JitaSell != nil // items with a market price first
		}
		if out[i].Contracts != out[j].Contracts {
			return out[i].Contracts > out[j].Contracts
		}
		if out[i].ICWContracts != out[j].ICWContracts {
			return out[i].ICWContracts > out[j].ICWContracts
		}
		if out[i].ListedISK != out[j].ListedISK {
			return out[i].ListedISK > out[j].ListedISK
		}
		return out[i].TypeID < out[j].TypeID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Time to liquidate

// LiquidityRow describes how fast the items on contracts sell at Jita.
type LiquidityRow struct {
	TypeID       int      `json:"type_id"`
	Name         string   `json:"name"`
	Category     string   `json:"category,omitempty"`
	Contracts    int      `json:"contracts"`
	Units        int64    `json:"units"`      // on all contracts
	ValueSell    float64  `json:"value_sell"` // those units at Jita sell
	JitaSell     *float64 `json:"jita_sell"`
	PriceNote    string   `json:"price_note,omitempty"`
	DailyVolume  *float64 `json:"daily_volume"`
	DailyISK     *float64 `json:"daily_isk"`
	TradeDays    int      `json:"trade_days"`
	Volatility   *float64 `json:"volatility"`
	Trend        *float64 `json:"trend"`
	TTLTypical   *float64 `json:"ttl_typical"` // median quantity per contract
	TTLAll       *float64 `json:"ttl_all"`     // every unit on contracts
	PriceRisk    *float64 `json:"price_risk"`  // 1σ move while selling the typical quantity, %
	DaysOfSupply *float64 `json:"days_of_supply"`
	Band         string   `json:"band"`
}

// LiquidityReport is the time-to-liquidate view.
type LiquidityReport struct {
	Region     int            `json:"region"`
	Share      float64        `json:"share"`
	WindowDays int            `json:"window_days"`
	Rows       []LiquidityRow `json:"rows"`
	Bands      []Bucket       `json:"bands"` // value on contracts per liquidity band
	Coverage   float64        `json:"coverage"`
}

var bandOrder = []string{"instant", "fast", "normal", "slow", "illiquid", "unknown"}

// ContractLiquidity reports velocity, volatility and time to liquidate for the
// item types on active contracts.
func (a *Analysis) ContractLiquidity(ctx context.Context, regionID int, limit int) (*LiquidityReport, error) {
	st, err := a.contractState(ctx)
	if err != nil {
		return nil, err
	}
	type acc struct {
		contracts map[int64]bool
		units     int64
		qtys      []float64
	}
	by := map[int]*acc{}
	for i := range st.contracts {
		c := &st.contracts[i]
		if regionID > 0 && c.RegionID != regionID {
			continue
		}
		perType := map[int]int64{}
		for _, it := range st.items[c.ContractID] {
			if it.Included && !it.BPC {
				perType[it.TypeID] += it.Quantity
			}
		}
		for id, q := range perType {
			x := by[id]
			if x == nil {
				x = &acc{contracts: map[int64]bool{}}
				by[id] = x
			}
			x.contracts[c.ContractID] = true
			x.units += q
			x.qtys = append(x.qtys, float64(q))
		}
	}
	rep := &LiquidityReport{Region: regionID, Share: LiquidationShare, WindowDays: LiquidityWindowDays}
	bands := map[string]*Bucket{}
	for _, b := range bandOrder {
		bands[b] = &Bucket{Label: b}
	}
	var covered, total float64
	for id, x := range by {
		sell, _, note := FairPrice(st.quotes[id], st.liq[id], st.types[id])
		if sell == nil {
			continue
		}
		r := LiquidityRow{TypeID: id, Name: st.types[id].Name, Category: st.category[id], Contracts: len(x.contracts), Units: x.units,
			ValueSell: float64(x.units) * *sell, JitaSell: sell, PriceNote: note}
		l := st.liq[id]
		if l != nil {
			r.DailyVolume, r.DailyISK, r.TradeDays, r.Volatility, r.Trend = ptr(l.DailyVolume), ptr(l.DailyISK), l.TradeDays, l.Volatility, l.Trend
			r.TTLTypical = TimeToLiquidate(int64(math.Max(*median(x.qtys), 1)), l)
			r.TTLAll = TimeToLiquidate(x.units, l)
			r.PriceRisk = PriceRisk(l.Volatility, r.TTLTypical)
			if l.DailyVolume > 0 {
				r.DaysOfSupply = ptr(float64(x.units) / l.DailyVolume)
			}
			covered += r.ValueSell
		}
		total += r.ValueSell
		r.Band = LiquidityBand(r.TTLTypical)
		b := bands[r.Band]
		b.Count++
		b.Value += r.ValueSell
		rep.Rows = append(rep.Rows, r)
	}
	for _, b := range bandOrder {
		rep.Bands = append(rep.Bands, *bands[b])
	}
	if total > 0 {
		rep.Coverage = covered / total
	}
	sort.Slice(rep.Rows, func(i, j int) bool { return rep.Rows[i].ValueSell > rep.Rows[j].ValueSell })
	if limit > 0 && len(rep.Rows) > limit {
		rep.Rows = rep.Rows[:limit]
	}
	if rep.Rows == nil {
		rep.Rows = []LiquidityRow{}
	}
	return rep, nil
}
