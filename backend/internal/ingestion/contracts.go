package ingestion

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"eden-index/internal/service"
)

// Public contracts. Everything here uses unauthenticated ESI routes only:
// /contracts/public/{region}, /contracts/public/items/{id}, /universe/names,
// /universe/stations/{id} and /route. Character, corporation and structure
// contracts need SSO scopes and are deliberately out of scope.

// ESIContract is an entry from /contracts/public/{region_id}.
type ESIContract struct {
	ContractID          int64    `json:"contract_id"`
	Type                string   `json:"type"`
	Title               string   `json:"title"`
	IssuerID            int64    `json:"issuer_id"`
	IssuerCorporationID int64    `json:"issuer_corporation_id"`
	ForCorporation      bool     `json:"for_corporation"`
	StartLocationID     int64    `json:"start_location_id"`
	EndLocationID       int64    `json:"end_location_id"`
	Price               float64  `json:"price"`
	Reward              float64  `json:"reward"`
	Collateral          float64  `json:"collateral"`
	Buyout              *float64 `json:"buyout"`
	Volume              float64  `json:"volume"`
	DaysToComplete      int      `json:"days_to_complete"`
	DateIssued          string   `json:"date_issued"`
	DateExpired         string   `json:"date_expired"`
}

// ESIContractItem is an entry from /contracts/public/items/{contract_id}.
type ESIContractItem struct {
	RecordID           int64 `json:"record_id"`
	TypeID             int   `json:"type_id"`
	Quantity           int64 `json:"quantity"`
	IsIncluded         bool  `json:"is_included"`
	IsBlueprintCopy    bool  `json:"is_blueprint_copy"`
	IsSingleton        bool  `json:"is_singleton"`
	MaterialEfficiency *int  `json:"material_efficiency"`
	TimeEfficiency     *int  `json:"time_efficiency"`
	Runs               *int  `json:"runs"`
}

// ESIStation is /universe/stations/{id} (subset).
type ESIStation struct {
	StationID int    `json:"station_id"`
	Name      string `json:"name"`
	SystemID  int    `json:"system_id"`
}

func (c *ESIClient) PublicContractsPage(ctx context.Context, regionID, page int) ([]ESIContract, *response, error) {
	var out []ESIContract
	r, err := c.Get(ctx, fmt.Sprintf("/contracts/public/%d/?page=%d", regionID, page), &out)
	return out, r, err
}

func (c *ESIClient) PublicContractItemsPage(ctx context.Context, contractID int64, page int) ([]ESIContractItem, *response, error) {
	var out []ESIContractItem
	r, err := c.Get(ctx, fmt.Sprintf("/contracts/public/items/%d/?page=%d", contractID, page), &out)
	return out, r, err
}

func (c *ESIClient) Station(ctx context.Context, id int64) (*ESIStation, error) {
	var s ESIStation
	_, err := c.Get(ctx, fmt.Sprintf("/universe/stations/%d/", id), &s)
	return &s, err
}

// ContractOptions configures the contract scanner.
type ContractOptions struct {
	Regions     []int   // regions to scan; empty = every region with a market
	ItemBudget  int     // max item fetches per run (the rest wait for the next run)
	RouteBudget int     // max courier route lookups per run
	AlertProfit float64 // post opportunities with at least this net profit to the webhook (0 = off)
}

// normTime turns an ESI timestamp into canonical RFC3339 UTC so stored
// timestamps compare correctly as strings.
func normTime(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.UTC().Format(time.RFC3339)
}

