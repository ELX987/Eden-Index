package service

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// economicsSchema stores CCP Monthly Economic Report (MER) data. The MER ships
// a dozen CSVs of very different shapes, so they are kept in one long table:
// one row per (dataset, day, key, metric). Monthly datasets use the first day
// of the month as their day.
const economicsSchema = `
CREATE TABLE IF NOT EXISTS mer_series (
    dataset  TEXT NOT NULL,
    day      TEXT NOT NULL,
    k        TEXT NOT NULL,
    metric   TEXT NOT NULL,
    value    DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (dataset, day, k, metric)
);
`

// MERRow is one value of an MER dataset.
type MERRow struct {
	Day    string  `json:"day"`
	Key    string  `json:"key"`
	Metric string  `json:"metric"`
	Value  float64 `json:"value"`
}

// ReplaceMERDataset swaps all rows of dataset between fromDay and toDay
// (inclusive) for rows, in one transaction.
func (d *Database) ReplaceMERDataset(ctx context.Context, dataset, fromDay, toDay string, rows []MERRow) error {
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, d.rebind(`DELETE FROM mer_series WHERE dataset=? AND day>=? AND day<=?`), dataset, fromDay, toDay); err != nil {
		return err
	}
	// Multi-row inserts keep a 100k-row dataset to a few hundred statements.
	const batch = 200
	for start := 0; start < len(rows); start += batch {
		part := rows[start:min(start+batch, len(rows))]
		var b strings.Builder
		b.WriteString(`INSERT INTO mer_series (dataset, day, k, metric, value) VALUES `)
		args := make([]any, 0, len(part)*5)
		for i, r := range part {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("(?,?,?,?,?)")
			args = append(args, dataset, r.Day, r.Key, r.Metric, r.Value)
		}
		b.WriteString(` ON CONFLICT (dataset, day, k, metric) DO UPDATE SET value=excluded.value`)
		if _, err := tx.ExecContext(ctx, d.rebind(b.String()), args...); err != nil {
			return fmt.Errorf("insert %s: %w", dataset, err)
		}
	}
	return tx.Commit()
}

// MERDatasetInfo summarises what is stored for one dataset.
type MERDatasetInfo struct {
	Dataset string `json:"dataset"`
	From    string `json:"from"`
	To      string `json:"to"`
	Rows    int64  `json:"rows"`
}

