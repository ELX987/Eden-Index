package service

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// Industry is the Industry Intelligence service: it owns the cached SDE graph
// and price snapshots shared by cost, tree, history, opportunity and plan
// calculations.
type Industry struct {
	DB *Database

	mu          sync.Mutex
	graph       *IndustryGraph
	graphAt     time.Time
	priceCache  map[int]priceCacheEntry
	globals     map[int]GlobalPrice
	globalsAt   time.Time
}

type priceCacheEntry struct {
	prices map[int]PriceQuote
	at     time.Time
}

func NewIndustry(db *Database) *Industry {
	return &Industry{DB: db, priceCache: map[int]priceCacheEntry{}}
}

// Invalidate drops cached graph and prices (used after an SDE or snapshot job).
func (ind *Industry) Invalidate() {
	ind.mu.Lock()
	ind.graph = nil
	ind.priceCache = map[int]priceCacheEntry{}
	ind.globals = nil
	ind.mu.Unlock()
}

// Graph returns the cached recipe graph.
func (ind *Industry) Graph(ctx context.Context) (*IndustryGraph, error) {
	ind.mu.Lock()
	if ind.graph != nil && time.Since(ind.graphAt) < 30*time.Second {
		g := ind.graph
		ind.mu.Unlock()
		return g, nil
	}
	ind.mu.Unlock()
	g, err := ind.DB.LoadIndustryGraph(ctx)
	if err != nil {
		return nil, err
	}
	ind.mu.Lock()
	ind.graph, ind.graphAt = g, time.Now()
	ind.mu.Unlock()
	return g, nil
}

