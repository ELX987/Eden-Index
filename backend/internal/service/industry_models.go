package service

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// IndustryProfile is a complete set of build assumptions. Every cost result
// carries the profile it was evaluated under so numbers are never opaque.
type IndustryProfile struct {
	ID                    string  `json:"id"`
	Name                  string  `json:"name,omitempty"`
	ME                    int     `json:"me"`
	TE                    int     `json:"te"`
	Runs                  int     `json:"runs"`
	IndustryLevel         int     `json:"industry_level"`
	AdvancedIndustryLevel int     `json:"advanced_industry_level"`
	ReactionsLevel        int     `json:"reactions_level"`
	RequiredSkillLevel    int     `json:"required_skill_level"`
	Structure             string  `json:"structure"`
	StructureMatBonus     float64 `json:"structure_mat_bonus"`
	StructureTimeBonus    float64 `json:"structure_time_bonus"`
	StructureCostBonus    float64 `json:"structure_cost_bonus"`
	RigMatBonus           float64 `json:"rig_mat_bonus"`
	RigTimeBonus          float64 `json:"rig_time_bonus"`
	ImplantTimeBonus      float64 `json:"implant_time_bonus"`
	FacilityTax           float64 `json:"facility_tax_pct"`
	SCCSurcharge          float64 `json:"scc_surcharge_pct"`
	AlphaTax              float64 `json:"alpha_tax_pct"`
	ExordiumSurcharge     float64 `json:"exordium_surcharge_pct"`
	SalesTax              float64 `json:"sales_tax_pct"`
	BrokerFee             float64 `json:"broker_fee_pct"`
	PriceBasis            string  `json:"price_basis"`
	RegionID              int     `json:"region_id"`
	LocationID            int     `json:"location_id"`
	SystemID              int     `json:"system_id"`
	IncludeInvention      bool    `json:"include_invention"`
	InventionSkillFactor  float64 `json:"invention_skill_factor"`
	CopyCost              float64 `json:"copy_cost"`
}

// IndustryOverrides are explicit user edits layered on top of a built-in
// profile. Pointer fields distinguish "not supplied" from zero.
type IndustryOverrides struct {
	ME                    *int     `json:"me"`
	TE                    *int     `json:"te"`
	Runs                  *int     `json:"runs"`
	IndustryLevel         *int     `json:"industry_level"`
	AdvancedIndustryLevel *int     `json:"advanced_industry_level"`
	ReactionsLevel        *int     `json:"reactions_level"`
	RequiredSkillLevel    *int     `json:"required_skill_level"`
	Structure             *string  `json:"structure"`
	RigMatBonus           *float64 `json:"rig_mat_bonus"`
	RigTimeBonus          *float64 `json:"rig_time_bonus"`
	ImplantTimeBonus      *float64 `json:"implant_time_bonus"`
	FacilityTax           *float64 `json:"facility_tax_pct"`
	SCCSurcharge          *float64 `json:"scc_surcharge_pct"`
	AlphaTax              *float64 `json:"alpha_tax_pct"`
	ExordiumSurcharge     *float64 `json:"exordium_surcharge_pct"`
	SalesTax              *float64 `json:"sales_tax_pct"`
	BrokerFee             *float64 `json:"broker_fee_pct"`
	PriceBasis            *string  `json:"price_basis"`
	RegionID              *int     `json:"region_id"`
	LocationID            *int     `json:"location_id"`
	SystemID              *int     `json:"system_id"`
	IncludeInvention      *bool    `json:"include_invention"`
	InventionSkillFactor  *float64 `json:"invention_skill_factor"`
	CopyCost              *float64 `json:"copy_cost"`
}

// StructureBonus holds the engineering-complex role modifiers used by the
// job-time and material formulas. Values are data, not scattered constants.
type StructureBonus struct {
	Key       string  `json:"key"`
	Name      string  `json:"name"`
	MatBonus  float64 `json:"mat_bonus"`
	TimeBonus float64 `json:"time_bonus"`
	CostBonus float64 `json:"cost_bonus"`
	Note      string  `json:"note"`
}

