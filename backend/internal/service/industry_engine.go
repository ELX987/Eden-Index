package service

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// PriceQuote is one item's usable price at a valuation context.
type PriceQuote struct {
	TypeID        int     `json:"type_id"`
	Price         float64 `json:"price"`
	Available     bool    `json:"available"`
	Fallback      string  `json:"fallback,omitempty"`
	Thin          bool    `json:"thin"`
	SellMin       float64 `json:"sell_min"`
	SellP5        float64 `json:"sell_p5"`
	SellVolume    int64   `json:"sell_volume"`
	BuyMax        float64 `json:"buy_max"`
	BuyP5         float64 `json:"buy_p5"`
	BuyVolume     int64   `json:"buy_volume"`
	SellOrders    int     `json:"sell_orders"`
	BuyOrders     int     `json:"buy_orders"`
	AdjustedPrice float64 `json:"adjusted_price"`
	AveragePrice  float64 `json:"average_price"`
	Day           string  `json:"day,omitempty"`
}

// GlobalPrice holds CCP's global adjusted/average prices.
type GlobalPrice struct {
	Adjusted float64
	Average  float64
}

// ForecastPrice carries a stored per-type price forecast used to value inputs
// in forecast cost-band calculations.
type ForecastPrice struct {
	PredictedSellP5 float64 `json:"predicted_sell_p5"`
	Low80           float64 `json:"low_80"`
	High80          float64 `json:"high_80"`
	Low95           float64 `json:"low_95"`
	High95          float64 `json:"high_95"`
}

// MarketSummary is the output market comparison for a cost result.
type MarketSummary struct {
	SellP5     float64 `json:"sell_p5"`
	BuyMax     float64 `json:"buy_max"`
	NetSell    float64 `json:"net_sell"`
	ProfitUnit float64 `json:"profit_unit"`
	ProfitJob  float64 `json:"profit_per_job"`
	MarginPct  float64 `json:"margin_pct"`
	ROIPct     float64 `json:"roi_pct"`
	ISKPerHour float64 `json:"isk_per_hour"`
	Available  bool    `json:"available"`
}

// CostBreakdown decomposes the unit cost.
type CostBreakdown struct {
	MaterialsPerJob float64 `json:"materials_per_job"`
	JobFee          float64 `json:"job_fee"`
	Invention       float64 `json:"invention"`
	SCICost         float64 `json:"sci_cost"`
	SCCSurcharge    float64 `json:"scc_surcharge"`
	FacilityTax     float64 `json:"facility_tax"`
	AlphaTax        float64 `json:"alpha_tax"`
	Exordium        float64 `json:"exordium"`
	Materials       float64 `json:"materials_unit"`
	JobFeeUnit      float64 `json:"job_fee_unit"`
	InventionUnit   float64 `json:"invention_unit"`
	OtherUnit       float64 `json:"other_unit"`
	JobTimeSeconds  float64 `json:"job_time_seconds"`
	EIV             float64 `json:"eiv"`
	JobCount        int     `json:"job_count"`
}

// CostCoverage reports how much of the tree could be priced.
type CostCoverage struct {
	PricedInputs int      `json:"priced_inputs"`
	TotalInputs  int      `json:"total_inputs"`
	ThinInputs   []string `json:"thin_inputs,omitempty"`
	Unpriced     []string `json:"unpriced,omitempty"`
}

// Bottleneck explains a cost driver or risk in a tree.
type Bottleneck struct {
	TypeID     int     `json:"type_id"`
	TypeName   string  `json:"type_name"`
	UnitCost   float64 `json:"unit_cost"`
	TotalCost  float64 `json:"total_cost"`
	SharePct   float64 `json:"share_pct"`
	Decision   string  `json:"decision"`
	Reason     string  `json:"reason"`
	Confidence float64 `json:"confidence"`
}

// CostNode is one node of the annotated production tree.
type CostNode struct {
	TypeID              int         `json:"type_id"`
	TypeName            string      `json:"type_name"`
	Activity            string      `json:"activity,omitempty"`
	Decision            string      `json:"decision"` // build|buy
	Quantity            float64     `json:"quantity"`
	UnitCost            float64     `json:"unit_cost"`
	TotalCost           float64     `json:"total_cost"`
	Materials           float64     `json:"materials_cost"`
	JobFee              float64     `json:"job_fee"`
	Invention           float64     `json:"invention_cost"`
	SharePct            float64     `json:"share_pct"`
	Priced              bool        `json:"priced"`
	Thin                bool        `json:"thin"`
	Source              string      `json:"price_source,omitempty"`
	Confidence          float64     `json:"confidence"`
	AlternativeCost     float64     `json:"alternative_cost"`
	AlternativeDecision string      `json:"alternative_decision"`
	Savings             float64     `json:"savings"`
	MaterialsUnit       float64     `json:"materials_unit"`
	JobFeeUnit          float64     `json:"job_fee_unit"`
	InventionUnit       float64     `json:"invention_unit"`
	VolumeM3            float64     `json:"volume_m3"`
	PricedChildren      int         `json:"priced_children"`
	TotalChildren       int         `json:"total_children"`
	RecipeID            int         `json:"recipe_id,omitempty"`
	BlueprintTypeID     int         `json:"blueprint_type_id,omitempty"`
	JobTimeSeconds      float64     `json:"job_time_seconds,omitempty"`
	Children            []*CostNode `json:"children,omitempty"`
}

