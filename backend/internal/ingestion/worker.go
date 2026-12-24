package ingestion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"eden-index/internal/service"
)

// Job names.
const (
	JobStatic        = "static"
	JobSnapshots     = "snapshots"
	JobHistory       = "history"
	JobPrices        = "prices"
	JobRollup        = "rollup"
	JobContracts     = "contracts"
	JobSweep         = "sweep"
	JobCrossmarket   = "crossmarket"
	JobPrediction    = "prediction"
	JobZkill         = "zkill"
	JobIndustry      = "industry"
	JobSDE           = "sde"
	JobCombat        = "combat"
	JobCombatArchive = "combat-archive"
)

// JobInfo describes a scheduled job for the status API.
type JobInfo struct {
	Name     string    `json:"name"`
	Interval string    `json:"interval"`
	Running  bool      `json:"running"`
	Progress string    `json:"progress,omitempty"`
	Items    int       `json:"items"`
	Errors   int       `json:"errors"`
	NextRun  time.Time `json:"next_run"`
}

type job struct {
	name     string
	interval time.Duration
	run      func(ctx context.Context, rep JobReporter) error
	trigger  chan struct{}

	mu       sync.Mutex
	running  bool
	progress string
	items    int
	errs     int
	nextRun  time.Time
}

// Worker orchestrates scheduled ingestion jobs and the on-demand history queue.
type Worker struct {
	Ingestor *Ingestor
	DB       *service.Database
	History  *HistoryQueue

	stores         *service.Stores
	snapshotRetain int
	alertWebhook   string
	zkill          *ZkillClient
	zkillLimit     int
	jobs           map[string]*job
	order          []string
	staticReady    chan struct{}
	staticOnce     sync.Once

	started  atomic.Bool
	lifeMu   sync.Mutex
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	dbMu     sync.RWMutex
	dbClosed bool
	activeMu sync.Mutex
	active   map[int64]bool
}

var errWorkerStopped = errors.New("worker stopped")

// Options configures job intervals.
type Options struct {
	StaticInterval   time.Duration
	SnapshotInterval time.Duration
	HistoryInterval  time.Duration
	SnapshotRetain   int
	HistoryWorkers   int
	AlertWebhook     string // optional Discord/Slack-compatible webhook URL

	ContractInterval time.Duration // 0 disables the public contract scanner
	Contracts        ContractOptions

	HistorySweep int          // top N items per region for market-wide trade totals (0 = off)
	MER          *MERImporter // nil disables the Monthly Economic Report importer

	Zkill      *ZkillClient // nil disables external Zkillboard enrichment
	ZkillLimit int          // systems refreshed per Zkillboard run (0 = off)

	SDE              *SDEImporter // nil disables static-data recipe import
	IndustryRegions  []int
	IndustryProfiles []string

	Combat                *CombatImporter       // nil disables the scheduled combat import/rollup job
	CombatInterval        time.Duration         // 0 disables the combat job
	CombatArchive         *ZkillArchiveImporter // nil disables the daily zKillboard archive job
	CombatArchiveInterval time.Duration         // 0 disables the archive job
}

func NewWorker(ing *Ingestor, db *service.Database, opt Options) *Worker {
	return NewWorkerWithStores(ing, service.SingleStore(db), opt)
}