var IndustryStructures = []StructureBonus{
	{Key: "npc", Name: "NPC station", MatBonus: 0, TimeBonus: 0, CostBonus: 0, Note: "No role bonus; NPC facility tax 0.25%"},
	{Key: "raitaru", Name: "Raitaru", MatBonus: 0.01, TimeBonus: 0.15, CostBonus: 0.03, Note: "1% ME, 15% faster, 3% SCI cost reduction"},
	{Key: "azbel", Name: "Azbel", MatBonus: 0.01, TimeBonus: 0.20, CostBonus: 0.04, Note: "1% ME, 20% faster, 4% SCI cost reduction"},
	{Key: "sotiyo", Name: "Sotiyo", MatBonus: 0.01, TimeBonus: 0.30, CostBonus: 0.05, Note: "1% ME, 30% faster, 5% SCI cost reduction"},
	{Key: "tatara", Name: "Tatara", MatBonus: 0, TimeBonus: 0.25, CostBonus: 0, Note: "Reaction time role bonus"},
	{Key: "fulcrum", Name: "The Fulcrum (Zarzakh)", MatBonus: 0.06, TimeBonus: 0.70, CostBonus: 0, Note: "Assembly line 186 target list only"},
}

// StructureByKey returns the structure bonus definition.
func StructureByKey(key string) (StructureBonus, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	for _, s := range IndustryStructures {
		if s.Key == key {
			return s, true
		}
	}
	return StructureBonus{}, false
}

// BuiltinIndustryProfiles returns the versioned built-in assumption profiles.
func BuiltinIndustryProfiles() []IndustryProfile {
	npc := IndustryProfile{
		ID: "npc-max", Name: "Max skills · NPC station",
		ME: 10, TE: 20, Runs: 1,
		IndustryLevel: 5, AdvancedIndustryLevel: 5, ReactionsLevel: 5, RequiredSkillLevel: 5,
		Structure:   "npc",
		FacilityTax: 0.25, SCCSurcharge: 4, AlphaTax: 0, ExordiumSurcharge: 0,
		SalesTax: 3.37, BrokerFee: 1.5,
		PriceBasis: "sell_p5", RegionID: ReferenceRegion, LocationID: ReferenceRegion, SystemID: 30000142,
		IncludeInvention: true, InventionSkillFactor: 1, CopyCost: 0,
	}
	ec := npc
	ec.ID, ec.Name = "engineering-t2", "Max skills · Engineering Complex (T2 rigs)"
	ec.Structure = "raitaru"
	applyStructureBonus(&ec, "raitaru")
	ec.RigMatBonus = -0.048
	ec.RigTimeBonus = -0.48
	ec.FacilityTax = 1.0
	ec.ImplantTimeBonus = 0

	casual := npc
	casual.ID, casual.Name = "casual", "Casual / mid skills · NPC station"
	casual.ME, casual.TE = 6, 10
	casual.IndustryLevel, casual.AdvancedIndustryLevel, casual.ReactionsLevel = 3, 3, 3
	casual.RequiredSkillLevel = 3
	casual.FacilityTax = 0.25

	capital := npc
	capital.ID, capital.Name = "capital", "Capital / supercapital · Sotiyo"
	capital.Structure = "sotiyo"
	applyStructureBonus(&capital, "sotiyo")
	capital.RigMatBonus = -0.048
	capital.RigTimeBonus = -0.72
	capital.FacilityTax = 1.0
	capital.IncludeInvention = true

	return []IndustryProfile{npc, ec, casual, capital}
}

// IndustryProfileByID resolves a built-in profile by id.
func IndustryProfileByID(id string) (IndustryProfile, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		id = "npc-max"
	}
	for _, p := range BuiltinIndustryProfiles() {
		if p.ID == id {
			return p, true
		}
	}
	return IndustryProfile{}, false
}

func applyStructureBonus(p *IndustryProfile, key string) {
	if s, ok := StructureByKey(key); ok {
		p.Structure = s.Key
		p.StructureMatBonus = s.MatBonus
		p.StructureTimeBonus = s.TimeBonus
		p.StructureCostBonus = s.CostBonus
	}
}