// GlobalPrices returns CCP's average and adjusted prices, cached briefly.
func (ind *Industry) GlobalPrices(ctx context.Context) (map[int]GlobalPrice, error) {
	ind.mu.Lock()
	if ind.globals != nil && time.Since(ind.globalsAt) < 5*time.Minute {
		g := ind.globals
		ind.mu.Unlock()
		return g, nil
	}
	ind.mu.Unlock()
	rows, err := ind.DB.query(ctx, `SELECT type_id, COALESCE(adjusted_price,0), COALESCE(average_price,0) FROM types
		WHERE adjusted_price IS NOT NULL OR average_price IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]GlobalPrice{}
	for rows.Next() {
		var id int
		var adj, avg float64
		if err := rows.Scan(&id, &adj, &avg); err != nil {
			return nil, err
		}
		out[id] = GlobalPrice{Adjusted: adj, Average: avg}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ind.mu.Lock()
	ind.globals, ind.globalsAt = out, time.Now()
	ind.mu.Unlock()
	return out, nil
}

// LivePrices returns the current order-book quote for every type in a region
// or hub station, cached for a short period.
func (ind *Industry) LivePrices(ctx context.Context, locationID int) (map[int]PriceQuote, error) {
	if locationID <= 0 {
		locationID = ReferenceRegion
	}
	ind.mu.Lock()
	if e, ok := ind.priceCache[locationID]; ok && time.Since(e.at) < 2*time.Minute {
		p := e.prices
		ind.mu.Unlock()
		return p, nil
	}
	ind.mu.Unlock()
	var snaps []Snapshot
	var err error
	if _, ok := HubByID(locationID); ok {
		snaps, err = ind.DB.CurrentHubSnapshots(ctx, locationID, nil)
	} else {
		snaps, err = ind.DB.CurrentSnapshotsForRegion(ctx, locationID)
	}
	if err != nil {
		return nil, err
	}
	if len(snaps) == 0 && locationID != ReferenceRegion {
		// Fallback chain: use Jita 4-4 / The Forge prices when the requested
		// location has no snapshot yet.
		if _, ok := HubByID(ReferenceHub); ok {
			snaps, err = ind.DB.CurrentHubSnapshots(ctx, ReferenceHub, nil)
			if err != nil {
				return nil, err
			}
		}
	}
	out := make(map[int]PriceQuote, len(snaps))
	for _, s := range snaps {
		out[s.TypeID] = quoteFromSnapshot(s)
	}
	ind.mu.Lock()
	ind.priceCache[locationID] = priceCacheEntry{prices: out, at: time.Now()}
	ind.mu.Unlock()
	return out, nil
}

func quoteFromSnapshot(s Snapshot) PriceQuote {
	f := func(p *float64) float64 {
		if p == nil {
			return 0
		}
		return *p
	}
	q := PriceQuote{
		TypeID: s.TypeID, SellMin: f(s.SellMin), SellP5: f(s.SellP5),
		BuyMax: f(s.BuyMax), BuyP5: f(s.BuyP5), SellVolume: s.SellVolume, BuyVolume: s.BuyVolume,
		SellOrders: s.SellOrders, BuyOrders: s.BuyOrders, Day: s.Day,
	}
	for _, v := range []float64{q.SellP5, q.SellMin, q.BuyMax, q.BuyP5} {
		if v > 0 {
			q.Available = true
			q.Price = v
			break
		}
	}
	q.Thin = q.SellVolume < 1000 && q.BuyVolume < 1000
	return q
}

// LatestSnapshotDay returns the newest snapshot day for a region or hub.
func (ind *Industry) LatestSnapshotDay(ctx context.Context, locationID int) string {
	var day sql.NullString
	_ = ind.DB.queryRow(ctx, `SELECT MAX(day) FROM market_snapshots WHERE region_id=?`, locationID).Scan(&day)
	if day.String != "" {
		return day.String
	}
	return time.Now().UTC().Format("2006-01-02")
}

func (ind *Industry) systemSCI(ctx context.Context, systemID int) (map[string]float64, error) {
	sci, err := ind.DB.IndustrySystemIndices(ctx, systemID)
	if err != nil {
		return nil, err
	}
	if len(sci) == 0 && systemID != 30000142 {
		sci, err = ind.DB.IndustrySystemIndices(ctx, 30000142)
		if err != nil {
			return nil, err
		}
	}
	return sci, nil
}

func (ind *Industry) profileContext(ctx context.Context, req IndustryCostRequest) (IndustryProfile, error) {
	p, err := ResolveIndustryProfile(req.Profile, req.Overrides)
	if err != nil {
		return p, err
	}
	if req.RegionID > 0 {
		p.RegionID = req.RegionID
	}
	if req.LocationID > 0 {
		p.LocationID = req.LocationID
	} else if req.RegionID > 0 {
		p.LocationID = req.RegionID
	}
	if req.PriceBasis != "" {
		p.PriceBasis = strings.ToLower(req.PriceBasis)
	}
	if p.LocationID <= 0 {
		p.LocationID = p.RegionID
	}
	return p, nil
}

// ComputeCost evaluates a product's build cost and market margin.
func (ind *Industry) ComputeCost(ctx context.Context, req IndustryCostRequest) (*IndustryCostResult, error) {
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	p, err := ind.profileContext(ctx, req)
	if err != nil {
		return nil, err
	}
	if req.RegionID == 0 {
		req.RegionID = p.RegionID
	}
	if req.LocationID == 0 {
		req.LocationID = p.LocationID
	}
	prices, err := ind.LivePrices(ctx, p.LocationID)
	if err != nil {
		return nil, err
	}
	globals, err := ind.GlobalPrices(ctx)
	if err != nil {
		return nil, err
	}
	sci, err := ind.systemSCI(ctx, p.SystemID)
	if err != nil {
		return nil, err
	}
	return ind.computeCost(req, g, prices, globals, sci, ind.LatestSnapshotDay(ctx, p.LocationID))
}

// RecipeView is a recipe with resolved display names.
type RecipeView struct {
	RecipeRecord
	BlueprintName string             `json:"blueprint_name"`
	OutputName    string             `json:"output_name"`
	Inputs        []RecipeInputView  `json:"inputs,omitempty"`
	Skills        []RecipeSkillView  `json:"skills,omitempty"`
	TimeSeconds   int                `json:"time_seconds"`
	IsBuildable   bool               `json:"is_buildable"`
}

type RecipeInputView struct {
	MaterialTypeID   int     `json:"material_type_id"`
	MaterialName     string  `json:"material_name"`
	BaseQuantity     float64 `json:"base_quantity"`
	ConsumptionClass string  `json:"consumption_class"`
}

type RecipeSkillView struct {
	SkillTypeID int    `json:"skill_type_id"`
	SkillName   string `json:"skill_name"`
	Level       int    `json:"level"`
}

// Recipes returns normalized recipes matching a filter, with names resolved.
func (ind *Industry) Recipes(ctx context.Context, f RecipeFilter) ([]RecipeView, error) {
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	recs, err := ind.DB.QueryRecipes(ctx, g, f)
	if err != nil {
		return nil, err
	}
	out := make([]RecipeView, 0, len(recs))
	for _, r := range recs {
		v := RecipeView{
			RecipeRecord: r, BlueprintName: g.typeName(r.BlueprintTypeID), OutputName: g.typeName(r.OutputTypeID),
			TimeSeconds: r.BaseTimeSeconds,
			IsBuildable: r.Activity == "manufacturing" || r.Activity == "reaction",
		}
		for _, in := range r.Inputs {
			v.Inputs = append(v.Inputs, RecipeInputView{MaterialTypeID: in.MaterialTypeID, MaterialName: g.typeName(in.MaterialTypeID),
				BaseQuantity: in.BaseQuantity, ConsumptionClass: in.ConsumptionClass})
		}
		for _, sk := range r.Skills {
			v.Skills = append(v.Skills, RecipeSkillView{SkillTypeID: sk.SkillTypeID, SkillName: g.typeName(sk.SkillTypeID), Level: sk.Level})
		}
		out = append(out, v)
	}
	return out, nil
}

// IndustryItemSummary is the compact build card returned for an item page.
type IndustryItemSummary struct {
	TypeID          int                 `json:"type_id"`
	TypeName        string              `json:"type_name"`
	Buildable       bool                `json:"buildable"`
	Activity        string              `json:"activity,omitempty"`
	BlueprintTypeID int                 `json:"blueprint_type_id,omitempty"`
	BlueprintName   string              `json:"blueprint_name,omitempty"`
	TechLevel       int                 `json:"tech_level"`
	GroupID         int                 `json:"group_id"`
	GroupName       string              `json:"group_name,omitempty"`
	CategoryID      int                 `json:"category_id,omitempty"`
	CategoryName    string              `json:"category_name,omitempty"`
	RegularBuild    bool                `json:"regular_build"`
	IsBlueprint     bool                `json:"is_blueprint"`
	Recipe          *RecipeView         `json:"recipe,omitempty"`
	Direct          *IndustryCostResult `json:"direct,omitempty"`
	FullChain       *IndustryCostResult `json:"full_chain,omitempty"`
	Cautions        []IndustryCaution   `json:"cautions,omitempty"`
	SDEVersion      string              `json:"sde_version"`
	Warnings        []string            `json:"warnings,omitempty"`
}

// ItemSummary returns the buildability and default-profile costs for an item.
func (ind *Industry) ItemSummary(ctx context.Context, typeID int) (*IndustryItemSummary, error) {
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	if typeID <= 0 {
		return nil, fmt.Errorf("%w: type_id is required", ErrInvalidInput)
	}
	summary := &IndustryItemSummary{TypeID: typeID, TypeName: g.typeName(typeID), SDEVersion: g.Version}
	var meta SDEType
	if t, ok := g.Types[typeID]; ok {
		meta = t
		summary.TechLevel = t.TechLevel
		summary.GroupID = t.GroupID
		summary.GroupName = t.GroupName
		summary.CategoryID = t.CategoryID
		summary.CategoryName = t.CategoryName
		summary.RegularBuild = isRegularlyBuildable(t)
	}
	// Direct recipe for this product, or if a blueprint was requested, the
	// blueprint's manufacturing recipe.
	recipe, ok := g.primaryRecipe(typeID, "")
	isBP := false
	if !ok || recipe.OutputTypeID == 0 {
		if recs, ok2 := g.ByBlueprint[typeID]; ok2 {
			isBP = true
			for _, r := range recs {
				if r.Activity == "manufacturing" || r.Activity == "reaction" {
					recipe, ok = r, true
					break
				}
			}
		}
	}
	summary.IsBlueprint = isBP
	if !ok || recipe.OutputTypeID == 0 {
		if _, isInv := g.InventionByBlueprint[typeID]; isInv {
			summary.IsBlueprint = true
		}
		summary.Warnings = []string{"no manufacturing recipe in the static data export for this type"}
		return summary, nil
	}
	summary.Buildable = true
	summary.Activity = recipe.Activity
	summary.BlueprintTypeID = recipe.BlueprintTypeID
	summary.BlueprintName = g.typeName(recipe.BlueprintTypeID)
	recipes, err := ind.Recipes(ctx, RecipeFilter{BlueprintID: recipe.BlueprintTypeID, Activity: recipe.Activity})
	if err == nil && len(recipes) > 0 {
		summary.Recipe = &recipes[0]
	}
	productID := recipe.OutputTypeID
	summary.TypeID = productID
	summary.TypeName = g.typeName(productID)
	if pt, ok := g.Types[productID]; ok {
		meta = pt
		summary.TechLevel = pt.TechLevel
		summary.GroupID = pt.GroupID
		summary.GroupName = pt.GroupName
		summary.CategoryID = pt.CategoryID
		summary.CategoryName = pt.CategoryName
		summary.RegularBuild = isRegularlyBuildable(pt)
	}
	summary.Cautions = IndustryCautionsFor(meta, recipe.Activity)
	if direct, err := ind.ComputeCost(ctx, IndustryCostRequest{TypeID: productID, Mode: "direct", Profile: "npc-max", Quantity: 1}); err == nil {
		summary.Direct = direct
	}
	if full, err := ind.ComputeCost(ctx, IndustryCostRequest{TypeID: productID, Mode: "full_chain", Profile: "engineering-t2", Quantity: 1}); err == nil {
		summary.FullChain = full
	} else {
		summary.Warnings = append(summary.Warnings, err.Error())
	}
	if len(summary.Warnings) == 0 {
		summary.Warnings = nil
	}
	return summary, nil
}

// OpportunityOptions selects a precomputed ranking slice.
type OpportunityOptions struct {
	RegionID  int
	ProfileID string
	Sort      string
	Category  string
	Limit     int
	Recompute bool
}

// Opportunities returns stored rankings, computing them on demand if empty or
// explicitly requested.
func (ind *Industry) Opportunities(ctx context.Context, opt OpportunityOptions) ([]IndustryOpportunity, error) {
	if opt.RegionID <= 0 {
		opt.RegionID = ReferenceRegion
	}
	if opt.ProfileID == "" {
		opt.ProfileID = "npc-max"
	}
	if _, ok := IndustryProfileByID(opt.ProfileID); !ok {
		return nil, fmt.Errorf("%w: unknown profile %q", ErrInvalidInput, opt.ProfileID)
	}
	if opt.Limit <= 0 || opt.Limit > 500 {
		opt.Limit = 100
	}
	if opt.Recompute {
		if _, err := ind.ComputeOpportunities(ctx, opt.RegionID, opt.ProfileID); err != nil {
			return nil, err
		}
	}
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	listFiltered := func() ([]IndustryOpportunity, bool, error) {
		rows, err := ind.DB.ListIndustryOpportunities(ctx, opt.RegionID, opt.ProfileID, opt.Sort, opt.Category, opt.Limit)
		if err != nil {
			return nil, false, err
		}
		out := rows[:0]
		removed := false
		for _, r := range rows {
			if g.IsRegularlyBuildable(r.TypeID) {
				if opt.Category == "" || strings.EqualFold(r.CategoryName, opt.Category) {
					out = append(out, r)
				}
			} else {
				removed = true
			}
		}
		return out, removed, nil
	}
	rows, removed, err := listFiltered()
	if err != nil {
		return nil, err
	}
	if (len(rows) == 0 || removed) && !opt.Recompute {
		if _, err := ind.ComputeOpportunities(ctx, opt.RegionID, opt.ProfileID); err != nil {
			return nil, err
		}
		rows, _, err = listFiltered()
		if err != nil {
			return nil, err
		}
	}
	return rows, nil
}

// ComputeOpportunities ranks buildable items for a region/profile. Direct
// costs are used so the ranking is fast and transparent; full-chain details
// are available in the calculator/tree.
func (ind *Industry) ComputeOpportunities(ctx context.Context, regionID int, profileID string) (int, error) {
	g, err := ind.Graph(ctx)
	if err != nil {
		return 0, err
	}
	if len(g.PrimaryByOutput) == 0 {
		return 0, nil
	}
	prof, err := ResolveIndustryProfile(profileID, nil)
	if err != nil {
		return 0, err
	}
	if regionID <= 0 {
		regionID = ReferenceRegion
	}
	prices, err := ind.LivePrices(ctx, regionID)
	if err != nil {
		return 0, err
	}
	globals, err := ind.GlobalPrices(ctx)
	if err != nil {
		return 0, err
	}
	sci, err := ind.systemSCI(ctx, prof.SystemID)
	if err != nil {
		return 0, err
	}
	asOf := ind.LatestSnapshotDay(ctx, regionID)
	var rows []IndustryOpportunity
	for productID, recipe := range g.PrimaryByOutput {
		if recipe.OutputTypeID == 0 || !g.IsRegularlyBuildable(productID) {
			continue
		}
		// Require an output market price; this also skips non-market items.
		q := prices[productID]
		outPrice := q.SellP5
		if outPrice <= 0 {
			outPrice = q.BuyMax
		}
		if outPrice <= 0 {
			continue
		}
		res, err := ind.computeCost(IndustryCostRequest{
			TypeID: productID, Quantity: 1, Mode: "direct", Profile: profileID,
			RegionID: regionID, LocationID: regionID,
		}, g, prices, globals, sci, asOf)
		if err != nil || res == nil || res.UnitCost <= 0 || !res.Market.Available {
			continue
		}
		if res.Coverage.TotalInputs == 0 || res.Coverage.PricedInputs < res.Coverage.TotalInputs {
			// Keep partially priced rows, but rank them below confident ones
			// via the confidence field; skip completely unpriced.
			if res.Coverage.PricedInputs == 0 {
				continue
			}
		}
		rows = append(rows, IndustryOpportunity{
			TypeID: productID, BlueprintTypeID: recipe.BlueprintTypeID, Activity: recipe.Activity,
			TypeName: g.typeName(productID), UnitCost: res.UnitCost, TotalCost: res.TotalCost,
			SellP5: res.Market.SellP5, BuyMax: res.Market.BuyMax, NetSell: res.Market.NetSell,
			MarginPct: res.Market.MarginPct, ROIPct: res.Market.ROIPct, ProfitPerJob: res.Market.ProfitJob,
			Capital: res.TotalCost, ISKPerHour: res.Market.ISKPerHour, Confidence: res.Confidence,
			PricedInputs: res.Coverage.PricedInputs, TotalInputs: res.Coverage.TotalInputs,
			ComputedAt: asOf,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].MarginPct != rows[j].MarginPct {
			return rows[i].MarginPct > rows[j].MarginPct
		}
		return rows[i].TypeID < rows[j].TypeID
	})
	if len(rows) > 10000 {
		rows = rows[:10000]
	}
	if err := ind.DB.ReplaceIndustryOpportunities(ctx, regionID, profileID, rows); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// IndustryHistoryPoint is one day of historical direct/full-chain cost.
type IndustryHistoryPoint struct {
	Day           string  `json:"day"`
	UnitCost      float64 `json:"unit_cost"`
	TotalCost     float64 `json:"total_cost"`
	Materials     float64 `json:"materials"`
	JobFee        float64 `json:"job_fee"`
	Invention     float64 `json:"invention"`
	SellP5        float64 `json:"sell_p5"`
	NetSell       float64 `json:"net_sell"`
	MarginPct     float64 `json:"margin_pct"`
	Confidence    float64 `json:"confidence"`
	PricedInputs  int     `json:"priced_inputs"`
	TotalInputs   int     `json:"total_inputs"`
}

type IndustryHistoryResult struct {
	TypeID     int                    `json:"type_id"`
	TypeName   string                 `json:"type_name"`
	Mode       string                 `json:"mode"`
	Profile    IndustryProfile        `json:"profile"`
	RegionID   int                    `json:"region_id"`
	Days       int                    `json:"days"`
	FromDay    string                 `json:"from_day"`
	SDEVersion string                 `json:"sde_version"`
	Series     []IndustryHistoryPoint `json:"series"`
	Warnings   []string               `json:"warnings,omitempty"`
}

// History computes a daily cost series over stored snapshot days.
func (ind *Industry) History(ctx context.Context, req IndustryCostRequest, days int) (*IndustryHistoryResult, error) {
	if days <= 0 {
		days = 90
	}
	if days > 365 {
		days = 365
	}
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	p, err := ind.profileContext(ctx, req)
	if err != nil {
		return nil, err
	}
	if req.LocationID == 0 && req.RegionID > 0 {
		req.LocationID = req.RegionID
	}
	if req.LocationID == 0 {
		req.LocationID = p.LocationID
	}
	if req.RegionID == 0 {
		req.RegionID = p.RegionID
	}
	req.Quantity = 1
	mode := strings.ToLower(req.Mode)
	if mode == "" {
		mode = "direct"
	}
	fromDay := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	globals, err := ind.GlobalPrices(ctx)
	if err != nil {
		return nil, err
	}
	sci, err := ind.systemSCI(ctx, p.SystemID)
	if err != nil {
		return nil, err
	}
	// Resolve the product type (allows blueprint ids too).
	typeID := req.TypeID
	if _, ok := g.primaryRecipe(typeID, ""); !ok {
		for _, r := range g.ByBlueprint[typeID] {
			if (r.Activity == "manufacturing" || r.Activity == "reaction") && r.OutputTypeID > 0 {
				typeID = r.OutputTypeID
				break
			}
		}
	}
	reach := reachableTypes(g, typeID)
	dayRows, err := ind.DB.SnapshotRowsForTypes(ctx, req.LocationID, reach, fromDay)
	if err != nil {
		return nil, err
	}
	res := &IndustryHistoryResult{
		TypeID: typeID, TypeName: g.typeName(typeID), Mode: mode, Profile: p,
		RegionID: req.RegionID, Days: days, FromDay: fromDay, SDEVersion: g.Version,
		Series: []IndustryHistoryPoint{},
	}
	daysSorted := make([]string, 0, len(dayRows))
	for d := range dayRows {
		daysSorted = append(daysSorted, d)
	}
	sort.Strings(daysSorted)
	for _, day := range daysSorted {
		pm := map[int]PriceQuote{}
		for tid, s := range dayRows[day] {
			pm[tid] = quoteFromSnapshot(s)
		}
		dayReq := req
		dayReq.TypeID = typeID
		dayReq.Mode = mode
		out, err := ind.computeCost(dayReq, g, pm, globals, sci, day)
		if err != nil || out == nil {
			continue
		}
		res.Series = append(res.Series, IndustryHistoryPoint{
			Day: day, UnitCost: out.UnitCost, TotalCost: out.TotalCost, Materials: out.Breakdown.MaterialsPerJob,
			JobFee: out.Breakdown.JobFee, Invention: out.Breakdown.Invention, SellP5: out.Market.SellP5,
			NetSell: out.Market.NetSell, MarginPct: out.Market.MarginPct, Confidence: out.Confidence,
			PricedInputs: out.Coverage.PricedInputs, TotalInputs: out.Coverage.TotalInputs,
		})
	}
	if len(res.Series) == 0 {
		res.Warnings = []string{"no stored daily snapshots cover the reachable inputs for this range"}
	}
	return res, nil
}

// reachableTypes collects the input graph reachable from a product, including
// invention and reaction materials, bounded to avoid huge queries.
func reachableTypes(g *IndustryGraph, root int) []int {
	seen := map[int]bool{root: true}
	queue := []int{root}
	for len(queue) > 0 && len(seen) < 2000 {
		id := queue[0]
		queue = queue[1:]
		addInputs := func(r RecipeRecord) {
			for _, in := range r.Inputs {
				if !seen[in.MaterialTypeID] {
					seen[in.MaterialTypeID] = true
					queue = append(queue, in.MaterialTypeID)
				}
			}
		}
		if r, ok := g.primaryRecipe(id, ""); ok {
			addInputs(r)
		}
		if r, ok := g.InventionByBlueprint[id]; ok {
			addInputs(r)
		}
		for _, r := range g.ByBlueprint[id] {
			addInputs(r)
		}
	}
	out := make([]int, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

// SnapshotRowsForTypes returns snapshot rows grouped by day for the given
// types in one region or hub since fromDay.
func (d *Database) SnapshotRowsForTypes(ctx context.Context, locationID int, typeIDs []int, fromDay string) (map[string]map[int]Snapshot, error) {
	out := map[string]map[int]Snapshot{}
	for start := 0; start < len(typeIDs); start += 400 {
		end := min(start+400, len(typeIDs))
		chunk := typeIDs[start:end]
		q := `SELECT ` + snapCols + ` FROM market_snapshots s WHERE s.region_id=? AND s.day>=? AND s.type_id IN (` + placeholders(len(chunk)) + `)`
		args := []any{locationID, fromDay}
		args = append(args, intsToArgs(chunk)...)
		rows, err := d.query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var s Snapshot
			var sellMin, sellP5, buyMax, buyP5 sql.NullFloat64
			if err := rows.Scan(&s.RegionID, &s.TypeID, &s.Day, &sellMin, &sellP5, &buyMax, &buyP5,
				&s.SellVolume, &s.BuyVolume, &s.SellOrders, &s.BuyOrders, &s.UpdatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			s.SellMin, s.SellP5, s.BuyMax, s.BuyP5 = ptrFloat(sellMin), ptrFloat(sellP5), ptrFloat(buyMax), ptrFloat(buyP5)
			if out[s.Day] == nil {
				out[s.Day] = map[int]Snapshot{}
			}
			out[s.Day][s.TypeID] = s
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func ptrFloat(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

// IndustrySensitivity shows the effect of a ±20% move in one top input.
type IndustrySensitivity struct {
	TypeID        int     `json:"type_id"`
	TypeName      string  `json:"type_name"`
	BaseUnitCost  float64 `json:"base_unit_cost"`
	UpUnitCost    float64 `json:"up_unit_cost"`
	DownUnitCost  float64 `json:"down_unit_cost"`
	UpMarginPct   float64 `json:"up_margin_pct"`
	DownMarginPct float64 `json:"down_margin_pct"`
	SharePct      float64 `json:"share_pct"`
}

// IndustryForecastResult is the response for /industry/forecast.
type IndustryForecastResult struct {
	TypeID          int                   `json:"type_id"`
	TypeName        string                `json:"type_name"`
	HorizonDays     int                   `json:"horizon_days"`
	AsOf            string                `json:"as_of"`
	Profile         IndustryProfile       `json:"profile"`
	SDEVersion      string                `json:"sde_version"`
	CurrentUnitCost float64               `json:"current_unit_cost"`
	ForecastUnitCost float64              `json:"forecast_unit_cost"`
	PredictedSellP5 float64               `json:"predicted_sell_p5"`
	PredictedLow    float64               `json:"predicted_low"`
	PredictedHigh   float64               `json:"predicted_high"`
	PredictedMarginPct float64            `json:"predicted_margin_pct"`
	PredictedROIPct float64               `json:"predicted_roi_pct"`
	Confidence      float64               `json:"confidence"`
	Sensitivities   []IndustrySensitivity `json:"sensitivities"`
	Warnings        []string              `json:"warnings,omitempty"`
}

// Forecast combines current cost with stored 30-day predictions for the
// output and top inputs, and reports ±20% input sensitivities.
func (ind *Industry) Forecast(ctx context.Context, req IndustryCostRequest, horizon int) (*IndustryForecastResult, error) {
	if horizon <= 0 {
		horizon = 30
	}
	if horizon > 90 {
		horizon = 90
	}
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	base, err := ind.ComputeCost(ctx, req)
	if err != nil {
		return nil, err
	}
	// Stored prediction for the output type/region.
	predRows, _ := ind.DB.PredictionsForTypes(ctx, base.RegionID, []int{base.TypeID})
	pred := predRows[base.TypeID]
	predSell := base.Market.SellP5
	low, high := base.Market.SellP5, base.Market.SellP5
	confidence := base.Confidence
	warnings := []string{}
	if pred != nil {
		predSell = pred.PredictedSellP5
		low, high = pred.Low80, pred.High80
		confidence = math.Min(confidence, pred.Confidence)
		if horizon > 30 {
			warnings = append(warnings, "stored forecasts are 30-day models; longer horizons use damped extrapolation")
		}
	} else {
		warnings = append(warnings, "no stored price forecast for the output; current price is used")
	}
	prof := base.Profile
	netSell := predSell * (1 - (prof.SalesTax+prof.BrokerFee)/100)
	pm := 0.0
	if netSell > 0 {
		pm = (netSell - base.UnitCost) / netSell * 100
	}
	roi := 0.0
	if base.UnitCost > 0 {
		roi = (netSell - base.UnitCost) * float64(base.ProducedQuantity) / base.TotalCost * 100
	}
	// Sensitivities: top direct inputs by share, ±20% price.
	root := base.CostTree
	var direct []*CostNode
	if root != nil {
		direct = root.Children
	}
	sort.Slice(direct, func(i, j int) bool { return direct[i].TotalCost > direct[j].TotalCost })
	maxItems := min(5, len(direct))
	sens := make([]IndustrySensitivity, 0, maxItems)
	produced := float64(max(base.ProducedQuantity, 1))
	for _, n := range direct[:maxItems] {
		// Unit cost impact of a ±20% move in this input, holding others fixed.
		delta := n.UnitCost * 0.2 * n.Quantity / produced
		up := base.UnitCost + delta
		down := base.UnitCost - delta
		if down < 0 {
			down = 0
		}
		upMargin, downMargin := 0.0, 0.0
		if netSell > 0 {
			upMargin = (netSell - up) / netSell * 100
			downMargin = (netSell - down) / netSell * 100
		}
		sens = append(sens, IndustrySensitivity{
			TypeID: n.TypeID, TypeName: n.TypeName, BaseUnitCost: base.UnitCost,
			UpUnitCost: up, DownUnitCost: down, UpMarginPct: upMargin, DownMarginPct: downMargin,
			SharePct: n.SharePct,
		})
	}
	_ = g
	if len(warnings) == 0 {
		warnings = nil
	}
	return &IndustryForecastResult{
		TypeID: base.TypeID, TypeName: base.TypeName, HorizonDays: horizon, AsOf: base.AsOf,
		Profile: base.Profile, SDEVersion: base.SDEVersion, CurrentUnitCost: base.UnitCost,
		ForecastUnitCost: base.UnitCost, PredictedSellP5: predSell, PredictedLow: low, PredictedHigh: high,
		PredictedMarginPct: pm, PredictedROIPct: roi, Confidence: confidence,
		Sensitivities: sens, Warnings: warnings,
	}, nil
}

// PredictionsForTypes reads stored predictions for a set of types/region.
func (d *Database) PredictionsForTypes(ctx context.Context, regionID int, typeIDs []int) (map[int]*PredictionRow, error) {
	if len(typeIDs) == 0 {
		return map[int]*PredictionRow{}, nil
	}
	out := map[int]*PredictionRow{}
	for start := 0; start < len(typeIDs); start += 400 {
		end := min(start+400, len(typeIDs))
		chunk := typeIDs[start:end]
		q := `SELECT type_id, region_id, as_of, method, predicted_sell_p5, predicted_buy_max, predicted_avg, predicted_volume,
			low_80, high_80, low_95, high_95, confidence, history_days, computed_at
			FROM type_predictions WHERE region_id=? AND type_id IN (` + placeholders(len(chunk)) + `)`
		args := []any{regionID}
		args = append(args, intsToArgs(chunk)...)
		rows, err := d.query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p PredictionRow
			if err := rows.Scan(&p.TypeID, &p.RegionID, &p.AsOf, &p.Method, &p.PredictedSellP5, &p.PredictedBuyMax,
				&p.PredictedAvg, &p.PredictedVolume, &p.Low80, &p.High80, &p.Low95, &p.High95, &p.Confidence,
				&p.HistoryDays, &p.ComputedAt); err != nil {
				rows.Close()
				return nil, err
			}
			cp := p
			out[p.TypeID] = &cp
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PredictionRow is a stored 30-day price forecast used by industry forecast.
type PredictionRow struct {
	TypeID           int     `json:"type_id"`
	RegionID         int     `json:"region_id"`
	AsOf             string  `json:"as_of"`
	Method           string  `json:"method"`
	PredictedSellP5  float64 `json:"predicted_sell_p5"`
	PredictedBuyMax  float64 `json:"predicted_buy_max"`
	PredictedAvg     float64 `json:"predicted_avg"`
	PredictedVolume  float64 `json:"predicted_volume"`
	Low80            float64 `json:"low_80"`
	High80           float64 `json:"high_80"`
	Low95            float64 `json:"low_95"`
	High95           float64 `json:"high_95"`
	Confidence       float64 `json:"confidence"`
	HistoryDays      int     `json:"history_days"`
	ComputedAt       string  `json:"computed_at"`
}

// IndustryPlanRequest is the POST body for /industry/plan.
type IndustryPlanRequest struct {
	IndustryCostRequest
	DeadlineDays int     `json:"deadline_days"`
	BudgetISK    float64 `json:"budget_isk"`
}

type IndustryShoppingItem struct {
	TypeID      int     `json:"type_id"`
	TypeName    string  `json:"type_name"`
	Quantity    float64 `json:"quantity"`
	UnitPrice   float64 `json:"unit_price"`
	TotalCost   float64 `json:"total_cost"`
	Priced      bool    `json:"priced"`
	Thin        bool    `json:"thin,omitempty"`
	Fallback    string  `json:"fallback,omitempty"`
}

type IndustryPlanResult struct {
	TypeID          int                    `json:"type_id"`
	TypeName        string                 `json:"type_name"`
	OutputQuantity  int                    `json:"output_quantity"`
	Runs            int                    `json:"runs"`
	Jobs            int                    `json:"jobs"`
	JobTimeSeconds  float64                `json:"job_time_seconds"`
	TotalCost       float64                `json:"total_cost"`
	UnitCost        float64                `json:"unit_cost"`
	ExpectedRevenue float64                `json:"expected_revenue"`
	ExpectedProfit  float64                `json:"expected_profit"`
	MarginPct       float64                `json:"margin_pct"`
	ROIPct          float64                `json:"roi_pct"`
	BudgetOK        bool                   `json:"budget_ok"`
	DeadlineOK      bool                   `json:"deadline_ok"`
	Profile         IndustryProfile        `json:"profile"`
	ShoppingList    []IndustryShoppingItem `json:"shopping_list"`
	Warnings        []string               `json:"warnings"`
	SDEVersion      string                 `json:"sde_version"`
	Summary         *IndustryCostResult    `json:"summary,omitempty"`
}

// Plan builds a production shopping list, job count and risk notes.
func (ind *Industry) Plan(ctx context.Context, req IndustryPlanRequest) (*IndustryPlanResult, error) {
	if req.Quantity <= 0 {
		return nil, fmt.Errorf("%w: quantity must be greater than zero", ErrInvalidInput)
	}
	if req.Mode == "" {
		req.Mode = "direct"
	}
	cost, err := ind.ComputeCost(ctx, req.IndustryCostRequest)
	if err != nil {
		return nil, err
	}
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	recipe, ok := g.primaryRecipe(cost.TypeID, "")
	if !ok {
		return nil, fmt.Errorf("%w: no recipe for type %d", ErrInvalidInput, cost.TypeID)
	}
	jobs := 1
	if recipe.MaxRuns > 0 {
		jobs = int(math.Ceil(float64(cost.Runs) / float64(recipe.MaxRuns)))
	}
	agg := map[int]*IndustryShoppingItem{}
	var walk func(n *CostNode)
	walk = func(n *CostNode) {
		if n == nil {
			return
		}
		if n.Decision == "buy" {
			it := agg[n.TypeID]
			if it == nil {
				it = &IndustryShoppingItem{TypeID: n.TypeID, TypeName: n.TypeName, UnitPrice: n.UnitCost,
					Priced: n.Priced, Thin: n.Thin, Fallback: n.Source}
				agg[n.TypeID] = it
			}
			it.Quantity += n.Quantity
			it.TotalCost += n.TotalCost
			return
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	if cost.CostTree != nil {
		// For the plan, expand top-level materials: build children are left
		// as buy leaves when computing direct mode, which is the default.
		for _, ch := range cost.CostTree.Children {
			walk(ch)
		}
	}
	list := make([]IndustryShoppingItem, 0, len(agg))
	for _, it := range agg {
		list = append(list, *it)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].TotalCost > list[j].TotalCost })
	warnings := append([]string(nil), cost.Warnings...)
	revenue := cost.Market.NetSell * float64(cost.ProducedQuantity)
	budgetOK := req.BudgetISK <= 0 || cost.TotalCost <= req.BudgetISK
	if !budgetOK {
		warnings = append(warnings, fmt.Sprintf("estimated cost %.0f ISK exceeds budget %.0f ISK", cost.TotalCost, req.BudgetISK))
	}
	deadlineOK := req.DeadlineDays <= 0 || cost.Breakdown.JobTimeSeconds <= float64(req.DeadlineDays)*86400
	if !deadlineOK {
		warnings = append(warnings, fmt.Sprintf("estimated job time %.1f hours exceeds the %.0f day deadline",
			cost.Breakdown.JobTimeSeconds/3600, float64(req.DeadlineDays)))
	}
	if len(warnings) == 0 {
		warnings = []string{}
	}
	return &IndustryPlanResult{
		TypeID: cost.TypeID, TypeName: cost.TypeName, OutputQuantity: cost.ProducedQuantity, Runs: cost.Runs,
		Jobs: jobs, JobTimeSeconds: cost.Breakdown.JobTimeSeconds, TotalCost: cost.TotalCost,
		UnitCost: cost.UnitCost, ExpectedRevenue: revenue,
		ExpectedProfit: revenue - cost.TotalCost, MarginPct: cost.Market.MarginPct, ROIPct: cost.Market.ROIPct,
		BudgetOK: budgetOK, DeadlineOK: deadlineOK, Profile: cost.Profile, ShoppingList: list,
		Warnings: warnings, SDEVersion: cost.SDEVersion, Summary: cost,
	}, nil
}

// BPCValueResult models a blueprint copy's economic value.
type BPCValueResult struct {
	BlueprintTypeID int              `json:"blueprint_type_id"`
	BlueprintName   string           `json:"blueprint_name,omitempty"`
	ProductTypeID   int              `json:"product_type_id"`
	ProductName     string           `json:"product_name"`
	ME              int              `json:"me"`
	TE              int              `json:"te"`
	Runs            int              `json:"runs"`
	RegionID        int              `json:"region_id"`
	UnitCost        float64          `json:"unit_cost"`
	NetSell         float64          `json:"net_sell"`
	MarginPerRun    float64          `json:"margin_per_run"`
	TotalMargin     float64          `json:"total_margin"`
	LiquidityDiscount float64        `json:"liquidity_discount"`
	RiskHaircut     float64          `json:"risk_haircut"`
	ReplacementCost float64          `json:"replacement_cost"`
	ModeledValue    float64          `json:"modeled_value"`
	BaseValue       float64          `json:"base_value"`
	ResearchPremium float64          `json:"research_premium"`
	Profile         IndustryProfile  `json:"profile"`
	Invention       *InventionDetail `json:"invention,omitempty"`
	Confidence      float64          `json:"confidence"`
	Assumptions     []string         `json:"assumptions"`
	Warnings        []string         `json:"warnings"`
	AsOf            string           `json:"as_of"`
	SDEVersion      string           `json:"sde_version"`
}

// BPCValue computes the conservative economic value of a blueprint copy.
func (ind *Industry) BPCValue(ctx context.Context, blueprintID int, me, te, runs, regionID int) (*BPCValueResult, error) {
	if blueprintID <= 0 {
		return nil, fmt.Errorf("%w: blueprint_type_id is required", ErrInvalidInput)
	}
	if runs <= 0 {
		runs = 1
	}
	if runs > 100000 {
		runs = 100000
	}
	if me < 0 {
		me = 0
	}
	if me > 10 {
		me = 10
	}
	if te < 0 {
		te = 0
	}
	if te > 20 {
		te = 20
	}
	if regionID <= 0 {
		regionID = ReferenceRegion
	}
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	// Find the manufacturing recipe for this blueprint.
	var manuf *RecipeRecord
	for i := range g.ByBlueprint[blueprintID] {
		r := g.ByBlueprint[blueprintID][i]
		if r.Activity == "manufacturing" && r.OutputTypeID > 0 {
			manuf = &r
			break
		}
	}
	if manuf == nil {
		return nil, fmt.Errorf("%w: no manufacturing recipe for blueprint %d", ErrInvalidInput, blueprintID)
	}
	productID := manuf.OutputTypeID
	makeCost := func(m, teVal int) (*IndustryCostResult, error) {
		ov := &IndustryOverrides{ME: &m, TE: &teVal}
		return ind.ComputeCost(ctx, IndustryCostRequest{
			TypeID: productID, Quantity: max(manuf.OutputQuantity, 1) * runs, Mode: "direct",
			Profile: "npc-max", Overrides: ov, RegionID: regionID, LocationID: regionID,
		})
	}
	cost, err := makeCost(me, te)
	if err != nil {
		return nil, err
	}
	baseCost, err := makeCost(0, 0)
	if err != nil {
		baseCost = cost
	}
	liquidityDiscount := 0.8
	riskHaircut := 0.15
	outputQty := max(manuf.OutputQuantity, 1)
	totalMargin := (cost.Market.NetSell - cost.UnitCost) * float64(outputQty*runs)
	rawValue := math.Max(0, totalMargin*liquidityDiscount*(1-riskHaircut))

	baseMargin := (baseCost.Market.NetSell - baseCost.UnitCost) * float64(outputQty*runs)
	rawBaseValue := math.Max(0, baseMargin*liquidityDiscount*(1-riskHaircut))

	prices, err := ind.LivePrices(ctx, regionID)
	if err != nil {
		return nil, err
	}
	globals, err := ind.GlobalPrices(ctx)
	if err != nil {
		return nil, err
	}
	prof := cost.Profile
	sci, _ := ind.systemSCI(ctx, prof.SystemID)
	eng := newCostEngine(g, prof, "direct", prices, globals, sci)
	replacement := 0.0
	warnings := []string{}
	assumptions := []string{
		"Conservative BPC model: expected output margin across remaining runs, discounted 20% for liquidity and 15% for risk",
		fmt.Sprintf("ME %d / TE %d across %d remaining runs at %s profile in region %d", me, te, runs, prof.ID, regionID),
		"Blueprints and blueprint copies are not directly market-priced; this is a modelled value",
	}
	var invDetail *InventionDetail
	if inv, ok := g.InventionByBlueprint[blueprintID]; ok {
		invDetail = eng.invention(inv, max(runs, inv.OutputQuantity))
		if invDetail != nil && invDetail.ExpectedSuccessCost > 0 {
			replacement = invDetail.ExpectedSuccessCost
			assumptions = append(assumptions, "Replacement value capped by expected invention cost per successful copy")
		}
	} else {
		bpQuote := eng.quote(blueprintID)
		if bpQuote.Available && bpQuote.Price > 0 {
			replacement = bpQuote.Price
			assumptions = append(assumptions, "Replacement value capped by the blueprint's market price")
		} else {
			warnings = append(warnings, "no replacement cost estimate (invention data and blueprint market price unavailable); value is uncapped")
		}
	}
	value := rawValue
	baseValue := rawBaseValue
	if replacement > 0 {
		if value > replacement {
			value = replacement
		}
		if baseValue > replacement {
			baseValue = replacement
		}
	}
	if cost.Market.SellP5 <= 0 {
		warnings = append(warnings, "no output market price; margin-based BPC value is unreliable")
	}
	if len(cost.Warnings) > 0 {
		warnings = append(warnings, cost.Warnings...)
	}
	if len(warnings) == 0 {
		warnings = nil
	}
	confidence := cost.Confidence
	if replacement <= 0 {
		confidence *= 0.85
	}
	if me == 0 && te == 0 {
		baseValue = value
	}
	return &BPCValueResult{
		BlueprintTypeID: blueprintID, BlueprintName: g.typeName(blueprintID),
		ProductTypeID: productID, ProductName: g.typeName(productID),
		ME: me, TE: te, Runs: runs, RegionID: regionID, UnitCost: cost.UnitCost, NetSell: cost.Market.NetSell,
		MarginPerRun: (cost.Market.NetSell - cost.UnitCost) * float64(outputQty), TotalMargin: totalMargin,
		LiquidityDiscount: liquidityDiscount, RiskHaircut: riskHaircut, ReplacementCost: replacement,
		ModeledValue: value, BaseValue: baseValue, ResearchPremium: math.Max(0, value-baseValue),
		Profile: prof, Invention: invDetail, Confidence: confidence,
		Assumptions: assumptions, Warnings: warnings, AsOf: cost.AsOf, SDEVersion: cost.SDEVersion,
	}, nil
}


// IndustryRegionActivity summarizes SCI for one activity across a region.
type IndustryRegionActivity struct {
	Activity    string  `json:"activity"`
	Systems     int     `json:"systems"`
	AvgIndex    float64 `json:"avg_cost_index"`
	MinIndex    float64 `json:"min_cost_index"`
	MaxIndex    float64 `json:"max_cost_index"`
}

// IndustryRegionSystem is one system ranked by manufacturing cost index.
type IndustryRegionSystem struct {
	SystemID      int      `json:"system_id"`
	SystemName    string   `json:"system_name"`
	Security      float64  `json:"security"`
	Manufacturing *float64 `json:"manufacturing"`
	Reaction      *float64 `json:"reaction"`
	Invention     *float64 `json:"invention"`
}

// IndustryRegionSummary powers the Industry card on region pages.
type IndustryRegionSummary struct {
	RegionID        int                     `json:"region_id"`
	ProfileID       string                  `json:"profile_id"`
	SDEImported     bool                    `json:"sde_imported"`
	SDEVersion      string                  `json:"sde_version,omitempty"`
	AsOf            string                  `json:"as_of,omitempty"`
	Activities      []IndustryRegionActivity `json:"activities"`
	Systems         []IndustryRegionSystem  `json:"systems"`
	TopOpportunities []IndustryOpportunity  `json:"top_opportunities"`
	Notes           []string                `json:"notes,omitempty"`
}

// RegionSummary returns local system cost indices and top build opportunities
// for a region. SCI comes from solar_systems joined to industry_system_index.
func (ind *Industry) RegionSummary(ctx context.Context, regionID int, profileID string) (*IndustryRegionSummary, error) {
	if regionID <= 0 {
		regionID = ReferenceRegion
	}
	if profileID == "" {
		profileID = "npc-max"
	}
	if _, ok := IndustryProfileByID(profileID); !ok {
		return nil, fmt.Errorf("%w: unknown profile %q", ErrInvalidInput, profileID)
	}
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	out := &IndustryRegionSummary{
		RegionID: regionID, ProfileID: profileID, SDEImported: g.Import != nil,
		SDEVersion: g.Version, Activities: []IndustryRegionActivity{}, Systems: []IndustryRegionSystem{},
		TopOpportunities: []IndustryOpportunity{},
	}
	rows, err := ind.DB.query(ctx, `SELECT i.activity, COUNT(*), AVG(i.cost_index), MIN(i.cost_index), MAX(i.cost_index)
		FROM industry_system_index i JOIN solar_systems s ON s.system_id=i.system_id
		WHERE s.region_id=? GROUP BY i.activity ORDER BY i.activity`, regionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a IndustryRegionActivity
		if err := rows.Scan(&a.Activity, &a.Systems, &a.AvgIndex, &a.MinIndex, &a.MaxIndex); err != nil {
			rows.Close()
			return nil, err
		}
		out.Activities = append(out.Activities, a)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Top systems by lowest manufacturing cost index.
	rows, err = ind.DB.query(ctx, `SELECT s.system_id, s.name, s.security,
		MAX(CASE WHEN i.activity='manufacturing' THEN i.cost_index END) AS mfg,
		MAX(CASE WHEN i.activity='reaction' THEN i.cost_index END) AS rxn,
		MAX(CASE WHEN i.activity='invention' THEN i.cost_index END) AS inv
		FROM solar_systems s LEFT JOIN industry_system_index i ON i.system_id=s.system_id
		WHERE s.region_id=? GROUP BY s.system_id, s.name, s.security
		HAVING MAX(CASE WHEN i.activity='manufacturing' THEN i.cost_index END) IS NOT NULL
		ORDER BY MAX(CASE WHEN i.activity='manufacturing' THEN i.cost_index END) ASC, s.security DESC, s.name ASC LIMIT 8`, regionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r IndustryRegionSystem
		var mfg, rxn, inv sql.NullFloat64
		if err := rows.Scan(&r.SystemID, &r.SystemName, &r.Security, &mfg, &rxn, &inv); err != nil {
			rows.Close()
			return nil, err
		}
		r.Manufacturing, r.Reaction, r.Invention = ptrFloat(mfg), ptrFloat(rxn), ptrFloat(inv)
		out.Systems = append(out.Systems, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out.Activities) == 0 {
		out.Notes = append(out.Notes, "No system cost indices are stored for this region yet; run the industry job after the system reference data is loaded.")
	}
	if g.Import == nil {
		out.Notes = append(out.Notes, "Static data has not been imported; run the sde job to enable build opportunities.")
	} else {
		opps, err := ind.Opportunities(ctx, OpportunityOptions{RegionID: regionID, ProfileID: profileID, Sort: "margin", Limit: 8})
		if err != nil {
			out.Notes = append(out.Notes, "Could not load build opportunities: "+err.Error())
		} else {
			out.TopOpportunities = opps
			out.AsOf = ind.LatestSnapshotDay(ctx, regionID)
		}
	}
	return out, nil
}

// IndustryBasketItemRequest is one basket line for build-vs-buy appraisal.
type IndustryBasketItemRequest struct {
	TypeID   int `json:"type_id"`
	Quantity int `json:"quantity"`
}

// IndustryBasketRequest asks for the cost to build a mixed basket.
type IndustryBasketRequest struct {
	Items      []IndustryBasketItemRequest `json:"items"`
	Profile    string                      `json:"profile"`
	Overrides  *IndustryOverrides          `json:"overrides,omitempty"`
	RegionID   int                         `json:"region_id,omitempty"`
	LocationID int                         `json:"location_id,omitempty"`
	PriceBasis string                      `json:"price_basis,omitempty"`
	Mode       string                      `json:"mode,omitempty"`
}

type IndustryBasketLine struct {
	TypeID        int     `json:"type_id"`
	TypeName      string  `json:"type_name"`
	Quantity      int     `json:"quantity"`
	Buildable     bool    `json:"buildable"`
	UnitCost      float64 `json:"unit_cost"`
	BuildCost     float64 `json:"build_cost"`
	SellP5        float64 `json:"sell_p5"`
	BuyMax        float64 `json:"buy_max"`
	MarketSell    float64 `json:"market_sell"`
	MarketBuy     float64 `json:"market_buy"`
	NetSell       float64 `json:"net_sell"`
	Savings       float64 `json:"savings"`
	MarginPct     float64 `json:"margin_pct"`
	Confidence    float64 `json:"confidence"`
	Error         string  `json:"error,omitempty"`
}

type IndustryBasketResult struct {
	LocationID         int                   `json:"location_id"`
	RegionID           int                   `json:"region_id"`
	Profile            IndustryProfile       `json:"profile"`
	Mode               string                `json:"mode"`
	SDEVersion         string                `json:"sde_version"`
	AsOf               string                `json:"as_of"`
	Currency           string                `json:"currency"`
	TotalItems         int                   `json:"total_items"`
	BuildableItems     int                   `json:"buildable_items"`
	TotalBuildCost     float64               `json:"total_build_cost"`
	BuildableMarketValue float64             `json:"buildable_market_value"`
	TotalMarketValue   float64               `json:"total_market_value"`
	TotalMarketBuy     float64               `json:"total_market_buy"`
	Savings            float64               `json:"savings"`
	SavingsPct         float64               `json:"savings_pct"`
	Lines              []IndustryBasketLine  `json:"lines"`
	Warnings           []string              `json:"warnings"`
}

// BasketCost computes a direct/full-chain build cost for each buildable item
// in a basket, next to market values at the selected location. Used by the
// Appraisal build-vs-buy toggle.
func (ind *Industry) BasketCost(ctx context.Context, req IndustryBasketRequest) (*IndustryBasketResult, error) {
	if len(req.Items) == 0 {
		return nil, fmt.Errorf("%w: items are required", ErrInvalidInput)
	}
	if len(req.Items) > 1000 {
		return nil, fmt.Errorf("%w: at most 1000 basket lines are supported", ErrInvalidInput)
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "direct"
	}
	if mode != "direct" && mode != "full_chain" && mode != "optimal" {
		return nil, fmt.Errorf("%w: invalid mode", ErrInvalidInput)
	}
	profReq := IndustryCostRequest{Profile: req.Profile, Overrides: req.Overrides, RegionID: req.RegionID, LocationID: req.LocationID, PriceBasis: req.PriceBasis}
	prof, err := ind.profileContext(ctx, profReq)
	if err != nil {
		return nil, err
	}
	if req.RegionID > 0 {
		prof.RegionID = req.RegionID
	}
	if req.LocationID > 0 {
		prof.LocationID = req.LocationID
	}
	g, err := ind.Graph(ctx)
	if err != nil {
		return nil, err
	}
	prices, err := ind.LivePrices(ctx, prof.LocationID)
	if err != nil {
		return nil, err
	}
	globals, err := ind.GlobalPrices(ctx)
	if err != nil {
		return nil, err
	}
	sci, err := ind.systemSCI(ctx, prof.SystemID)
	if err != nil {
		return nil, err
	}
	asOf := ind.LatestSnapshotDay(ctx, prof.LocationID)
	// Aggregate duplicate type ids while preserving first-seen order.
	order := []int{}
	qtyByType := map[int]int{}
	for _, it := range req.Items {
		if it.TypeID <= 0 || it.Quantity <= 0 {
			continue
		}
		if _, ok := qtyByType[it.TypeID]; !ok {
			order = append(order, it.TypeID)
		}
		qtyByType[it.TypeID] += it.Quantity
	}
	out := &IndustryBasketResult{
		LocationID: prof.LocationID, RegionID: prof.RegionID, Profile: prof, Mode: mode,
		SDEVersion: g.Version, AsOf: asOf, Currency: "ISK", Lines: []IndustryBasketLine{}, Warnings: []string{},
	}
	for _, typeID := range order {
		qty := qtyByType[typeID]
		line := IndustryBasketLine{TypeID: typeID, TypeName: g.typeName(typeID), Quantity: qty}
		if q, ok := prices[typeID]; ok {
			line.SellP5, line.BuyMax = q.SellP5, q.BuyMax
		} else if gp, ok := globals[typeID]; ok {
			if gp.Average > 0 {
				line.SellP5 = gp.Average
			}
			if gp.Adjusted > 0 {
				line.BuyMax = gp.Adjusted
			}
		}
		line.MarketSell = line.SellP5 * float64(qty)
		line.MarketBuy = line.BuyMax * float64(qty)
		out.TotalItems += qty
		out.TotalMarketValue += line.MarketSell
		out.TotalMarketBuy += line.MarketBuy
		// Can this item be built?
		recipe, ok := g.primaryRecipe(typeID, "")
		if !ok || recipe.OutputTypeID == 0 {
			for _, r := range g.ByBlueprint[typeID] {
				if (r.Activity == "manufacturing" || r.Activity == "reaction") && r.OutputTypeID > 0 {
					recipe, ok = r, true
					break
				}
			}
		}
		if !ok || recipe.OutputTypeID == 0 {
			line.Error = "no manufacturing recipe"
			out.Lines = append(out.Lines, line)
			continue
		}
		costReq := IndustryCostRequest{
			TypeID: typeID, Quantity: qty, Mode: mode, Profile: req.Profile, Overrides: req.Overrides,
			RegionID: prof.RegionID, LocationID: prof.LocationID, PriceBasis: req.PriceBasis,
		}
		res, err := ind.computeCost(costReq, g, prices, globals, sci, asOf)
		if err != nil || res == nil {
			line.Error = "could not calculate build cost"
			if err != nil {
				line.Error = err.Error()
			}
			out.Lines = append(out.Lines, line)
			continue
		}
		line.Buildable = true
		line.TypeName = res.TypeName
		line.UnitCost = res.UnitCost
		line.BuildCost = res.UnitCost * float64(qty)
		line.MarketSell = res.Market.SellP5 * float64(qty)
		line.MarketBuy = res.Market.BuyMax * float64(qty)
		line.SellP5 = res.Market.SellP5
		line.BuyMax = res.Market.BuyMax
		line.NetSell = res.Market.NetSell * float64(qty)
		line.Savings = line.NetSell - line.BuildCost
		line.MarginPct = res.Market.MarginPct
		line.Confidence = res.Confidence
		out.BuildableItems++
		out.TotalBuildCost += line.BuildCost
		out.BuildableMarketValue += line.NetSell
		out.Lines = append(out.Lines, line)
	}
	out.Savings = out.BuildableMarketValue - out.TotalBuildCost
	if out.BuildableMarketValue > 0 {
		out.SavingsPct = out.Savings / out.BuildableMarketValue * 100
	}
	if out.BuildableItems == 0 {
		out.Warnings = append(out.Warnings, "none of the basket items have a build recipe in the static data export")
	}
	if out.SDEVersion == "" {
		out.Warnings = append(out.Warnings, "static data has not been imported")
	}
	return out, nil
}
