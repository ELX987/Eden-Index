package service

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Public contracts: storage. The scanner (ingestion/contracts.go) writes these
// tables; contract_analysis.go values, scores and indexes them.

const contractSchema = `
CREATE TABLE IF NOT EXISTS contracts (
    contract_id        BIGINT PRIMARY KEY,
    region_id          INTEGER NOT NULL,
    type               TEXT NOT NULL,
    title              TEXT,
    issuer_id          BIGINT NOT NULL DEFAULT 0,
    issuer_corp_id     BIGINT NOT NULL DEFAULT 0,
    for_corporation    INTEGER NOT NULL DEFAULT 0,
    start_location_id  BIGINT NOT NULL DEFAULT 0,
    end_location_id    BIGINT NOT NULL DEFAULT 0,
    price              DOUBLE PRECISION NOT NULL DEFAULT 0,
    reward             DOUBLE PRECISION NOT NULL DEFAULT 0,
    collateral         DOUBLE PRECISION NOT NULL DEFAULT 0,
    buyout             DOUBLE PRECISION,
    volume             DOUBLE PRECISION NOT NULL DEFAULT 0,
    days_to_complete   INTEGER NOT NULL DEFAULT 0,
    date_issued        TEXT NOT NULL,
    date_expired       TEXT NOT NULL,
    first_seen         TEXT NOT NULL,
    last_seen          TEXT NOT NULL,
    active             INTEGER NOT NULL DEFAULT 1,
    gone_at            TEXT,
    items_status       TEXT NOT NULL DEFAULT 'pending',
    items_error        TEXT,
    jumps              INTEGER,
    alerted            INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_contracts_region ON contracts (region_id, active);
CREATE INDEX IF NOT EXISTS idx_contracts_active ON contracts (active, type);

CREATE TABLE IF NOT EXISTS contract_items (
    contract_id   BIGINT NOT NULL,
    record_id     BIGINT NOT NULL,
    type_id       INTEGER NOT NULL,
    quantity      BIGINT NOT NULL,
    is_included   INTEGER NOT NULL DEFAULT 1,
    is_singleton  INTEGER NOT NULL DEFAULT 0,
    is_bpc        INTEGER NOT NULL DEFAULT 0,
    me            INTEGER,
    te            INTEGER,
    runs          INTEGER,
    PRIMARY KEY (contract_id, record_id)
);
CREATE INDEX IF NOT EXISTS idx_contract_items_type ON contract_items (type_id);

-- Latest valuation of each contract against the Jita 4-4 order book and
-- The Forge trade history. Kept after a contract disappears so completed
-- single-item contracts can be counted as contract sales.
CREATE TABLE IF NOT EXISTS contract_values (
    contract_id     BIGINT PRIMARY KEY,
    valued_at       TEXT NOT NULL,
    value_sell      DOUBLE PRECISION NOT NULL DEFAULT 0,
    value_buy       DOUBLE PRECISION NOT NULL DEFAULT 0,
    value_wanted    DOUBLE PRECISION NOT NULL DEFAULT 0,
    unpriced_est    DOUBLE PRECISION NOT NULL DEFAULT 0,
    items_total     INTEGER NOT NULL DEFAULT 0,
    items_priced    INTEGER NOT NULL DEFAULT 0,
    distinct_types  INTEGER NOT NULL DEFAULT 0,
    singletons      INTEGER NOT NULL DEFAULT 0,
    bpcs            INTEGER NOT NULL DEFAULT 0,
    flagged         INTEGER NOT NULL DEFAULT 0,
    capped          INTEGER NOT NULL DEFAULT 0,
    researched      INTEGER NOT NULL DEFAULT 0,
    wanted_items    INTEGER NOT NULL DEFAULT 0,
    top_type_id     INTEGER NOT NULL DEFAULT 0,
    top_qty         BIGINT NOT NULL DEFAULT 0,
    top_share       DOUBLE PRECISION NOT NULL DEFAULT 0,
    single_type     INTEGER NOT NULL DEFAULT 0,
    ttl_days        DOUBLE PRECISION,
    ttl_weighted    DOUBLE PRECISION,
    volatility      DOUBLE PRECISION,
    liquid_7d       DOUBLE PRECISION NOT NULL DEFAULT 0,
    risk_isk        DOUBLE PRECISION NOT NULL DEFAULT 0,
    risk_cover      DOUBLE PRECISION NOT NULL DEFAULT 0,
    history_cover   DOUBLE PRECISION NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_contract_values_type ON contract_values (top_type_id);

-- Names of stations, structures and issuers seen on contracts.
CREATE TABLE IF NOT EXISTS eve_names (
    id         BIGINT PRIMARY KEY,
    name       TEXT NOT NULL,
    category   TEXT NOT NULL,
    system_id  INTEGER
);

-- Daily contract index per region (region_id 0 = all scanned regions).
CREATE TABLE IF NOT EXISTS contract_index_daily (
    day           TEXT NOT NULL,
    region_id     INTEGER NOT NULL,
    price_index   DOUBLE PRECISION,
    liquid_index  DOUBLE PRECISION,
    median_ttl    DOUBLE PRECISION,
    contracts     INTEGER NOT NULL DEFAULT 0,
    indexed       INTEGER NOT NULL DEFAULT 0,
    value_sell    DOUBLE PRECISION NOT NULL DEFAULT 0,
    profitable    INTEGER NOT NULL DEFAULT 0,
    profit_total  DOUBLE PRECISION NOT NULL DEFAULT 0,
    PRIMARY KEY (day, region_id)
);
`