// ResolveIndustryProfile applies request-level location/basis overrides and
// optional profile overrides, then validates every field.
func ResolveIndustryProfile(profileID string, overrides *IndustryOverrides) (IndustryProfile, error) {
	p, ok := IndustryProfileByID(profileID)
	if !ok {
		return p, fmt.Errorf("%w: unknown industry profile %q", ErrInvalidInput, profileID)
	}
	if overrides != nil {
		if overrides.ME != nil {
			p.ME = *overrides.ME
		}
		if overrides.TE != nil {
			p.TE = *overrides.TE
		}
		if overrides.Runs != nil {
			p.Runs = *overrides.Runs
		}
		if overrides.IndustryLevel != nil {
			p.IndustryLevel = *overrides.IndustryLevel
		}
		if overrides.AdvancedIndustryLevel != nil {
			p.AdvancedIndustryLevel = *overrides.AdvancedIndustryLevel
		}
		if overrides.ReactionsLevel != nil {
			p.ReactionsLevel = *overrides.ReactionsLevel
		}
		if overrides.RequiredSkillLevel != nil {
			p.RequiredSkillLevel = *overrides.RequiredSkillLevel
		}
		if overrides.Structure != nil {
			applyStructureBonus(&p, *overrides.Structure)
		}
		if overrides.RigMatBonus != nil {
			p.RigMatBonus = *overrides.RigMatBonus
		}
		if overrides.RigTimeBonus != nil {
			p.RigTimeBonus = *overrides.RigTimeBonus
		}
		if overrides.ImplantTimeBonus != nil {
			p.ImplantTimeBonus = *overrides.ImplantTimeBonus
		}
		if overrides.FacilityTax != nil {
			p.FacilityTax = *overrides.FacilityTax
		}
		if overrides.SCCSurcharge != nil {
			p.SCCSurcharge = *overrides.SCCSurcharge
		}
		if overrides.AlphaTax != nil {
			p.AlphaTax = *overrides.AlphaTax
		}
		if overrides.ExordiumSurcharge != nil {
			p.ExordiumSurcharge = *overrides.ExordiumSurcharge
		}
		if overrides.SalesTax != nil {
			p.SalesTax = *overrides.SalesTax
		}
		if overrides.BrokerFee != nil {
			p.BrokerFee = *overrides.BrokerFee
		}
		if overrides.PriceBasis != nil {
			p.PriceBasis = strings.ToLower(*overrides.PriceBasis)
		}
		if overrides.RegionID != nil {
			p.RegionID = *overrides.RegionID
		}
		if overrides.LocationID != nil {
			p.LocationID = *overrides.LocationID
		}
		if overrides.SystemID != nil {
			p.SystemID = *overrides.SystemID
		}
		if overrides.IncludeInvention != nil {
			p.IncludeInvention = *overrides.IncludeInvention
		}
		if overrides.InventionSkillFactor != nil {
			p.InventionSkillFactor = *overrides.InventionSkillFactor
		}
		if overrides.CopyCost != nil {
			p.CopyCost = *overrides.CopyCost
		}
	}
	if p.ME < 0 || p.ME > 10 {
		return p, fmt.Errorf("%w: ME must be between 0 and 10", ErrInvalidInput)
	}
	if p.TE < 0 || p.TE > 20 {
		return p, fmt.Errorf("%w: TE must be between 0 and 20", ErrInvalidInput)
	}
	if p.Runs < 1 || p.Runs > 100000 {
		return p, fmt.Errorf("%w: runs must be between 1 and 100000", ErrInvalidInput)
	}
	if p.IndustryLevel < 0 || p.IndustryLevel > 5 || p.AdvancedIndustryLevel < 0 || p.AdvancedIndustryLevel > 5 || p.ReactionsLevel < 0 || p.ReactionsLevel > 5 || p.RequiredSkillLevel < 0 || p.RequiredSkillLevel > 5 {
		return p, fmt.Errorf("%w: skill levels must be between 0 and 5", ErrInvalidInput)
	}
	if p.FacilityTax < 0 || p.FacilityTax > 10 || p.SalesTax < 0 || p.SalesTax > 50 || p.BrokerFee < 0 || p.BrokerFee > 10 {
		return p, fmt.Errorf("%w: fee percentages out of range", ErrInvalidInput)
	}
	if p.SCCSurcharge < 0 || p.AlphaTax < 0 || p.ExordiumSurcharge < 0 || p.ImplantTimeBonus < 0 || p.ImplantTimeBonus > 0.5 {
		return p, fmt.Errorf("%w: surcharge percentages out of range", ErrInvalidInput)
	}
	if p.PriceBasis == "" {
		p.PriceBasis = "sell_p5"
	}
	switch p.PriceBasis {
	case "sell_p5", "sell_min", "buy_max", "average":
	default:
		return p, fmt.Errorf("%w: price_basis must be sell_p5, sell_min, buy_max or average", ErrInvalidInput)
	}
	if p.RegionID <= 0 {
		p.RegionID = ReferenceRegion
	}
	if p.LocationID <= 0 {
		p.LocationID = p.RegionID
	}
	if p.SystemID <= 0 {
		p.SystemID = 30000142
	}
	if p.InventionSkillFactor <= 0 {
		p.InventionSkillFactor = 1
	}
	if p.CopyCost < 0 {
		p.CopyCost = 0
	}
	if p.Name == "" {
		p.Name = p.ID
	}
	return p, nil
}

