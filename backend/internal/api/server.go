// Package api exposes Eden Index data over a JSON REST API and optionally
// serves the built frontend.
package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"eden-index/internal/config"
	"eden-index/internal/ingestion"
	"eden-index/internal/service"
)

// Server wires handlers to the database, analysis service and ingestion worker.
type Server struct {
	cfg      *config.Config
	db       *service.Database
	stores   *service.Stores
	analysis *service.Analysis
	industry *service.Industry
	combat   *service.Combat
	worker   *ingestion.Worker // nil when ingestion is disabled
	ing      *ingestion.Ingestor
	started  time.Time

	statusMu      sync.Mutex
	esiStatus     *ingestion.ESIServerStatus
	esiErr        string
	esiCheckAt    time.Time
	esiRefreshing bool
	counts        map[string]int64
	countsAt      time.Time

	cacheMu sync.Mutex
	cache   map[string]cacheEntry

	auth    *adminAuth
	limiter *ipLimiter
	// inflight caps how many requests can be executing at once. When the
	// database is saturated the API sheds load with a 429 instead of letting
	// it queue behind every client.
	inflight chan struct{}
	// Logs, when set, backs the admin panel's server log view.
	Logs interface{ Lines() []string }
	// combatProcess, when set, runs a queued combat import job asynchronously
	// using the ingestion clients (ESI/Zkill). When nil, manual payload jobs are
	// processed by the service layer directly.
	combatProcess func(ctx context.Context, jobID string)
}

type cacheEntry struct {
	at time.Time
	v  any
}

// NewServer wraps a single monolithic database as all four domain stores.
// It accepts either the legacy (analysis, ingestor, worker) argument list or
// the simplified (ingestor, worker) form; NewServerWithStores is preferred
// for split deployments.
func NewServer(cfg *config.Config, db *service.Database, args ...any) *Server {
	var an *service.Analysis
	var ing *ingestion.Ingestor
	var w *ingestion.Worker
	for _, arg := range args {
		switch v := arg.(type) {
		case *service.Analysis:
			an = v
		case *ingestion.Ingestor:
			ing = v
		case *ingestion.Worker:
			w = v
		}
	}
	s := NewServerWithStores(cfg, service.SingleStore(db), ing, w)
	if an != nil {
		s.analysis = an
	}
	return s
}

func NewServerWithStores(cfg *config.Config, stores *service.Stores, ing *ingestion.Ingestor, w *ingestion.Worker) *Server {
	if stores == nil {
		stores = &service.Stores{}
	}
	return &Server{cfg: cfg, db: stores.Market, stores: stores,
		analysis: service.NewAnalysisWithStores(stores), industry: service.NewIndustryWithStores(stores),
		combat: service.NewCombatWithStores(stores), ing: ing, worker: w, started: time.Now(),
		auth:     newAdminAuth(cfg.AdminUser, cfg.AdminPassword, cfg.AdminToken),
		inflight: make(chan struct{}, max(cfg.APIConcurrency, 1))}
}

func (s *Server) storeSet() *service.Stores {
	if s.stores != nil {
		return s.stores
	}
	if s.db != nil {
		return service.SingleStore(s.db)
	}
	return &service.Stores{}
}

// Handler builds the HTTP handler tree.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /api/v1/status", s.status)
	mux.HandleFunc("GET /api/v1/regions", s.regions)
	mux.HandleFunc("GET /api/v1/regions/trade", s.regionTrade)
	mux.HandleFunc("GET /api/v1/months", s.months)
	mux.HandleFunc("GET /api/v1/groups", s.groups)
	mux.HandleFunc("GET /api/v1/groups/{id}", s.groupOverview)
	mux.HandleFunc("POST /api/v1/groups/{id}/history", s.queueGroupHistory)
	mux.HandleFunc("GET /api/v1/groups/{id}/trend", s.groupTrend)
	mux.HandleFunc("GET /api/v1/market", s.market)
	mux.HandleFunc("POST /api/v1/market/history", s.queueMarketHistory)
	mux.HandleFunc("GET /api/v1/types", s.typesByID)
	mux.HandleFunc("GET /api/v1/types/search", s.searchTypes)
	mux.HandleFunc("POST /api/v1/types/resolve", s.resolveTypes)
	mux.HandleFunc("POST /api/v1/types/details", s.refreshTypeDetailsBulk)
	mux.HandleFunc("GET /api/v1/types/{id}", s.typeInfo)
	mux.HandleFunc("POST /api/v1/types/{id}/details", s.refreshTypeDetails)
	mux.HandleFunc("GET /api/v1/types/{id}/compare", s.compareItem)
	mux.HandleFunc("POST /api/v1/types/{id}/history", s.queueTypeHistory)
	mux.HandleFunc("GET /api/v1/types/{id}/history", s.history)
	mux.HandleFunc("GET /api/v1/types/{id}/monthly", s.monthly)
	mux.HandleFunc("GET /api/v1/types/{id}/snapshots", s.snapshots)
	mux.HandleFunc("GET /api/v1/prices", s.prices)
	mux.HandleFunc("GET /api/v1/hubs", s.hubs)
	mux.HandleFunc("GET /api/v1/movers", s.movers)
	mux.HandleFunc("GET /api/v1/heatmap", s.heatmap)
	mux.HandleFunc("GET /api/v1/arbitrage", s.arbitrage)
	mux.HandleFunc("POST /api/v1/arbitrage/jumps", s.refreshArbitrageJumps)
	mux.HandleFunc("GET /api/v1/index", s.edenIndex)
	mux.HandleFunc("POST /api/v1/appraisal", s.appraisal)
	mux.HandleFunc("POST /api/v1/appraisal/history", s.appraisalHistory)
	mux.HandleFunc("GET /api/v1/tracked", s.tracked)
	mux.HandleFunc("POST /api/v1/tracked", s.admin(s.addTracked))
	mux.HandleFunc("DELETE /api/v1/tracked/{id}", s.admin(s.removeTracked))
	mux.HandleFunc("POST /api/v1/tracked/import", s.admin(s.importTracked))
	mux.HandleFunc("POST /api/v1/admin/login", s.login)
	mux.HandleFunc("POST /api/v1/admin/logout", s.logout)
	mux.HandleFunc("GET /api/v1/admin/session", s.session)
	mux.HandleFunc("GET /api/v1/admin/status", s.admin(s.adminStatus))
	mux.HandleFunc("GET /api/v1/admin/logs", s.admin(s.adminLogs))
	mux.HandleFunc("POST /api/v1/admin/jobs/{name}/run", s.admin(s.runJob))
	mux.HandleFunc("GET /api/v1/alerts", s.admin(s.alerts))
	mux.HandleFunc("POST /api/v1/alerts", s.admin(s.createAlert))
	mux.HandleFunc("DELETE /api/v1/alerts/{id}", s.admin(s.deleteAlert))
	s.contractRoutes(mux)
	s.economicsRoutes(mux)
	s.crossMarketRoutes(mux)
	s.vulnerabilityRoutes(mux)
	s.predictionRoutes(mux)
	s.industryRoutes(mux)
	s.combatRoutes(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "unknown endpoint")
	})
	if fe := s.frontend(); fe != nil {
		mux.Handle("/", fe)
	}
	return s.logging(s.securityHeaders(s.cors(s.rateLimit(s.concurrency(gzipMiddleware(mux))))))
}