func NewWorkerWithStores(ing *Ingestor, stores *service.Stores, opt Options) *Worker {
	if stores == nil {
		if ing != nil {
			stores = ing.storeSet()
		}
		if stores == nil {
			stores = &service.Stores{}
		}
	}
	if ing != nil {
		ing.Stores = stores
		ing.DB = stores.Market
	}
	db := stores.Market
	if db == nil && ing != nil {
		db = ing.DB
	}
	w := &Worker{
		Ingestor:       ing,
		DB:             db,
		stores:         stores,
		snapshotRetain: opt.SnapshotRetain,
		alertWebhook:   opt.AlertWebhook,
		zkill:          opt.Zkill,
		zkillLimit:     opt.ZkillLimit,
		jobs:           map[string]*job{},
		staticReady:    make(chan struct{}),
		active:         map[int64]bool{},
	}
	w.History = newHistoryQueue(ing, max(opt.HistoryWorkers, 1))
	w.add(JobStatic, opt.StaticInterval, ing.RunStatic)
	w.add(JobSnapshots, opt.SnapshotInterval, func(ctx context.Context, rep JobReporter) error {
		if err := ing.RunSnapshots(ctx, rep, w.snapshotRetain); err != nil {
			return err
		}
		w.CheckAlerts(ctx, rep)
		// The sweep picks items from the fresh order books; it skips histories
		// that are already current, so running it after every refresh is cheap.
		if sj, ok := w.jobs[JobSweep]; ok {
			if w.started.Load() {
				_ = w.Trigger(JobSweep)
			} else {
				// CLI RunOnce has no scheduler loop to consume the trigger; run
				// the follow-up inline so it is not silently dropped.
				_ = w.execute(ctx, sj)
			}
		}
		return nil
	})
	w.add(JobHistory, opt.HistoryInterval, w.runTrackedHistory)
	w.add(JobPrices, 24*time.Hour, func(ctx context.Context, rep JobReporter) error { return ing.RefreshPrices(ctx) })
	w.add(JobRollup, 6*time.Hour, w.runRollupJob)
	if opt.HistorySweep > 0 {
		n := opt.HistorySweep
		w.add(JobSweep, 24*time.Hour, func(ctx context.Context, rep JobReporter) error { return w.runSweep(ctx, rep, n) })
	}
	if opt.MER != nil {
		w.add(JobMER, 12*time.Hour, opt.MER.Run)
	}
	if opt.ContractInterval > 0 {
		copt := opt.Contracts
		w.add(JobContracts, opt.ContractInterval, func(ctx context.Context, rep JobReporter) error {
			return w.runContracts(ctx, rep, copt)
		})
	}
	// Analysis passes are pure DB reads over data the other jobs already
	// collected. They run on a slower cadence than the snapshots they read.
	w.add(JobCrossmarket, 6*time.Hour, w.runCrossMarketJob)
	w.add(JobPrediction, 6*time.Hour, w.runPredictionJob)
	w.add(JobVulnerability, 24*time.Hour, w.runVulnerabilityJob)
	if opt.Zkill != nil && opt.ZkillLimit > 0 {
		w.add(JobZkill, 24*time.Hour, w.runZkillJob)
	}
	if opt.SDE != nil {
		w.add(JobSDE, 7*24*time.Hour, opt.SDE.Run)
	}
	if opt.Combat != nil && opt.CombatInterval > 0 {
		w.add(JobCombat, opt.CombatInterval, opt.Combat.RunScheduled)
	}
	if opt.CombatArchive != nil && opt.CombatArchiveInterval > 0 {
		w.add(JobCombatArchive, opt.CombatArchiveInterval, opt.CombatArchive.Run)
	}
	regions, profiles := opt.IndustryRegions, opt.IndustryProfiles
	w.add(JobIndustry, 24*time.Hour, func(ctx context.Context, rep JobReporter) error {
		if err := w.Ingestor.RunIndustryIndices(ctx, rep); err != nil {
			rep.Error("industry indices", err)
		}
		return w.Ingestor.RunIndustryRankings(ctx, rep, regions, profiles)
	})
	return w
}

// runContracts scans public contracts, queues The Forge history for the items
// on them (it drives time to liquidate) and posts new big opportunities.
func (w *Worker) runContracts(ctx context.Context, rep JobReporter, opt ContractOptions) error {
	res, err := w.Ingestor.RunContracts(ctx, rep, opt)
	if err != nil {
		return err
	}
	queued := 0
	if len(res.HistoryTypes) > 0 {
		queued, err = w.History.EnqueueRegionTypes(ctx, TheForge, res.HistoryTypes)
		if err != nil {
			rep.Error("queue contract item history", err)
		}
	}
	if opt.AlertProfit > 0 {
		w.alertContracts(ctx, rep, opt.AlertProfit)
	}
	rep.Progress(fmt.Sprintf("%d contracts active (%d new), %d item lists fetched, %d valued, %d courier routes, %d history fetches queued",
		res.Seen, res.New, res.ItemFetches, res.Valued, res.Routes, queued))
	return nil
}

