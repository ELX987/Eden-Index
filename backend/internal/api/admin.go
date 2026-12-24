package api

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"eden-index/internal/service"
)

// adminStatus is the full ingestion and resource picture for the admin panel.
func (s *Server) adminStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	last, lastOK, err := s.db.LastRuns(ctx)
	if err != nil {
		serverErr(w, err)
		return
	}
	runs, err := s.db.RecentRuns(ctx, 50)
	if err != nil {
		serverErr(w, err)
		return
	}
	errs, err := s.db.RecentErrors(ctx, 100)
	if err != nil {
		serverErr(w, err)
		return
	}
	counts, err := s.cachedCounts(ctx)
	if err != nil {
		serverErr(w, err)
		return
	}
	alerts, _ := s.db.ListAlerts(ctx)
	staticAt, _ := s.db.GetKV(ctx, "static_loaded_at")
	resp := map[string]any{
		"uptime":           time.Since(s.started).Round(time.Second).String(),
		"started_at":       s.started.UTC().Format(time.RFC3339),
		"database":         s.db.Driver(),
		"ingestion":        s.worker != nil,
		"last_runs":        last,
		"last_success":     lastOK,
		"recent_runs":      runs,
		"recent_errors":    errs,
		"counts":           counts,
		"static_loaded_at": staticAt,
		"zkill":            s.zkillFreshness(ctx),
		"esi":              s.ing.ESI.Stats(),
		"resources":        s.resources(ctx),
		"server_alerts":    len(alerts),
		"config": map[string]any{
			"admin_user":     s.auth.user,
			"token_enabled":  s.auth.token != "",
			"trust_proxy":    s.cfg.TrustProxy,
			"rate_limit":     s.cfg.RateLimit,
			"rate_burst":     s.cfg.RateBurst,
			"cors_origin":    s.cfg.CORSOrigin,
			"history_sweep":  s.cfg.HistorySweep,
			"mer_enabled":    !s.cfg.DisableMER,
			"webhook_set":    s.cfg.AlertWebhook != "",
			"contracts_scan": !s.cfg.DisableContracts,
		},
	}
	if s.worker != nil {
		resp["jobs"] = s.worker.Jobs()
		resp["history_queue"] = s.worker.History.Stats()
	}
	st, esiErr := s.esiServerStatus()
	resp["tranquility"] = st
	if esiErr != "" {
		resp["tranquility_error"] = esiErr
	}
	writeJSON(w, 200, resp)
}

// zkillFreshness reports how many Zkillboard snapshots are stored and whether
// the newest/older rows are still inside the 24h freshness window.
func (s *Server) zkillFreshness(ctx context.Context) map[string]any {
	out := map[string]any{
		"rows":        0,
		"fresh_rows":  0,
		"stale_rows":  0,
		"latest":      "",
		"oldest":      "",
		"fresh":       false,
		"fresh_hours": 24,
	}
	if s.db == nil || s.db.DB == nil {
		out["error"] = "database unavailable"
		return out
	}
	var rows, fresh int
	var oldest, latest string
	if err := s.db.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MIN(computed_at), ''), COALESCE(MAX(computed_at), '')
		FROM system_zkill`).Scan(&rows, &oldest, &latest); err != nil {
		out["error"] = err.Error()
		return out
	}
	out["rows"] = rows
	out["oldest"] = oldest
	out["latest"] = latest
	if rows > 0 {
		cutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
		if err := s.db.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM system_zkill WHERE computed_at>=?`, cutoff).Scan(&fresh); err != nil {
			out["error"] = err.Error()
		} else {
			out["fresh_rows"] = fresh
			out["stale_rows"] = rows - fresh
		}
	}
	if latest != "" {
		if t, err := time.Parse(time.RFC3339, latest); err == nil {
			age := time.Since(t)
			out["latest_age_seconds"] = int(age.Seconds())
			out["fresh"] = age <= 24*time.Hour
		}
	}
	return out
}

// resources reports process and database resource usage.
func (s *Server) resources(ctx context.Context) map[string]any {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	out := map[string]any{
		"go_version":     runtime.Version(),
		"cpus":           runtime.NumCPU(),
		"goroutines":     runtime.NumGoroutine(),
		"heap_alloc":     m.HeapAlloc,
		"heap_sys":       m.HeapSys,
		"sys":            m.Sys,
		"gc_cycles":      m.NumGC,
		"gc_pause_total": time.Duration(m.PauseTotalNs).String(),
	}
	if s.limiter != nil {
		s.limiter.mu.Lock()
		out["rate_limited_clients"] = len(s.limiter.buckets)
		s.limiter.mu.Unlock()
	}
	s.cacheMu.Lock()
	out["cache_entries"] = len(s.cache)
	s.cacheMu.Unlock()
	stores := s.storeSet()
	if size, err := stores.SizeBytes(ctx, s.storeDSNs()); err == nil {
		out["db_bytes"] = size
	}
	out["db_domains"] = len(stores.All())
	if st, err := os.Stat(os.TempDir()); err == nil && st.IsDir() {
		out["temp_dir"] = os.TempDir()
	}
	return out
}

// storeDSNs builds the per-domain DSNs for size reporting. Missing auxiliary
// DSNs fall back to the market DSN so single-database tests work.
func (s *Server) storeDSNs() service.StoreDSNs {
	var d service.StoreDSNs
	if s.cfg != nil {
		d = service.StoreDSNs{
			Market:    s.cfg.DBDSN,
			Contracts: s.cfg.ContractsDSN,
			Industry:  s.cfg.IndustryDSN,
			Combat:    s.cfg.CombatDSN,
		}
	}
	base := d.Market
	if strings.TrimSpace(d.Contracts) == "" {
		d.Contracts = base
	}
	if strings.TrimSpace(d.Industry) == "" {
		d.Industry = base
	}
	if strings.TrimSpace(d.Combat) == "" {
		d.Combat = base
	}
	return d
}

