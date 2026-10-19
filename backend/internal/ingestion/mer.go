package ingestion

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"eden-index/internal/service"
)

// JobMER imports CCP's Monthly Economic Report raw data.
const JobMER = "mer"

// The MER zip is ~70 MB (most of it the kill dump); anything far larger is
// not what we expect and is refused.
const merMaxBytes = 400 << 20

// MERImporter downloads and imports the Monthly Economic Report. CCP publishes
// it as https://web.ccpgamescdn.com/aws/community/EVEOnline_MER_YYYYMM.zip a
// couple of weeks into the following month.
type MERImporter struct {
	DB       *service.Database
	BaseURL  string
	UA       string
	Backfill int // months of regional data to import on the first run
	HTTP     *http.Client
}

func NewMERImporter(db *service.Database, base, ua string, backfill int) *MERImporter {
	return &MERImporter{DB: db, BaseURL: base, UA: ua, Backfill: backfill, HTTP: &http.Client{Timeout: 10 * time.Minute}}
}

func (m *MERImporter) url(month time.Time) string {
	return fmt.Sprintf("%s/EVEOnline_MER_%s.zip", m.BaseURL, month.Format("200601"))
}

// Run imports the newest report (all datasets) and then backfills the
// month-only regional datasets from older reports that are not stored yet.
func (m *MERImporter) Run(ctx context.Context, rep JobReporter) error {
	now := time.Now().UTC()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var latest time.Time
	for i := 1; i <= 3; i++ {
		mo := first.AddDate(0, -i, 0)
		if done, _ := m.DB.GetKV(ctx, "mer_loaded:"+mo.Format("200601")); done != "" {
			latest = mo
			break
		}
		ok, err := m.exists(ctx, mo)
		if err != nil {
			return err
		}
		if ok {
			rep.Progress("importing MER " + mo.Format("2006-01"))
			if err := m.importMonth(ctx, rep, mo, true); err != nil {
				return fmt.Errorf("MER %s: %w", mo.Format("2006-01"), err)
			}
			latest = mo
			break
		}
	}
	if latest.IsZero() {
		rep.Progress("no MER published in the last three months")
		return nil
	}
	for i := 1; i < m.Backfill; i++ {
		mo := latest.AddDate(0, -i, 0)
		key := mo.Format("200601")
		if done, _ := m.DB.GetKV(ctx, "mer_loaded:"+key); done != "" {
			continue
		}
		if missing, _ := m.DB.GetKV(ctx, "mer_missing:"+key); missing != "" {
			continue
		}
		ok, err := m.exists(ctx, mo)
		if err != nil {
			rep.Error("MER "+key, err)
			continue
		}
		if !ok {
			_ = m.DB.SetKV(ctx, "mer_missing:"+key, time.Now().UTC().Format(time.RFC3339))
			continue
		}
		rep.Progress("backfilling MER " + mo.Format("2006-01"))
		if err := m.importMonth(ctx, rep, mo, false); err != nil {
			rep.Error("MER "+key, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	rep.Progress("latest MER " + latest.Format("2006-01"))
	return nil
}

func (m *MERImporter) exists(ctx context.Context, month time.Time) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, m.url(month), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", m.UA)
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return true, nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden:
		// S3-backed CDNs answer 403 for keys that don't exist.
		return false, nil
	}
	return false, fmt.Errorf("HEAD %s: %s", m.url(month), resp.Status)
}

// download fetches a report into a temporary file.
func (m *MERImporter) download(ctx context.Context, month time.Time) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url(month), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", m.UA)
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", m.url(month), resp.Status)
	}
	f, err := os.CreateTemp("", "eden-mer-*.zip")
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, merMaxBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > merMaxBytes {
		err = fmt.Errorf("report larger than %d MB", merMaxBytes>>20)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// csvSpec maps one MER CSV onto a dataset. Each row yields one value per
// metric column, or a single value named by metricCol when that is set.
type csvSpec struct {
	file, dataset string
	dayCol        string   // date column; empty for single-month files
	keys          []string // columns joined into the row key
	metrics       []string
	metricCol     string
	valueCol      string
	history       bool // multi-year file: imported from the newest report only
}

var merSpecs = []csvSpec{
	{file: "money_supply.csv", dataset: "money_supply", dayCol: "history_date", history: true,
		metrics: []string{"character_isk", "corporation_isk", "total_isk", "isk_velocity", "isk_velocity_wo_accessories"}},
	{file: "mining_production_destruction.csv", dataset: "mpd", dayCol: "history_date", keys: []string{"location_metagroup"}, history: true,
		metrics: []string{"mined_value", "produced_value", "destroyed_value"}},
	{file: "mining_history_by_security_band.csv", dataset: "mining_band", dayCol: "history_date", keys: []string{"security_band"}, history: true,
		metrics: miningMetrics},
	{file: "moon_materials_history_by_class.csv", dataset: "moon_class", dayCol: "history_date", keys: []string{"moon_class"}, history: true,
		metricCol: "source", valueCol: "quantity"},
	{file: "sinks_and_faucets_history.csv", dataset: "sinks_faucets", dayCol: "history_date", keys: []string{"entry_name"}, history: true,
		metrics: []string{"entry_sink_value", "entry_faucet_value"}},
	{file: "commodity_sinks_and_faucets_history.csv", dataset: "commodity_faucets", dayCol: "history_date", keys: []string{"group_name"}, history: true,
		metricCol: "-", valueCol: "group_value"},
	{file: "economy_indices_details.csv", dataset: "indices", dayCol: "history_date", keys: []string{"primary_index", "sub_index"}, history: true,
		metrics: []string{"price_change", "total_value", "price_change_weighted"}},
	{file: "key_economic_figures_by_region.csv", dataset: "region_figures", keys: []string{"region_name"},
		metrics: []string{"destroyed_value", "mined_value", "produced_value", "trade_value", "loyalty_points", "npc_bounties"}},
	{file: "mining_by_region.csv", dataset: "mining_region", keys: []string{"region_name"}, metrics: miningMetrics},
	{file: "moon_materials_by_region.csv", dataset: "moon_region", keys: []string{"region_name"}, metricCol: "source", valueCol: "quantity"},
}

var miningMetrics = []string{"asteroid_volume_mined", "gas_volume_mined", "ice_volume_mined", "moon_volume_mined",
	"asteroid_volume_wasted", "gas_volume_wasted", "ice_volume_wasted", "moon_volume_wasted"}

// importMonth imports one report. full also imports the multi-year history
// files (only needed from the newest report, which contains all of it).
func (m *MERImporter) importMonth(ctx context.Context, rep JobReporter, month time.Time, full bool) error {
	path, err := m.download(ctx, month)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		name := f.Name[strings.LastIndex(f.Name, "/")+1:]
		if strings.HasSuffix(name, ".csv") {
			files[name] = f
		}
	}
	monthDay := month.Format("2006-01") + "-01"
	for _, spec := range merSpecs {
		if spec.history && !full {
			continue
		}
		f, ok := files[spec.file]
		if !ok {
			rep.Error("MER "+month.Format("200601"), fmt.Errorf("%s missing from report", spec.file))
			continue
		}
		n, err := m.importCSV(ctx, f, spec, monthDay)
		if err != nil {
			rep.Error("MER "+spec.file, err)
			continue
		}
		rep.AddItems(n)
	}
	if f, ok := files["kill_dump.csv"]; ok {
		rep.Progress("aggregating MER kill dump " + month.Format("2006-01"))
		n, err := m.importKills(ctx, f, files["static_solarsystems.csv"], monthDay)
		if err != nil {
			rep.Error("MER kill_dump.csv", err)
		}
		rep.AddItems(n)
	}
	return m.DB.SetKV(ctx, "mer_loaded:"+month.Format("200601"), time.Now().UTC().Format(time.RFC3339))
}