func (w *Worker) storeSet() *service.Stores {
	if w == nil {
		return nil
	}
	if w.stores != nil {
		return w.stores
	}
	if w.DB == nil {
		return nil
	}
	return service.SingleStore(w.DB)
}

// alertContracts posts new low-risk contract opportunities above minProfit to
// the webhook, once per contract.
func (w *Worker) alertContracts(ctx context.Context, rep JobReporter, minProfit float64) {
	stores := w.storeSet()
	if stores == nil || stores.Contracts == nil {
		rep.Error("contract alerts", errors.New("contracts database is not configured"))
		return
	}
	an := service.NewAnalysisWithStores(stores)
	opps, _, err := an.ContractOpportunities(ctx, service.OpportunityFilter{ContractParams: service.DefaultContractParams(),
		Types: []string{"item_exchange", "auction"}, MinProfit: minProfit, MaxRisk: 40, MaxMargin: 300, Sort: "profit", Limit: 50})
	if err != nil {
		rep.Error("contract alerts", err)
		return
	}
	done, err := stores.Contracts.AlertedContracts(ctx)
	if err != nil {
		rep.Error("contract alerts", err)
		return
	}
	var sent []int64
	for _, o := range opps {
		if done[o.ContractID] {
			continue
		}
		name := o.TopTypeName
		if o.Title != "" {
			name = o.Title
		}
		msg := fmt.Sprintf("Eden Index contract: %s in %s, cost %.0f ISK, est. net profit %.0f ISK (%.1f%%), risk %.0f/100 - contract %d",
			name, o.RegionName, o.Cost, *o.NetProfit, valueOrZero(o.MarginPct), o.Risk, o.ContractID)
		log.Printf("[alert] %s", msg)
		if w.alertWebhook != "" {
			if err := postWebhook(ctx, w.alertWebhook, msg); err != nil {
				rep.Error("contract alert webhook", err)
				continue
			}
		}
		sent = append(sent, o.ContractID)
	}
	if err := stores.Contracts.MarkContractsAlerted(ctx, sent); err != nil {
		rep.Error("contract alerts", err)
	}
}

func valueOrZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func (w *Worker) add(name string, interval time.Duration, fn func(context.Context, JobReporter) error) {
	w.jobs[name] = &job{name: name, interval: interval, run: fn, trigger: make(chan struct{}, 1)}
	w.order = append(w.order, name)
}

// Start launches the job loops. The static job runs first (if stale) and the
// others wait for static data to exist.
func (w *Worker) Start(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	w.lifeMu.Lock()
	w.cancel = cancel
	w.lifeMu.Unlock()
	w.started.Store(true)

	if err := w.Ingestor.SeedTracked(runCtx); err != nil {
		log.Printf("seed tracked types: %v", err)
	}
	w.History.start(runCtx, &w.wg)

	_, lastOK, err := w.DB.LastRuns(runCtx)
	if err != nil {
		log.Printf("read last runs: %v", err)
	}
	_, staticDone := lastOK[JobStatic]
	if staticDone {
		w.markStaticReady()
	}
	for _, name := range w.order {
		j := w.jobs[name]
		// First run: immediately if never succeeded, else when the interval elapses.
		delay := time.Duration(0)
		if r, ok := lastOK[name]; ok {
			if t, err := time.Parse(time.RFC3339, r.FinishedAt); err == nil {
				delay = time.Until(t.Add(j.interval))
				if delay < 0 {
					delay = 0
				}
			}
		}
		if name == JobStatic && !staticDone {
			delay = 0
		}
		w.wg.Add(1)
		go func(j *job, delay time.Duration) {
			defer w.wg.Done()
			w.loop(runCtx, j, delay)
		}(j, delay)
	}
}

