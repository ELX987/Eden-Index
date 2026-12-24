package api

import (
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"eden-index/internal/ingestion"
	"eden-index/internal/service"
)

// Public contract endpoints (contract mode in the UI).

func (s *Server) contractRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/contracts/config", s.contractConfig)
	mux.HandleFunc("GET /api/v1/contracts/overview", s.contractOverview)
	mux.HandleFunc("GET /api/v1/contracts/opportunities", s.contractOpportunities)
	mux.HandleFunc("GET /api/v1/contracts/index", s.contractIndex)
	mux.HandleFunc("GET /api/v1/contracts/items", s.contractItems)
	mux.HandleFunc("GET /api/v1/contracts/liquidity", s.contractLiquidity)
	mux.HandleFunc("GET /api/v1/contracts/{id}", s.contractDetail)
	mux.HandleFunc("POST /api/v1/contracts/{id}/queue", s.queueContractDetailHistory)
}

// contractParams reads mode/tax/broker query parameters.
func contractParams(r *http.Request) service.ContractParams {
	p := service.DefaultContractParams()
	if r.URL.Query().Get("mode") == "instant" {
		p.Mode = "instant"
	}
	p.SalesTaxPct = min(max(floatParam(r, "tax", p.SalesTaxPct), 0), 100)
	p.BrokerPct = min(max(floatParam(r, "broker", p.BrokerPct), 0), 100)
	return p
}

func (s *Server) contractConfig(w http.ResponseWriter, r *http.Request) {
	regions := s.cfg.ContractRegions
	resp := map[string]any{
		"enabled":           !s.cfg.DisableContracts && s.worker != nil,
		"regions":           regions,
		"all_regions":       regions == nil,
		"interval":          s.cfg.ContractInterval.String(),
		"liquidation_share": service.LiquidationShare,
		"window_days":       service.LiquidityWindowDays,
		"liquidity_region":  service.LiquidityRegion,
		"valuation_hub":     service.ReferenceHub,
		"defaults":          service.DefaultContractParams(),
	}
	if s.worker != nil {
		for _, j := range s.worker.Jobs() {
			if j.Name == ingestion.JobContracts {
				resp["job"] = j
			}
		}
	}
	last, err := s.storeSet().Contracts.LastContractScan(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	resp["last_scan"] = last
	writeJSON(w, 200, resp)
}

func (s *Server) contractOverview(w http.ResponseWriter, r *http.Request) {
	p := contractParams(r)
	region := intParam(r, "region", 0)
	key := fmt.Sprintf("contracts:overview:%s:%g:%g:%d", p.Mode, p.SalesTaxPct, p.BrokerPct, region)
	v, err := s.cached(key, time.Minute, func() (any, error) { return s.analysis.ContractOverview(r.Context(), p, region) })
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) contractOpportunities(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := service.OpportunityFilter{
		ContractParams: contractParams(r),
		Regions:        intList(q.Get("region")),
		MinProfit:      floatParam(r, "min_profit", 0),
		MinMargin:      floatParam(r, "min_margin", 0),
		MaxMargin:      floatParam(r, "max_margin", 0),
		MaxTTL:         floatParam(r, "max_ttl", 0),
		MaxRisk:        floatParam(r, "max_risk", 0),
		MaxCost:        floatParam(r, "max_cost", 0),
		Query:          q.Get("q"),
		Sort:           q.Get("sort"),
		Limit:          min(max(intParam(r, "limit", 200), 1), 2000),
		Unvalued:       q.Get("unvalued") == "1",
	}
	for _, t := range strings.Split(q.Get("type"), ",") {
		switch t = strings.TrimSpace(t); t {
		case "item_exchange", "auction", "courier":
			f.Types = append(f.Types, t)
		}
	}
	rows, total, err := s.analysis.ContractOpportunities(r.Context(), f)
	if err != nil {
		serverErr(w, err)
		return
	}
	if rows == nil {
		rows = []service.Opportunity{}
	}
	if wantsCSV(r) {
		out := make([][]string, 0, len(rows))
		for _, o := range rows {
			out = append(out, []string{strconv.FormatInt(o.ContractID, 10), o.Type, o.RegionName, o.Title, o.TopTypeName,
				strconv.Itoa(o.Items), fmtF(&o.Cost), fmtF(o.ValueSell), fmtF(o.ValueBuy), fmtF(o.NetProfit), fmtF(o.MarginPct),
				fmtF(o.Profit1Sigma), fmtF(o.TTLDays), fmtF(o.Volatility), fmtF(&o.Risk), fmtF(&o.Confidence), fmtF(&o.Score),
				o.Classification, strings.Join(o.Tags, " "), o.DateExpired, o.StartName, o.EndName, fmtF(&o.Reward),
				fmtF(&o.Collateral), fmtF(&o.Volume), fmtF(o.ISKPerJump),
				fmtF(o.BPCModelledValue), fmtF(o.ValueSellWithBPC), fmtF(o.NetProfitWithBPC), fmtF(o.MarginPctWithBPC)})
		}
		if err := writeCSVWithMeta(w, "contract-opportunities", []string{"contract_id", "type", "region", "title", "main_item", "items", "cost",
			"value_sell", "value_buy", "net_profit", "margin_pct", "profit_1sigma", "ttl_days", "volatility_pct", "risk",
			"confidence", "score", "classification", "tags", "expires", "start", "end", "reward", "collateral", "volume_m3",
			"isk_per_jump", "bpc_modelled_value", "value_sell_with_bpc", "net_profit_with_bpc", "margin_pct_with_bpc"}, out, &exportMeta{Total: total}); err != nil {
			log.Printf("export contract opportunities: %v", err)
		}
		return
	}
	writeJSON(w, 200, map[string]any{"params": f, "total": total, "rows": rows})
}

func (s *Server) contractIndex(w http.ResponseWriter, r *http.Request) {
	days := min(max(intParam(r, "days", 90), 2), 730)
	v, err := s.cached(fmt.Sprintf("contracts:index:%d", days), 5*time.Minute, func() (any, error) {
		return s.analysis.ContractIndexHistory(r.Context(), days)
	})
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"days": days, "series": v})
}

