package api

import (
	"encoding/json"
	"io"
	"net/http"

	"eden-index/internal/service"
)

// appraisalHistory values a pasted basket over time: POST
// {"text": "...", "location": id, "days": 90, "price_percent": 100}.
func (s *Server) appraisalHistory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text         string  `json:"text"`
		Location     int     `json:"location"`
		Days         int     `json:"days"`
		PricePercent float64 `json:"price_percent"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be {\"text\": \"...\", \"location\": <region or hub station id>}")
		return
	}
	if body.Location <= 0 {
		body.Location = service.ReferenceHub
	}
	if body.Days <= 0 {
		body.Days = 90
	}
	res, err := s.analysis.AppraisalHistory(r.Context(), body.Text, body.Location, body.Days, body.PricePercent)
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}