// Shutdown stops scheduling and fetching, waits up to the context deadline for
// in-flight work to drain, then blocks all further worker writes and marks any
// still-running job runs aborted. Callers should close the database only after
// Shutdown has returned.
func (w *Worker) Shutdown(ctx context.Context) error {
	w.lifeMu.Lock()
	cancel := w.cancel
	w.lifeMu.Unlock()
	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	var err error
	select {
	case <-done:
	case <-ctx.Done():
		select {
		case <-done:
		default:
			err = ctx.Err()
		}
	}
	// Serialize with in-flight database writes, then stop new ones. Any job
	// still running after the bounded wait is marked aborted while the DB is
	// still open; later writes from its goroutine are dropped by dbWrite.
	w.dbMu.Lock()
	w.dbClosed = true
	ids := w.activeRunIDs()
	if len(ids) > 0 {
		abortCtx, cancelAbort := context.WithTimeout(context.Background(), 5*time.Second)
		if aerr := w.DB.AbortRuns(abortCtx, ids, "interrupted by shutdown"); aerr != nil && err == nil {
			err = aerr
		}
		cancelAbort()
	}
	w.dbMu.Unlock()
	return err
}

func (w *Worker) dbWrite(fn func() error) error {
	w.dbMu.RLock()
	defer w.dbMu.RUnlock()
	if w.dbClosed {
		return errWorkerStopped
	}
	return fn()
}

func (w *Worker) trackRun(id int64) {
	w.activeMu.Lock()
	if w.active == nil {
		w.active = map[int64]bool{}
	}
	w.active[id] = true
	w.activeMu.Unlock()
}

func (w *Worker) untrackRun(id int64) {
	w.activeMu.Lock()
	delete(w.active, id)
	w.activeMu.Unlock()
}

func (w *Worker) activeRunIDs() []int64 {
	w.activeMu.Lock()
	defer w.activeMu.Unlock()
	ids := make([]int64, 0, len(w.active))
	for id := range w.active {
		ids = append(ids, id)
	}
	return ids
}

func (w *Worker) markStaticReady() {
	w.staticOnce.Do(func() { close(w.staticReady) })
}

func (w *Worker) loop(ctx context.Context, j *job, firstDelay time.Duration) {
	if j.name != JobStatic {
		select {
		case <-w.staticReady:
		case <-ctx.Done():
			return
		}
	}
	timer := time.NewTimer(firstDelay)
	defer timer.Stop()
	j.mu.Lock()
	j.nextRun = time.Now().Add(firstDelay)
	j.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-j.trigger:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		next := j.interval
		if status := w.execute(ctx, j); status == "failed" && next > 5*time.Minute {
			next = 5 * time.Minute // retry failed jobs sooner
		}
		timer.Reset(next)
		j.mu.Lock()
		j.nextRun = time.Now().Add(next)
		j.mu.Unlock()
	}
}

// Trigger requests an immediate run of a job.
func (w *Worker) Trigger(name string) error {
	j, ok := w.jobs[name]
	if !ok {
		return fmt.Errorf("unknown job %q", name)
	}
	select {
	case j.trigger <- struct{}{}:
	default:
	}
	return nil
}

// Jobs returns live job state.
func (w *Worker) Jobs() []JobInfo {
	out := make([]JobInfo, 0, len(w.order))
	for _, name := range w.order {
		j := w.jobs[name]
		j.mu.Lock()
		out = append(out, JobInfo{Name: j.name, Interval: j.interval.String(), Running: j.running, Progress: j.progress,
			Items: j.items, Errors: j.errs, NextRun: j.nextRun})
		j.mu.Unlock()
	}
	return out
}

// reporter implements JobReporter for one run.
type reporter struct {
	w      *Worker
	j      *job
	runID  int64
	items  atomic.Int64
	errs   atomic.Int64
	logged atomic.Int64
}

func (r *reporter) Progress(msg string) {
	r.j.mu.Lock()
	r.j.progress = msg
	r.j.items = int(r.items.Load())
	r.j.errs = int(r.errs.Load())
	r.j.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.w.dbWrite(func() error {
		return r.w.DB.UpdateRunProgress(ctx, r.runID, int(r.items.Load()), int(r.errs.Load()), msg)
	})
}