// RecipeRecord is a normalized blueprint activity row with its inputs and skills.
type RecipeRecord struct {
	RecipeID        int                 `json:"recipe_id"`
	BlueprintTypeID int                 `json:"blueprint_type_id"`
	Activity        string              `json:"activity"`
	OutputTypeID    int                 `json:"output_type_id"`
	OutputQuantity  int                 `json:"output_quantity"`
	Probability     float64             `json:"probability"`
	BaseTimeSeconds int                 `json:"base_time_seconds"`
	MaxRuns         int                 `json:"max_runs"`
	SDEVersion      string              `json:"sde_version"`
	Inputs          []RecipeInputRecord `json:"inputs,omitempty"`
	Skills          []RecipeSkillRecord `json:"skills,omitempty"`
}

type RecipeInputRecord struct {
	MaterialTypeID   int     `json:"material_type_id"`
	BaseQuantity     float64 `json:"base_quantity"`
	ConsumptionClass string  `json:"consumption_class"`
}

type RecipeSkillRecord struct {
	SkillTypeID int `json:"skill_type_id"`
	Level       int `json:"level"`
}

// SDEType is the compact type metadata imported from the static data export.
type SDEType struct {
	TypeID            int     `json:"type_id"`
	Name              string  `json:"name"`
	GroupID           int     `json:"group_id"`
	GroupName         string  `json:"group_name"`
	CategoryID        int     `json:"category_id"`
	CategoryName      string  `json:"category_name"`
	Volume            float64 `json:"volume"`
	PackagedVolume    float64 `json:"packaged_volume"`
	TimeBonusPerLevel float64 `json:"time_bonus_per_level"`
	PortionSize       int     `json:"portion_size"`
	Published         bool    `json:"published"`
	BasePrice         float64 `json:"base_price"`
	TechLevel         int     `json:"tech_level"`
	MetaGroupID       int     `json:"meta_group_id"`
	MetaLevel         int     `json:"meta_level"`
	MarketGroupID     int     `json:"market_group_id"`
	SpecialEdition    bool    `json:"special_edition"`
}

// SDEImport records one static-data import for auditability.
type SDEImport struct {
	ID             int64  `json:"id,omitempty"`
	Build          string `json:"build"`
	Source         string `json:"source"`
	Checksum       string `json:"checksum"`
	ImportedAt     string `json:"imported_at"`
	BlueprintCount int    `json:"blueprint_count"`
	RecipeCount    int    `json:"recipe_count"`
	TypeCount      int    `json:"type_count"`
	Notes          string `json:"notes,omitempty"`
}