// ---------------------------------------------------------------------------
// Helpers

// decodeBody decodes a JSON request body of at most limit bytes.
func decodeBody(r *http.Request, v any, limit int64) error {
	return json.NewDecoder(io.LimitReader(r.Body, limit)).Decode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func serverErr(w http.ResponseWriter, err error) {
	if writeContextErr(w, err) {
		return
	}
	log.Printf("api error: %v", err)
	writeErr(w, http.StatusInternalServerError, "internal error")
}

func intParam(r *http.Request, name string, def int) int {
	if v, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return v
	}
	return def
}

func floatParam(r *http.Request, name string, def float64) float64 {
	// NaN/Inf would silently disable comparisons and break JSON encoding.
	if v, err := strconv.ParseFloat(r.URL.Query().Get(name), 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		return v
	}
	return def
}

func intList(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		if v, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
			out = append(out, v)
		}
	}
	return out
}

func pathID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

func validMonth(m string) bool {
	_, err := time.Parse("2006-01", m)
	return err == nil
}

func wantsCSV(r *http.Request) bool { return r.URL.Query().Get("format") == "csv" }

func fmtF(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', 2, 64)
}

// cached returns a recent result for key, or computes and stores it. Used for
// expensive aggregate endpoints whose inputs only change when ingestion runs.
func (s *Server) cached(key string, ttl time.Duration, fn func() (any, error)) (any, error) {
	s.cacheMu.Lock()
	if e, ok := s.cache[key]; ok && time.Since(e.at) < ttl {
		s.cacheMu.Unlock()
		return e.v, nil
	}
	s.cacheMu.Unlock()
	v, err := fn()
	if err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	if s.cache == nil {
		s.cache = map[string]cacheEntry{}
	}
	// Keys can derive from query parameters, so bound the map: drop expired
	// entries, then the oldest, once it is full.
	if len(s.cache) >= maxCacheEntries {
		var oldest string
		var oldestAt time.Time
		for k, e := range s.cache {
			if time.Since(e.at) > time.Hour {
				delete(s.cache, k)
				continue
			}
			if oldest == "" || e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		if len(s.cache) >= maxCacheEntries {
			delete(s.cache, oldest)
		}
	}
	s.cache[key] = cacheEntry{at: time.Now(), v: v}
	s.cacheMu.Unlock()
	return v, nil
}

const maxCacheEntries = 256

// invalidate drops cached results whose key starts with prefix.
func (s *Server) invalidate(prefix string) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	for k := range s.cache {
		if strings.HasPrefix(k, prefix) {
			delete(s.cache, k)
		}
	}
}

// ---------------------------------------------------------------------------
// Middleware

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if d := time.Since(start); d > 500*time.Millisecond || rec.status >= 400 {
				log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, rec.status, d.Round(time.Millisecond))
			}
		}
	})
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	compressing bool
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	// Responses with no body must never gain a gzip stream/header.
	if (code >= 100 && code < 200) || code == http.StatusNoContent || code == http.StatusNotModified {
		g.ResponseWriter.WriteHeader(code)
		return
	}
	if isCompressibleContentType(g.Header().Get("Content-Type")) {
		g.compressing = true
		g.Header().Del("Content-Length")
		g.Header().Set("Content-Encoding", "gzip")
		g.Header().Add("Vary", "Accept-Encoding")
		g.gz.Reset(g.ResponseWriter)
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if g.compressing {
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipResponseWriter) Flush() {
	if g.compressing {
		if err := g.gz.Flush(); err != nil {
			log.Printf("gzip flush: %v", err)
		}
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipResponseWriter) Push(target string, opts *http.PushOptions) error {
	if p, ok := g.ResponseWriter.(http.Pusher); ok {
		return p.Push(target, opts)
	}
	return http.ErrNotSupported
}

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed); return w }}

