package api

import (
	"context"
	"log"
	"net/http"
	"strconv"
	"strings"

	"eden-index/internal/service"
)

// SetCombatProcess sets the asynchronous import runner used by
// POST /api/v1/battles/import. When unset, manual payload imports are handled
// by the service layer directly.
func (s *Server) SetCombatProcess(fn func(ctx context.Context, jobID string)) {
	s.combatProcess = fn
}

// combatRoutes registers the Combat & Battle Intelligence endpoints.
func (s *Server) combatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/battles", s.combatBattles)
	mux.HandleFunc("POST /api/v1/battles/import", s.combatImport)
	mux.HandleFunc("GET /api/v1/battles/import/{job_id}", s.combatImportStatus)
	mux.HandleFunc("GET /api/v1/battles/{id}", s.combatBattle)
	// A literal /killmails pattern conflicts with /battles/import/{job_id} in
	// Go's ServeMux (neither is more specific), so the killmail route is a
	// two-wildcard subroute dispatched below. Literal /export and /import/...
	// patterns remain more specific and win over this generic pattern.
	mux.HandleFunc("GET /api/v1/battles/{id}/{sub}", s.combatBattleSubroute)
	mux.HandleFunc("POST /api/v1/battles/{id}/revalue", s.combatRevalue)
	mux.HandleFunc("GET /api/v1/regions/{id}/combat", s.combatRegion)
	mux.HandleFunc("GET /api/v1/combat/systems/{id}", s.combatSystem)
	mux.HandleFunc("GET /api/v1/combat/overview", s.combatOverview)
	mux.HandleFunc("GET /api/v1/killmails/{id}", s.combatKillmail)
}

func optionalFloatParam(r *http.Request, name string) (*float64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return nil, nil
	}
	v, err := strictFloatQuery(r, name, 0)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

var combatShipClasses = map[string]bool{
	"capitals": true, "capital": true, "supercapital": true, "structure": true,
	"freighter": true, "battleship": true, "battlecruiser": true, "cruiser": true,
	"destroyer": true, "frigate": true, "industrial": true, "other": true,
}