// adminLogs returns the most recent server log lines (?limit=, ?q= filter).
func (s *Server) adminLogs(w http.ResponseWriter, r *http.Request) {
	if s.Logs == nil {
		writeJSON(w, 200, map[string]any{"lines": []string{}})
		return
	}
	lines := s.Logs.Lines()
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))); q != "" {
		var keep []string
		for _, l := range lines {
			if strings.Contains(strings.ToLower(l), q) {
				keep = append(keep, l)
			}
		}
		lines = keep
	}
	if n := min(max(intParam(r, "limit", 500), 1), 5000); len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, 200, map[string]any{"lines": lines})
}

// ParseTypeList reads item ids and/or names from a CSV or plain list. Each
// row's first column is a type id or an item name; a header row and blank or
// unrecognised rows are skipped. Columns named type_id / name are honoured
// when a header is present.
func ParseTypeList(text string) (ids []int, names []string) {
	cr := csv.NewReader(strings.NewReader(text))
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	cr.TrimLeadingSpace = true
	// Without a header the first column holds either an id or a name.
	idCol, nameCol := 0, 0
	for row := 0; ; row++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue
		}
		if row == 0 {
			hid, hname := -1, -1
			for i, c := range rec {
				switch strings.ToLower(strings.TrimSpace(c)) {
				case "type_id", "typeid", "id", "type id":
					hid = i
				case "name", "type_name", "item", "item_name", "type name", "item name":
					hname = i
				}
			}
			if hid >= 0 || hname >= 0 {
				idCol, nameCol = hid, hname
				continue
			}
		}
		if idCol >= 0 && idCol < len(rec) {
			if v, err := strconv.Atoi(strings.TrimSpace(rec[idCol])); err == nil && v > 0 {
				ids = append(ids, v)
				continue
			}
		}
		if nameCol >= 0 && nameCol < len(rec) {
			if n := strings.TrimSpace(rec[nameCol]); n != "" && len(n) <= 200 {
				names = append(names, n)
			}
		}
	}
	return ids, names
}

// resolveTypeList turns parsed ids and names into known market types.
func (s *Server) resolveTypeList(ctx context.Context, ids []int, names []string) ([]service.Type, []string, error) {
	seen := map[int]bool{}
	var out []service.Type
	var unknown []string
	if len(ids) > 0 {
		m, err := s.db.GetTypes(ctx, ids)
		if err != nil {
			return nil, nil, err
		}
		for _, id := range ids {
			if t, ok := m[id]; ok && !seen[id] {
				seen[id] = true
				t.Description = ""
				out = append(out, t)
			} else if !ok {
				unknown = append(unknown, strconv.Itoa(id))
			}
		}
	}
	if len(names) > 0 {
		m, err := s.db.TypesByNames(ctx, names)
		if err != nil {
			return nil, nil, err
		}
		for _, n := range names {
			t, ok := m[strings.ToLower(n)]
			if !ok {
				unknown = append(unknown, n)
				continue
			}
			if !seen[t.TypeID] {
				seen[t.TypeID] = true
				t.Description = ""
				out = append(out, t)
			}
		}
	}
	return out, unknown, nil
}

// resolveTypes is the public, read-only resolver behind the browser watchlist
// CSV import: POST {"text": "<csv>"} -> known types and unrecognised rows.
func (s *Server) resolveTypes(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeBody(r, &body, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be {\"text\": \"<csv or one item per line>\"}")
		return
	}
	ids, names := ParseTypeList(body.Text)
	if len(ids)+len(names) > maxImportRows {
		writeErr(w, http.StatusBadRequest, "at most "+strconv.Itoa(maxImportRows)+" rows per import")
		return
	}
	types, unknown, err := s.resolveTypeList(r.Context(), ids, names)
	if err != nil {
		serverErr(w, err)
		return
	}
	if types == nil {
		types = []service.Type{}
	}
	writeJSON(w, 200, map[string]any{"types": types, "unknown": unknown})
}

const maxImportRows = 500

// importTracked adds a CSV list of items to the server-wide Eden Index basket.
func (s *Server) importTracked(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text    string `json:"text"`
		Replace bool   `json:"replace"`
	}
	if err := decodeBody(r, &body, 256<<10); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be {\"text\": \"<csv>\", \"replace\": false}")
		return
	}
	ids, names := ParseTypeList(body.Text)
	if len(ids)+len(names) > maxImportRows {
		writeErr(w, http.StatusBadRequest, "at most "+strconv.Itoa(maxImportRows)+" rows per import")
		return
	}
	types, unknown, err := s.resolveTypeList(r.Context(), ids, names)
	if err != nil {
		serverErr(w, err)
		return
	}
	if body.Replace && len(types) > 0 {
		cur, err := s.db.TrackedTypes(r.Context())
		if err != nil {
			serverErr(w, err)
			return
		}
		keep := map[int]bool{}
		for _, t := range types {
			keep[t.TypeID] = true
		}
		for _, t := range cur {
			if !keep[t.TypeID] {
				if err := s.db.UntrackType(r.Context(), t.TypeID); err != nil {
					serverErr(w, err)
					return
				}
			}
		}
	}
	for _, t := range types {
		if err := s.db.TrackType(r.Context(), t.TypeID, "import"); err != nil {
			serverErr(w, err)
			return
		}
		s.enqueueType(r.Context(), t.TypeID, nil)
	}
	s.invalidate("index:")
	if unknown == nil {
		unknown = []string{}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "added": len(types), "unknown": unknown})
}
