package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// StoreDSNs holds the connection DSN for each database domain.
type StoreDSNs struct {
	Market    string
	Contracts string
	Industry  string
	Combat    string
}

// Stores owns the four domain databases of a split deployment. In a
// single-database deployment all fields point at the same handle.
type Stores struct {
	Market    *Database
	Contracts *Database
	Industry  *Database
	Combat    *Database
}

// OpenStores opens and migrates each domain database, wires reference-table
// peers between the distinct handles and closes any already-opened handles if
// a later one fails.
func OpenStores(driver string, dsns StoreDSNs) (*Stores, error) {
	s := &Stores{}
	specs := []struct {
		domain string
		dsn    string
		dst    **Database
	}{
		{DomainMarket, dsns.Market, &s.Market},
		{DomainContracts, dsns.Contracts, &s.Contracts},
		{DomainIndustry, dsns.Industry, &s.Industry},
		{DomainCombat, dsns.Combat, &s.Combat},
	}
	closeAll := func() {
		for _, db := range s.All() {
			_ = db.Close()
		}
	}
	for _, spec := range specs {
		if strings.TrimSpace(spec.dsn) == "" {
			closeAll()
			return nil, fmt.Errorf("%s database DSN is empty", spec.domain)
		}
		db, err := openDatabase(context.Background(), driver, spec.dsn, spec.domain)
		if err != nil {
			closeAll()
			return nil, fmt.Errorf("open %s database: %w", spec.domain, err)
		}
		*spec.dst = db
	}
	handles := s.All()
	for _, db := range handles {
		peers := make([]*Database, 0, len(handles)-1)
		for _, other := range handles {
			if other != db {
				peers = append(peers, other)
			}
		}
		db.setRefPeers(peers)
	}
	return s, nil
}

// SingleStore wraps one monolithic database as all four domain stores.
func SingleStore(db *Database) *Stores {
	return &Stores{Market: db, Contracts: db, Industry: db, Combat: db}
}

// Close closes every distinct non-nil database handle.
func (s *Stores) Close() error {
	if s == nil {
		return nil
	}
	var errs []error
	for _, db := range s.All() {
		if err := db.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// All returns the distinct non-nil database handles in market, contracts,
// industry, combat order.
func (s *Stores) All() []*Database {
	if s == nil {
		return nil
	}
	seen := map[*Database]bool{}
	var out []*Database
	for _, db := range []*Database{s.Market, s.Contracts, s.Industry, s.Combat} {
		if db == nil || seen[db] {
			continue
		}
		seen[db] = true
		out = append(out, db)
	}
	return out
}

// Ping verifies that every distinct database handle is reachable.
func (s *Stores) Ping(ctx context.Context) error {
	for _, db := range s.All() {
		if err := db.Ping(ctx); err != nil {
			return fmt.Errorf("ping %s database: %w", db.Domain(), err)
		}
	}
	return nil
}

// SizeBytes sums the on-disk or database size of every distinct handle using
// the DSN of its first occurrence in dsns.
func (s *Stores) SizeBytes(ctx context.Context, dsns StoreDSNs) (int64, error) {
	if s == nil {
		return 0, nil
	}
	type item struct {
		db  *Database
		dsn string
	}
	items := []item{
		{s.Market, dsns.Market},
		{s.Contracts, dsns.Contracts},
		{s.Industry, dsns.Industry},
		{s.Combat, dsns.Combat},
	}
	seen := map[*Database]bool{}
	var total int64
	for _, it := range items {
		if it.db == nil || seen[it.db] {
			continue
		}
		seen[it.db] = true
		n, err := it.db.SizeBytes(ctx, it.dsn)
		if err != nil {
			return 0, fmt.Errorf("size %s database: %w", it.db.Domain(), err)
		}
		total += n
	}
	return total, nil
}

var storeCountTables = []string{
	"regions", "market_groups", "types", "market_snapshots", "market_history",
	"tracked_types", "contracts", "contract_items", "industry_opportunities",
	"battles", "battle_killmails",
}

// Counts aggregates row counts across the domain handles. Reference tables are
// counted from Market only so shared tables are not counted four times.
func (s *Stores) Counts(ctx context.Context) (map[string]int64, error) {
	out := make(map[string]int64, len(storeCountTables))
	if s == nil {
		return out, nil
	}
	for _, table := range storeCountTables {
		out[table] = 0
		domain := tableOwnerDomain(table)
		handle := s.handleForDomain(domain)
		if handle == nil {
			continue
		}
		ok, err := handle.tableExists(ctx, table)
		if err != nil {
			return nil, fmt.Errorf("check table %s: %w", table, err)
		}
		if !ok {
			continue
		}
		var n int64
		if err := handle.queryRow(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			return nil, fmt.Errorf("count %s: %w", table, err)
		}
		out[table] = n
	}
	return out, nil
}

func (s *Stores) handleForDomain(domain string) *Database {
	switch domain {
	case DomainMarket:
		if s.Market != nil {
			return s.Market
		}
		if all := s.All(); len(all) > 0 {
			return all[0]
		}
		return nil
	case DomainContracts:
		return s.Contracts
	case DomainIndustry:
		return s.Industry
	case DomainCombat:
		return s.Combat
	}
	return nil
}

func tableOwnerDomain(table string) string {
	for _, t := range ReferenceTableNames {
		if t == table {
			return DomainMarket
		}
	}
	for _, domain := range []string{DomainMarket, DomainContracts, DomainIndustry, DomainCombat} {
		for _, t := range domainTables[domain] {
			if t == table {
				return domain
			}
		}
	}
	return ""
}

func (d *Database) tableExists(ctx context.Context, table string) (bool, error) {
	if d.driver == "postgres" {
		var ok bool
		if err := d.queryRow(ctx, `SELECT to_regclass(?) IS NOT NULL`, table).Scan(&ok); err != nil {
			return false, err
		}
		return ok, nil
	}
	var n int
	if err := d.queryRow(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// setRefPeers configures the distinct peer databases that receive reference
// table write-through from d. Nil and self peers are ignored.
func (d *Database) setRefPeers(peers []*Database) {
	seen := map[*Database]bool{d: true}
	out := make([]*Database, 0, len(peers))
	for _, p := range peers {
		if p == nil || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	d.refPeers = out
}

func peerLabel(peer *Database) string {
	if peer == nil {
		return "peer"
	}
	return peer.Domain()
}

// syncToRefPeers applies fn to each distinct peer, wrapping errors with the
// table and destination domain.
func (d *Database) syncToRefPeers(ctx context.Context, table string, fn func(peer *Database) error) error {
	seen := map[*Database]bool{d: true}
	for _, peer := range d.refPeers {
		if peer == nil || seen[peer] {
			continue
		}
		seen[peer] = true
		if err := fn(peer); err != nil {
			return fmt.Errorf("sync %s to %s: %w", table, peerLabel(peer), err)
		}
	}
	return nil
}
