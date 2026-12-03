package api

import (
	"net/http"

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
	Type   service.Type           `json:"type"`
	Region service.Region         `json:"region"`
	Hub    CrossMarketHub         `json:"hub"`
	Gap    service.CrossMarketGap `json:"gap"`
}

// CrossMarketHub is the compact hub object embedded in a gap response.
type CrossMarketHub struct {
	StationID int    `json:"station_id"`
	Name      string `json:"name"`
	Short     string `json:"short"`
	RegionID  int    `json:"region_id"`
}

// crossMarketGap returns the live region-vs-hub gap for one type.
func (s *Server) crossMarketGap(w http.ResponseWriter, r *http.Request) {
	typeID := intParam(r, "typeId", 0)
	regionID := intParam(r, "regionId", 0)
	hubID := intParam(r, "hubId", service.ReferenceHub)
	if typeID <= 0 || regionID <= 0 {
		writeErr(w, http.StatusBadRequest, "typeId and regionId are required")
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
	resp := CrossMarketGapResponse{Type: *t, Region: region, Gap: *g}
	resp.Hub = CrossMarketHub{StationID: hub.StationID, Name: hub.Name, Short: hub.Short, RegionID: hub.RegionID}
	writeJSON(w, http.StatusOK, resp)
}

// crossMarketGaps returns the strongest stored gaps for a region/hub pair.
func (s *Server) crossMarketGaps(w http.ResponseWriter, r *http.Request) {
	regionID := intParam(r, "regionId", 0)
	if regionID <= 0 {
		writeErr(w, http.StatusBadRequest, "regionId is required")
		return
	}
	hubID := intParam(r, "hubId", service.ReferenceHub)
	minGap := intParam(r, "minGap", 2)
	if minGap < 0 {
		minGap = 0
	}
	if minGap > 100 {
		minGap = 100
	}
	limit := intParam(r, "limit", 25)
	if limit < 1 {
		limit = 1
	}
	if limit > 100 {
		limit = 100
	}
	sinceDays := intParam(r, "sinceDays", 2)
	if sinceDays < 1 {
		sinceDays = 1
	}
	if sinceDays > 30 {
		sinceDays = 30
	}
	gaps, err := s.analysis.TopCrossMarketGaps(r.Context(), regionID, hubID, minGap, limit, sinceDays)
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
		"count":       len(gaps),
		"gaps":        gaps,
		"types":       types,
	})
}