// isCompressibleContentType limits gzip to textual/JSON/CSV responses so
// already-compressed or binary payloads are passed through untouched.
func isCompressibleContentType(ct string) bool {
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	ct = strings.ToLower(strings.TrimSpace(ct))
	switch ct {
	case "application/json", "text/json", "application/javascript", "text/javascript",
		"application/xml", "text/xml", "application/xhtml+xml", "image/svg+xml":
		return true
	}
	return strings.HasPrefix(ct, "text/") || strings.HasSuffix(ct, "+json") || strings.HasSuffix(ct, "+xml")
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.Method == http.MethodHead ||
			!strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gz := gzPool.Get().(*gzip.Writer)
		gw := &gzipResponseWriter{ResponseWriter: w, gz: gz}
		defer func() {
			if gw.compressing {
				if err := gz.Close(); err != nil {
					log.Printf("gzip close: %v", err)
				}
			}
			gzPool.Put(gz)
		}()
		next.ServeHTTP(gw, r)
	})
}

// frontend serves the built SPA with index.html fallback for client routes.
// Missing /assets/* files return 404 instead of the SPA shell.
func (s *Server) frontend() http.Handler {
	dir := s.cfg.FrontendDir
	if dir == "" {
		return nil
	}
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		log.Printf("frontend not found at %s (run `npm run build` in frontend/); serving API only", dir)
		return nil
	}
	log.Printf("serving frontend from %s", dir)
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Join(dir, filepath.FromSlash(filepath.Clean("/"+r.URL.Path)))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				// index.html and other unhashed files must revalidate so a
				// rebuilt bundle cannot leave browsers requesting old chunk
				// names that the server (correctly) answers with 404.
				w.Header().Set("Cache-Control", "no-cache")
			}
			fs.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/assets" || strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, index)
	})
}

// ---------------------------------------------------------------------------
// Handlers: status & reference data

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	uptime := time.Since(s.started).Round(time.Second).String()
	uptimeSeconds := int64(time.Since(s.started).Seconds())
	if err := s.storeSet().Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "database": "error", "error": "database unavailable",
			"uptime": uptime, "uptime_seconds": uptimeSeconds,
		})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "database": "ok", "uptime": uptime, "uptime_seconds": uptimeSeconds,
	})
}

// esiServerStatus returns the cached Tranquility status. A stale value is
// refreshed in the background so status requests never wait on ESI (except
// the very first one, which waits briefly).
func (s *Server) esiServerStatus() (*ingestion.ESIServerStatus, string) {
	s.statusMu.Lock()
	stale := time.Since(s.esiCheckAt) > time.Minute
	first := s.esiCheckAt.IsZero()
	if stale && !s.esiRefreshing {
		s.esiRefreshing = true
		done := make(chan struct{})
		go func() {
			defer close(done)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			st, err := s.ing.ESI.ServerStatus(ctx)
			s.statusMu.Lock()
			defer s.statusMu.Unlock()
			s.esiCheckAt, s.esiRefreshing = time.Now(), false
			if err != nil {
				s.esiStatus, s.esiErr = nil, err.Error()
			} else {
				s.esiStatus, s.esiErr = st, ""
			}
		}()
		if first {
			s.statusMu.Unlock()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
			}
			s.statusMu.Lock()
		}
	}
	defer s.statusMu.Unlock()
	return s.esiStatus, s.esiErr
}

// cachedCounts returns table row counts, recomputed at most every 5 minutes
// (COUNT(*) over the history tables is not free).
func (s *Server) cachedCounts(ctx context.Context) (map[string]int64, error) {
	s.statusMu.Lock()
	if s.counts != nil && time.Since(s.countsAt) < 5*time.Minute {
		c := s.counts
		s.statusMu.Unlock()
		return c, nil
	}
	s.statusMu.Unlock()
	c, err := s.storeSet().Counts(ctx)
	if err != nil {
		return nil, err
	}
	s.statusMu.Lock()
	s.counts, s.countsAt = c, time.Now()
	s.statusMu.Unlock()
	return c, nil
}

// status is the public health summary: when data was last refreshed and
// what is running. Error details, ESI internals, run logs and resource usage
// are admin-only (see adminStatus).
func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	last, lastOK, err := s.db.LastRuns(ctx)
	if err != nil {
		serverErr(w, err)
		return
	}
	counts, err := s.cachedCounts(ctx)
	if err != nil {
		serverErr(w, err)
		return
	}
	type runSummary struct {
		Status     string `json:"status"`
		StartedAt  string `json:"started_at"`
		FinishedAt string `json:"finished_at,omitempty"`
	}
	summarize := func(m map[string]service.JobRun) map[string]runSummary {
		out := make(map[string]runSummary, len(m))
		for k, v := range m {
			out[k] = runSummary{Status: v.Status, StartedAt: v.StartedAt, FinishedAt: v.FinishedAt}
		}
		return out
	}
	staticAt, _ := s.db.GetKV(ctx, "static_loaded_at")
	resp := map[string]any{
		"ingestion":        s.worker != nil,
		"last_runs":        summarize(last),
		"last_success":     summarize(lastOK),
		"counts":           counts,
		"static_loaded_at": staticAt,
	}
	if s.worker != nil {
		jobs := s.worker.Jobs()
		for i := range jobs {
			jobs[i].Progress = ""
		}
		resp["jobs"] = jobs
	}
	st, _ := s.esiServerStatus()
	resp["tranquility"] = st
	writeJSON(w, 200, resp)
}