func (s *Server) contractItems(w http.ResponseWriter, r *http.Request) {
	rows, err := s.analysis.ContractItems(r.Context(), intParam(r, "region", 0), intParam(r, "group", 0), r.URL.Query().Get("q"),
		min(max(intParam(r, "limit", 500), 1), 5000))
	if err != nil {
		serverErr(w, err)
		return
	}
	if wantsCSV(r) {
		out := make([][]string, 0, len(rows))
		for _, it := range rows {
			out = append(out, []string{strconv.Itoa(it.TypeID), it.Name, it.Category, strconv.Itoa(it.Contracts),
				strconv.FormatInt(it.Units, 10), fmtF(it.MarketPrice), fmtF(it.MinUnit), fmtF(it.MedianUnit), fmtF(it.ICWPrice),
				fmtF(it.ICWMedian), strconv.Itoa(it.ICWContracts), fmtF(it.JitaSell), fmtF(it.JitaBuy),
				fmtF(it.DiscountPct), fmtF(it.BestDiscountPct), strconv.Itoa(it.Sales30), fmtF(it.DailyVolume),
				fmtF(it.Volatility), fmtF(it.TTLMedian)})
		}
		if err := writeCSV(w, "contract-items", []string{"type_id", "name", "category", "contracts", "units", "market_price", "contract_price", "median_unit",
			"icw_price", "icw_median", "icw_contracts",
			"jita_sell", "jita_buy", "median_vs_jita_pct", "best_vs_jita_pct", "contract_sales_30d", "jita_daily_volume",
			"volatility_pct", "ttl_days_median_qty"}, out); err != nil {
			log.Printf("export contract items: %v", err)
		}
		return
	}
	writeJSON(w, 200, rows)
}

func (s *Server) contractLiquidity(w http.ResponseWriter, r *http.Request) {
	rep, err := s.analysis.ContractLiquidity(r.Context(), intParam(r, "region", 0), min(max(intParam(r, "limit", 500), 1), 5000))
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, rep)
}

func (s *Server) contractDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid contract id")
		return
	}
	d, err := s.analysis.ContractDetail(r.Context(), id, contractParams(r))
	if err != nil {
		serverErr(w, err)
		return
	}
	if d == nil {
		writeErr(w, http.StatusNotFound, "contract not found (only public contracts in scanned regions are indexed)")
		return
	}
	// GET is read-only: POST /contracts/{id}/queue explicitly enqueues any
	// missing liquidity history for the contract's priced items.
	writeJSON(w, 200, d)
}

func missingContractLiquidityIDs(d *service.ContractDetail) []int {
	if d == nil {
		return nil
	}
	var ids []int
	for _, ln := range d.Lines {
		if ln.Priced && ln.Liquidity == nil {
			ids = append(ids, ln.TypeID)
		}
	}
	return ids
}

// queueContractDetailHistory is the explicit action that queues The Forge
// history for priced contract lines missing liquidity.
func (s *Server) queueContractDetailHistory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid contract id")
		return
	}
	if s.worker == nil {
		writeErr(w, http.StatusConflict, "ingestion is disabled")
		return
	}
	d, err := s.analysis.ContractDetail(r.Context(), id, contractParams(r))
	if err != nil {
		serverErr(w, err)
		return
	}
	if d == nil {
		writeErr(w, http.StatusNotFound, "contract not found (only public contracts in scanned regions are indexed)")
		return
	}
	ids := missingContractLiquidityIDs(d)
	n := 0
	if len(ids) > 0 {
		n, err = s.worker.History.EnqueueRegionTypes(r.Context(), service.LiquidityRegion, ids)
		if err != nil {
			serverErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":             true,
		"contract_id":    id,
		"history_queued": n,
		"types_missing":  len(ids),
	})
}