// InventionDetail documents the probabilistic invention estimate.
type InventionDetail struct {
	BlueprintTypeID     int      `json:"blueprint_type_id"`
	SuccessChance       float64  `json:"success_chance"`
	ExpectedAttempts    float64  `json:"expected_attempts"`
	AttemptCost         float64  `json:"attempt_cost"`
	ExpectedSuccessCost float64  `json:"expected_success_cost"`
	RunsPerSuccess      int      `json:"runs_per_success"`
	CostForJob          float64  `json:"cost_for_job"`
	Materials           []string `json:"materials,omitempty"`
}

// IndustryCostResult is the stable response shape for POST /industry/cost and
// POST /industry/tree.
type IndustryCostResult struct {
	TypeID           int              `json:"type_id"`
	TypeName         string           `json:"type_name"`
	BlueprintTypeID  int              `json:"blueprint_type_id"`
	Activity         string           `json:"activity"`
	Quantity         int              `json:"quantity"`
	Runs             int              `json:"runs"`
	ProducedQuantity int              `json:"produced_quantity"`
	Mode             string           `json:"mode"`
	AsOf             string           `json:"as_of"`
	SDEVersion       string           `json:"sde_version"`
	Profile          IndustryProfile  `json:"profile"`
	LocationID       int              `json:"location_id"`
	RegionID         int              `json:"region_id"`
	Currency         string           `json:"currency"`
	UnitCost         float64          `json:"unit_cost"`
	TotalCost        float64          `json:"total_cost"`
	Breakdown        CostBreakdown    `json:"breakdown"`
	Market           MarketSummary    `json:"market"`
	CostTree         *CostNode        `json:"cost_tree,omitempty"`
	Bottlenecks      []Bottleneck     `json:"bottlenecks"`
	Coverage         CostCoverage     `json:"coverage"`
	Confidence       float64          `json:"confidence"`
	Warnings         []string         `json:"warnings"`
	Invention        *InventionDetail `json:"invention,omitempty"`
}

type evalKey struct {
	TypeID int
	Runs   int
}

type evalResult struct {
	Node      *CostNode
	TotalCost float64
	Units     float64
	UnitCost  float64
	Priced    int
	Total     int
	Unpriced  []string
	Thin      []string
	CycleHit  bool
}

type costEngine struct {
	Graph   *IndustryGraph
	Profile IndustryProfile
	Mode    string
	Prices  map[int]PriceQuote
	Globals map[int]GlobalPrice
	SCI     map[string]float64
	// Forecasts optionally overrides input prices with stored predictions.
	Forecasts map[int]ForecastPrice

	MaxDepth       int
	MaxNodes       int
	nodes          int
	memo           map[evalKey]*evalResult
	visiting       map[int]bool
	warnings       []string
	warnSet        map[string]bool
	missingSCI     bool
	unmetSkillReqs int
}

func newCostEngine(g *IndustryGraph, p IndustryProfile, mode string, prices map[int]PriceQuote, globals map[int]GlobalPrice, sci map[string]float64) *costEngine {
	if mode == "" {
		mode = "direct"
	}
	return &costEngine{
		Graph: g, Profile: p, Mode: mode, Prices: prices, Globals: globals, SCI: sci,
		MaxDepth: 24, MaxNodes: 1000,
		memo: map[evalKey]*evalResult{}, visiting: map[int]bool{},
		warnSet: map[string]bool{},
	}
}

func (e *costEngine) warn(msg string) bool {
	if !e.warnSet[msg] {
		e.warnSet[msg] = true
		e.warnings = append(e.warnings, msg)
		return true
	}
	return false
}