func (s *Server) regions(w http.ResponseWriter, r *http.Request) {
	regions, err := s.db.ListRegions(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	if regions == nil {
		regions = []service.Region{}
	}
	writeJSON(w, 200, regions)
}

func (s *Server) months(w http.ResponseWriter, r *http.Request) {
	v, err := s.cached("months", 10*time.Minute, func() (any, error) { return s.db.HistoryMonths(r.Context()) })
	if err != nil {
		serverErr(w, err)
		return
	}
	m := v.([]string)
	cur := service.MonthOf(time.Now())
	if len(m) == 0 || m[0] != cur {
		m = append([]string{cur}, m...)
	}
	writeJSON(w, 200, m)
}

func (s *Server) groups(w http.ResponseWriter, r *http.Request) {
	g, err := s.db.ListMarketGroups(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	if g == nil {
		g = []service.MarketGroup{}
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, 200, g)
}

// ---------------------------------------------------------------------------
// Handlers: market analysis

func (s *Server) groupOverviewFor(w http.ResponseWriter, r *http.Request, groupID int) {
	region := intParam(r, "region", service.ReferenceRegion)
	month := r.URL.Query().Get("month")
	if month != "" && !validMonth(month) {
		writeErr(w, http.StatusBadRequest, "month must be YYYY-MM")
		return
	}
	ov, err := s.analysis.GroupOverview(r.Context(), groupID, region, month, intParam(r, "limit", 500))
	if err != nil {
		serverErr(w, err)
		return
	}
	if ov == nil {
		writeErr(w, http.StatusNotFound, "market group not found")
		return
	}
	if wantsCSV(r) {
		rows := make([][]string, 0, len(ov.Items))
		for _, it := range ov.Items {
			rows = append(rows, []string{strconv.Itoa(it.TypeID), it.Name, fmtF(it.SellP5), fmtF(it.BuyMax),
				strconv.FormatInt(it.SellVolume, 10), fmtF(it.RefSellP5), fmtF(it.VsRefPct), fmtF(it.MonthAvg),
				fmtF(it.PrevAvg), fmtF(it.MoMPct), strconv.FormatInt(it.MonthVol, 10)})
		}
		if err := writeCSV(w, fmt.Sprintf("group-%d-region-%d-%s", groupID, region, ov.Month),
			[]string{"type_id", "name", "sell_p5", "buy_max", "sell_volume", "jita_sell_p5", "vs_jita_pct",
				"month_avg", "prev_month_avg", "mom_pct", "month_volume"}, rows); err != nil {
			log.Printf("export group overview: %v", err)
		}
		return
	}
	writeJSON(w, 200, ov)
}

func (s *Server) groupOverview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.groupOverviewFor(w, r, id)
}

// queueGroupHistory is the explicit POST action that queues history refreshes
// for a group's items. GET /groups/{id} and GET /market stay read-only.
func (s *Server) queueGroupHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	s.queueGroupHistoryFor(w, r, id)
}

func (s *Server) queueMarketHistory(w http.ResponseWriter, r *http.Request) {
	s.queueGroupHistoryFor(w, r, intParam(r, "category", 0))
}

func (s *Server) queueGroupHistoryFor(w http.ResponseWriter, r *http.Request, groupID int) {
	if s.worker == nil {
		writeErr(w, http.StatusConflict, "ingestion is disabled")
		return
	}
	region := intParam(r, "region", service.ReferenceRegion)
	month := r.URL.Query().Get("month")
	if month != "" && !validMonth(month) {
		writeErr(w, http.StatusBadRequest, "month must be YYYY-MM")
		return
	}
	if groupID == 0 {
		writeErr(w, http.StatusBadRequest, "group is required")
		return
	}
	ov, err := s.analysis.GroupOverview(r.Context(), groupID, region, month, min(max(intParam(r, "limit", 500), 1), 5000))
	if err != nil {
		serverErr(w, err)
		return
	}
	if ov == nil {
		writeErr(w, http.StatusNotFound, "market group not found")
		return
	}
	var ids []int
	for _, it := range ov.Items {
		if it.SellP5 != nil || it.BuyMax != nil {
			ids = append(ids, it.TypeID)
		}
	}
	n := 0
	if len(ids) > 0 {
		n, err = s.worker.History.EnqueueRegionTypes(r.Context(), region, ids)
		if err != nil {
			serverErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":              true,
		"group_id":        groupID,
		"region_id":       region,
		"history_queued":  n,
		"history_pending": s.pendingHistoryRegion(),
	})
}

func (s *Server) pendingHistoryRegion() int {
	if s.worker == nil || s.worker.History == nil {
		return 0
	}
	return s.worker.History.Stats().Pending
}