// Contract is a public contract from ESI plus scanner bookkeeping.
type Contract struct {
	ContractID      int64    `json:"contract_id"`
	RegionID        int      `json:"region_id"`
	Type            string   `json:"type"`
	Title           string   `json:"title,omitempty"`
	IssuerID        int64    `json:"issuer_id"`
	IssuerCorpID    int64    `json:"issuer_corporation_id"`
	ForCorporation  bool     `json:"for_corporation"`
	StartLocationID int64    `json:"start_location_id"`
	EndLocationID   int64    `json:"end_location_id"`
	Price           float64  `json:"price"`
	Reward          float64  `json:"reward"`
	Collateral      float64  `json:"collateral"`
	Buyout          *float64 `json:"buyout,omitempty"`
	Volume          float64  `json:"volume"`
	DaysToComplete  int      `json:"days_to_complete,omitempty"`
	DateIssued      string   `json:"date_issued"`
	DateExpired     string   `json:"date_expired"`
	FirstSeen       string   `json:"first_seen"`
	LastSeen        string   `json:"last_seen"`
	Active          bool     `json:"active"`
	GoneAt          string   `json:"gone_at,omitempty"`
	ItemsStatus     string   `json:"items_status"`
	Jumps           *int     `json:"jumps,omitempty"`
}

// Cost is what accepting the contract costs in ISK: the buyout of an auction
// when set, otherwise the price (an auction's starting bid).
func (c *Contract) Cost() float64 {
	if c.Buyout != nil && *c.Buyout > 0 {
		return *c.Buyout
	}
	return c.Price
}

// ContractItem is one line of a contract.
type ContractItem struct {
	ContractID int64 `json:"-"`
	RecordID   int64 `json:"record_id"`
	TypeID     int   `json:"type_id"`
	Quantity   int64 `json:"quantity"`
	Included   bool  `json:"is_included"` // false = the issuer asks for this item
	Singleton  bool  `json:"is_singleton"`
	BPC        bool  `json:"is_blueprint_copy"`
	ME         *int  `json:"material_efficiency,omitempty"`
	TE         *int  `json:"time_efficiency,omitempty"`
	Runs       *int  `json:"runs,omitempty"`
}

// EveName is a resolved station, structure or character/corporation name.
type EveName struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	SystemID int    `json:"system_id,omitempty"`
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const contractCols = `c.contract_id, c.region_id, c.type, COALESCE(c.title,''), c.issuer_id, c.issuer_corp_id, c.for_corporation,
	c.start_location_id, c.end_location_id, c.price, c.reward, c.collateral, c.buyout, c.volume, c.days_to_complete,
	c.date_issued, c.date_expired, c.first_seen, c.last_seen, c.active, COALESCE(c.gone_at,''), c.items_status, c.jumps`