// checkRecipeSkills warns when a recipe requires a skill level above the
// profile's assumed required-skill level and counts each unmet requirement.
func (e *costEngine) checkRecipeSkills(recipe RecipeRecord, p IndustryProfile) {
	for _, sk := range recipe.Skills {
		if sk.Level > p.RequiredSkillLevel {
			msg := fmt.Sprintf("blueprint skill %s requires level %d; profile assumes %d",
				e.Graph.typeName(sk.SkillTypeID), sk.Level, p.RequiredSkillLevel)
			if e.warn(msg) {
				e.unmetSkillReqs++
			}
		}
	}
}

func (e *costEngine) jobTime(recipe RecipeRecord, p IndustryProfile) float64 {
	return JobTimeSecondsWithTypes(recipe, p, e.Graph.Types)
}

func nodeConfidence(priced, total int, thin []string) float64 {
	conf := 100.0
	if total > 0 {
		conf -= 60 * float64(total-priced) / float64(total)
	}
	if len(thin) > 0 {
		conf -= math.Min(20, float64(len(thin))*5)
	}
	return math.Max(0, math.Min(100, conf))
}

func (e *costEngine) sciFor(activity string) float64 {
	// ESI uses longer names for the research activities than the SDE.
	esiKey := activity
	switch activity {
	case "research_material":
		esiKey = "researching_material_efficiency"
	case "research_time":
		esiKey = "researching_time_efficiency"
	}
	if v, ok := e.SCI[esiKey]; ok && v > 0 {
		return v
	}
	if v, ok := e.SCI[activity]; ok && v > 0 {
		return v
	}
	e.missingSCI = true
	return 0.05
}

// quote resolves a unit price using the requested basis and fallback chain.
func (e *costEngine) quote(typeID int) PriceQuote {
	q, ok := e.Prices[typeID]
	gp := e.Globals[typeID]
	q.AdjustedPrice, q.AveragePrice = gp.Adjusted, gp.Average
	basis := e.Profile.PriceBasis
	var basisPrice float64
	switch basis {
	case "sell_min":
		basisPrice = q.SellMin
	case "buy_max":
		basisPrice = q.BuyMax
	case "average":
		basisPrice = q.AveragePrice
	default:
		basisPrice = q.SellP5
	}
	if ok && basisPrice > 0 {
		q.Price, q.Available, q.Fallback = basisPrice, true, ""
		q.Thin = q.SellVolume < 1000 && q.BuyVolume < 1000
		return q
	}
	// Fallback chain: snapshot other side, then CCP average, then adjusted.
	if ok {
		for _, alt := range []float64{q.SellP5, q.BuyMax, q.SellMin, q.BuyP5} {
			if alt > 0 {
				q.Price, q.Available, q.Fallback = alt, true, "snapshot_side_fallback"
				q.Thin = q.SellVolume < 1000 && q.BuyVolume < 1000
				return q
			}
		}
	}
	if q.AveragePrice > 0 {
		q.Price, q.Available, q.Fallback = q.AveragePrice, true, "ccp_average"
		q.Thin = true
		return q
	}
	if q.AdjustedPrice > 0 {
		q.Price, q.Available, q.Fallback = q.AdjustedPrice, true, "ccp_adjusted"
		q.Thin = true
		return q
	}
	q.Available = false
	return q
}

func (e *costEngine) eivPrice(typeID int) (float64, bool) {
	gp := e.Globals[typeID]
	if gp.Adjusted > 0 {
		return gp.Adjusted, true
	}
	if gp.Average > 0 {
		return gp.Average, true
	}
	q := e.quote(typeID)
	return q.Price, q.Available
}

func (e *costEngine) priceOf(typeID int) (float64, PriceQuote, bool) {
	if fp, ok := e.Forecasts[typeID]; ok && fp.PredictedSellP5 > 0 {
		q := PriceQuote{TypeID: typeID, Price: fp.PredictedSellP5, Available: true, Fallback: "forecast"}
		return q.Price, q, true
	}
	q := e.quote(typeID)
	return q.Price, q, q.Available
}