// csvRows iterates a CSV inside the zip, passing a column lookup per row.
func csvRows(f *zip.File, fn func(col func(string) string) error) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	cr := csv.NewReader(rc)
	cr.ReuseRecord = true
	cr.FieldsPerRecord = -1
	hdr, err := cr.Read()
	if err != nil {
		return err
	}
	idx := map[string]int{}
	for i, h := range hdr {
		idx[strings.TrimSpace(strings.TrimPrefix(h, string(rune(0xFEFF))))] = i
	}
	var rec []string
	col := func(name string) string {
		if i, ok := idx[name]; ok && i < len(rec) {
			return rec[i]
		}
		return ""
	}
	for {
		rec, err = cr.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := fn(col); err != nil {
			return err
		}
	}
}

type merKey struct{ day, k, metric string }

func (m *MERImporter) importCSV(ctx context.Context, f *zip.File, spec csvSpec, monthDay string) (int, error) {
	vals := map[merKey]float64{}
	err := csvRows(f, func(col func(string) string) error {
		day := monthDay
		if spec.dayCol != "" {
			day = col(spec.dayCol)
			if len(day) < 10 {
				return nil
			}
			day = day[:10]
		}
		parts := make([]string, len(spec.keys))
		for i, k := range spec.keys {
			parts[i] = strings.TrimSpace(col(k))
		}
		key := strings.Join(parts, " | ")
		if spec.metricCol != "" {
			metric := "value"
			if spec.metricCol != "-" {
				metric = col(spec.metricCol)
			}
			if v, err := strconv.ParseFloat(col(spec.valueCol), 64); err == nil {
				vals[merKey{day, key, metric}] += v
			}
			return nil
		}
		for _, mt := range spec.metrics {
			if v, err := strconv.ParseFloat(col(mt), 64); err == nil {
				vals[merKey{day, key, mt}] += v
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(vals), m.store(ctx, spec.dataset, vals)
}

func (m *MERImporter) store(ctx context.Context, dataset string, vals map[merKey]float64) error {
	if len(vals) == 0 {
		return nil
	}
	rows := make([]service.MERRow, 0, len(vals))
	from, to := "9999", ""
	for k, v := range vals {
		rows = append(rows, service.MERRow{Day: k.day, Key: k.k, Metric: k.metric, Value: v})
		from, to = min(from, k.day), max(to, k.day)
	}
	return m.DB.ReplaceMERDataset(ctx, dataset, from, to, rows)
}

// importKills condenses the kill dump (~700k rows a month) into daily kills
// by security band, monthly kills by region, and the most destroyed hulls.
func (m *MERImporter) importKills(ctx context.Context, f, systems *zip.File, monthDay string) (int, error) {
	type sys struct{ band, region string }
	sysInfo := map[string]sys{}
	if systems != nil {
		_ = csvRows(systems, func(col func(string) string) error {
			sysInfo[col("solarsystem_id")] = sys{col("solarsystem_metagroup"), col("region_name")}
			return nil
		})
	}
	daily := map[merKey]float64{}
	region := map[merKey]float64{}
	type ship struct{ kills, lost float64 }
	ships := map[string]*ship{}
	err := csvRows(f, func(col func(string) string) error {
		dt := col("kill_datetime")
		if len(dt) < 10 {
			return nil
		}
		day := dt[:10]
		lost, _ := strconv.ParseFloat(col("ccp_isk_lost"), 64)
		destroyed, _ := strconv.ParseFloat(col("ccp_isk_destroyed"), 64)
		si, ok := sysInfo[col("kill_solarsystem_id")]
		if !ok || si.band == "" {
			si = sys{"Other", "Other"}
		}
		daily[merKey{day, si.band, "kills"}]++
		daily[merKey{day, si.band, "isk_lost"}] += lost
		daily[merKey{day, si.band, "isk_destroyed"}] += destroyed
		region[merKey{monthDay, si.region, "kills"}]++
		region[merKey{monthDay, si.region, "isk_lost"}] += lost
		region[merKey{monthDay, si.region, "isk_destroyed"}] += destroyed
		t := col("victim_ship_type_id")
		s := ships[t]
		if s == nil {
			s = &ship{}
			ships[t] = s
		}
		s.kills++
		s.lost += lost
		return nil
	})
	if err != nil {
		return 0, err
	}
	// Keep the 200 hulls with the most ISK lost.
	ids := make([]string, 0, len(ships))
	for id := range ships {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ships[ids[i]].lost > ships[ids[j]].lost })
	top := map[merKey]float64{}
	for _, id := range ids[:min(200, len(ids))] {
		top[merKey{monthDay, id, "kills"}] = ships[id].kills
		top[merKey{monthDay, id, "isk_lost"}] = ships[id].lost
	}
	for ds, vals := range map[string]map[merKey]float64{"kills_daily": daily, "kills_region": region, "kills_ship": top} {
		if err := m.store(ctx, ds, vals); err != nil {
			return 0, err
		}
	}
	return len(daily) + len(region) + len(top), nil
}