func scanContract(sc interface{ Scan(...any) error }) (Contract, error) {
	var c Contract
	var forCorp, active int
	var buyout sql.NullFloat64
	var jumps sql.NullInt64
	err := sc.Scan(&c.ContractID, &c.RegionID, &c.Type, &c.Title, &c.IssuerID, &c.IssuerCorpID, &forCorp,
		&c.StartLocationID, &c.EndLocationID, &c.Price, &c.Reward, &c.Collateral, &buyout, &c.Volume, &c.DaysToComplete,
		&c.DateIssued, &c.DateExpired, &c.FirstSeen, &c.LastSeen, &active, &c.GoneAt, &c.ItemsStatus, &jumps)
	c.ForCorporation, c.Active = forCorp != 0, active != 0
	c.Buyout = nullF(buyout)
	if jumps.Valid && jumps.Int64 >= 0 {
		j := int(jumps.Int64)
		c.Jumps = &j
	}
	return c, err
}

// UpsertContracts stores the contracts seen in one region scan and returns how
// many were new. Contract terms never change after issue, so existing rows
// only get their last_seen refreshed (and are re-activated if a partial scan
// had wrongly retired them).
func (d *Database) UpsertContracts(ctx context.Context, regionID int, rows []Contract, seenAt string) (int, error) {
	existing := map[int64]bool{}
	r, err := d.query(ctx, `SELECT contract_id FROM contracts WHERE region_id=?`, regionID)
	if err != nil {
		return 0, err
	}
	for r.Next() {
		var id int64
		if err := r.Scan(&id); err != nil {
			r.Close()
			return 0, err
		}
		existing[id] = true
	}
	r.Close()
	if err := r.Err(); err != nil {
		return 0, err
	}

	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ins, err := tx.PrepareContext(ctx, d.rebind(`INSERT INTO contracts (contract_id, region_id, type, title, issuer_id, issuer_corp_id,
		for_corporation, start_location_id, end_location_id, price, reward, collateral, buyout, volume, days_to_complete,
		date_issued, date_expired, first_seen, last_seen, active, items_status)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?)
		ON CONFLICT (contract_id) DO UPDATE SET last_seen=excluded.last_seen, active=1, gone_at=NULL, region_id=excluded.region_id`))
	if err != nil {
		return 0, err
	}
	defer ins.Close()
	upd, err := tx.PrepareContext(ctx, d.rebind(`UPDATE contracts SET last_seen=?, active=1, gone_at=NULL WHERE contract_id=?`))
	if err != nil {
		return 0, err
	}
	defer upd.Close()
	added := 0
	for _, c := range rows {
		if existing[c.ContractID] {
			if _, err := upd.ExecContext(ctx, seenAt, c.ContractID); err != nil {
				return 0, err
			}
			continue
		}
		status := "pending"
		if c.Type != "item_exchange" && c.Type != "auction" {
			status = "none" // couriers (and loans) carry no item list we value
		}
		if _, err := ins.ExecContext(ctx, c.ContractID, regionID, c.Type, c.Title, c.IssuerID, c.IssuerCorpID, b2i(c.ForCorporation),
			c.StartLocationID, c.EndLocationID, c.Price, c.Reward, c.Collateral, c.Buyout, c.Volume, c.DaysToComplete,
			c.DateIssued, c.DateExpired, seenAt, seenAt, status); err != nil {
			return 0, err
		}
		added++
	}
	return added, tx.Commit()
}

// MarkContractsGone retires active contracts of a region that the scan at
// seenAt did not return: they were accepted, expired or deleted.
func (d *Database) MarkContractsGone(ctx context.Context, regionID int, seenAt string) error {
	_, err := d.exec(ctx, `UPDATE contracts SET active=0, gone_at=? WHERE region_id=? AND active=1 AND last_seen < ?`, seenAt, regionID, seenAt)
	return err
}