// PriceBasisValue extracts the requested price from an order-book snapshot.
func PriceBasisValue(s Snapshot, basis string) (float64, bool) {
	var p *float64
	switch basis {
	case "sell_min":
		p = s.SellMin
	case "buy_max":
		p = s.BuyMax
	default:
		p = s.SellP5
	}
	if p != nil && *p > 0 {
		return *p, true
	}
	if s.BuyMax != nil && *s.BuyMax > 0 {
		return *s.BuyMax, true
	}
	if s.SellMin != nil && *s.SellMin > 0 {
		return *s.SellMin, true
	}
	return 0, false
}

// IndustryGraph is the in-memory directed recipe graph.
type IndustryGraph struct {
	// ByBlueprint indexes every activity by blueprint type id.
	ByBlueprint map[int][]RecipeRecord
	// PrimaryByOutput maps an output type id to its preferred manufacturing
	// (or reaction) recipe for the product.
	PrimaryByOutput map[int]RecipeRecord
	// InventionByBlueprint maps a blueprint type id to the invention recipe
	// that produces BPCs of that blueprint.
	InventionByBlueprint map[int]RecipeRecord
	// Types carries SDE metadata by type id.
	Types   map[int]SDEType
	Version string
	Import  *SDEImport
}

// NewIndustryGraph indexes a flat list of recipe records.
func NewIndustryGraph(recipes []RecipeRecord, types map[int]SDEType, version string, imp *SDEImport) *IndustryGraph {
	g := &IndustryGraph{
		ByBlueprint:          map[int][]RecipeRecord{},
		PrimaryByOutput:      map[int]RecipeRecord{},
		InventionByBlueprint: map[int]RecipeRecord{},
		Types:                types,
		Version:              version,
		Import:               imp,
	}
	if g.Types == nil {
		g.Types = map[int]SDEType{}
	}
	for _, r := range recipes {
		r.Inputs = append([]RecipeInputRecord(nil), r.Inputs...)
		r.Skills = append([]RecipeSkillRecord(nil), r.Skills...)
		g.ByBlueprint[r.BlueprintTypeID] = append(g.ByBlueprint[r.BlueprintTypeID], r)
		if r.Activity == "invention" && r.OutputTypeID > 0 {
			g.InventionByBlueprint[r.OutputTypeID] = r
		}
		if (r.Activity == "manufacturing" || r.Activity == "reaction") && r.OutputTypeID > 0 {
			cur, ok := g.PrimaryByOutput[r.OutputTypeID]
			if !ok || (cur.Activity == "reaction" && r.Activity == "manufacturing") {
				g.PrimaryByOutput[r.OutputTypeID] = r
			}
		}
	}
	return g
}

func (g *IndustryGraph) primaryRecipe(typeID int, activity string) (RecipeRecord, bool) {
	if g == nil {
		return RecipeRecord{}, false
	}
	if activity != "" {
		for _, r := range g.ByBlueprint[typeID] {
			if r.Activity == activity && r.OutputTypeID > 0 {
				return r, true
			}
		}
		// Allow callers to ask by product type id as a convenience.
		if recs, ok := g.ByBlueprint[typeID]; ok && len(recs) > 0 {
			for _, r := range recs {
				if r.Activity == activity {
					return r, true
				}
			}
		}
	}
	if r, ok := g.PrimaryByOutput[typeID]; ok {
		return r, true
	}
	return RecipeRecord{}, false
}

// recipeForType finds the recipe producing typeID, preferring manufacturing.
func (g *IndustryGraph) recipeForType(typeID int) (RecipeRecord, bool) {
	if g == nil {
		return RecipeRecord{}, false
	}
	if r, ok := g.PrimaryByOutput[typeID]; ok {
		return r, true
	}
	for _, r := range g.ByBlueprint[typeID] {
		if r.Activity == "manufacturing" || r.Activity == "reaction" {
			if r.OutputTypeID == typeID {
				return r, true
			}
		}
	}
	return RecipeRecord{}, false
}

func (g *IndustryGraph) typeName(typeID int) string {
	if g == nil {
		return fmt.Sprintf("#%d", typeID)
	}
	if t, ok := g.Types[typeID]; ok && t.Name != "" {
		return t.Name
	}
	return fmt.Sprintf("#%d", typeID)
}

