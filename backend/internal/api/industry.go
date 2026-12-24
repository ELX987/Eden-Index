package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"eden-index/internal/service"
)

// industryRoutes registers the Industry Intelligence API.
func (s *Server) industryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/industry/profiles", s.industryProfiles)
	mux.HandleFunc("GET /api/v1/industry/overview", s.industryOverview)
	mux.HandleFunc("GET /api/v1/industry/region", s.industryRegion)
	mux.HandleFunc("GET /api/v1/industry/recipes", s.industryRecipes)
	mux.HandleFunc("GET /api/v1/industry/items/{type_id}", s.industryItem)
	mux.HandleFunc("POST /api/v1/industry/cost", s.industryCost)
	mux.HandleFunc("POST /api/v1/industry/tree", s.industryTree)
	mux.HandleFunc("GET /api/v1/industry/margin", s.industryMargin)
	mux.HandleFunc("GET /api/v1/industry/sourcing", s.industrySourcing)
	mux.HandleFunc("GET /api/v1/industry/history", s.industryHistory)
	mux.HandleFunc("GET /api/v1/industry/forecast", s.industryForecast)
	mux.HandleFunc("POST /api/v1/industry/plan", s.industryPlan)
	mux.HandleFunc("POST /api/v1/industry/basket", s.industryBasket)
	mux.HandleFunc("GET /api/v1/industry/blueprints/{blueprint_type_id}/bpc-value", s.industryBPCValue)
}

func (s *Server) industryProfiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"profiles":   service.BuiltinIndustryProfiles(),
		"structures": service.IndustryStructures,
	})
}

func (s *Server) industryOverview(w http.ResponseWriter, r *http.Request) {
	regionID := intParam(r, "region", service.ReferenceRegion)
	if regionID <= 0 {
		regionID = service.ReferenceRegion
	}
	profileID := r.URL.Query().Get("profile")
	if profileID == "" {
		profileID = "npc-max"
	}
	limit := intParam(r, "limit", 10)
	if limit < 1 || limit > 50 {
		limit = 10
	}
	stores := s.storeSet()
	imp, err := stores.Industry.SDEImportStatus(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	indexRows, indexAt, err := stores.Industry.IndustryIndexStatus(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	opps, err := s.industry.Opportunities(r.Context(), service.OpportunityOptions{
		RegionID: regionID, ProfileID: profileID, Sort: "margin", Limit: limit,
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	byROI, _ := s.industry.Opportunities(r.Context(), service.OpportunityOptions{
		RegionID: regionID, ProfileID: profileID, Sort: "roi", Limit: limit,
	})
	byProfit, _ := s.industry.Opportunities(r.Context(), service.OpportunityOptions{
		RegionID: regionID, ProfileID: profileID, Sort: "profit", Limit: limit,
	})
	var single []service.IndustryOpportunity
	if len(byROI) > 0 {
		single = byROI[:1]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sde": map[string]any{
			"imported": imp != nil, "import": imp,
		},
		"system_index": map[string]any{
			"rows": indexRows, "fetched_at": indexAt,
		},
		"region_id":  regionID,
		"profile_id": profileID,
		"count":      len(opps),
		"top_margin": opps,
		"top_roi":    byROI,
		"top_profit": byProfit,
		"best_roi":   single,
	})
}

func (s *Server) industryRegion(w http.ResponseWriter, r *http.Request) {
	regionID := intParam(r, "region", service.ReferenceRegion)
	if regionID <= 0 {
		regionID = service.ReferenceRegion
	}
	profileID := r.URL.Query().Get("profile")
	if profileID == "" {
		profileID = "npc-max"
	}
	key := "industryregion:" + strconv.Itoa(regionID) + ":" + profileID
	v, err := s.cached(key, 2*time.Minute, func() (any, error) {
		return s.industry.RegionSummary(r.Context(), regionID, profileID)
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) industryRecipes(w http.ResponseWriter, r *http.Request) {
	typeID := intParam(r, "type_id", 0)
	blueprintID := intParam(r, "blueprint_id", 0)
	if blueprintID == 0 {
		blueprintID = intParam(r, "blueprintId", 0)
	}
	if typeID == 0 {
		typeID = intParam(r, "typeId", 0)
	}
	activity := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("activity")))
	recipes, err := s.industry.Recipes(r.Context(), service.RecipeFilter{TypeID: typeID, BlueprintID: blueprintID, Activity: activity})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if recipes == nil {
		recipes = []service.RecipeView{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":   len(recipes),
		"recipes": recipes,
	})
}

func (s *Server) industryItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("type_id"))
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid type_id")
		return
	}
	summary, err := s.industry.ItemSummary(r.Context(), id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) industryCost(w http.ResponseWriter, r *http.Request) {
	s.industryCostShared(w, r, false)
}