// RunContracts scans public contracts, fetches line items for new ones,
// values everything against Eden Index's own order books and history, and
// records the daily contract indexes.
func (i *Ingestor) RunContracts(ctx context.Context, rep JobReporter, opt ContractOptions) (*ContractRunResult, error) {
	regions := opt.Regions
	if len(regions) == 0 {
		all, err := i.DB.ListRegions(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range all {
			if r.ActiveOrders > 0 {
				regions = append(regions, r.RegionID)
			}
		}
	}
	if len(regions) == 0 {
		return nil, errors.New("no regions to scan; static data job must run first")
	}
	res := &ContractRunResult{}
	scanAt := time.Now().UTC().Format(time.RFC3339)
	for n, regionID := range regions {
		seen, added, err := i.scanContractRegion(ctx, regionID, scanAt)
		if err != nil {
			rep.Error(fmt.Sprintf("contracts region %d", regionID), err)
			continue
		}
		res.Seen += seen
		res.New += added
		rep.AddItems(seen)
		rep.Progress(fmt.Sprintf("contracts: %d/%d regions scanned (%d active, %d new)", n+1, len(regions), res.Seen, res.New))
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Line items for contracts we have not seen before.
	pending, err := i.contractsDB().ContractsNeedingItems(ctx, max(opt.ItemBudget, 1))
	if err != nil {
		return nil, err
	}
	rep.Progress(fmt.Sprintf("fetching items of %d contracts", len(pending)))
	var done atomic.Int64
	var typeMu sync.Mutex
	newTypes := map[int]bool{}
	forEach(ctx, pending, 8, func(ctx context.Context, id int64) {
		items, err := i.fetchContractItems(ctx, id)
		if err != nil {
			// 403/404: the contract expired or was accepted between the list
			// and the item call. Anything else is retried next run.
			var he *HTTPError
			if errors.Is(err, ErrNotFound) || (errors.As(err, &he) && he.Status == 403) {
				_ = i.contractsDB().SetContractItemsStatus(ctx, id, "gone", trimMsg(err.Error()))
			} else {
				rep.Error(fmt.Sprintf("contract %d items", id), err)
				_ = i.contractsDB().SetContractItemsStatus(ctx, id, "error", trimMsg(err.Error()))
			}
			return
		}
		if err := i.contractsDB().ReplaceContractItems(ctx, id, items); err != nil {
			rep.Error(fmt.Sprintf("store contract %d items", id), err)
			return
		}
		typeMu.Lock()
		for _, it := range items {
			newTypes[it.TypeID] = true
		}
		typeMu.Unlock()
		if n := done.Add(1); n%250 == 0 {
			rep.Progress(fmt.Sprintf("contract items %d/%d", n, len(pending)))
		}
	})
	res.ItemFetches = int(done.Load())
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Names: unknown item types (e.g. non-market items), stations and issuers.
	if err := i.resolveContractNames(ctx, newTypes); err != nil {
		rep.Error("contract names", err)
	}
	if n, err := i.resolveCourierRoutes(ctx, max(opt.RouteBudget, 0)); err != nil {
		rep.Error("courier routes", err)
	} else {
		res.Routes = n
	}

	rep.Progress("valuing contracts")
	an := service.NewAnalysisWithStores(i.storeSet())
	valued, err := an.RevalueContracts(ctx)
	if err != nil {
		return nil, fmt.Errorf("value contracts: %w", err)
	}
	res.Valued = valued
	if err := an.RecordContractIndex(ctx); err != nil {
		rep.Error("contract index", err)
	}
	if _, err := i.contractsDB().PruneContracts(ctx, 35); err != nil {
		rep.Error("prune contracts", err)
	}
	// Types to liquidate need trade history in The Forge (most valuable first).
	res.HistoryTypes, err = an.ContractTypesByValue(ctx, 3000)
	if err != nil {
		rep.Error("contract types", err)
	}
	return res, nil
}

// ContractRunResult summarises one scan.
type ContractRunResult struct {
	Seen, New, ItemFetches, Routes, Valued int
	HistoryTypes                           []int
}

// scanContractRegion fetches every page of a region's public contracts.
func (i *Ingestor) scanContractRegion(ctx context.Context, regionID int, scanAt string) (seen, added int, err error) {
	first, resp, err := i.ESI.PublicContractsPage(ctx, regionID, 1)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	all := first
	for p := 2; p <= resp.Pages; p++ {
		page, _, err := i.ESI.PublicContractsPage(ctx, regionID, p)
		if err != nil {
			// A partial list would wrongly mark the missing contracts as gone.
			return 0, 0, fmt.Errorf("page %d: %w", p, err)
		}
		all = append(all, page...)
	}
	rows := make([]service.Contract, 0, len(all))
	seenIDs := map[int64]bool{}
	for _, c := range all {
		if seenIDs[c.ContractID] {
			continue
		}
		seenIDs[c.ContractID] = true
		rows = append(rows, service.Contract{
			ContractID: c.ContractID, RegionID: regionID, Type: c.Type, Title: truncateUTF8(strings.TrimSpace(c.Title), 200),
			IssuerID: c.IssuerID, IssuerCorpID: c.IssuerCorporationID, ForCorporation: c.ForCorporation,
			StartLocationID: c.StartLocationID, EndLocationID: c.EndLocationID,
			Price: c.Price, Reward: c.Reward, Collateral: c.Collateral, Buyout: c.Buyout, Volume: c.Volume,
			DaysToComplete: c.DaysToComplete, DateIssued: normTime(c.DateIssued), DateExpired: normTime(c.DateExpired),
		})
	}
	added, err = i.contractsDB().UpsertContracts(ctx, regionID, rows, scanAt)
	if err != nil {
		return 0, 0, err
	}
	if err := i.contractsDB().MarkContractsGone(ctx, regionID, scanAt); err != nil {
		return 0, 0, err
	}
	return len(rows), added, nil
}

func (i *Ingestor) fetchContractItems(ctx context.Context, id int64) ([]service.ContractItem, error) {
	first, resp, err := i.ESI.PublicContractItemsPage(ctx, id, 1)
	if err != nil {
		// ESI occasionally answers 200 with an empty body for an expired or
		// accepted contract. Treat that as "no items" instead of logging an
		// EOF error and retrying the same contract forever.
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, nil
		}
		return nil, err
	}
	all := first
	for p := 2; resp != nil && p <= resp.Pages; p++ {
		page, _, err := i.ESI.PublicContractItemsPage(ctx, id, p)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return nil, err
		}
		all = append(all, page...)
	}
	out := make([]service.ContractItem, 0, len(all))
	for _, it := range all {
		if it.TypeID == 0 {
			continue
		}
		out = append(out, service.ContractItem{ContractID: id, RecordID: it.RecordID, TypeID: it.TypeID, Quantity: max(it.Quantity, 1),
			Included: it.IsIncluded, Singleton: it.IsSingleton, BPC: it.IsBlueprintCopy,
			ME: it.MaterialEfficiency, TE: it.TimeEfficiency, Runs: it.Runs})
	}
	return out, nil
}