// evaluate computes the job-level cost of producing `runs` jobs of typeID.
// For types without a recipe, it produces a market-priced leaf for one unit.
func (e *costEngine) evaluate(typeID int, runs int, depth int) *evalResult {
	if runs < 1 {
		runs = 1
	}
	if e.nodes >= e.MaxNodes {
		e.warn("calculation truncated at the node limit")
		return e.buyLeaf(typeID, float64(runs))
	}
	key := evalKey{typeID, runs}
	if r, ok := e.memo[key]; ok {
		return cloneEval(r)
	}
	e.nodes++
	if e.visiting[typeID] || depth > e.MaxDepth {
		e.warn(fmt.Sprintf("cycle or depth limit encountered at type %d; treated as a market purchase", typeID))
		r := e.buyLeaf(typeID, float64(runs))
		r.CycleHit = true
		return r
	}
	recipe, ok := e.Graph.primaryRecipe(typeID, "")
	if !ok || recipe.OutputTypeID == 0 {
		return e.buyLeaf(typeID, float64(runs))
	}
	e.visiting[typeID] = true
	defer delete(e.visiting, typeID)

	eff := e.Profile
	if recipe.Activity == "reaction" {
		eff.ME, eff.TE = 0, 0
	}
	e.checkRecipeSkills(recipe, eff)
	outQty := max(recipe.OutputQuantity, 1)
	units := float64(outQty * runs)

	materialCost := 0.0
	priced, total := 0, 0
	var unpriced, thin []string
	var children []*CostNode
	var jobFee, eiv float64

	for _, in := range recipe.Inputs {
		if in.ConsumptionClass == "decryptor" || in.ConsumptionClass == "skill" {
			continue
		}
		qty := AdjustedMEQuantity(in.BaseQuantity, runs, eff.ME, eff.StructureMatBonus, eff.RigMatBonus)
		if qty <= 0 {
			continue
		}
		buyPrice, buyQuote, buyOK := e.priceOf(in.MaterialTypeID)
		if !buyOK {
			e.warn(fmt.Sprintf("no price for %s (%d)", e.Graph.typeName(in.MaterialTypeID), in.MaterialTypeID))
		}

		useBuild := false
		var built *evalResult
		if e.Mode != "direct" && depth < e.MaxDepth {
			if childRecipe, ok := e.Graph.recipeForType(in.MaterialTypeID); ok && childRecipe.OutputTypeID == in.MaterialTypeID {
				childOut := max(childRecipe.OutputQuantity, 1)
				childRuns := int(math.Ceil(qty / float64(childOut)))
				if childRuns < 1 {
					childRuns = 1
				}
				built = e.evaluate(in.MaterialTypeID, childRuns, depth+1)
				if built != nil && built.UnitCost > 0 {
					buildUnit := built.UnitCost
					switch e.Mode {
					case "full_chain":
						// Expand every buildable component, regardless of market price.
						useBuild = true
					case "optimal":
						if !buyOK || buildUnit <= buyPrice {
							useBuild = true
						}
					}
				}
			}
		}
		if useBuild && built != nil {
			consumedTotal := qty * built.UnitCost
			share := qty / built.Units
			if share <= 0 || share > 1 {
				share = 1
			}
			node := scaleCostNode(built.Node, share)
			node.Quantity = qty
			node.TotalCost = consumedTotal
			if buyOK && buyPrice > 0 {
				node.AlternativeCost = buyPrice
				node.AlternativeDecision = "buy"
				node.Savings = (buyPrice - node.UnitCost) * qty
			} else {
				node.AlternativeCost = 0
				node.AlternativeDecision = ""
				node.Savings = 0
			}
			children = append(children, node)
			materialCost += consumedTotal
			priced += built.Priced
			total += built.Total
			unpriced = append(unpriced, built.Unpriced...)
			thin = append(thin, built.Thin...)
		} else {
			total++
			if buyOK {
				priced++
			} else {
				unpriced = append(unpriced, e.Graph.typeName(in.MaterialTypeID))
			}
			if buyQuote.Thin && buyOK {
				thin = append(thin, e.Graph.typeName(in.MaterialTypeID))
			}
			cost := qty * buyPrice
			materialCost += cost
			leafConf := 100.0
			if !buyOK {
				leafConf = 10
			} else if buyQuote.Thin {
				leafConf = 55
			}
			leaf := &CostNode{
				TypeID: in.MaterialTypeID, TypeName: e.Graph.typeName(in.MaterialTypeID),
				Activity: "", Decision: "buy", Quantity: qty, UnitCost: buyPrice, TotalCost: cost,
				Priced: buyOK, Thin: buyQuote.Thin, Source: buyQuote.Fallback, Confidence: leafConf,
				VolumeM3: SDEPackagedVolume(e.Graph.Types, in.MaterialTypeID) * qty,
			}
			if buyQuote.Fallback != "" {
				leaf.Source = buyQuote.Fallback
			}
			// In optimal/full_chain a build alternative was evaluated even when
			// buying won; report it (direct mode deliberately skips this).
			if built != nil && built.UnitCost > 0 {
				leaf.AlternativeCost = built.UnitCost
				leaf.AlternativeDecision = "build"
				if buyOK {
					leaf.Savings = (built.UnitCost - buyPrice) * qty
				}
			}
			children = append(children, leaf)
		}
		// EIV uses base ME 0 material quantities x CCP adjusted prices.
		if ap, ok := e.eivPrice(in.MaterialTypeID); ok {
			eiv += in.BaseQuantity * float64(runs) * ap
		}
	}

	jobFee, _, _, _, _, _ = e.jobFee(recipe.Activity, eiv, eff)
	inventionCost := 0.0
	var invDetail *InventionDetail
	if recipe.Activity == "manufacturing" && e.Profile.IncludeInvention {
		if inv, ok := e.Graph.InventionByBlueprint[recipe.BlueprintTypeID]; ok {
			invDetail = e.invention(inv, runs)
			inventionCost = invDetail.CostForJob
		}
	}
	jobCost := materialCost + jobFee + inventionCost
	unitCost := 0.0
	materialsUnit, jobFeeUnit, inventionUnit := 0.0, 0.0, 0.0
	if units > 0 {
		unitCost = jobCost / units
		materialsUnit = materialCost / units
		jobFeeUnit = jobFee / units
		inventionUnit = inventionCost / units
	}
	pricedChildren, totalChildren := 0, len(children)
	for _, ch := range children {
		if ch.Priced {
			pricedChildren++
		}
	}
	node := &CostNode{
		TypeID: typeID, TypeName: e.Graph.typeName(typeID), Activity: recipe.Activity, Decision: "build",
		Quantity: units, UnitCost: unitCost, TotalCost: jobCost,
		Materials: materialCost, JobFee: jobFee, Invention: inventionCost,
		Priced: len(unpriced) == 0, Thin: len(thin) > 0,
		Confidence:    nodeConfidence(priced, total, thin),
		MaterialsUnit: materialsUnit, JobFeeUnit: jobFeeUnit, InventionUnit: inventionUnit,
		VolumeM3:       SDEPackagedVolume(e.Graph.Types, typeID) * units,
		PricedChildren: pricedChildren, TotalChildren: totalChildren,
		RecipeID: recipe.RecipeID, BlueprintTypeID: recipe.BlueprintTypeID,
		JobTimeSeconds: e.jobTime(recipe, eff) * float64(runs),
		Children:       children,
	}
	if altPrice, _, altOK := e.priceOf(typeID); altOK && altPrice > 0 {
		node.AlternativeCost = altPrice
		node.AlternativeDecision = "buy"
		node.Savings = (altPrice - unitCost) * units
	}
	res := &evalResult{Node: node, TotalCost: jobCost, Units: units, UnitCost: unitCost,
		Priced: priced, Total: total, Unpriced: industryDedupeStrings(unpriced), Thin: industryDedupeStrings(thin)}
	e.memo[key] = res
	return cloneEval(res)
}