// ContractsNeedingItems lists active item contracts whose items are not
// loaded yet, most expensive first.
func (d *Database) ContractsNeedingItems(ctx context.Context, limit int) ([]int64, error) {
	rows, err := d.query(ctx, `SELECT contract_id FROM contracts WHERE active=1 AND items_status IN ('pending','error')
		ORDER BY CASE WHEN items_status='pending' THEN 0 ELSE 1 END, price DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (d *Database) SetContractItemsStatus(ctx context.Context, id int64, status, msg string) error {
	_, err := d.exec(ctx, `UPDATE contracts SET items_status=?, items_error=? WHERE contract_id=?`, status, TruncateUTF8(msg, 300), id)
	return err
}

// ReplaceContractItems stores a contract's item list and marks it loaded.
func (d *Database) ReplaceContractItems(ctx context.Context, id int64, items []ContractItem) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, d.rebind(`DELETE FROM contract_items WHERE contract_id=?`), id); err != nil {
		return err
	}
	const cols = 10
	seen := map[int64]bool{}
	for start := 0; start < len(items); start += 300 {
		chunk := items[start:min(start+300, len(items))]
		var sb strings.Builder
		sb.WriteString(`INSERT INTO contract_items (contract_id, record_id, type_id, quantity, is_included, is_singleton, is_bpc, me, te, runs) VALUES `)
		args := make([]any, 0, len(chunk)*cols)
		n := 0
		for _, it := range chunk {
			if seen[it.RecordID] {
				continue
			}
			seen[it.RecordID] = true
			if n > 0 {
				sb.WriteByte(',')
			}
			n++
			sb.WriteString("(" + placeholders(cols) + ")")
			args = append(args, id, it.RecordID, it.TypeID, it.Quantity, b2i(it.Included), b2i(it.Singleton), b2i(it.BPC), it.ME, it.TE, it.Runs)
		}
		if n == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, d.rebind(sb.String()), args...); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, d.rebind(`UPDATE contracts SET items_status='ok', items_error=NULL WHERE contract_id=?`), id); err != nil {
		return err
	}
	return tx.Commit()
}

// ActiveContracts returns every active contract.
func (d *Database) ActiveContracts(ctx context.Context) ([]Contract, error) {
	rows, err := d.query(ctx, `SELECT `+contractCols+` FROM contracts c WHERE c.active=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contract
	for rows.Next() {
		c, err := scanContract(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *Database) GetContract(ctx context.Context, id int64) (*Contract, error) {
	c, err := scanContract(d.queryRow(ctx, `SELECT `+contractCols+` FROM contracts c WHERE c.contract_id=?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func scanItems(rows *sql.Rows) (map[int64][]ContractItem, error) {
	defer rows.Close()
	out := map[int64][]ContractItem{}
	for rows.Next() {
		var it ContractItem
		var inc, single, bpc int
		var me, te, runs sql.NullInt64
		if err := rows.Scan(&it.ContractID, &it.RecordID, &it.TypeID, &it.Quantity, &inc, &single, &bpc, &me, &te, &runs); err != nil {
			return nil, err
		}
		it.Included, it.Singleton, it.BPC = inc != 0, single != 0, bpc != 0
		it.ME, it.TE, it.Runs = nullI(me), nullI(te), nullI(runs)
		out[it.ContractID] = append(out[it.ContractID], it)
	}
	return out, rows.Err()
}

func nullI(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

const itemCols = `ci.contract_id, ci.record_id, ci.type_id, ci.quantity, ci.is_included, ci.is_singleton, ci.is_bpc, ci.me, ci.te, ci.runs`

// ActiveContractItems returns the items of every active contract.
func (d *Database) ActiveContractItems(ctx context.Context) (map[int64][]ContractItem, error) {
	rows, err := d.query(ctx, `SELECT `+itemCols+` FROM contract_items ci JOIN contracts c ON c.contract_id=ci.contract_id WHERE c.active=1`)
	if err != nil {
		return nil, err
	}
	return scanItems(rows)
}

func (d *Database) ContractItems(ctx context.Context, id int64) ([]ContractItem, error) {
	rows, err := d.query(ctx, `SELECT `+itemCols+` FROM contract_items ci WHERE ci.contract_id=? ORDER BY ci.record_id`, id)
	if err != nil {
		return nil, err
	}
	m, err := scanItems(rows)
	return m[id], err
}

// ContractValue is the stored valuation of one contract. Prices are Jita 4-4:
// ValueSell lists the items at the robust sell price, ValueBuy dumps them into
// the best buy orders. Liquidity fields come from The Forge trade history.
type ContractValue struct {
	ContractID       int64    `json:"contract_id"`
	ValuedAt         string   `json:"valued_at"`
	ValueSell        float64  `json:"value_sell"`
	ValueBuy         float64  `json:"value_buy"`
	ValueWanted      float64  `json:"value_wanted"` // items the issuer asks for, at sell price
	UnpricedEst      float64  `json:"unpriced_est"` // CCP average price of items without a Jita price (not counted)
	ItemsTotal       int      `json:"items_total"`
	ItemsPriced      int      `json:"items_priced"`
	DistinctTypes    int      `json:"distinct_types"`
	Singletons       int      `json:"singletons"`
	BPCs             int      `json:"bpcs"`
	Flagged          int      `json:"flagged"`
	Capped           int      `json:"capped"`     // lines valued at the thin-market cap
	Researched       int      `json:"researched"` // researched blueprint originals (ME/TE > 0)
	WantedItems      int      `json:"wanted_items"`
	TopTypeID        int      `json:"top_type_id"`
	TopQty           int64    `json:"top_qty"`
	TopShare         float64  `json:"top_share"`
	SingleType       bool     `json:"single_type"`
	TTLDays          *float64 `json:"ttl_days"`
	TTLWeighted      *float64 `json:"ttl_weighted"`
	Volatility       *float64 `json:"volatility"`
	Liquid7d         float64  `json:"liquid_7d"`
	RiskISK          float64  `json:"risk_isk"`   // one-sigma ISK move over each type's time to sell
	RiskCover        float64  `json:"risk_cover"` // share of value with known volatility
	HistoryCover     float64  `json:"history_cover"`
	BPCModelledTotal float64  `json:"bpc_modelled_total"`
	BPCModelledLines int      `json:"bpc_modelled_lines"`
	ValueSellWithBPC float64  `json:"value_sell_with_bpc"`
}

const valueCols = `contract_id, valued_at, value_sell, value_buy, value_wanted, unpriced_est, items_total, items_priced, distinct_types,
	singletons, bpcs, flagged, capped, researched, wanted_items, top_type_id, top_qty, top_share, single_type, ttl_days, ttl_weighted, volatility, liquid_7d, risk_isk, risk_cover, history_cover`

// SaveContractValues upserts valuations.
func (d *Database) SaveContractValues(ctx context.Context, vals []ContractValue) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	set := []string{}
	for _, c := range strings.Split(valueCols, ",") {
		c = strings.TrimSpace(c)
		if c != "contract_id" {
			set = append(set, c+"=excluded."+c)
		}
	}
	stmt, err := tx.PrepareContext(ctx, d.rebind(`INSERT INTO contract_values (`+valueCols+`) VALUES (`+placeholders(26)+`)
		ON CONFLICT (contract_id) DO UPDATE SET `+strings.Join(set, ", ")))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, v := range vals {
		if _, err := stmt.ExecContext(ctx, v.ContractID, v.ValuedAt, v.ValueSell, v.ValueBuy, v.ValueWanted, v.UnpricedEst, v.ItemsTotal,
			v.ItemsPriced, v.DistinctTypes, v.Singletons, v.BPCs, v.Flagged, v.Capped, v.Researched, v.WantedItems, v.TopTypeID, v.TopQty, v.TopShare,
			b2i(v.SingleType), v.TTLDays, v.TTLWeighted, v.Volatility, v.Liquid7d, v.RiskISK, v.RiskCover, v.HistoryCover); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanValue(sc interface{ Scan(...any) error }) (ContractValue, error) {
	var v ContractValue
	var single int
	var ttl, ttlw, vol sql.NullFloat64
	err := sc.Scan(&v.ContractID, &v.ValuedAt, &v.ValueSell, &v.ValueBuy, &v.ValueWanted, &v.UnpricedEst, &v.ItemsTotal, &v.ItemsPriced,
		&v.DistinctTypes, &v.Singletons, &v.BPCs, &v.Flagged, &v.Capped, &v.Researched, &v.WantedItems, &v.TopTypeID, &v.TopQty, &v.TopShare, &single,
		&ttl, &ttlw, &vol, &v.Liquid7d, &v.RiskISK, &v.RiskCover, &v.HistoryCover)
	v.SingleType = single != 0
	v.TTLDays, v.TTLWeighted, v.Volatility = nullF(ttl), nullF(ttlw), nullF(vol)
	return v, err
}

// ActiveContractValues returns the valuations of active contracts.
func (d *Database) ActiveContractValues(ctx context.Context) (map[int64]ContractValue, error) {
	rows, err := d.query(ctx, `SELECT `+prefixCols("v.", valueCols)+` FROM contract_values v JOIN contracts c ON c.contract_id=v.contract_id WHERE c.active=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]ContractValue{}
	for rows.Next() {
		v, err := scanValue(rows)
		if err != nil {
			return nil, err
		}
		out[v.ContractID] = v
	}
	return out, rows.Err()
}

func (d *Database) GetContractValue(ctx context.Context, id int64) (*ContractValue, error) {
	v, err := scanValue(d.queryRow(ctx, `SELECT `+valueCols+` FROM contract_values WHERE contract_id=?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func prefixCols(p, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// ContractSale counts single-type item exchange contracts that disappeared
// before expiring, which almost always means someone accepted them.
type ContractSale struct {
	TypeID    int     `json:"type_id"`
	Contracts int     `json:"contracts"`
	Units     int64   `json:"units"`
	ISK       float64 `json:"isk"`
}

// ContractSales aggregates presumed sales since `since` (RFC3339), optionally in one region.
func (d *Database) ContractSales(ctx context.Context, since string, regionID int) (map[int]ContractSale, error) {
	q := `SELECT v.top_type_id, COUNT(*), SUM(v.top_qty), SUM(c.price) FROM contracts c JOIN contract_values v ON v.contract_id=c.contract_id
		WHERE c.active=0 AND c.type='item_exchange' AND v.single_type=1 AND v.bpcs=0 AND c.gone_at >= ? AND c.gone_at < c.date_expired`
	args := []any{since}
	if regionID > 0 {
		q += ` AND c.region_id=?`
		args = append(args, regionID)
	}
	rows, err := d.query(ctx, q+` GROUP BY v.top_type_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]ContractSale{}
	for rows.Next() {
		var s ContractSale
		if err := rows.Scan(&s.TypeID, &s.Contracts, &s.Units, &s.ISK); err != nil {
			return nil, err
		}
		out[s.TypeID] = s
	}
	return out, rows.Err()
}

// PruneContracts deletes contracts (and their items and values) that have
// been gone for more than keepDays.
func (d *Database) PruneContracts(ctx context.Context, keepDays int) (int64, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -keepDays).Format(time.RFC3339)
	sub := `SELECT contract_id FROM contracts WHERE active=0 AND gone_at < ?`
	for _, t := range []string{"contract_items", "contract_values"} {
		if _, err := d.exec(ctx, `DELETE FROM `+t+` WHERE contract_id IN (`+sub+`)`, cutoff); err != nil {
			return 0, err
		}
	}
	res, err := d.exec(ctx, `DELETE FROM contracts WHERE active=0 AND gone_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---------------------------------------------------------------------------
// Names

func (d *Database) UpsertNames(ctx context.Context, names []EveName) error {
	if len(names) == 0 {
		return nil
	}
	if err := d.upsertNamesLocal(ctx, names); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "eve_names", func(peer *Database) error {
		return peer.upsertNamesLocal(ctx, names)
	})
}

func (d *Database) upsertNamesLocal(ctx context.Context, names []EveName) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, d.rebind(`INSERT INTO eve_names (id, name, category, system_id) VALUES (?,?,?,?)
		ON CONFLICT (id) DO UPDATE SET name=CASE WHEN excluded.name <> '' THEN excluded.name ELSE eve_names.name END,
		category=excluded.category, system_id=COALESCE(excluded.system_id, eve_names.system_id)`))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, n := range names {
		var sys any
		if n.SystemID != 0 {
			sys = n.SystemID
		}
		if _, err := stmt.ExecContext(ctx, n.ID, TruncateUTF8(n.Name, 200), n.Category, sys); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Names returns stored names for ids (missing ids are absent).
func (d *Database) Names(ctx context.Context, ids []int64) (map[int64]EveName, error) {
	out := map[int64]EveName{}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := d.query(ctx, `SELECT id, name, category, COALESCE(system_id,0) FROM eve_names WHERE id IN (`+placeholders(len(chunk))+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var n EveName
			if err := rows.Scan(&n.ID, &n.Name, &n.Category, &n.SystemID); err != nil {
				rows.Close()
				return nil, err
			}
			out[n.ID] = n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// NameSystem returns the stored solar system of a station; ok is false when
// it has not been looked up yet.
func (d *Database) NameSystem(ctx context.Context, id int64) (int, bool, error) {
	var sys sql.NullInt64
	err := d.queryRow(ctx, `SELECT system_id FROM eve_names WHERE id=?`, id).Scan(&sys)
	if err == sql.ErrNoRows || (err == nil && !sys.Valid) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return max(int(sys.Int64), 0), true, nil
}

// ContractEntitiesMissingNames lists location and issuer ids of active
// contracts that have no eve_names row yet.
func (d *Database) ContractEntitiesMissingNames(ctx context.Context, limit int) ([]int64, error) {
	rows, err := d.query(ctx, `SELECT id FROM (
			SELECT start_location_id AS id FROM contracts WHERE active=1
			UNION SELECT end_location_id FROM contracts WHERE active=1
			UNION SELECT issuer_id FROM contracts WHERE active=1
		) x WHERE id > 0 AND id NOT IN (SELECT id FROM eve_names) LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CouriersMissingJumps lists active courier contracts without a route length.
func (d *Database) CouriersMissingJumps(ctx context.Context, limit int) ([]Contract, error) {
	rows, err := d.query(ctx, `SELECT `+contractCols+` FROM contracts c WHERE c.active=1 AND c.type='courier' AND c.jumps IS NULL
		ORDER BY c.reward DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contract
	for rows.Next() {
		c, err := scanContract(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetContractJumps stores a courier route length (-1 = unknown).
func (d *Database) SetContractJumps(ctx context.Context, id int64, jumps int) error {
	_, err := d.exec(ctx, `UPDATE contracts SET jumps=? WHERE contract_id=?`, jumps, id)
	return err
}

// MarkContractsAlerted records that contracts were sent to the webhook.
func (d *Database) MarkContractsAlerted(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		if _, err := d.exec(ctx, `UPDATE contracts SET alerted=1 WHERE contract_id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

// AlertedContracts returns active contracts that were already sent to the webhook.
func (d *Database) AlertedContracts(ctx context.Context) (map[int64]bool, error) {
	rows, err := d.query(ctx, `SELECT contract_id FROM contracts WHERE active=1 AND alerted=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// InsertTypeNamesIfMissing stores names of item types that are not in the
// market tree (they never overwrite existing rows).
func (d *Database) InsertTypeNamesIfMissing(ctx context.Context, types []Type) error {
	if err := d.insertTypeNamesIfMissingLocal(ctx, types); err != nil {
		return err
	}
	return d.syncToRefPeers(ctx, "types", func(peer *Database) error {
		return peer.insertTypeNamesIfMissingLocal(ctx, types)
	})
}

func (d *Database) insertTypeNamesIfMissingLocal(ctx context.Context, types []Type) error {
	for _, t := range types {
		if _, err := d.exec(ctx, `INSERT INTO types (type_id, name) VALUES (?,?) ON CONFLICT (type_id) DO NOTHING`, t.TypeID, t.Name); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// History series for liquidity

// HistorySeries returns non-outlier daily history since fromDay for many
// types in one region, keyed by type and sorted by day.
func (d *Database) HistorySeries(ctx context.Context, regionID int, typeIDs []int, fromDay string) (map[int][]HistoryRow, error) {
	out := map[int][]HistoryRow{}
	for start := 0; start < len(typeIDs); start += 500 {
		chunk := typeIDs[start:min(start+500, len(typeIDs))]
		rows, err := d.query(ctx, `SELECT type_id, day, average, highest, lowest, volume, order_count FROM market_history
			WHERE region_id=? AND day>=? AND outlier=0 AND type_id IN (`+placeholders(len(chunk))+`) ORDER BY type_id, day`,
			append([]any{regionID, fromDay}, intsToArgs(chunk)...)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			h := HistoryRow{RegionID: regionID}
			if err := rows.Scan(&h.TypeID, &h.Day, &h.Average, &h.Highest, &h.Lowest, &h.Volume, &h.OrderCount); err != nil {
				rows.Close()
				return nil, err
			}
			out[h.TypeID] = append(out[h.TypeID], h)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Daily contract index

type ContractIndexDay struct {
	Day         string   `json:"day"`
	RegionID    int      `json:"region_id"`
	PriceIndex  *float64 `json:"price_index"`
	LiquidIndex *float64 `json:"liquid_index"`
	MedianTTL   *float64 `json:"median_ttl"`
	Contracts   int      `json:"contracts"`
	Indexed     int      `json:"indexed"`
	ValueSell   float64  `json:"value_sell"`
	Profitable  int      `json:"profitable"`
	ProfitTotal float64  `json:"profit_total"`
}

func (d *Database) UpsertContractIndexDays(ctx context.Context, rows []ContractIndexDay) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, d.rebind(`INSERT INTO contract_index_daily (day, region_id, price_index, liquid_index, median_ttl,
		contracts, indexed, value_sell, profitable, profit_total) VALUES (?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (day, region_id) DO UPDATE SET price_index=excluded.price_index, liquid_index=excluded.liquid_index,
		median_ttl=excluded.median_ttl, contracts=excluded.contracts, indexed=excluded.indexed, value_sell=excluded.value_sell,
		profitable=excluded.profitable, profit_total=excluded.profit_total`))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.ExecContext(ctx, r.Day, r.RegionID, r.PriceIndex, r.LiquidIndex, r.MedianTTL, r.Contracts, r.Indexed,
			r.ValueSell, r.Profitable, r.ProfitTotal); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *Database) ContractIndexSeries(ctx context.Context, fromDay string) ([]ContractIndexDay, error) {
	rows, err := d.query(ctx, `SELECT day, region_id, price_index, liquid_index, median_ttl, contracts, indexed, value_sell, profitable, profit_total
		FROM contract_index_daily WHERE day>=? ORDER BY day`, fromDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContractIndexDay
	for rows.Next() {
		var r ContractIndexDay
		var pi, li, mt sql.NullFloat64
		if err := rows.Scan(&r.Day, &r.RegionID, &pi, &li, &mt, &r.Contracts, &r.Indexed, &r.ValueSell, &r.Profitable, &r.ProfitTotal); err != nil {
			return nil, err
		}
		r.PriceIndex, r.LiquidIndex, r.MedianTTL = nullF(pi), nullF(li), nullF(mt)
		out = append(out, r)
	}
	return out, rows.Err()
}

// LastContractScan returns when the newest contract row was seen (empty if never).
func (d *Database) LastContractScan(ctx context.Context) (string, error) {
	var s sql.NullString
	err := d.queryRow(ctx, `SELECT MAX(last_seen) FROM contracts`).Scan(&s)
	return s.String, err
}
