package api

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"eden-index/internal/service"
)

// crossMarketRoutes registers the read-only cross-market gap endpoints.
func (s *Server) crossMarketRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/crossmarket/gap", s.crossMarketGap)
	mux.HandleFunc("GET /api/v1/crossmarket/gaps", s.crossMarketGaps)
}

// CrossMarketGapResponse pairs a gap with the static region, hub and type
// names needed to render it. The gap keeps its own field so the JSON stays
// flat and the frontend can render each piece independently.
type CrossMarketGapResponse struct {
	Type       service.Type           `json:"type"`
	Region     service.Region         `json:"region"`
	Hub        CrossMarketHub         `json:"hub"`
	Gap        service.CrossMarketGap `json:"gap"`
	Direction  string                 `json:"direction"`
	Definition string                 `json:"definition"`
}

// CrossMarketHub is the compact hub object embedded in a gap response.
type CrossMarketHub struct {
	StationID int    `json:"station_id"`
	Name      string `json:"name"`
	Short     string `json:"short"`
	RegionID  int    `json:"region_id"`
}

func strictIntQuery(r *http.Request, name string, def int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", name)
	}
	return v, nil
}

func strictFloatQuery(r *http.Request, name string, def float64) (float64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("%s must be a finite number", name)
	}
	return v, nil
}

func crossMarketDirectionParam(r *http.Request) (string, error) {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("direction"))) {
	case "", service.CrossMarketDirectionHubToRegion:
		return service.CrossMarketDirectionHubToRegion, nil
	case service.CrossMarketDirectionRegionToHub:
		return service.CrossMarketDirectionRegionToHub, nil
	case service.CrossMarketDirectionBoth, "absolute", "all":
		return service.CrossMarketDirectionBoth, nil
	default:
		return "", fmt.Errorf("direction must be hub_to_region, region_to_hub or both")
	}
}

// crossMarketGap returns the live region-vs-hub gap for one type.
func (s *Server) crossMarketGap(w http.ResponseWriter, r *http.Request) {
	typeID, err := strictIntQuery(r, "typeId", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	regionID, err := strictIntQuery(r, "regionId", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hubID, err := strictIntQuery(r, "hubId", service.ReferenceHub)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if typeID <= 0 || regionID <= 0 || hubID <= 0 {
		writeErr(w, http.StatusBadRequest, "typeId and regionId are required and must be positive; hubId must be positive")
		return
	}
	g, err := s.analysis.CrossMarketGap(r.Context(), typeID, regionID, hubID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	t, err := s.db.GetType(r.Context(), typeID)
	if err != nil {
		serverErr(w, err)
		return
	}
	if t == nil {
		writeErr(w, http.StatusNotFound, "type not found")
		return
	}
	regions, err := s.analysis.Regions(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	region, ok := regions[regionID]
	if !ok {
		writeErr(w, http.StatusNotFound, "region not found")
		return
	}
	hub, ok := service.HubByID(hubID)
	if !ok {
		writeErr(w, http.StatusNotFound, "hub not found")
		return
	}
	resp := CrossMarketGapResponse{
		Type: *t, Region: region, Gap: *g,
		Direction: g.Direction, Definition: service.CrossMarketGapDefinition,
	}
	resp.Hub = CrossMarketHub{StationID: hub.StationID, Name: hub.Name, Short: hub.Short, RegionID: hub.RegionID}
	writeJSON(w, http.StatusOK, resp)
}

// crossMarketGaps returns the strongest stored gaps for a region/hub pair.
// minGap is a percentage magnitude and accepts decimals; direction defaults to
// hub_to_region to preserve the historical positive-gap response.
func (s *Server) crossMarketGaps(w http.ResponseWriter, r *http.Request) {
	regionID, err := strictIntQuery(r, "regionId", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if regionID <= 0 {
		writeErr(w, http.StatusBadRequest, "regionId is required")
		return
	}
	hubID, err := strictIntQuery(r, "hubId", service.ReferenceHub)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if hubID <= 0 {
		writeErr(w, http.StatusBadRequest, "hubId must be positive")
		return
	}
	minGap, err := strictFloatQuery(r, "minGap", 2)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if minGap < 0 {
		minGap = 0
	}
	if minGap > 100 {
		minGap = 100
	}
	limit, err := strictIntQuery(r, "limit", 25)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	sinceDays, err := strictIntQuery(r, "sinceDays", 2)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if sinceDays < 1 {
		sinceDays = 1
	}
	if sinceDays > 30 {
		sinceDays = 30
	}
	direction, err := crossMarketDirectionParam(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	gaps, err := s.analysis.TopCrossMarketGapsDirection(r.Context(), regionID, hubID, minGap, direction, limit, sinceDays)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if gaps == nil {
		gaps = []service.CrossMarketGap{}
	}
	ids := make([]int, 0, len(gaps))
	for _, g := range gaps {
		ids = append(ids, g.TypeID)
	}
	types, err := s.db.GetTypes(r.Context(), ids)
	if err != nil {
		serverErr(w, err)
		return
	}
	if types == nil {
		types = map[int]service.Type{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"region_id":   regionID,
		"hub_id":      hubID,
		"min_gap_pct": minGap,
		"direction":   direction,
		"definition":  service.CrossMarketGapDefinition,
		"count":       len(gaps),
		"gaps":        gaps,
		"types":       types,
	})
}