func (e *costEngine) buyLeaf(typeID int, qty float64) *evalResult {
	price, q, ok := e.priceOf(typeID)
	cost := price * qty
	conf := 100.0
	if !ok {
		conf = 10
	} else if q.Thin {
		conf = 55
	}
	node := &CostNode{
		TypeID: typeID, TypeName: e.Graph.typeName(typeID), Decision: "buy", Quantity: qty,
		UnitCost: price, TotalCost: cost, Priced: ok, Thin: q.Thin, Source: q.Fallback,
		Confidence: conf, VolumeM3: SDEPackagedVolume(e.Graph.Types, typeID) * qty,
	}
	if !ok {
		e.warn(fmt.Sprintf("no price for %s (%d)", e.Graph.typeName(typeID), typeID))
	}
	priced, total := 0, 1
	if ok {
		priced = 1
	}
	return &evalResult{Node: node, TotalCost: cost, Units: qty, UnitCost: price, Priced: priced, Total: total}
}

// jobFee computes the installation fee using the plan's transparent formula.
func (e *costEngine) jobFee(activity string, eiv float64, p IndustryProfile) (total, sci, scc, fac, alpha, exo float64) {
	sciRate := e.sciFor(activity)
	sciTerm := sciRate * (1 - p.StructureCostBonus)
	if sciTerm < 0 {
		sciTerm = 0
	}
	sci = eiv * sciTerm
	scc = eiv * (p.SCCSurcharge / 100)
	fac = eiv * (p.FacilityTax / 100)
	alpha = eiv * (p.AlphaTax / 100)
	exo = eiv * (p.ExordiumSurcharge / 100)
	total = sci + scc + fac + alpha + exo
	if total < 0 {
		total = 0
	}
	return total, sci, scc, fac, alpha, exo
}