// resolveContractNames fills in names for item types that are not on the
// market tree, and for the stations and issuers of active contracts.
func (i *Ingestor) resolveContractNames(ctx context.Context, typeIDs map[int]bool) error {
	ids := make([]int, 0, len(typeIDs))
	for id := range typeIDs {
		ids = append(ids, id)
	}
	known, err := i.DB.GetTypes(ctx, ids)
	if err != nil {
		return err
	}
	var missing []int
	for _, id := range ids {
		if _, ok := known[id]; !ok {
			missing = append(missing, id)
		}
	}
	sort.Ints(missing)
	for start := 0; start < len(missing); start += 1000 {
		names, err := i.resolveNames(ctx, missing[start:min(start+1000, len(missing))])
		if err != nil {
			return err
		}
		types := make([]service.Type, 0, len(names))
		for _, n := range names {
			types = append(types, service.Type{TypeID: n.ID, Name: n.Name})
		}
		if err := i.DB.InsertTypeNamesIfMissing(ctx, types); err != nil {
			return err
		}
	}

	// Stations (NPC station ids are below 2^31; player structures need auth
	// and are shown by id) and issuers.
	pending, err := i.contractsDB().ContractEntitiesMissingNames(ctx, 5000)
	if err != nil {
		return err
	}
	var resolvable []int
	for _, id := range pending {
		if id > 0 && id < 1<<31-1 {
			resolvable = append(resolvable, int(id))
		}
	}
	sort.Ints(resolvable)
	var out []service.EveName
	for start := 0; start < len(resolvable); start += 1000 {
		names, err := i.resolveNames(ctx, resolvable[start:min(start+1000, len(resolvable))])
		if err != nil {
			return err
		}
		for _, n := range names {
			out = append(out, service.EveName{ID: int64(n.ID), Name: n.Name, Category: n.Category})
		}
	}
	// Remember unresolvable ids (structures, deleted characters) so they are
	// not retried every run.
	got := map[int64]bool{}
	for _, n := range out {
		got[n.ID] = true
	}
	for _, id := range pending {
		if !got[id] {
			cat := "unknown"
			if id >= 1_000_000_000_000 {
				cat = "structure"
			}
			out = append(out, service.EveName{ID: id, Name: "", Category: cat})
		}
	}
	return i.contractsDB().UpsertNames(ctx, out)
}

// resolveCourierRoutes computes high-sec ("secure") jump counts for courier
// contracts between NPC stations. Station systems and routes are cached.
func (i *Ingestor) resolveCourierRoutes(ctx context.Context, budget int) (int, error) {
	if budget == 0 {
		return 0, nil
	}
	list, err := i.contractsDB().CouriersMissingJumps(ctx, budget)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range list {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		from, err1 := i.stationSystem(ctx, c.StartLocationID)
		to, err2 := i.stationSystem(ctx, c.EndLocationID)
		jumps := -1 // unknown (structure endpoint or no route)
		if err1 == nil && err2 == nil && from > 0 && to > 0 {
			if j, err := i.Jumps(ctx, from, to, "secure"); err == nil {
				jumps = j
			} else if !errors.Is(err, ErrNotFound) {
				return n, err
			}
		}
		if err := i.contractsDB().SetContractJumps(ctx, c.ContractID, jumps); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// stationSystem returns the solar system of an NPC station (0 for structures).
func (i *Ingestor) stationSystem(ctx context.Context, id int64) (int, error) {
	if id <= 0 || id >= 1<<31-1 {
		return 0, nil
	}
	contracts := i.contractsDB()
	if sys, ok, err := contracts.NameSystem(ctx, id); err != nil || ok {
		return sys, err
	}
	st, err := i.ESI.Station(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			_ = contracts.UpsertNames(ctx, []service.EveName{{ID: id, Category: "unknown", SystemID: -1}})
			return 0, nil
		}
		return 0, err
	}
	if err := contracts.UpsertNames(ctx, []service.EveName{{ID: id, Name: st.Name, Category: "station", SystemID: st.SystemID}}); err != nil {
		return 0, err
	}
	return st.SystemID, nil
}
