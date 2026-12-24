package ingestion

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"eden-index/internal/service"
	"eden-index/internal/textutil"
)

// Ingestor implements the data collection jobs against ESI.
type Ingestor struct {
	ESI    *ESIClient
	DB     *service.Database
	Stores *service.Stores
}

func NewIngestor(esi *ESIClient, db *service.Database) *Ingestor {
	return &Ingestor{ESI: esi, DB: db, Stores: service.SingleStore(db)}
}

func NewIngestorWithStores(esi *ESIClient, stores *service.Stores) *Ingestor {
	ing := &Ingestor{ESI: esi}
	if stores != nil {
		ing.Stores = stores
		ing.DB = stores.Market
	}
	return ing
}

// storeSet returns the configured domain stores, deriving a single-store set
// from DB for callers that constructed an Ingestor directly.
func (i *Ingestor) storeSet() *service.Stores {
	if i == nil {
		return nil
	}
	if i.Stores != nil {
		return i.Stores
	}
	if i.DB == nil {
		return nil
	}
	return service.SingleStore(i.DB)
}

func (i *Ingestor) contractsDB() *service.Database {
	if s := i.storeSet(); s != nil && s.Contracts != nil {
		return s.Contracts
	}
	if i != nil {
		return i.DB
	}
	return nil
}

func (i *Ingestor) industryDB() *service.Database {
	if s := i.storeSet(); s != nil && s.Industry != nil {
		return s.Industry
	}
	if i != nil {
		return i.DB
	}
	return nil
}

// DefaultTrackedTypes are seeded on first start so the dashboards have
// month-over-month history immediately: minerals, PLEX & injectors, popular
// hulls, fuel, and common modules/drones.
var DefaultTrackedTypes = []int{
	34, 35, 36, 37, 38, 39, 40, 11399, // minerals
	44992, 40520, 40519, // PLEX (global market), Large Skill Injector, Skill Extractor
	587, 32880, 16240, 24698, 638, 645, 17478, 22544, 28606, 17715, 12005, // ships
	17888, 16274, 17887, 17889, 16273, 16272, 16275, // ice products
	4051, 4246, 4247, 4312, // fuel blocks
	28668, 33475, 2048, 3244, 2456, 2185, 12058, 1319, 11578, 4405, // modules, drones, misc
}

// Reference region used for "vs Jita" comparisons.
const TheForge = 10000002

// Region IDs that are unreachable (Jove regions) and never have markets.
var joveRegions = map[int]bool{10000004: true, 10000017: true, 10000019: true}

var empireRegions = map[string]bool{
	"Aridia": true, "Black Rise": true, "Derelik": true, "Devoid": true, "Domain": true, "Essence": true,
	"Everyshore": true, "Genesis": true, "Heimatar": true, "Kador": true, "Khanid": true, "Kor-Azor": true,
	"Lonetrek": true, "Metropolis": true, "Molden Heath": true, "Placid": true, "Sinq Laison": true,
	"Solitude": true, "Tash-Murkon": true, "The Bleak Lands": true, "The Citadel": true, "The Forge": true,
	"Verge Vendor": true,
	"Exordium":     true, // starter region for new pilots (high-sec)
}

var npcNullRegions = map[string]bool{
	"Curse": true, "Great Wildlands": true, "Outer Ring": true, "Stain": true, "Syndicate": true, "Venal": true,
}

// ClassifyRegion labels a region with its broad space type.
func ClassifyRegion(id int, name string) string {
	switch {
	case id == service.PlexRegion:
		return "Global"
	case id == 10000070:
		return "Pochven"
	case id == 10001000:
		return "Zarzakh"
	case id >= 11000000 && id < 12000000:
		return "Wormhole"
	case empireRegions[name]:
		return "Empire"
	case npcNullRegions[name]:
		return "NPC Null"
	default:
		return "Sov Null"
	}
}

// ReclassifyRegions re-applies ClassifyRegion to stored regions, so fixes to
// the classification take effect at startup instead of at the next weekly
// static-data refresh.
func (i *Ingestor) ReclassifyRegions(ctx context.Context) error {
	regions, err := i.DB.ListRegions(ctx)
	if err != nil {
		return err
	}
	for _, r := range regions {
		if cls := ClassifyRegion(r.RegionID, r.Name); cls != r.SpaceClass {
			if err := i.DB.SetRegionClass(ctx, r.RegionID, cls); err != nil {
				return err
			}
		}
	}
	return nil
}

// marketRegion reports whether a region id can host a market.
func marketRegion(id int) bool {
	if id == service.PlexRegion {
		return true // global PLEX market
	}
	if joveRegions[id] {
		return false
	}
	return (id >= 10000000 && id < 11000000) || (id >= 11000000 && id < 12000000)
}