func (d *Database) MERDatasets(ctx context.Context) ([]MERDatasetInfo, error) {
	rows, err := d.query(ctx, `SELECT dataset, MIN(day), MAX(day), COUNT(*) FROM mer_series GROUP BY dataset ORDER BY dataset`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MERDatasetInfo
	for rows.Next() {
		var i MERDatasetInfo
		if err := rows.Scan(&i.Dataset, &i.From, &i.To, &i.Rows); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// MERSeries returns a dataset between two days (inclusive, "" = open). With
// bucket "month" values are combined per calendar month: "sum" for flows,
// "avg" for rates, "last" for stocks such as the money supply. metrics and
// keys optionally restrict the result.
func (d *Database) MERSeries(ctx context.Context, dataset, from, to, bucket, agg string, metrics, keys []string) ([]MERRow, error) {
	q := `SELECT day, k, metric, value FROM mer_series WHERE dataset=?`
	args := []any{dataset}
	if from != "" {
		q += ` AND day>=?`
		args = append(args, from)
	}
	if to != "" {
		q += ` AND day<=?`
		args = append(args, to)
	}
	if len(metrics) > 0 {
		q += ` AND metric IN (` + placeholders(len(metrics)) + `)`
		for _, m := range metrics {
			args = append(args, m)
		}
	}
	if len(keys) > 0 {
		q += ` AND k IN (` + placeholders(len(keys)) + `)`
		for _, k := range keys {
			args = append(args, k)
		}
	}
	q += ` ORDER BY day`
	rows, err := d.query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var raw []MERRow
	for rows.Next() {
		var r MERRow
		if err := rows.Scan(&r.Day, &r.Key, &r.Metric, &r.Value); err != nil {
			return nil, err
		}
		raw = append(raw, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if bucket != "month" {
		return raw, nil
	}
	type gk struct{ month, k, metric string }
	type acc struct {
		sum, last float64
		n         int
	}
	groups := map[gk]*acc{}
	var order []gk
	for _, r := range raw {
		g := gk{r.Day[:7], r.Key, r.Metric}
		a := groups[g]
		if a == nil {
			a = &acc{}
			groups[g] = a
			order = append(order, g)
		}
		a.sum += r.Value
		a.last = r.Value // rows are ordered by day
		a.n++
	}
	out := make([]MERRow, 0, len(order))
	for _, g := range order {
		a := groups[g]
		v := a.sum
		switch agg {
		case "avg":
			v = a.sum / float64(a.n)
		case "last":
			v = a.last
		}
		out = append(out, MERRow{Day: g.month + "-01", Key: g.k, Metric: g.metric, Value: v})
	}
	return out, nil
}

// LatestMERValue returns the most recent value of dataset/metric (any key).
func (d *Database) LatestMERValue(ctx context.Context, dataset, metric string) (day string, value float64, err error) {
	err = d.queryRow(ctx, `SELECT day, value FROM mer_series WHERE dataset=? AND metric=? ORDER BY day DESC LIMIT 1`,
		dataset, metric).Scan(&day, &value)
	if err == sql.ErrNoRows {
		return "", 0, nil
	}
	return day, value, err
}

// ---------------------------------------------------------------------------
// Regional trade totals from ESI market history

// RegionTrade is what traded in one region over a period, summed over every
// item whose daily history Eden Index holds.
type RegionTrade struct {
	RegionID int     `json:"region_id"`
	Name     string  `json:"name"`
	ISK      float64 `json:"isk"`   // Σ average price × units
	Units    int64   `json:"units"` // Σ units traded
	M3       float64 `json:"m3"`    // Σ units × packaged volume (where known)
	Types    int     `json:"types"` // distinct items with trades
	// PLEX is traded on the global market but still appears in regional
	// history when ESI returns it. These fields make the non-PLEX split exact.
	PlexISK      float64 `json:"plex_isk"`
	PlexUnits    int64   `json:"plex_units"`
	NonPlexISK   float64 `json:"non_plex_isk"`
	NonPlexUnits int64   `json:"non_plex_units"`
}

// RegionTradeTotals sums market history from fromDay through toDay per
// region. Outlier days (price spikes flagged at ingestion) are excluded so a
// single manipulated trade cannot inflate the ISK totals.
func (d *Database) RegionTradeTotals(ctx context.Context, fromDay, toDay string) ([]RegionTrade, error) {
	rows, err := d.query(ctx, `SELECT h.region_id, COALESCE(r.name,''), SUM(h.average*h.volume), SUM(h.volume),
			SUM(h.volume*COALESCE(NULLIF(t.packaged_volume, 0), t.volume, 0)), COUNT(DISTINCT h.type_id),
			SUM(CASE WHEN h.type_id = ? THEN h.average*h.volume ELSE 0 END),
			SUM(CASE WHEN h.type_id = ? THEN h.volume ELSE 0 END)
		FROM market_history h
		JOIN regions r ON r.region_id = h.region_id
		LEFT JOIN types t ON t.type_id = h.type_id
		WHERE h.day >= ? AND h.day <= ? AND h.outlier = 0
		GROUP BY h.region_id, r.name`, PlexTypeID, PlexTypeID, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RegionTrade
	for rows.Next() {
		var t RegionTrade
		var units, plexUnits sql.NullFloat64
		if err := rows.Scan(&t.RegionID, &t.Name, &t.ISK, &units, &t.M3, &t.Types,
			&t.PlexISK, &plexUnits); err != nil {
			return nil, err
		}
		t.Units = int64(units.Float64)
		t.PlexUnits = int64(plexUnits.Float64)
		t.NonPlexISK = t.ISK - t.PlexISK
		t.NonPlexUnits = t.Units - t.PlexUnits
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ISK > out[j].ISK })
	return out, rows.Err()
}

// LatestHistoryDay is the most recent day in market history ("" if none).
func (d *Database) LatestHistoryDay(ctx context.Context) (string, error) {
	var day sql.NullString
	err := d.queryRow(ctx, `SELECT MAX(day) FROM market_history WHERE region_id=?`, ReferenceRegion).Scan(&day)
	return day.String, err
}

// TopOrderedTypes returns the n items with the most live orders in a region.
func (d *Database) TopOrderedTypes(ctx context.Context, regionID, n int) ([]int, error) {
	rows, err := d.query(ctx, `SELECT s.type_id FROM market_snapshots s
		JOIN regions r ON r.region_id = s.region_id AND r.last_snapshot_day = s.day
		WHERE s.region_id=? ORDER BY s.sell_orders + s.buy_orders DESC, s.type_id LIMIT ?`, regionID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// TypesNeedingDetails lists traded items whose packaged volume is not loaded
// yet (it is needed for m³ traded totals).
func (d *Database) TypesNeedingDetails(ctx context.Context, limit int) ([]int, error) {
	rows, err := d.query(ctx, `SELECT t.type_id FROM types t
		WHERE (t.details_at IS NULL OR t.details_at = '')
		AND EXISTS (SELECT 1 FROM market_history h WHERE h.type_id = t.type_id)
		ORDER BY t.type_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
