package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"eden-index/internal/service"
)

func (s *Server) economicsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/economics/summary", s.economicsSummary)
	mux.HandleFunc("GET /api/v1/economics/series", s.economicsSeries)
}

// tradePeriods are the selectable windows for regional trade totals.
var tradePeriods = map[string]struct {
	days, merMonths int
}{
	"week":    {7, 1},
	"month":   {30, 1},
	"quarter": {91, 3},
	"year":    {365, 12},
}

// regionTrade sums ISK, units and m³ traded per region over a period from ESI
// market history, alongside CCP's official MER trade value and the ISK money
// supply for scale.
func (s *Server) regionTrade(w http.ResponseWriter, r *http.Request) {
	period := r.URL.Query().Get("period")
	p, ok := tradePeriods[period]
	if !ok {
		period, p = "month", tradePeriods["month"]
	}
	v, err := s.cached("regiontrade:"+period, 30*time.Minute, func() (any, error) {
		return s.computeRegionTrade(r.Context(), period, p.days, p.merMonths)
	})
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) computeRegionTrade(ctx context.Context, period string, days, merMonths int) (map[string]any, error) {
	to, err := s.db.LatestHistoryDay(ctx)
	if err != nil {
		return nil, err
	}
	if to == "" {
		to = time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	}
	end, _ := time.Parse("2006-01-02", to)
	from := end.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	regions, err := s.db.RegionTradeTotals(ctx, from, to)
	if err != nil {
		return nil, err
	}
	if regions == nil {
		regions = []service.RegionTrade{}
	}
	var total service.RegionTrade
	types := 0
	for _, rt := range regions {
		total.ISK += rt.ISK
		total.Units += rt.Units
		total.M3 += rt.M3
		total.PlexISK += rt.PlexISK
		total.PlexUnits += rt.PlexUnits
		total.NonPlexISK += rt.NonPlexISK
		total.NonPlexUnits += rt.NonPlexUnits
		types = max(types, rt.Types)
	}
	total.Types = types

	// Official figures from the newest MER months.
	supplyDay, supply, err := s.db.LatestMERValue(ctx, "money_supply", "total_isk")
	if err != nil {
		return nil, err
	}
	figs, err := s.db.MERSeries(ctx, "region_figures", "", "", "", "", []string{"trade_value"}, nil)
	if err != nil {
		return nil, err
	}
	monthSet := map[string]bool{}
	for _, f := range figs {
		monthSet[f.Day] = true
	}
	months := make([]string, 0, len(monthSet))
	for m := range monthSet {
		months = append(months, m)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(months)))
	months = months[:min(merMonths, len(months))]
	use := map[string]bool{}
	for _, m := range months {
		use[m] = true
	}
	merByRegion := map[string]float64{}
	merTotal := 0.0
	for _, f := range figs {
		if use[f.Day] {
			merByRegion[f.Key] += f.Value
			merTotal += f.Value
		}
	}
	resp := map[string]any{
		"period":  period,
		"from":    from,
		"to":      to,
		"days":    days,
		"total":   total,
		"regions": regions,
		"money_supply": map[string]any{
			"day":       supplyDay,
			"total_isk": supply,
		},
		"mer": map[string]any{
			"months":      months,
			"trade_value": merTotal,
			"by_region":   merByRegion,
			"complete":    len(months) == merMonths,
		},
	}
	return resp, nil
}

// economicsSummary lists stored MER datasets and headline figures.
func (s *Server) economicsSummary(w http.ResponseWriter, r *http.Request) {
	v, err := s.cached("econ:summary", 10*time.Minute, func() (any, error) {
		ctx := r.Context()
		ds, err := s.db.MERDatasets(ctx)
		if err != nil {
			return nil, err
		}
		if ds == nil {
			ds = []service.MERDatasetInfo{}
		}
		out := map[string]any{"datasets": ds}
		for _, m := range []string{"total_isk", "character_isk", "corporation_isk", "isk_velocity"} {
			day, val, err := s.db.LatestMERValue(ctx, "money_supply", m)
			if err != nil {
				return nil, err
			}
			out[m] = val
			out["money_supply_day"] = day
		}
		return out, nil
	})
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

const maxSeriesRows = 60000

var merDatasets = map[string]bool{
	"money_supply": true, "mpd": true, "mining_band": true, "moon_class": true, "sinks_faucets": true,
	"commodity_faucets": true, "indices": true, "region_figures": true, "mining_region": true,
	"moon_region": true, "kills_daily": true, "kills_region": true, "kills_ship": true, "battles": true,
}

func validDay(d string) bool {
	_, err := time.Parse("2006-01-02", d)
	return err == nil
}

func splitList(v string, maxN int) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" && len(p) <= 120 {
			out = append(out, p)
		}
		if len(out) >= maxN {
			break
		}
	}
	return out
}

// economicsSeries returns one MER dataset:
// ?dataset=&from=YYYY-MM-DD&to=&bucket=day|month&agg=sum|avg|last&metrics=a,b&keys=x,y
func (s *Server) economicsSeries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ds := q.Get("dataset")
	if !merDatasets[ds] {
		writeErr(w, http.StatusBadRequest, "unknown dataset")
		return
	}
	from, to := q.Get("from"), q.Get("to")
	if (from != "" && !validDay(from)) || (to != "" && !validDay(to)) {
		writeErr(w, http.StatusBadRequest, "from/to must be YYYY-MM-DD")
		return
	}
	bucket := q.Get("bucket")
	if bucket != "month" {
		bucket = "day"
	}
	agg := q.Get("agg")
	if agg != "avg" && agg != "last" {
		agg = "sum"
	}
	metrics, keys := splitList(q.Get("metrics"), 20), splitList(q.Get("keys"), 50)
	key := strings.Join([]string{"econ", ds, from, to, bucket, agg, strings.Join(metrics, ","), strings.Join(keys, ",")}, ":")
	// Only small results are cached: parameters are caller-chosen, and large
	// daily series would let anyone fill server memory.
	s.cacheMu.Lock()
	e, hit := s.cache[key]
	s.cacheMu.Unlock()
	var rows []service.MERRow
	if hit && time.Since(e.at) < 10*time.Minute {
		rows = e.v.([]service.MERRow)
	} else {
		var err error
		rows, err = s.db.MERSeries(r.Context(), ds, from, to, bucket, agg, metrics, keys)
		if err != nil {
			serverErr(w, err)
			return
		}
		if len(rows) > maxSeriesRows {
			writeErr(w, http.StatusBadRequest, "too many rows: narrow from/to, filter metrics/keys or use bucket=month")
			return
		}
		if rows == nil {
			rows = []service.MERRow{}
		}
		if len(rows) <= 5000 {
			_, _ = s.cached(key, 10*time.Minute, func() (any, error) { return rows, nil })
		}
	}
	v := rows
	w.Header().Set("Cache-Control", "public, max-age=600")
	writeJSON(w, 200, map[string]any{"dataset": ds, "rows": v})
}