// combatBattles lists and filters battles.
func (s *Server) combatBattles(w http.ResponseWriter, r *http.Request) {
	region, err := strictIntQuery(r, "region", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	system, err := strictIntQuery(r, "system", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	typeID, err := strictIntQuery(r, "type_id", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	limit, err := strictIntQuery(r, "limit", 25)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	offset, err := strictIntQuery(r, "offset", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if offset < 0 {
		writeErr(w, http.StatusBadRequest, "offset must be zero or greater")
		return
	}
	limit = clampInt(limit, 1, 100)
	from, err := service.NormalizeTimeBound(r.URL.Query().Get("from"), false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	to, err := service.NormalizeTimeBound(r.URL.Query().Get("to"), true)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	minValue, err := optionalFloatParam(r, "min_value")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	maxValue, err := optionalFloatParam(r, "max_value")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	minImpact, err := optionalFloatParam(r, "min_impact")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	maxImpact, err := optionalFloatParam(r, "max_impact")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	minConfidence, err := optionalFloatParam(r, "min_confidence")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	shipClass := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("ship_class")))
	if shipClass != "" && !combatShipClasses[shipClass] {
		writeErr(w, http.StatusBadRequest, "unknown ship_class")
		return
	}
	sortBy := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	switch sortBy {
	case "", "recent", "destroyed", "impact", "confidence", "kills":
	default:
		writeErr(w, http.StatusBadRequest, "sort must be recent, destroyed, impact, confidence or kills")
		return
	}
	var skirmish *bool
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("skirmish"))) {
	case "", "1", "true", "yes":
		skirmish = nil
	case "0", "false", "no":
		v := false
		skirmish = &v
	default:
		writeErr(w, http.StatusBadRequest, "skirmish must be 0 or 1")
		return
	}
	filter := service.BattleFilter{
		RegionID:      region,
		SystemID:      system,
		From:          from,
		To:            to,
		Source:        r.URL.Query().Get("source"),
		MinValue:      minValue,
		MaxValue:      maxValue,
		MinImpact:     minImpact,
		MaxImpact:     maxImpact,
		MinConfidence: minConfidence,
		ShipClass:     shipClass,
		TypeID:        typeID,
		Q:             r.URL.Query().Get("q"),
		Skirmish:      skirmish,
		Sort:          sortBy,
		Limit:         limit,
		Offset:        offset,
	}
	res, err := s.combat.ListBattles(r.Context(), filter)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// combatImport enqueues an asynchronous import job.
func (s *Server) combatImport(w http.ResponseWriter, r *http.Request) {
	var req service.ImportJobRequest
	if err := decodeBody(r, &req, 512<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid import request body")
		return
	}
	job, err := s.combat.CreateImportJob(r.Context(), req)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	jobID := job.JobID
	if s.combatProcess != nil {
		go s.combatProcess(context.Background(), jobID)
	} else {
		go func() {
			_ = s.combat.ProcessManualImportJob(context.Background(), jobID)
		}()
	}
	writeJSON(w, http.StatusAccepted, job)
}

// combatImportStatus returns the current state of an import job.
func (s *Server) combatImportStatus(w http.ResponseWriter, r *http.Request) {
	jobID := strings.TrimSpace(r.PathValue("job_id"))
	if jobID == "" || len(jobID) > 128 {
		writeErr(w, http.StatusBadRequest, "invalid job id")
		return
	}
	job, err := s.combat.GetImportJob(r.Context(), jobID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// combatBattle returns the full battle detail.
func (s *Server) combatBattle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	detail, err := s.combat.GetBattleDetail(r.Context(), id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) combatBattleSubroute(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("sub") {
	case "killmails":
		s.combatBattleKillmails(w, r)
	case "export":
		s.combatBattleExport(w, r)
	default:
		writeErr(w, http.StatusNotFound, "unknown endpoint")
	}
}

// combatBattleKillmails returns a paginated killmail list for a battle.
func (s *Server) combatBattleKillmails(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sortBy := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	if sortBy == "" {
		sortBy = "time"
	}
	if sortBy != "time" && sortBy != "value" {
		writeErr(w, http.StatusBadRequest, "sort must be time or value")
		return
	}
	order := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("order")))
	if order == "" {
		order = "desc"
	}
	if order != "asc" && order != "desc" {
		writeErr(w, http.StatusBadRequest, "order must be asc or desc")
		return
	}
	limit, err := strictIntQuery(r, "limit", 50)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	offset, err := strictIntQuery(r, "offset", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if offset < 0 {
		writeErr(w, http.StatusBadRequest, "offset must be zero or greater")
		return
	}
	limit = clampInt(limit, 1, 200)
	res, err := s.combat.GetBattleKillmails(r.Context(), id, sortBy, order, limit, offset)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func csvFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// combatBattleExport exports a battle as CSV (killmail rows) or JSON (full
// detail).
func (s *Server) combatBattleExport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}
	switch format {
	case "json":
		detail, err := s.combat.GetBattleDetail(r.Context(), id)
		if err != nil {
			writeServiceErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, detail)
	case "csv":
		kms, err := s.combat.ExportBattleKillmails(r.Context(), id)
		if err != nil {
			writeServiceErr(w, err)
			return
		}
		header := []string{
			"killmail_id", "occurred_at", "system_id", "region_id", "victim_character_id",
			"victim_character_name", "victim_ship_type_id", "victim_ship_name", "victim_ship_class",
			"attacker_count", "destroyed_isk", "dropped_isk", "gross_loss_isk", "insurance_est_isk",
			"net_loss_isk", "confidence", "price_coverage", "valuation_lag_days",
		}
		rows := make([][]string, 0, len(kms))
		for _, km := range kms {
			rows = append(rows, []string{
				strconv.FormatInt(km.KillmailID, 10),
				km.OccurredAt,
				strconv.Itoa(km.SystemID),
				strconv.Itoa(km.RegionID),
				strconv.FormatInt(km.VictimCharacterID, 10),
				km.VictimCharacterName,
				strconv.Itoa(km.VictimShipTypeID),
				km.VictimShipName,
				km.VictimShipClass,
				strconv.Itoa(km.AttackerCount),
				csvFloat(km.DestroyedISK),
				csvFloat(km.DroppedISK),
				csvFloat(km.GrossLossISK),
				csvFloat(km.InsuranceEstISK),
				csvFloat(km.NetLossISK),
				csvFloat(km.Confidence),
				csvFloat(km.PriceCoverage),
				strconv.Itoa(km.ValuationLagDays),
			})
		}
		name := "battle-" + strconv.Itoa(id)
		if err := writeCSVWithMeta(w, name, header, rows, &exportMeta{Total: len(rows)}); err != nil {
			log.Printf("export battle csv: %v", err)
		}
	default:
		writeErr(w, http.StatusBadRequest, "format must be csv or json")
	}
}

// combatRevalue recomputes a battle's valuation, participants and impact.
func (s *Server) combatRevalue(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	detail, err := s.combat.RevalueBattle(r.Context(), id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// combatRegion returns the regional combat summary.
func (s *Server) combatRegion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	window := clampInt(intParam(r, "window", 30), 7, 365)
	res, err := s.combat.RegionCombatSummary(r.Context(), id, window)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// combatSystem returns the system-level combat summary.
func (s *Server) combatSystem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	window := clampInt(intParam(r, "window", 90), 7, 365)
	res, err := s.combat.SystemCombatSummary(r.Context(), id, window)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// combatOverview returns the global combat overview.
func (s *Server) combatOverview(w http.ResponseWriter, r *http.Request) {
	window := clampInt(intParam(r, "window", 30), 7, 365)
	res, err := s.combat.Overview(r.Context(), window)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// combatKillmail returns one killmail and its battle link.
func (s *Server) combatKillmail(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.PathValue("id"))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	res, err := s.combat.GetKillmail(r.Context(), id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