// invention computes expected cost per successful BPC and amortizes it over
// the job's runs.
func (e *costEngine) invention(inv RecipeRecord, jobRuns int) *InventionDetail {
	p := inv.Probability
	if p <= 0 {
		p = 1
	}
	p = p * e.Profile.InventionSkillFactor
	if p > 1 {
		p = 1
	}
	if p < 0.001 {
		p = 0.001
	}
	attemptCost := 0.0
	var mats []string
	for _, in := range inv.Inputs {
		price, q, ok := e.priceOf(in.MaterialTypeID)
		if !ok {
			e.warn(fmt.Sprintf("no price for invention material %s (%d)", e.Graph.typeName(in.MaterialTypeID), in.MaterialTypeID))
		} else if q.Thin {
			mats = append(mats, e.Graph.typeName(in.MaterialTypeID)+" (thin)")
		}
		attemptCost += in.BaseQuantity * price
		mats = append(mats, fmt.Sprintf("%s × %g", e.Graph.typeName(in.MaterialTypeID), in.BaseQuantity))
	}
	attempts := 1 / p
	successCost := attempts*attemptCost + e.Profile.CopyCost
	runsPerSuccess := max(inv.OutputQuantity, 1)
	neededCopies := int(math.Ceil(float64(jobRuns) / float64(runsPerSuccess)))
	if neededCopies < 1 {
		neededCopies = 1
	}
	return &InventionDetail{
		BlueprintTypeID: inv.BlueprintTypeID, SuccessChance: p, ExpectedAttempts: attempts,
		AttemptCost: attemptCost, ExpectedSuccessCost: successCost, RunsPerSuccess: runsPerSuccess,
		CostForJob: successCost * float64(neededCopies), Materials: mats,
	}
}

func scaleCostNode(n *CostNode, factor float64) *CostNode {
	if n == nil {
		return nil
	}
	if factor <= 0 {
		factor = 1
	}
	c := *n
	c.Quantity *= factor
	c.TotalCost *= factor
	c.Materials *= factor
	c.JobFee *= factor
	c.Invention *= factor
	c.Savings *= factor
	c.VolumeM3 *= factor
	if len(n.Children) > 0 {
		c.Children = make([]*CostNode, len(n.Children))
		for i, ch := range n.Children {
			c.Children[i] = scaleCostNode(ch, factor)
		}
	}
	return &c
}

func cloneEval(r *evalResult) *evalResult {
	if r == nil {
		return nil
	}
	c := *r
	c.Node = scaleCostNode(r.Node, 1)
	c.Unpriced = append([]string(nil), r.Unpriced...)
	c.Thin = append([]string(nil), r.Thin...)
	return &c
}

func industryDedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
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

func computeShares(node *CostNode, rootTotal float64, depth int) {
	if node == nil {
		return
	}
	if rootTotal > 0 {
		node.SharePct = node.TotalCost / rootTotal * 100
	}
	for _, ch := range node.Children {
		computeShares(ch, rootTotal, depth+1)
	}
}

func collectBottlenecks(root *CostNode, thin map[string]bool) []Bottleneck {
	if root == nil {
		return nil
	}
	var all []Bottleneck
	var walk func(n *CostNode, rootNode bool)
	walk = func(n *CostNode, rootNode bool) {
		if !rootNode {
			confidence := 100.0
			if !n.Priced {
				confidence = 10
			} else if n.Thin {
				confidence = 55
			}
			reason := ""
			switch {
			case !n.Priced:
				reason = "unpriced: estimate is incomplete"
			case n.Thin:
				reason = "thin market price"
			case n.Decision == "build":
				reason = "built input"
			default:
				reason = "market input"
			}
			all = append(all, Bottleneck{
				TypeID: n.TypeID, TypeName: n.TypeName, UnitCost: n.UnitCost, TotalCost: n.TotalCost,
				SharePct: n.SharePct, Decision: n.Decision, Reason: reason, Confidence: confidence,
			})
		}
		for _, ch := range n.Children {
			walk(ch, false)
		}
	}
	walk(root, true)
	sort.Slice(all, func(i, j int) bool { return all[i].TotalCost > all[j].TotalCost })
	if len(all) > 10 {
		all = all[:10]
	}
	return all
}