func (s *Server) industryTree(w http.ResponseWriter, r *http.Request) {
	s.industryCostShared(w, r, true)
}

func (s *Server) industryCostShared(w http.ResponseWriter, r *http.Request, treeOnly bool) {
	var req service.IndustryCostRequest
	if err := decodeBody(r, &req, 16<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.TypeID <= 0 {
		writeErr(w, http.StatusBadRequest, "type_id is required")
		return
	}
	if req.Quantity < 0 || req.Quantity > 1_000_000_000 {
		writeErr(w, http.StatusBadRequest, "quantity must be between 1 and 1,000,000,000")
		return
	}
	keyBytes, _ := json.Marshal(req)
	sum := sha256.Sum256(keyBytes)
	key := "industrycost:" + hex.EncodeToString(sum[:12])
	v, err := s.cached(key, 2*time.Minute, func() (any, error) {
		return s.industry.ComputeCost(r.Context(), req)
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	res := v.(*service.IndustryCostResult)
	if !treeOnly {
		// The cost response keeps the full tree as well: the plan's stable
		// contract includes cost_tree and clients that only want totals can
		// ignore it.
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) industryMargin(w http.ResponseWriter, r *http.Request) {
	regionID := intParam(r, "region", service.ReferenceRegion)
	if regionID <= 0 {
		regionID = service.ReferenceRegion
	}
	profileID := r.URL.Query().Get("profile")
	if profileID == "" {
		profileID = "npc-max"
	}
	sortBy := r.URL.Query().Get("sort")
	if sortBy == "" {
		sortBy = "margin"
	}
	limit := intParam(r, "limit", 50)
	if limit < 1 || limit > 500 {
		limit = 50
	}
	recompute := r.URL.Query().Get("recompute") == "1" || r.URL.Query().Get("recompute") == "true"
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	rows, err := s.industry.Opportunities(r.Context(), service.OpportunityOptions{
		RegionID: regionID, ProfileID: profileID, Sort: sortBy, Category: category, Limit: limit, Recompute: recompute,
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if rows == nil {
		rows = []service.IndustryOpportunity{}
	}
	if wantsCSV(r) {
		out := make([][]string, 0, len(rows))
		for _, o := range rows {
			out = append(out, []string{
				strconv.Itoa(o.TypeID), o.TypeName, strconv.Itoa(o.BlueprintTypeID), o.Activity,
				strconv.FormatFloat(o.UnitCost, 'f', 2, 64), strconv.FormatFloat(o.TotalCost, 'f', 2, 64),
				strconv.FormatFloat(o.SellP5, 'f', 2, 64), strconv.FormatFloat(o.BuyMax, 'f', 2, 64),
				strconv.FormatFloat(o.NetSell, 'f', 2, 64), strconv.FormatFloat(o.MarginPct, 'f', 2, 64),
				strconv.FormatFloat(o.ROIPct, 'f', 2, 64), strconv.FormatFloat(o.ProfitPerJob, 'f', 2, 64),
				strconv.FormatFloat(o.Capital, 'f', 2, 64), strconv.FormatFloat(o.ISKPerHour, 'f', 2, 64),
				strconv.FormatFloat(o.Confidence, 'f', 1, 64), strconv.Itoa(o.PricedInputs), strconv.Itoa(o.TotalInputs), o.ComputedAt,
				strconv.FormatInt(o.SellVolume, 10), strconv.FormatInt(o.BuyVolume, 10), strconv.FormatFloat(o.LiquidityScore, 'f', 2, 64),
			})
		}
		name := fmt.Sprintf("industry-margin-%d-%s-%s", regionID, profileID, sortBy)
		if err := writeCSVWithMeta(w, name, []string{"type_id", "type_name", "blueprint_type_id", "activity", "unit_cost", "total_cost",
			"sell_p5", "buy_max", "net_sell", "margin_pct", "roi_pct", "profit_per_job", "capital", "isk_per_hour", "confidence",
			"priced_inputs", "total_inputs", "computed_at", "sell_volume", "buy_volume", "liquidity_score"}, out, &exportMeta{Total: len(rows)}); err != nil {
			log.Printf("export industry margin: %v", err)
		}
		return
	}
	categories, _ := s.storeSet().Industry.ListIndustryOpportunityCategories(r.Context(), regionID, profileID)
	if categories == nil {
		categories = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"region_id":     regionID,
		"profile_id":    profileID,
		"sort":          sortBy,
		"category":      category,
		"categories":    categories,
		"count":         len(rows),
		"opportunities": rows,
	})
}

func (s *Server) historyCostRequest(r *http.Request) service.IndustryCostRequest {
	req := service.IndustryCostRequest{
		TypeID:     intParam(r, "type_id", intParam(r, "typeId", 0)),
		Mode:       r.URL.Query().Get("mode"),
		Profile:    r.URL.Query().Get("profile"),
		RegionID:   intParam(r, "region", 0),
		LocationID: intParam(r, "location", 0),
		PriceBasis: r.URL.Query().Get("price_basis"),
	}
	req.Overrides = overrideQuery(r)
	return req
}

// overrideQuery accepts the same assumption overrides on GET history/forecast
// endpoints as the calculator sends on POST /industry/cost.
func overrideQuery(r *http.Request) *service.IndustryOverrides {
	q := r.URL.Query()
	ov := &service.IndustryOverrides{}
	any := false
	intPtr := func(name string, dst **int) {
		if !q.Has(name) {
			return
		}
		if v, err := strconv.Atoi(q.Get(name)); err == nil {
			*dst = &v
			any = true
		}
	}
	floatPtr := func(name string, dst **float64) {
		if !q.Has(name) {
			return
		}
		if v, err := strconv.ParseFloat(q.Get(name), 64); err == nil {
			*dst = &v
			any = true
		}
	}
	strPtr := func(name string, dst **string) {
		if !q.Has(name) {
			return
		}
		v := q.Get(name)
		*dst = &v
		any = true
	}
	intPtr("me", &ov.ME)
	intPtr("te", &ov.TE)
	intPtr("runs", &ov.Runs)
	intPtr("industry_level", &ov.IndustryLevel)
	intPtr("advanced_industry_level", &ov.AdvancedIndustryLevel)
	intPtr("reactions_level", &ov.ReactionsLevel)
	intPtr("required_skill_level", &ov.RequiredSkillLevel)
	strPtr("structure", &ov.Structure)
	floatPtr("rig_mat_bonus", &ov.RigMatBonus)
	floatPtr("rig_time_bonus", &ov.RigTimeBonus)
	floatPtr("implant_time_bonus", &ov.ImplantTimeBonus)
	floatPtr("facility_tax_pct", &ov.FacilityTax)
	floatPtr("scc_surcharge_pct", &ov.SCCSurcharge)
	floatPtr("alpha_tax_pct", &ov.AlphaTax)
	floatPtr("exordium_surcharge_pct", &ov.ExordiumSurcharge)
	floatPtr("sales_tax_pct", &ov.SalesTax)
	floatPtr("broker_fee_pct", &ov.BrokerFee)
	floatPtr("invention_skill_factor", &ov.InventionSkillFactor)
	floatPtr("copy_cost", &ov.CopyCost)
	if q.Has("include_invention") {
		if v, err := strconv.ParseBool(q.Get("include_invention")); err == nil {
			ov.IncludeInvention = &v
			any = true
		}
	}
	if !any {
		return nil
	}
	return ov
}

func (s *Server) industrySourcing(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	req := service.SourcingRequest{
		TypeID:          intParam(r, "type_id", intParam(r, "typeId", 0)),
		RegionID:        intParam(r, "region", service.ReferenceRegion),
		Profile:         q.Get("profile"),
		Mode:            q.Get("mode"),
		Quantity:        intParam(r, "quantity", 1),
		Runs:            intParam(r, "runs", 0),
		Overrides:       overrideQuery(r),
		PriceBasis:      q.Get("price_basis"),
		FreightISKPerM3: floatParam(r, "freight", 1000),
		CargoM3:         floatParam(r, "cargo", 60000),
		Limit:           intParam(r, "limit", 8),
		FreightSet:      true,
	}
	if req.TypeID <= 0 {
		writeErr(w, http.StatusBadRequest, "type_id is required")
		return
	}
	keyBytes, _ := json.Marshal(req)
	sum := sha256.Sum256(keyBytes)
	key := "industrysourcing:" + hex.EncodeToString(sum[:12])
	v, err := s.cached(key, 2*time.Minute, func() (any, error) {
		return s.industry.Sourcing(r.Context(), req)
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) industryHistory(w http.ResponseWriter, r *http.Request) {
	req := s.historyCostRequest(r)
	if req.TypeID <= 0 {
		writeErr(w, http.StatusBadRequest, "type_id is required")
		return
	}
	days := intParam(r, "days", 90)
	if days < 1 {
		days = 1
	}
	if days > 365 {
		days = 365
	}
	key := "industryhist:" + strconv.Itoa(req.TypeID) + ":" + strconv.Itoa(days) + ":" + req.Mode + ":" + req.Profile + ":" + strconv.Itoa(req.RegionID) + ":" + req.PriceBasis + ":" + r.URL.RawQuery
	v, err := s.cached(key, 5*time.Minute, func() (any, error) {
		return s.industry.History(r.Context(), req, days)
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) industryForecast(w http.ResponseWriter, r *http.Request) {
	req := s.historyCostRequest(r)
	if req.TypeID <= 0 {
		writeErr(w, http.StatusBadRequest, "type_id is required")
		return
	}
	horizon := intParam(r, "horizon", 30)
	if horizon < 1 {
		horizon = 1
	}
	if horizon > 90 {
		horizon = 90
	}
	key := "industryfc:" + strconv.Itoa(req.TypeID) + ":" + strconv.Itoa(horizon) + ":" + req.Mode + ":" + req.Profile + ":" + strconv.Itoa(req.RegionID) + ":" + req.PriceBasis + ":" + r.URL.RawQuery
	v, err := s.cached(key, 5*time.Minute, func() (any, error) {
		return s.industry.Forecast(r.Context(), req, horizon)
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) industryPlan(w http.ResponseWriter, r *http.Request) {
	var req service.IndustryPlanRequest
	if err := decodeBody(r, &req, 16<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.TypeID <= 0 || req.Quantity <= 0 {
		writeErr(w, http.StatusBadRequest, "type_id and quantity are required")
		return
	}
	res, err := s.industry.Plan(r.Context(), req)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) industryBasket(w http.ResponseWriter, r *http.Request) {
	var req service.IndustryBasketRequest
	if err := decodeBody(r, &req, 64<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(req.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "items are required")
		return
	}
	res, err := s.industry.BasketCost(r.Context(), req)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) industryBPCValue(w http.ResponseWriter, r *http.Request) {
	bpID, err := strconv.Atoi(r.PathValue("blueprint_type_id"))
	if err != nil || bpID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid blueprint_type_id")
		return
	}
	me := intParam(r, "me", 0)
	te := intParam(r, "te", 0)
	runs := intParam(r, "runs", 1)
	regionID := intParam(r, "region", service.ReferenceRegion)
	key := "industrybpc:" + strconv.Itoa(bpID) + ":" + strconv.Itoa(me) + ":" + strconv.Itoa(te) + ":" + strconv.Itoa(runs) + ":" + strconv.Itoa(regionID)
	v, err := s.cached(key, 5*time.Minute, func() (any, error) {
		return s.industry.BPCValue(r.Context(), bpID, me, te, runs, regionID)
	})
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
