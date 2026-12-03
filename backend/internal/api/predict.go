package api

import (
	"log"
	"net/http"
	"strconv"

	"eden-index/internal/service"
)

// predictionRoutes registers the price-prediction endpoints.
func (s *Server) predictionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/prediction/{typeId}/{regionId}", s.predictionDetail)
	mux.HandleFunc("GET /api/v1/predictions", s.predictionList)
}

func (s *Server) predictionDetail(w http.ResponseWriter, r *http.Request) {
	typeID, err := strconv.Atoi(r.PathValue("typeId"))
	if err != nil || typeID <= 0 {
		writeErr(w, http.StatusNotFound, "unknown type")
		return
	}
	regionID, err := strconv.Atoi(r.PathValue("regionId"))
	if err != nil || regionID <= 0 {
		writeErr(w, http.StatusNotFound, "unknown region")
		return
	}
	p, err := s.analysis.PredictPrice(r.Context(), typeID, regionID)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if err := s.db.RecordPrediction(r.Context(), *p); err != nil {
		log.Printf("store prediction: %v", err)
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) predictionList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	regionID, _ := strconv.Atoi(q.Get("regionId"))
	if regionID < 0 {
		regionID = 0
	}
	minConfidence := 0.0
	if raw := q.Get("minConfidence"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			minConfidence = v
		}
	}
	limit := 50
	if raw := q.Get("limit"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			limit = v
		}
	}
	if limit > 200 {
		limit = 200
	}
	list, err := s.analysis.PredictTop(r.Context(), regionID, minConfidence, limit)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if list == nil {
		list = []service.PricePrediction{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":       len(list),
		"predictions": list,
	})
}