// AdjustedMEQuantity computes the job-level material quantity:
// max(runs, ceil(round(runs*base*(1-ME/100)*M_structure*(1+rigMatMod), 2))).
func AdjustedMEQuantity(baseQty float64, runs, me int, structureMatBonus, rigMatBonus float64) float64 {
	if baseQty <= 0 || runs <= 0 {
		return 0
	}
	matMod := 1 - float64(me)/100
	if matMod < 0 {
		matMod = 0
	}
	structureMatMod := 1 - structureMatBonus
	if structureMatMod < 0 {
		structureMatMod = 0
	}
	rigMod := 1 + rigMatBonus
	if rigMod < 0 {
		rigMod = 0
	}
	raw := float64(runs) * baseQty * matMod * structureMatMod * rigMod
	rounded := math.Round(raw*100) / 100
	q := math.Ceil(rounded)
	if floor := float64(runs); q < floor {
		q = floor
	}
	return q
}

// JobTimeSeconds applies TE, skills, structure, rigs and implant time bonuses.
func JobTimeSeconds(r RecipeRecord, p IndustryProfile) float64 {
	base := float64(r.BaseTimeSeconds)
	if base <= 0 {
		return 0
	}
	te := 1 - float64(p.TE)/100
	if te < 0 {
		te = 0
	}
	ind, adv := 0.0, 0.0
	if r.Activity == "reaction" {
		ind = 0.04 * float64(p.ReactionsLevel)
	} else {
		ind = 0.04 * float64(p.IndustryLevel)
		adv = 0.03 * float64(p.AdvancedIndustryLevel)
	}
	structure := 1 - p.StructureTimeBonus
	if structure < 0 {
		structure = 0
	}
	rig := 1 + p.RigTimeBonus
	if rig < 0 {
		rig = 0
	}
	implant := 1 - p.ImplantTimeBonus
	if implant < 0 {
		implant = 0
	}
	t := base * te * (1 - ind) * (1 - adv) * structure * rig * implant
	if t < 0 {
		t = 0
	}
	return t
}

// SkillTimeBonusFactor applies blueprint required-skill time bonuses
// (SDE dogma attribute 1982, percent per level, negative reduces time). The
// profile's RequiredSkillLevel is clamped to 0..5 and each factor is clamped
// to at least 0.1. Reaction jobs do not use blueprint-skill time bonuses.
func SkillTimeBonusFactor(r RecipeRecord, p IndustryProfile, types map[int]SDEType) float64 {
	if r.Activity == "reaction" {
		return 1
	}
	level := p.RequiredSkillLevel
	if level < 0 {
		level = 0
	} else if level > 5 {
		level = 5
	}
	factor := 1.0
	for _, sk := range r.Skills {
		t, ok := types[sk.SkillTypeID]
		if !ok || t.TimeBonusPerLevel == 0 {
			continue
		}
		f := 1 + (t.TimeBonusPerLevel/100)*float64(level)
		if f < 0.1 {
			f = 0.1
		}
		factor *= f
	}
	return factor
}

// JobTimeSecondsWithTypes is JobTimeSeconds including blueprint skill time
// bonuses from the SDE type table.
func JobTimeSecondsWithTypes(r RecipeRecord, p IndustryProfile, types map[int]SDEType) float64 {
	return JobTimeSeconds(r, p) * SkillTimeBonusFactor(r, p, types)
}

// SDEPackagedVolume returns the packaged volume of a type, falling back to its
// unpackaged volume when packaged volume is unknown.
func SDEPackagedVolume(types map[int]SDEType, typeID int) float64 {
	t, ok := types[typeID]
	if !ok {
		return 0
	}
	if t.PackagedVolume > 0 {
		return t.PackagedVolume
	}
	return t.Volume
}

// sortRecipeInputs gives stable output ordering (by type id).
func sortRecipeInputs(in []RecipeInputRecord) {
	sort.Slice(in, func(i, j int) bool { return in[i].MaterialTypeID < in[j].MaterialTypeID })
}