func (r *reporter) AddItems(n int) {
	v := r.items.Add(int64(n))
	r.j.mu.Lock()
	r.j.items = int(v)
	r.j.mu.Unlock()
}

func (r *reporter) Error(ctxStr string, err error) {
	n := r.errs.Add(1)
	r.j.mu.Lock()
	r.j.errs = int(n)
	r.j.mu.Unlock()
	// Cap stored errors per run so an ESI outage doesn't flood the table.
	if r.logged.Add(1) <= 50 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = r.w.dbWrite(func() error {
			return r.w.DB.AddError(ctx, r.runID, r.j.name, ctxStr, trimMsg(err.Error()))
		})
		cancel()
	}
	log.Printf("[%s] %s: %v", r.j.name, ctxStr, err)
}

func (w *Worker) execute(ctx context.Context, j *job) string {
	j.mu.Lock()
	if j.running {
		j.mu.Unlock()
		return "skipped"
	}
	j.running, j.progress, j.items, j.errs = true, "starting", 0, 0
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.running = false
		j.mu.Unlock()
	}()
	if ctx.Err() != nil {
		return "aborted"
	}

	var runID int64
	if err := w.dbWrite(func() error {
		id, err := w.DB.StartRun(ctx, j.name)
		if err == nil {
			runID = id
			w.trackRun(id)
		}
		return err
	}); err != nil {
		if errors.Is(err, errWorkerStopped) {
			return "aborted"
		}
		log.Printf("[%s] cannot record run: %v", j.name, err)
		return "failed"
	}
	defer w.untrackRun(runID)
	rep := &reporter{w: w, j: j, runID: runID}
	start := time.Now()
	log.Printf("[%s] started", j.name)
	err := j.run(ctx, rep)
	status, msg := "ok", fmt.Sprintf("completed in %s", time.Since(start).Round(time.Second))
	if ctx.Err() != nil {
		status = "aborted"
		msg = "interrupted by shutdown"
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			msg = trimMsg(err.Error())
		}
	} else if err != nil {
		status, msg = "failed", trimMsg(err.Error())
		rep.Error("job", err)
	} else if rep.errs.Load() > 0 {
		status = "partial"
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = w.dbWrite(func() error {
		return w.DB.FinishRun(writeCtx, runID, status, int(rep.items.Load()), int(rep.errs.Load()), msg)
	})
	_ = w.dbWrite(func() error { return w.DB.PruneErrors(writeCtx, 2000) })
	cancel()
	log.Printf("[%s] %s: %s (%d items, %d errors)", j.name, status, msg, rep.items.Load(), rep.errs.Load())
	if j.name == JobStatic && status != "failed" && status != "aborted" {
		w.markStaticReady()
	}
	j.mu.Lock()
	j.progress = msg
	j.mu.Unlock()
	return status
}

// runTrackedHistory refreshes history of every tracked type in every region
// where it trades, skipping pairs that are already fresh.
func (w *Worker) runTrackedHistory(ctx context.Context, rep JobReporter) error {
	tracked, err := w.DB.TrackedTypes(ctx)
	if err != nil {
		return err
	}
	boundary := HistoryBoundary(time.Now())
	type pair struct{ region, typ int }
	var pairs []pair
	for _, t := range tracked {
		regions, err := w.Ingestor.MarketRegionsForType(ctx, t.TypeID)
		if err != nil {
			return err
		}
		fetched, err := w.DB.HistoryFetchedAt(ctx, t.TypeID)
		if err != nil {
			return err
		}
		for _, r := range regions {
			if at, ok := fetched[r]; ok && at.After(boundary) {
				continue
			}
			pairs = append(pairs, pair{r, t.TypeID})
		}
	}
	rep.Progress(fmt.Sprintf("%d region/type pairs to refresh for %d tracked types", len(pairs), len(tracked)))
	var done atomic.Int64
	forEach(ctx, pairs, 8, func(ctx context.Context, p pair) {
		if _, err := w.Ingestor.FetchHistory(ctx, p.region, p.typ); err != nil {
			rep.Error(fmt.Sprintf("history region %d type %d", p.region, p.typ), err)
			return
		}
		rep.AddItems(1)
		if n := done.Add(1); n%50 == 0 {
			rep.Progress(fmt.Sprintf("%d/%d pairs", n, len(pairs)))
		}
	})
	return ctx.Err()
}