// JobReporter is implemented by the scheduler and lets jobs report progress
// and errors to the job_runs/ingest_errors tables.
type JobReporter interface {
	Progress(msg string)
	Error(context string, err error)
	AddItems(n int)
}

// forEach runs fn over items with bounded parallelism.
func forEach[T any](ctx context.Context, items []T, parallel int, fn func(context.Context, T)) {
	var wg sync.WaitGroup
	ch := make(chan T)
	for i := 0; i < parallel; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range ch {
				if ctx.Err() != nil {
					continue
				}
				fn(ctx, it)
			}
		}()
	}
	for _, it := range items {
		if ctx.Err() != nil {
			break
		}
		ch <- it
	}
	close(ch)
	wg.Wait()
}

// ---------------------------------------------------------------------------
// Static data: regions, market group tree, type names, global prices.

func (i *Ingestor) RunStatic(ctx context.Context, rep JobReporter) error {
	// Regions
	ids, err := i.ESI.RegionIDs(ctx)
	if err != nil {
		return fmt.Errorf("region list: %w", err)
	}
	var regionIDs []int
	for _, id := range ids {
		if marketRegion(id) {
			regionIDs = append(regionIDs, id)
		}
	}
	rep.Progress(fmt.Sprintf("loading %d regions", len(regionIDs)))
	forEach(ctx, regionIDs, 8, func(ctx context.Context, id int) {
		r, err := i.ESI.Region(ctx, id)
		if err != nil {
			rep.Error(fmt.Sprintf("region %d", id), err)
			return
		}
		desc := r.Description
		if len(desc) > 2000 {
			desc = textutil.TruncateBytes(desc, 2000)
		}
		name := r.Name
		if id == service.PlexRegion {
			name = "Global PLEX Market"
		}
		if err := i.DB.UpsertRegion(ctx, service.Region{RegionID: id, Name: name, SpaceClass: ClassifyRegion(id, name), Description: desc}); err != nil {
			rep.Error(fmt.Sprintf("store region %d", id), err)
			return
		}
		rep.AddItems(1)
	})

	// Market groups (each carries its member type ids).
	groupIDs, err := i.ESI.MarketGroupIDs(ctx)
	if err != nil {
		return fmt.Errorf("market group list: %w", err)
	}
	rep.Progress(fmt.Sprintf("loading %d market groups", len(groupIDs)))
	var mu sync.Mutex
	groups := make([]service.MarketGroup, 0, len(groupIDs))
	typeGroup := map[int]int{}
	var done atomic.Int64
	forEach(ctx, groupIDs, 12, func(ctx context.Context, id int) {
		g, err := i.ESI.MarketGroup(ctx, id)
		if err != nil {
			rep.Error(fmt.Sprintf("market group %d", id), err)
			return
		}
		mu.Lock()
		groups = append(groups, service.MarketGroup{MarketGroupID: g.MarketGroupID, ParentID: g.ParentGroupID,
			Name: g.Name, Description: g.Description, HasTypes: len(g.Types) > 0})
		for _, t := range g.Types {
			typeGroup[t] = g.MarketGroupID
		}
		mu.Unlock()
		if n := done.Add(1); n%200 == 0 {
			rep.Progress(fmt.Sprintf("market groups %d/%d", n, len(groupIDs)))
		}
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := i.DB.UpsertMarketGroups(ctx, groups); err != nil {
		return fmt.Errorf("store market groups: %w", err)
	}
	rep.AddItems(len(groups))

	// Type names, resolved in bulk.
	typeIDs := make([]int, 0, len(typeGroup))
	for id := range typeGroup {
		typeIDs = append(typeIDs, id)
	}
	sort.Ints(typeIDs)
	rep.Progress(fmt.Sprintf("resolving %d type names", len(typeIDs)))
	var chunks [][]int
	for start := 0; start < len(typeIDs); start += 1000 {
		chunks = append(chunks, typeIDs[start:min(start+1000, len(typeIDs))])
	}
	forEach(ctx, chunks, 4, func(ctx context.Context, chunk []int) {
		names, err := i.resolveNames(ctx, chunk)
		if err != nil {
			rep.Error("type names", err)
			return
		}
		types := make([]service.Type, 0, len(names))
		for _, n := range names {
			g := typeGroup[n.ID]
			types = append(types, service.Type{TypeID: n.ID, Name: n.Name, MarketGroupID: &g})
		}
		if err := i.DB.UpsertTypeNames(ctx, types); err != nil {
			rep.Error("store type names", err)
			return
		}
		rep.AddItems(len(types))
	})

	if err := i.RefreshPrices(ctx); err != nil {
		rep.Error("global prices", err)
	}
	return i.DB.SetKV(ctx, "static_loaded_at", time.Now().UTC().Format(time.RFC3339))
}

// resolveNames calls /universe/names; if one id in the batch is invalid ESI
// rejects the whole request, so we split and retry to isolate it.
func (i *Ingestor) resolveNames(ctx context.Context, ids []int) ([]ESIName, error) {
	names, err := i.ESI.Names(ctx, ids)
	if err == nil {
		return names, nil
	}
	var he *HTTPError
	if !errors.As(err, &he) && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if len(ids) == 1 {
		return nil, nil // the bad id
	}
	mid := len(ids) / 2
	a, err := i.resolveNames(ctx, ids[:mid])
	if err != nil {
		return nil, err
	}
	b, err := i.resolveNames(ctx, ids[mid:])
	if err != nil {
		return nil, err
	}
	return append(a, b...), nil
}

// RefreshPrices updates CCP's global average/adjusted prices.
func (i *Ingestor) RefreshPrices(ctx context.Context) error {
	prices, err := i.ESI.Prices(ctx)
	if err != nil {
		return err
	}
	m := make(map[int][2]float64, len(prices))
	for _, p := range prices {
		m[p.TypeID] = [2]float64{p.AveragePrice, p.AdjustedPrice}
	}
	return i.DB.UpdateTypePrices(ctx, m)
}

// EnsureTypeDetails lazily fetches volume/description for a type.
func (i *Ingestor) EnsureTypeDetails(ctx context.Context, typeID int) (*service.Type, error) {
	t, err := i.DB.GetType(ctx, typeID)
	if err != nil {
		return nil, err
	}
	if t != nil && t.DetailsAt != "" {
		return t, nil
	}
	et, err := i.ESI.Type(ctx, typeID)
	if err != nil {
		if t != nil {
			return t, nil // serve what we have
		}
		return nil, err
	}
	nt := service.Type{TypeID: typeID, Name: et.Name, Volume: &et.Volume, PackagedVolume: &et.PackagedVolume, Description: et.Description}
	if et.MarketGroupID != 0 {
		mg := et.MarketGroupID
		nt.MarketGroupID = &mg
	}
	if err := i.DB.UpdateTypeDetails(ctx, nt); err != nil {
		return nil, err
	}
	return i.DB.GetType(ctx, typeID)
}

// ---------------------------------------------------------------------------
// Order book snapshots: every order in every region, aggregated per type.

func (i *Ingestor) RunSnapshots(ctx context.Context, rep JobReporter, retainDays int) error {
	regions, err := i.DB.ListRegions(ctx)
	if err != nil {
		return err
	}
	if len(regions) == 0 {
		return errors.New("no regions loaded yet; static data job must run first")
	}
	// Biggest markets first so the most useful data lands early.
	sort.Slice(regions, func(a, b int) bool { return regions[a].ActiveOrders > regions[b].ActiveOrders })
	day := time.Now().UTC().Format("2006-01-02")
	var done atomic.Int64
	forEach(ctx, regions, 3, func(ctx context.Context, r service.Region) {
		orders, types, err := i.snapshotRegion(ctx, r.RegionID, day)
		if err != nil {
			rep.Error(fmt.Sprintf("snapshot %s", r.Name), err)
			return
		}
		rep.AddItems(types)
		n := done.Add(1)
		rep.Progress(fmt.Sprintf("%d/%d regions (%s: %d orders)", n, len(regions), r.Name, orders))
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if retainDays > 0 {
		if _, err := i.DB.PruneSnapshots(ctx, retainDays); err != nil {
			rep.Error("prune snapshots", err)
		}
	}
	return nil
}

func (i *Ingestor) snapshotRegion(ctx context.Context, regionID int, day string) (int, int, error) {
	first, resp, err := i.ESI.OrdersPage(ctx, regionID, 1)
	if err != nil {
		return 0, 0, err
	}
	all := first
	if resp.Pages > 1 {
		pages := make([]int, 0, resp.Pages-1)
		for p := 2; p <= resp.Pages; p++ {
			pages = append(pages, p)
		}
		var mu sync.Mutex
		var firstErr error
		forEach(ctx, pages, 6, func(ctx context.Context, p int) {
			orders, _, err := i.ESI.OrdersPage(ctx, regionID, p)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("page %d: %w", p, err)
				}
				return
			}
			all = append(all, orders...)
		})
		if firstErr != nil {
			// A partial order book would produce wrong prices; skip this region.
			return 0, 0, firstErr
		}
		if ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
	}
	all = dedupeOrders(all)
	rows := AggregateOrders(all)
	if err := i.DB.ReplaceSnapshot(ctx, regionID, day, rows); err != nil {
		return 0, 0, err
	}
	if err := i.DB.SetRegionSnapshotMeta(ctx, regionID, day, len(all), len(rows)); err != nil {
		return 0, 0, err
	}
	// Trade hub stations get their own station-level book.
	for _, h := range service.Hubs {
		if h.RegionID != regionID {
			continue
		}
		var local []ESIOrder
		for _, o := range all {
			if o.LocationID == int64(h.StationID) {
				local = append(local, o)
			}
		}
		if err := i.DB.ReplaceSnapshot(ctx, h.StationID, day, AggregateOrders(local)); err != nil {
			return 0, 0, fmt.Errorf("hub %s: %w", h.Short, err)
		}
	}
	return len(all), len(rows), nil
}

// dedupeOrders drops repeated order ids. Pages of a large region are fetched
// in parallel, and if ESI's order cache refreshes mid-fetch an order can move
// between pages and appear twice.
func dedupeOrders(orders []ESIOrder) []ESIOrder {
	seen := make(map[int64]struct{}, len(orders))
	out := orders[:0]
	for _, o := range orders {
		if _, dup := seen[o.OrderID]; dup {
			continue
		}
		seen[o.OrderID] = struct{}{}
		out = append(out, o)
	}
	return out
}

// AggregateOrders reduces raw orders to per-type order book statistics. The
// "p5" prices are the volume-weighted average of the best 5% of volume on each
// side, which is far more robust against single bait orders than min/max.
func AggregateOrders(orders []ESIOrder) []service.Snapshot {
	type book struct{ sells, buys []ESIOrder }
	books := map[int]*book{}
	for _, o := range orders {
		b := books[o.TypeID]
		if b == nil {
			b = &book{}
			books[o.TypeID] = b
		}
		if o.IsBuyOrder {
			b.buys = append(b.buys, o)
		} else {
			b.sells = append(b.sells, o)
		}
	}
	out := make([]service.Snapshot, 0, len(books))
	for typeID, b := range books {
		s := service.Snapshot{TypeID: typeID, SellOrders: len(b.sells), BuyOrders: len(b.buys)}
		if len(b.sells) > 0 {
			sort.Slice(b.sells, func(i, j int) bool { return b.sells[i].Price < b.sells[j].Price })
			mn := b.sells[0].Price
			s.SellMin = &mn
			p5, vol := percentilePrice(b.sells)
			s.SellP5, s.SellVolume = &p5, vol
		}
		if len(b.buys) > 0 {
			sort.Slice(b.buys, func(i, j int) bool { return b.buys[i].Price > b.buys[j].Price })
			mx := b.buys[0].Price
			s.BuyMax = &mx
			p5, vol := percentilePrice(b.buys)
			s.BuyP5, s.BuyVolume = &p5, vol
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeID < out[j].TypeID })
	return out
}

// percentilePrice returns the weighted average price of the first 5% of volume
// in an already best-first sorted order list, plus the total volume.
func percentilePrice(sorted []ESIOrder) (float64, int64) {
	var total int64
	for _, o := range sorted {
		total += o.VolumeRemain
	}
	if total <= 0 {
		return sorted[0].Price, 0
	}
	target := float64(total) * 0.05
	if target < 1 {
		target = 1
	}
	var acc, isk float64
	for _, o := range sorted {
		take := float64(o.VolumeRemain)
		if acc+take > target {
			take = target - acc
		}
		isk += take * o.Price
		acc += take
		if acc >= target {
			break
		}
	}
	return isk / acc, total
}

// Jumps returns the number of jumps between two solar systems for a route
// flag ("secure" or "shortest"). Routes are static, so results are cached.
func (i *Ingestor) Jumps(ctx context.Context, from, to int, flag string) (int, error) {
	if from == to {
		return 0, nil
	}
	key := fmt.Sprintf("route:%d:%d:%s", from, to, flag)
	if v, err := i.DB.GetKV(ctx, key); err == nil && v != "" {
		var n int
		if _, err := fmt.Sscan(v, &n); err == nil {
			return n, nil
		}
	}
	route, err := i.ESI.Route(ctx, from, to, flag)
	if err != nil {
		return 0, err
	}
	n := max(len(route)-1, 0)
	_ = i.DB.SetKV(ctx, key, fmt.Sprint(n))
	return n, nil
}

// ---------------------------------------------------------------------------
// History

// HistoryBoundary returns the most recent time ESI's daily history refresh
// happened (~11:05 UTC). History fetched after this is considered fresh.
func HistoryBoundary(now time.Time) time.Time {
	now = now.UTC()
	b := time.Date(now.Year(), now.Month(), now.Day(), 11, 10, 0, 0, time.UTC)
	if now.Before(b) {
		b = b.AddDate(0, 0, -1)
	}
	return b
}

// FetchHistory pulls and stores daily history for one (region, type).
func (i *Ingestor) FetchHistory(ctx context.Context, regionID, typeID int) (int, error) {
	rows, err := i.ESI.History(ctx, regionID, typeID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	// An empty body or a 404 means the upstream has no history for this pair.
	// Clear any previously stored series so stale rows are not served as fresh,
	// and refresh history_status so schedulers don't repeatedly retry it.
	if errors.Is(err, ErrNotFound) || len(rows) == 0 {
		if err := i.DB.ReplaceHistory(ctx, regionID, typeID, nil); err != nil {
			return 0, err
		}
		return 0, nil
	}
	hist := make([]service.HistoryRow, 0, len(rows))
	for _, r := range rows {
		hist = append(hist, service.HistoryRow{Day: r.Date, Average: r.Average, Highest: r.Highest, Lowest: r.Lowest,
			Volume: r.Volume, OrderCount: r.OrderCount})
	}
	sort.Slice(hist, func(a, b int) bool { return hist[a].Day < hist[b].Day })
	service.MarkOutliers(hist)
	if err := i.DB.ReplaceHistory(ctx, regionID, typeID, hist); err != nil {
		return 0, err
	}
	return len(hist), nil
}

// MarketRegionsForType returns regions where a type currently has orders, or
// every region with an active market when no snapshot exists yet.
func (i *Ingestor) MarketRegionsForType(ctx context.Context, typeID int) ([]int, error) {
	if typeID == service.PlexTypeID {
		return []int{service.PlexRegion}, nil
	}
	snaps, err := i.DB.CurrentSnapshotsForType(ctx, typeID)
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, s := range snaps {
		ids = append(ids, s.RegionID)
	}
	if len(ids) > 0 {
		return ids, nil
	}
	regions, err := i.DB.ListRegions(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range regions {
		if r.RegionID == service.PlexRegion {
			continue // PLEX only trades in the global market
		}
		if r.ActiveOrders > 0 || r.LastSnapshotDay == "" {
			ids = append(ids, r.RegionID)
		}
	}
	return ids, nil
}

// EnsurePlexMarket creates the global PLEX region and keeps PLEX in the
// tracked set. The global region is not part of normal New Eden geography, so
// it is seeded explicitly and survives static-data refreshes.
func (i *Ingestor) EnsurePlexMarket(ctx context.Context) error {
	if err := i.DB.UpsertRegion(ctx, service.Region{
		RegionID:    service.PlexRegion,
		Name:        "Global PLEX Market",
		SpaceClass:  "Global",
		Description: "CCP's global PLEX market (ESI region 19000001). PLEX trades here from anywhere in New Eden.",
	}); err != nil {
		return err
	}
	t, err := i.DB.GetType(ctx, service.PlexTypeID)
	if err != nil {
		return err
	}
	if t == nil {
		g := 1923 // PLEX market group
		if err := i.DB.UpsertTypeNames(ctx, []service.Type{{TypeID: service.PlexTypeID, Name: "PLEX", MarketGroupID: &g}}); err != nil {
			return err
		}
	}
	return i.DB.TrackType(ctx, service.PlexTypeID, "system")
}

// SeedTracked inserts the default tracked types if the table is empty.
func (i *Ingestor) SeedTracked(ctx context.Context) error {
	seeded, err := i.DB.GetKV(ctx, "tracked_seeded")
	if err != nil {
		return err
	}
	if seeded == "" {
		for _, id := range DefaultTrackedTypes {
			if err := i.DB.TrackType(ctx, id, "default"); err != nil {
				return err
			}
		}
		log.Printf("seeded %d default tracked types", len(DefaultTrackedTypes))
		if err := i.DB.SetKV(ctx, "tracked_seeded", "1"); err != nil {
			return err
		}
	}
	return i.EnsurePlexMarket(ctx)
}

// truncateUTF8 cuts s to at most n bytes without splitting a UTF-8 sequence.
// It is a thin alias for the shared textutil helper kept for package callers.
func truncateUTF8(s string, n int) string { return textutil.TruncateBytes(s, n) }

// trimMsg shortens error strings for storage.
func trimMsg(s string) string {
	return textutil.TruncateWithEllipsis(strings.TrimSpace(s), 300)
}