func (s *Server) groupTrend(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	res, err := s.analysis.GroupTrend(r.Context(), id, intParam(r, "region", service.ReferenceRegion), min(max(intParam(r, "months", 12), 2), 36))
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

// market implements the roadmap endpoint GET /api/v1/market?region=X&category=Y&month=Z.
func (s *Server) market(w http.ResponseWriter, r *http.Request) {
	s.groupOverviewFor(w, r, intParam(r, "category", 0))
}

func (s *Server) searchTypes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(strings.TrimSpace(q)) < 2 {
		writeJSON(w, 200, []service.Type{})
		return
	}
	types, err := s.db.SearchTypes(r.Context(), q, min(max(intParam(r, "limit", 20), 1), 100))
	if err != nil {
		serverErr(w, err)
		return
	}
	if types == nil {
		types = []service.Type{}
	}
	writeJSON(w, 200, types)
}

// typesByID resolves basic info for up to 500 type ids (?ids=1,2,3).
func (s *Server) typesByID(w http.ResponseWriter, r *http.Request) {
	ids := intList(r.URL.Query().Get("ids"))
	if len(ids) == 0 || len(ids) > 500 {
		writeErr(w, http.StatusBadRequest, "ids must list 1-500 type ids")
		return
	}
	m, err := s.db.GetTypes(r.Context(), ids)
	if err != nil {
		serverErr(w, err)
		return
	}
	out := make([]service.Type, 0, len(m))
	for _, id := range ids {
		if t, ok := m[id]; ok {
			t.Description = ""
			out = append(out, t)
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) typeInfo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// Read-only: type details are fetched into the database by the static job
	// or the explicit POST /types/{id}/details action, never by a GET.
	t, err := s.db.GetType(r.Context(), id)
	if err != nil {
		serverErr(w, err)
		return
	}
	if t == nil {
		writeErr(w, http.StatusNotFound, "type not found")
		return
	}
	s.writeTypeInfo(w, r, id, t)
}

func (s *Server) writeTypeInfo(w http.ResponseWriter, r *http.Request, id int, t *service.Type) {
	var path []service.MarketGroup
	if t.MarketGroupID != nil {
		path, _ = s.analysis.GroupPath(r.Context(), *t.MarketGroupID)
	}
	tracked := false
	if list, err := s.db.TrackedTypes(r.Context()); err == nil {
		for _, tt := range list {
			if tt.TypeID == id {
				tracked = true
			}
		}
	}
	writeJSON(w, 200, map[string]any{"type": t, "path": path, "tracked": tracked})
}

// refreshTypeDetails is the explicit action for loading ESI type details.
func (s *Server) refreshTypeDetails(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.ing == nil {
		writeErr(w, http.StatusConflict, "ingestion is disabled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	t, err := s.ing.EnsureTypeDetails(ctx, id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	if t == nil {
		writeErr(w, http.StatusNotFound, "type not found")
		return
	}
	s.writeTypeInfo(w, r, id, t)
}

func (s *Server) refreshTypeDetailsBulk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int `json:"ids"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeBody(r, &body, 64<<10); err != nil {
			writeErr(w, http.StatusBadRequest, "body must be {\"ids\": [type ids]}")
			return
		}
	}
	if len(body.IDs) == 0 {
		body.IDs = intList(r.URL.Query().Get("ids"))
	}
	if len(body.IDs) == 0 || len(body.IDs) > 200 {
		writeErr(w, http.StatusBadRequest, "ids must list 1-200 type ids")
		return
	}
	if s.ing == nil {
		writeErr(w, http.StatusConflict, "ingestion is disabled")
		return
	}
	ids := uniqueSorted(body.IDs)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				_, _ = s.ing.EnsureTypeDetails(ctx, id)
			}(id)
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
	m, err := s.db.GetTypes(r.Context(), ids)
	if err != nil {
		serverErr(w, err)
		return
	}
	out := make([]service.Type, 0, len(m))
	for _, id := range ids {
		if t, ok := m[id]; ok {
			out = append(out, t)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(out), "types": out})
}

func (s *Server) pendingHistoryForType(typeID int) int {
	if s.worker == nil || s.worker.History == nil {
		return 0
	}
	return s.worker.History.PendingForType(typeID)
}

// queueTypeHistory is the explicit POST action that queues history fetches.
func (s *Server) queueTypeHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if s.worker == nil {
		writeErr(w, http.StatusConflict, "ingestion is disabled")
		return
	}
	regions := intList(r.URL.Query().Get("regions"))
	n := s.enqueueType(r.Context(), id, regions)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":              true,
		"type_id":         id,
		"history_pending": n,
	})
}

func (s *Server) enqueueType(ctx context.Context, typeID int, regions []int) int {
	if s.worker == nil {
		return 0
	}
	// Only regions where the item actually trades may be queued: arbitrary ids
	// from the query string would otherwise turn into failing ESI calls that
	// burn the shared ESI error budget.
	if len(regions) > 0 {
		trading, err := s.ing.MarketRegionsForType(ctx, typeID)
		if err != nil {
			return 0
		}
		ok := map[int]bool{}
		for _, r := range trading {
			ok[r] = true
		}
		var keep []int
		for _, r := range regions {
			if ok[r] {
				keep = append(keep, r)
			}
		}
		if len(keep) == 0 {
			return 0
		}
		regions = keep
	}
	n, err := s.worker.History.EnqueueType(ctx, typeID, regions, true)
	if err != nil {
		log.Printf("enqueue history %d: %v", typeID, err)
	}
	return n
}

func (s *Server) compareItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	cmp, err := s.analysis.CompareItem(r.Context(), id)
	if err != nil {
		serverErr(w, err)
		return
	}
	if cmp == nil {
		writeErr(w, http.StatusNotFound, "type not found")
		return
	}
	pending := s.pendingHistoryForType(id)
	if wantsCSV(r) {
		rows := make([][]string, 0, len(cmp.Regions))
		for _, rp := range cmp.Regions {
			var sp, bm *float64
			var sv int64
			if rp.Snapshot != nil {
				sp, bm, sv = rp.Snapshot.SellP5, rp.Snapshot.BuyMax, rp.Snapshot.SellVolume
			}
			rows = append(rows, []string{strconv.Itoa(rp.RegionID), rp.RegionName, rp.SpaceClass, fmtF(sp), fmtF(bm),
				strconv.FormatInt(sv, 10), fmtF(rp.VsRefPct), fmtF(rp.MonthAvg), fmtF(rp.PrevAvg), fmtF(rp.MoMPct),
				fmtF(rp.Avg30), strconv.FormatInt(rp.Volume30, 10)})
		}
		if err := writeCSV(w, fmt.Sprintf("compare-%d", id), []string{"region_id", "region", "space", "sell_p5", "buy_max",
			"sell_volume", "vs_jita_pct", "month_avg", "prev_month_avg", "mom_pct", "avg_30d", "volume_30d"}, rows); err != nil {
			log.Printf("export compare: %v", err)
		}
		return
	}
	writeJSON(w, 200, map[string]any{"comparison": cmp, "history_pending": pending})
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	regions := intList(r.URL.Query().Get("regions"))
	days := min(max(intParam(r, "days", 400), 1), 3650)
	from := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	rows, err := s.db.History(r.Context(), id, regions, from)
	if err != nil {
		serverErr(w, err)
		return
	}
	if rows == nil {
		rows = []service.HistoryRow{}
	}
	pending := s.pendingHistoryForType(id)
	writeJSON(w, 200, map[string]any{"type_id": id, "rows": rows, "history_pending": pending})
}

func (s *Server) monthly(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rows, err := s.db.Monthly(r.Context(), []int{id}, intList(r.URL.Query().Get("regions")), nil)
	if err != nil {
		serverErr(w, err)
		return
	}
	if rows == nil {
		rows = []service.MonthlyStat{}
	}
	writeJSON(w, 200, rows)
}

func (s *Server) snapshots(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	days := min(max(intParam(r, "days", 90), 1), 3650)
	from := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	rows, err := s.db.SnapshotSeries(r.Context(), id, intList(r.URL.Query().Get("regions")), from)
	if err != nil {
		serverErr(w, err)
		return
	}
	if rows == nil {
		rows = []service.Snapshot{}
	}
	writeJSON(w, 200, rows)
}

func (s *Server) prices(w http.ResponseWriter, r *http.Request) {
	types := intList(r.URL.Query().Get("types"))
	if len(types) == 0 || len(types) > 200 {
		writeErr(w, http.StatusBadRequest, "types must list 1-200 type ids")
		return
	}
	rows, err := s.db.CurrentSnapshotsForTypes(r.Context(), types, intList(r.URL.Query().Get("regions")))
	if err != nil {
		serverErr(w, err)
		return
	}
	if rows == nil {
		rows = []service.Snapshot{}
	}
	writeJSON(w, 200, rows)
}

func (s *Server) hubs(w http.ResponseWriter, r *http.Request) {
	h, err := s.db.HubsWithDays(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, h)
}

func (s *Server) movers(w http.ResponseWriter, r *http.Request) {
	month := r.URL.Query().Get("month")
	if month != "" && !validMonth(month) {
		writeErr(w, http.StatusBadRequest, "month must be YYYY-MM")
		return
	}
	res, err := s.analysis.Movers(r.Context(), intParam(r, "region", service.ReferenceRegion), month, min(max(intParam(r, "limit", 10), 1), 100))
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) heatmap(w http.ResponseWriter, r *http.Request) {
	group := intParam(r, "group", -1)
	if group < 0 {
		writeErr(w, http.StatusBadRequest, "group is required")
		return
	}
	res, err := s.analysis.Heatmap(r.Context(), group, intList(r.URL.Query().Get("regions")), min(max(intParam(r, "max", 40), 1), 200))
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) arbitrage(w http.ResponseWriter, r *http.Request) {
	p := service.ArbitrageParams{
		From:         intParam(r, "from", service.ReferenceRegion),
		To:           intParam(r, "to", 0),
		Mode:         r.URL.Query().Get("mode"),
		SalesTaxPct:  floatParam(r, "tax", 3.37),
		BrokerPct:    floatParam(r, "broker", 1.5),
		MinMarginPct: floatParam(r, "min_margin", 10),
		MaxMarginPct: floatParam(r, "max_margin", 500),
		MinProfit:    floatParam(r, "min_profit", 0),
		MaxPrice:     floatParam(r, "max_price", 0),
		Limit:        min(max(intParam(r, "limit", 100), 1), 500),
	}
	if p.To == 0 || p.To == p.From {
		writeErr(w, http.StatusBadRequest, "to must be a region or hub different from from")
		return
	}
	if p.Mode != "list" {
		p.Mode = "instant"
	}
	rows, err := s.analysis.Arbitrage(r.Context(), p)
	if err != nil {
		serverErr(w, err)
		return
	}
	s.fillVolumes(r.Context(), rows)
	if rows == nil {
		rows = []service.ArbitrageRow{}
	}
	// Hub-to-hub routes get cached jump counts so profit per jump can be
	// judged; GET only reads the cache, POST /arbitrage/jumps fills it.
	var jumps map[string]int
	fromHub, ok1 := service.HubByID(p.From)
	toHub, ok2 := service.HubByID(p.To)
	if ok1 && ok2 {
		jumps = s.cachedArbitrageJumps(r.Context(), fromHub.SystemID, toHub.SystemID)
	}
	if wantsCSV(r) {
		out := make([][]string, 0, len(rows))
		for _, a := range rows {
			out = append(out, []string{strconv.Itoa(a.TypeID), a.Name, fmtF(&a.BuyAt), fmtF(&a.SellAt), fmtF(&a.ProfitUnit),
				fmtF(&a.MarginPct), strconv.FormatInt(a.Units, 10), fmtF(&a.Profit), fmtF(a.Volume), fmtF(a.ISKPerM3)})
		}
		if err := writeCSV(w, fmt.Sprintf("arbitrage-%d-%d", p.From, p.To), []string{"type_id", "name", "buy_at", "sell_at",
			"profit_per_unit", "margin_pct", "units", "profit_total", "packaged_m3", "isk_per_m3"}, out); err != nil {
			log.Printf("export arbitrage: %v", err)
		}
		return
	}
	writeJSON(w, 200, map[string]any{"params": p, "rows": rows, "jumps": jumps})
}

func (s *Server) cachedArbitrageJumps(ctx context.Context, fromSystem, toSystem int) map[string]int {
	out := map[string]int{}
	for _, flag := range []string{"secure", "shortest"} {
		key := fmt.Sprintf("route:%d:%d:%s", fromSystem, toSystem, flag)
		if v, err := s.db.GetKV(ctx, key); err == nil && v != "" {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				out[flag] = n
			}
		}
	}
	return out
}

// refreshArbitrageJumps is the explicit action that fetches and caches ESI
// route jump counts for a hub-to-hub pair.
func (s *Server) refreshArbitrageJumps(w http.ResponseWriter, r *http.Request) {
	from, err := strictIntQuery(r, "from", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	to, err := strictIntQuery(r, "to", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	fromHub, ok1 := service.HubByID(from)
	toHub, ok2 := service.HubByID(to)
	if !ok1 || !ok2 || from == to {
		writeErr(w, http.StatusBadRequest, "from and to must be different hubs")
		return
	}
	if s.ing == nil {
		writeErr(w, http.StatusConflict, "ingestion is disabled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	jumps := map[string]int{}
	for _, flag := range []string{"secure", "shortest"} {
		n, err := s.ing.Jumps(ctx, fromHub.SystemID, toHub.SystemID, flag)
		if err != nil {
			if writeContextErr(w, err) {
				return
			}
			continue
		}
		jumps[flag] = n
	}
	if len(jumps) == 0 {
		writeErr(w, http.StatusBadGateway, "could not resolve route jumps")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "jumps": jumps})
}

// ensureDetails fetches missing type details (packaged volume) from ESI in
// the background, waiting briefly so most are ready for this response and
// the rest are cached for the next. At most 40 ids are fetched per call.
func (s *Server) ensureDetails(ids []int) {
	if len(ids) > 40 {
		ids = ids[:40]
	}
	if len(ids) == 0 {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				_, _ = s.ing.EnsureTypeDetails(ctx, id)
			}(id)
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(2500 * time.Millisecond):
	}
}

// fillVolumes adds already-stored packaged volumes (for ISK/m³) to arbitrage
// rows. It is read-only: ESI detail loading only happens through an explicit
// POST action or background job.
func (s *Server) fillVolumes(ctx context.Context, rows []service.ArbitrageRow) {
	var missing []int
	for _, r := range rows {
		if r.Volume == nil {
			missing = append(missing, r.TypeID)
		}
	}
	if len(missing) == 0 {
		return
	}
	types, err := s.db.GetTypes(ctx, missing)
	if err != nil {
		return
	}
	for i := range rows {
		t, ok := types[rows[i].TypeID]
		if rows[i].Volume == nil && ok && t.PackagedVolume != nil && *t.PackagedVolume > 0 {
			v := *t.PackagedVolume
			rows[i].Volume = &v
			iskm3 := rows[i].ProfitUnit / v
			rows[i].ISKPerM3 = &iskm3
		}
	}
}

func (s *Server) edenIndex(w http.ResponseWriter, r *http.Request) {
	months := min(max(intParam(r, "months", 12), 2), 24)
	// ?types= evaluates a caller-supplied basket (e.g. a browser watchlist)
	// instead of the server-wide basket.
	custom := intList(r.URL.Query().Get("types"))
	if len(custom) > maxCustomBasket {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("types may list at most %d type ids", maxCustomBasket))
		return
	}
	key := fmt.Sprintf("index:%d", months)
	if len(custom) > 0 {
		custom = uniqueSorted(custom)
		key = fmt.Sprintf("index:%d:%s", months, joinInts(custom))
	}
	// The index only moves when order books or history are refreshed, so a
	// short cache keeps the dashboard, region pages and region list snappy.
	res, err := s.cached(key, 2*time.Minute, func() (any, error) {
		basket := custom
		if len(basket) == 0 {
			tracked, err := s.db.TrackedTypes(r.Context())
			if err != nil {
				return nil, err
			}
			basket = make([]int, len(tracked))
			for i, t := range tracked {
				basket[i] = t.TypeID
			}
		}
		return s.analysis.EdenIndex(r.Context(), basket, months)
	})
	if err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

const maxCustomBasket = 200

func uniqueSorted(ids []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func joinInts(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}

// appraisal values a pasted item list: POST {"text": "...", "location": id}.
func (s *Server) appraisal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text         string  `json:"text"`
		Location     int     `json:"location"`
		PricePercent float64 `json:"price_percent"`
		RefineYield  float64 `json:"refine_yield"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "body must be {\"text\": \"...\", \"location\": <region or hub station id>}")
		return
	}
	if body.Location <= 0 {
		body.Location = service.ReferenceHub
	}
	opts := service.AppraisalOptions{PricePercent: body.PricePercent, RefineYield: body.RefineYield}
	res, err := s.analysis.AppraiseWithOptions(r.Context(), body.Text, body.Location, opts)
	if err != nil {
		serverErr(w, err)
		return
	}
	// Packaged volumes are loaded lazily; fetch the missing ones so the m³
	// total is meaningful, then re-price (cheap) with the new volumes.
	var missing []int
	for _, it := range res.Items {
		if it.Volume == nil {
			missing = append(missing, it.TypeID)
		}
	}
	if len(missing) > 0 && s.worker != nil {
		s.ensureDetails(missing)
		if again, err := s.analysis.AppraiseWithOptions(r.Context(), body.Text, body.Location, opts); err == nil {
			res = again
		}
	}
	writeJSON(w, 200, res)
}