// runSweep keeps daily history for the n most-ordered items of every region
// with a market, so regional ISK / volume traded totals cover the bulk of
// each market rather than just the watchlist basket.
func (w *Worker) runSweep(ctx context.Context, rep JobReporter, n int) error {
	regions, err := w.DB.ListRegions(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(regions, func(r service.Region) bool { return r.ActiveOrders > 0 }) {
		rep.Progress("waiting for the first order-book snapshot")
		return nil
	}
	boundary := HistoryBoundary(time.Now())
	type pair struct{ region, typ int }
	var pairs []pair
	for _, r := range regions {
		if r.ActiveOrders == 0 {
			continue
		}
		types, err := w.DB.TopOrderedTypes(ctx, r.RegionID, n)
		if err != nil {
			return err
		}
		fetched, err := w.DB.HistoryFetchedAtRegion(ctx, r.RegionID, types)
		if err != nil {
			return err
		}
		for _, t := range types {
			if at, ok := fetched[t]; ok && at.After(boundary) {
				continue
			}
			pairs = append(pairs, pair{r.RegionID, t})
		}
	}
	rep.Progress(fmt.Sprintf("%d region/item histories to refresh (top %d items per region)", len(pairs), n))
	var done atomic.Int64
	forEach(ctx, pairs, 6, func(ctx context.Context, p pair) {
		if _, err := w.Ingestor.FetchHistory(ctx, p.region, p.typ); err != nil {
			rep.Error(fmt.Sprintf("history region %d type %d", p.region, p.typ), err)
			return
		}
		rep.AddItems(1)
		if n := done.Add(1); n%200 == 0 {
			rep.Progress(fmt.Sprintf("%d/%d histories", n, len(pairs)))
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Packaged volumes (for m³ traded) are loaded once per item.
	ids, err := w.DB.TypesNeedingDetails(ctx, 3000)
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		rep.Progress(fmt.Sprintf("loading packaged volumes for %d items", len(ids)))
		forEach(ctx, ids, 6, func(ctx context.Context, id int) {
			if _, err := w.Ingestor.EnsureTypeDetails(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
				rep.Error(fmt.Sprintf("type %d details", id), err)
			}
		})
	}
	rep.Progress(fmt.Sprintf("%d histories refreshed, %d item volumes loaded", len(pairs), len(ids)))
	return ctx.Err()
}

// ---------------------------------------------------------------------------
// HistoryQueue: on-demand history fetches requested by API users (e.g. opening
// an item page). Requests are de-duplicated and stale-checked.

type histKey struct{ region, typ int }

type HistoryQueue struct {
	ing     *Ingestor
	workers int

	mu      sync.Mutex
	running int
	queue   []histKey
	pending map[histKey]bool
	byType  map[int]int // pending count per type
	idle    chan struct{}
	notify  chan struct{}
	done    atomic.Int64
	failed  atomic.Int64
}

const maxHistoryQueue = 20000

func newHistoryQueue(ing *Ingestor, workers int) *HistoryQueue {
	return &HistoryQueue{ing: ing, workers: workers, pending: map[histKey]bool{}, byType: map[int]int{}, notify: make(chan struct{}, 1)}
}

// start launches the queue workers and reports whether it started them. The
// workers exit when ctx is cancelled, after which start may be called again.
func (q *HistoryQueue) start(ctx context.Context, wg *sync.WaitGroup) bool {
	q.mu.Lock()
	if q.running > 0 {
		q.mu.Unlock()
		return false
	}
	n := max(q.workers, 1)
	q.running = n
	q.mu.Unlock()
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				q.mu.Lock()
				q.running--
				q.mu.Unlock()
			}()
			q.run(ctx)
		}()
	}
	return true
}