// computeCost evaluates one product under a profile and context.
func (i *Industry) computeCost(req IndustryCostRequest, graph *IndustryGraph, prices map[int]PriceQuote, globals map[int]GlobalPrice, sci map[string]float64, asOf string) (*IndustryCostResult, error) {
	if req.TypeID <= 0 {
		return nil, fmt.Errorf("%w: type_id is required", ErrInvalidInput)
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "direct"
	}
	switch mode {
	case "direct", "full_chain", "optimal":
	default:
		return nil, fmt.Errorf("%w: mode must be direct, full_chain or optimal", ErrInvalidInput)
	}
	var profile IndustryProfile
	var err error
	if req.ResolvedProfile != nil {
		profile = *req.ResolvedProfile
	} else {
		profile, err = ResolveIndustryProfile(req.Profile, req.Overrides)
		if err != nil {
			return nil, err
		}
	}
	if req.LocationID > 0 {
		profile.LocationID = req.LocationID
	}
	if req.RegionID > 0 {
		profile.RegionID = req.RegionID
	}
	if req.PriceBasis != "" {
		profile.PriceBasis = strings.ToLower(req.PriceBasis)
	}
	if profile.PriceBasis == "" {
		profile.PriceBasis = "sell_p5"
	}
	switch profile.PriceBasis {
	case "sell_p5", "sell_min", "buy_max", "average":
	default:
		return nil, fmt.Errorf("%w: invalid price_basis", ErrInvalidInput)
	}
	if profile.LocationID <= 0 {
		profile.LocationID = profile.RegionID
	}
	// Allow passing a blueprint id: resolve to its manufacturing product.
	typeID := req.TypeID
	recipe, ok := graph.primaryRecipe(typeID, "")
	if !ok || recipe.OutputTypeID == 0 {
		for _, r := range graph.ByBlueprint[typeID] {
			if r.Activity == "manufacturing" && r.OutputTypeID > 0 {
				recipe, typeID, ok = r, r.OutputTypeID, true
				break
			}
		}
	}
	if !ok || recipe.OutputTypeID == 0 {
		return nil, fmt.Errorf("%w: no build recipe for type %d", ErrInvalidInput, req.TypeID)
	}
	outQty := max(recipe.OutputQuantity, 1)
	qty := req.Quantity
	if qty <= 0 {
		runs := max(profile.Runs, 1)
		qty = outQty * runs
	}
	runs := int(math.Ceil(float64(qty) / float64(outQty)))
	if runs < 1 {
		runs = 1
	}
	profile.Runs = runs
	eng := newCostEngine(graph, profile, mode, prices, globals, sci)
	eng.Forecasts = req.ForecastPrices
	res := eng.evaluate(typeID, runs, 0)
	if res == nil || res.Node == nil {
		return nil, fmt.Errorf("%w: could not evaluate recipe for type %d", ErrInvalidInput, req.TypeID)
	}
	root := res.Node
	computeShares(root, res.TotalCost, 0)
	// Coverage and confidence.
	unpricedSet := map[string]bool{}
	thinSet := map[string]bool{}
	var walkCoverage func(n *CostNode)
	walkCoverage = func(n *CostNode) {
		if !n.Priced && n.Decision == "buy" {
			unpricedSet[n.TypeName] = true
		}
		if n.Thin && n.Decision == "buy" {
			thinSet[n.TypeName] = true
		}
		for _, ch := range n.Children {
			walkCoverage(ch)
		}
	}
	walkCoverage(root)
	cov := CostCoverage{PricedInputs: res.Priced, TotalInputs: res.Total, Unpriced: sortedKeys(unpricedSet), ThinInputs: sortedKeys(thinSet)}
	if cov.PricedInputs == 0 && cov.TotalInputs == 0 {
		// Root is priced from the market only.
		if q := eng.quote(typeID); q.Available {
			cov.PricedInputs, cov.TotalInputs = 1, 1
		}
	}
	confidence := 100.0
	if cov.TotalInputs > 0 {
		unc := float64(cov.TotalInputs-cov.PricedInputs) / float64(cov.TotalInputs)
		confidence -= 60 * unc
	}
	if len(cov.ThinInputs) > 0 {
		confidence -= math.Min(20, float64(len(cov.ThinInputs))*5)
	}
	if eng.missingSCI {
		confidence -= 5
		eng.warn("system cost index unavailable; using fallback SCI 0.05")
	}
	if res.CycleHit {
		confidence -= 15
	}
	for _, ch := range root.Children {
		if ch.Source != "" && ch.Decision == "buy" {
			confidence -= 2
			break
		}
	}
	if eng.unmetSkillReqs > 0 {
		confidence -= 3 * float64(eng.unmetSkillReqs)
	}
	confidence = math.Max(0, math.Min(100, confidence))
	root.Confidence = confidence

	q := eng.quote(typeID)
	outputQuote := prices[typeID]
	if !outputQuote.Available {
		outputQuote = q
	}
	// Prefer snapshot sell/buy for market comparison, independent of the
	// input valuation basis.
	sellP5 := outputQuote.SellP5
	buyMax := outputQuote.BuyMax
	if sellP5 <= 0 {
		sellP5 = outputQuote.Price
	}
	if buyMax <= 0 {
		buyMax = outputQuote.Price
	}
	netSell := sellP5 * (1 - (profile.SalesTax+profile.BrokerFee)/100)
	pUnit := netSell - res.UnitCost
	margin := 0.0
	if netSell > 0 {
		margin = (netSell - res.UnitCost) / netSell * 100
	}
	produced := outQty * runs
	profitJob := pUnit * float64(produced)
	roi := 0.0
	if res.TotalCost > 0 {
		roi = profitJob / res.TotalCost * 100
	}
	runTime := root.JobTimeSeconds
	iskHour := 0.0
	if runTime > 0 {
		iskHour = profitJob / (runTime / 3600)
	}
	market := MarketSummary{
		SellP5: sellP5, BuyMax: buyMax, NetSell: netSell, ProfitUnit: pUnit, ProfitJob: profitJob,
		MarginPct: margin, ROIPct: roi, ISKPerHour: iskHour, Available: sellP5 > 0,
	}
	if !market.Available {
		eng.warn("no market price for output; margin cannot be determined")
	}
	if root.Materials <= 0 && root.JobFee > 0 {
		eng.warn("recipe has no material inputs")
	}
	eivVal := 0.0
	for _, in := range recipe.Inputs {
		if ap, ok := eng.eivPrice(in.MaterialTypeID); ok {
			eivVal += in.BaseQuantity * float64(runs) * ap
		}
	}
	_, sciCost, sccCost, facCost, alphaCost, exoCost := eng.jobFee(recipe.Activity, eivVal, applyReactionZeroTE(profile, recipe.Activity))
	bd := CostBreakdown{
		MaterialsPerJob: root.Materials,
		JobFee:          root.JobFee,
		Invention:       root.Invention,
		SCICost:         sciCost,
		SCCSurcharge:    sccCost,
		FacilityTax:     facCost,
		AlphaTax:        alphaCost,
		Exordium:        exoCost,
		JobTimeSeconds:  runTime,
		EIV:             eivVal,
		JobCount:        runs,
	}
	if produced > 0 {
		bd.Materials = root.Materials / float64(produced)
		bd.JobFeeUnit = root.JobFee / float64(produced)
		bd.InventionUnit = root.Invention / float64(produced)
		bd.OtherUnit = 0
	}
	invDetail := eng.inventionDetail(recipe, runs)
	warnings := append([]string(nil), eng.warnings...)
	if !profile.IncludeInvention && len(graph.InventionByBlueprint) > 0 {
		if _, ok := graph.InventionByBlueprint[recipe.BlueprintTypeID]; ok {
			warnings = append(warnings, "invention cost excluded by profile")
		}
	}
	if warnings == nil {
		warnings = []string{}
	}
	result := &IndustryCostResult{
		TypeID: typeID, TypeName: graph.typeName(typeID), BlueprintTypeID: recipe.BlueprintTypeID,
		Activity: recipe.Activity, Quantity: qty, Runs: runs, ProducedQuantity: produced, Mode: mode,
		AsOf: asOf, SDEVersion: graph.Version, Profile: profile, LocationID: profile.LocationID, RegionID: profile.RegionID,
		Currency: "ISK", UnitCost: res.UnitCost, TotalCost: res.UnitCost * float64(produced),
		Breakdown: bd, Market: market, CostTree: root, Bottlenecks: collectBottlenecks(root, thinSet),
		Coverage: cov, Confidence: confidence, Warnings: warnings, Invention: invDetail,
	}
	return result, nil
}