// ---------------------------------------------------------------------------
// Handlers: tracked types & jobs

func (s *Server) tracked(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.TrackedTypes(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	if list == nil {
		list = []service.TrackedType{}
	}
	writeJSON(w, 200, list)
}

func (s *Server) addTracked(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TypeID int `json:"type_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil || body.TypeID <= 0 {
		writeErr(w, http.StatusBadRequest, "body must be {\"type_id\": <id>}")
		return
	}
	t, err := s.db.GetType(r.Context(), body.TypeID)
	if err != nil {
		serverErr(w, err)
		return
	}
	if t == nil {
		writeErr(w, http.StatusNotFound, "unknown type")
		return
	}
	if err := s.db.TrackType(r.Context(), body.TypeID, "user"); err != nil {
		serverErr(w, err)
		return
	}
	s.invalidate("index:")
	pending := s.enqueueType(r.Context(), body.TypeID, nil)
	writeJSON(w, 200, map[string]any{"ok": true, "history_pending": pending})
}

func (s *Server) removeTracked(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.db.UntrackType(r.Context(), id); err != nil {
		serverErr(w, err)
		return
	}
	s.invalidate("index:")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) runJob(w http.ResponseWriter, r *http.Request) {
	if s.worker == nil {
		writeErr(w, http.StatusConflict, "ingestion is disabled")
		return
	}
	if err := s.worker.Trigger(r.PathValue("name")); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true})
}

// ---------------------------------------------------------------------------
// Handlers: price alerts

func (s *Server) alerts(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListAlerts(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	if list == nil {
		list = []service.Alert{}
	}
	writeJSON(w, 200, list)
}

func (s *Server) createAlert(w http.ResponseWriter, r *http.Request) {
	var a service.Alert
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&a); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if _, ok := service.AlertMetrics[a.Metric]; !ok {
		writeErr(w, http.StatusBadRequest, "metric must be sell_p5, sell_min or buy_max")
		return
	}
	if a.Op != "below" && a.Op != "above" {
		writeErr(w, http.StatusBadRequest, "op must be below or above")
		return
	}
	if math.IsNaN(a.Threshold) || math.IsInf(a.Threshold, 0) || a.Threshold <= 0 || a.TypeID <= 0 || a.LocationID <= 0 {
		writeErr(w, http.StatusBadRequest, "type_id, location_id and a positive threshold are required")
		return
	}
	a.Note = service.TruncateUTF8(a.Note, 200)
	t, err := s.db.GetType(r.Context(), a.TypeID)
	if err != nil {
		serverErr(w, err)
		return
	}
	if t == nil {
		writeErr(w, http.StatusNotFound, "unknown type")
		return
	}
	id, err := s.db.CreateAlert(r.Context(), a)
	if err != nil {
		serverErr(w, err)
		return
	}
	// Evaluate immediately so the UI shows the current value.
	// Evaluate now so the UI shows the current value. Alerts this flips to
	// triggered must still be delivered, or the webhook would never see them.
	if fired, err := s.db.EvaluateAlerts(r.Context()); err != nil {
		log.Printf("evaluate alerts: %v", err)
	} else if len(fired) > 0 && s.worker != nil {
		go s.worker.NotifyAlerts(context.Background(), fired, func(err error) { log.Printf("alert webhook: %v", err) })
	}
	writeJSON(w, 200, map[string]any{"ok": true, "id": id})
}

func (s *Server) deleteAlert(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteAlert(r.Context(), int64(id)); err != nil {
		serverErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