// WaitIdle blocks until the queue has no pending or in-flight fetches.
func (q *HistoryQueue) WaitIdle(ctx context.Context) error {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.mu.Unlock()
			return nil
		}
		if q.idle == nil {
			q.idle = make(chan struct{})
		}
		ch := q.idle
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

func (q *HistoryQueue) run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		q.mu.Lock()
		if len(q.queue) == 0 {
			q.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-q.notify:
			}
			continue
		}
		k := q.queue[0]
		q.queue = q.queue[1:]
		if len(q.queue) > 0 {
			select { // wake another worker
			case q.notify <- struct{}{}:
			default:
			}
		}
		q.mu.Unlock()

		_, err := q.ing.FetchHistory(ctx, k.region, k.typ)
		if err != nil {
			q.failed.Add(1)
			log.Printf("[history-queue] region %d type %d: %v", k.region, k.typ, err)
		} else {
			q.done.Add(1)
		}
		q.mu.Lock()
		delete(q.pending, k)
		q.byType[k.typ]--
		if q.byType[k.typ] <= 0 {
			delete(q.byType, k.typ)
		}
		if len(q.pending) == 0 && q.idle != nil {
			close(q.idle)
			q.idle = nil
		}
		q.mu.Unlock()
	}
}

// EnqueueType queues history for a type in the given regions (or every region
// where it trades if regions is empty), skipping fresh pairs. front puts the
// work ahead of earlier requests. Returns the number of pending fetches.
func (q *HistoryQueue) EnqueueType(ctx context.Context, typeID int, regions []int, front bool) (int, error) {
	if len(regions) == 0 {
		var err error
		regions, err = q.ing.MarketRegionsForType(ctx, typeID)
		if err != nil {
			return 0, err
		}
	}
	fetched, err := q.ing.DB.HistoryFetchedAt(ctx, typeID)
	if err != nil {
		return 0, err
	}
	boundary := HistoryBoundary(time.Now())
	var keys []histKey
	for _, r := range regions {
		if at, ok := fetched[r]; ok && at.After(boundary) {
			continue
		}
		keys = append(keys, histKey{r, typeID})
	}
	q.push(keys, front)
	return q.PendingForType(typeID), nil
}

// EnqueueRegionTypes queues history for many types within one region.
func (q *HistoryQueue) EnqueueRegionTypes(ctx context.Context, regionID int, typeIDs []int) (int, error) {
	fetched, err := q.ing.DB.HistoryFetchedAtRegion(ctx, regionID, typeIDs)
	if err != nil {
		return 0, err
	}
	boundary := HistoryBoundary(time.Now())
	var keys []histKey
	for _, t := range typeIDs {
		if at, ok := fetched[t]; ok && at.After(boundary) {
			continue
		}
		keys = append(keys, histKey{regionID, t})
	}
	q.push(keys, false)
	return len(keys), nil
}

func (q *HistoryQueue) push(keys []histKey, front bool) {
	q.mu.Lock()
	var fresh []histKey
	for _, k := range keys {
		if q.pending[k] {
			continue
		}
		// On-demand requests come from public page views; cap the backlog so a
		// crawler walking every item can't queue unbounded ESI work.
		if len(q.pending) >= maxHistoryQueue {
			break
		}
		q.pending[k] = true
		q.byType[k.typ]++
		fresh = append(fresh, k)
	}
	if front {
		q.queue = append(fresh, q.queue...)
	} else {
		q.queue = append(q.queue, fresh...)
	}
	q.mu.Unlock()
	if len(fresh) > 0 {
		select {
		case q.notify <- struct{}{}:
		default:
		}
	}
}

func (q *HistoryQueue) PendingForType(typeID int) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.byType[typeID]
}

// QueueStats summarises the on-demand queue.
type QueueStats struct {
	Pending int   `json:"pending"`
	Done    int64 `json:"done"`
	Failed  int64 `json:"failed"`
}