// inventionDetail returns the invention estimate for the top-level recipe.
func (e *costEngine) inventionDetail(recipe RecipeRecord, runs int) *InventionDetail {
	if recipe.Activity != "manufacturing" || !e.Profile.IncludeInvention {
		return nil
	}
	inv, ok := e.Graph.InventionByBlueprint[recipe.BlueprintTypeID]
	if !ok {
		return nil
	}
	return e.invention(inv, runs)
}

func applyReactionZeroTE(p IndustryProfile, activity string) IndustryProfile {
	if activity == "reaction" {
		p.ME, p.TE = 0, 0
	}
	return p
}

// IndustryCostRequest is the POST body for /industry/cost and /industry/tree.
type IndustryCostRequest struct {
	TypeID     int                `json:"type_id"`
	Quantity   int                `json:"quantity"`
	Mode       string             `json:"mode"`
	Profile    string             `json:"profile"`
	Overrides  *IndustryOverrides `json:"overrides,omitempty"`
	RegionID   int                `json:"region_id,omitempty"`
	LocationID int                `json:"location_id,omitempty"`
	PriceBasis string             `json:"price_basis,omitempty"`
	// ResolvedProfile and ForecastPrices are internal hooks for build-location
	// comparison and forecast cost bands; they are never serialized.
	ResolvedProfile *IndustryProfile      `json:"-"`
	ForecastPrices  map[int]ForecastPrice `json:"-"`
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