func (q *HistoryQueue) Stats() QueueStats {
	q.mu.Lock()
	defer q.mu.Unlock()
	return QueueStats{Pending: len(q.pending), Done: q.done.Load(), Failed: q.failed.Load()}
}

// RunOnce executes a single job synchronously (CLI usage). It starts a
// temporary on-demand history queue, waits for work enqueued by the job to
// drain, and stops the queue before returning so no goroutines are leaked.
func (w *Worker) RunOnce(ctx context.Context, name string) error {
	j, ok := w.jobs[name]
	if !ok {
		return fmt.Errorf("unknown job %q", name)
	}
	if err := w.Ingestor.SeedTracked(ctx); err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	var qwg sync.WaitGroup
	queueStarted := w.History.start(runCtx, &qwg)
	defer func() {
		cancel()
		if queueStarted {
			qwg.Wait()
		}
	}()

	status := w.execute(runCtx, j)
	drainErr := w.History.WaitIdle(ctx)
	if status == "failed" || status == "aborted" {
		return fmt.Errorf("job %s", status)
	}
	if drainErr != nil {
		return drainErr
	}
	return nil
}

// runRollupJob rolls up the rolling current/previous months and reconciles any
// older months with daily data but no monthly rollup (e.g. after a missed run
// or downtime). Pruning also rolls up months about to be deleted.
func (w *Worker) runRollupJob(ctx context.Context, rep JobReporter) error {
	now := time.Now().UTC()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	months := []string{first.Format("2006-01"), first.AddDate(0, -1, 0).Format("2006-01")}
	n, err := w.DB.RollupSnapshots(ctx, months)
	if err != nil {
		return err
	}
	rep.AddItems(int(n))
	missing, err := w.DB.MissingRollupMonths(ctx)
	if err != nil {
		return err
	}
	backfilled := 0
	if len(missing) > 0 {
		nb, err := w.DB.BackfillRollups(ctx)
		if err != nil {
			return err
		}
		backfilled = len(missing)
		rep.AddItems(int(nb))
		rep.Progress(fmt.Sprintf("rolled up %d rows; backfilled %d missing month rollups (%s)",
			n, backfilled, strings.Join(missing, ", ")))
	} else {
		rep.Progress(fmt.Sprintf("rolled up %d rows; 0 missing month rollups", n))
	}
	return nil
}

// CheckAlerts evaluates price alerts and posts newly fired ones to the
// configured webhook (Discord "content" / Slack "text" compatible payload).
func (w *Worker) CheckAlerts(ctx context.Context, rep JobReporter) {
	fired, err := w.DB.EvaluateAlerts(ctx)
	if err != nil {
		rep.Error("alerts", err)
		return
	}
	w.NotifyAlerts(ctx, fired, func(err error) { rep.Error("alert webhook", err) })
}

// NotifyAlerts logs fired alerts and posts them to the webhook, if configured.
func (w *Worker) NotifyAlerts(ctx context.Context, fired []service.Alert, onErr func(error)) {
	for _, a := range fired {
		msg := FormatAlert(a)
		log.Printf("[alert] %s", msg)
		if w.alertWebhook == "" {
			continue
		}
		if err := postWebhook(ctx, w.alertWebhook, msg); err != nil {
			onErr(err)
		}
	}
}

// FormatAlert renders a human-readable alert message.
func FormatAlert(a service.Alert) string {
	loc := fmt.Sprintf("location %d", a.LocationID)
	if h, ok := service.HubByID(a.LocationID); ok {
		loc = h.Short
	}
	v := 0.0
	if a.LastValue != nil {
		v = *a.LastValue
	}
	return fmt.Sprintf("Eden Index alert: %s %s in %s is %.2f ISK (%s %.2f)%s",
		a.TypeName, a.Metric, loc, v, a.Op, a.Threshold, noteSuffix(a.Note))
}

func noteSuffix(n string) string {
	if n == "" {
		return ""
	}
	return " - " + n
}

func postWebhook(ctx context.Context, url, msg string) error {
	body, _ := json.Marshal(map[string]string{"content": msg, "text": msg})
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("webhook returned %d", res.StatusCode)
	}
	return nil
}
