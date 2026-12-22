package ingestion

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"eden-index/internal/service"
)

// JobMER imports CCP's Monthly Economic Report raw data.
const JobMER = "mer"

// The MER zip is ~70 MB (most of it the kill dump); anything far larger is
// not what we expect and is refused.
const merMaxBytes = 400 << 20

// MERImporter imports the Monthly Economic Report. Reports extracted into
// local month folders (Dir/YYYYMM/, laid out like the zip: data/*.csv) are
// imported first. Months not on disk are pulled from EVE Ref's mirror
// (https://data.everef.net/ccp/mer/), which publishes a JSON index per year;
// the older CCP CDN layout is still supported as a fallback.
//
// The index also tells us which months exist, so a run does not need to probe
// months that have not been published yet.
type MERImporter struct {
	DB       *service.Database
	BaseURL  string
	UA       string
	Backfill int    // months of regional data to import on the first run
	Dir      string // local folder of extracted reports ("" = downloads only)
	HTTP     *http.Client

	indexMu    sync.Mutex
	indexCache map[int]merIndexCacheEntry
}

// merIndexCacheEntry keeps a year index briefly: new reports appear during the
// month, so an empty index from an earlier run must not be cached forever.
type merIndexCacheEntry struct {
	index merYearIndex
	at    time.Time
}

const merIndexTTL = time.Hour

func NewMERImporter(db *service.Database, dir, base, ua string, backfill int) *MERImporter {
	return &MERImporter{
		DB: db, Dir: dir, BaseURL: strings.TrimRight(base, "/"), UA: ua, Backfill: backfill,
		HTTP:       &http.Client{Timeout: 10 * time.Minute},
		indexCache: map[int]merIndexCacheEntry{},
	}
}

// merIndexFile is one entry in an EVE Ref year index.
type merIndexFile struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

// merYearIndex is the subset of /ccp/mer/<year>/index.json we use.
type merYearIndex struct {
	Files []merIndexFile `json:"files"`
}

// merSource is a report discovered via an index or the legacy URL layout.
type merSource struct {
	URL  string
	Size int64
}

// defaultURL is the legacy location for a report. EVE Ref (and mirrors that
// copy its /ccp/mer layout) puts zips under a year folder; the old CCP CDN
// puts them directly under the base.
func (m *MERImporter) defaultURL(month time.Time) string {
	name := fmt.Sprintf("EVEOnline_MER_%s.zip", month.Format("200601"))
	base := strings.TrimRight(m.BaseURL, "/")
	lower := strings.ToLower(base)
	if strings.Contains(lower, "data.everef.net") || strings.Contains(lower, "/ccp/mer") {
		return fmt.Sprintf("%s/%s/%s", base, month.Format("2006"), name)
	}
	return fmt.Sprintf("%s/%s", base, name)
}

// yearIndex loads and caches one year's EVE Ref index. A 404/403 or a
// non-JSON response means the base is not an index mirror, so the caller falls
// back to the legacy layout.
func (m *MERImporter) yearIndex(ctx context.Context, year int) (merYearIndex, error) {
	m.indexMu.Lock()
	cached, ok := m.indexCache[year]
	m.indexMu.Unlock()
	if ok && time.Since(cached.at) < merIndexTTL {
		return cached.index, nil
	}
	url := fmt.Sprintf("%s/%d/index.json", strings.TrimRight(m.BaseURL, "/"), year)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return merYearIndex{}, err
	}
	req.Header.Set("User-Agent", m.UA)
	req.Header.Set("Accept", "application/json")
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return merYearIndex{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
		m.indexMu.Lock()
		m.indexCache[year] = merIndexCacheEntry{index: merYearIndex{}, at: time.Now()}
		m.indexMu.Unlock()
		return merYearIndex{}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return merYearIndex{}, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	var idx merYearIndex
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&idx); err != nil {
		// A directory-listing HTML page or an older mirror is not an error;
		// the caller can still try the direct URL.
		m.indexMu.Lock()
		m.indexCache[year] = merIndexCacheEntry{index: merYearIndex{}, at: time.Now()}
		m.indexMu.Unlock()
		return merYearIndex{}, nil
	}
	m.indexMu.Lock()
	m.indexCache[year] = merIndexCacheEntry{index: idx, at: time.Now()}
	m.indexMu.Unlock()
	return idx, nil
}

// source finds a report in the year index, falling back to a direct URL probe
// for the old CDN. The returned bool is false when the month is not published.
func (m *MERImporter) source(ctx context.Context, month time.Time) (*merSource, bool, error) {
	name := fmt.Sprintf("EVEOnline_MER_%s.zip", month.Format("200601"))
	if m.BaseURL == "" {
		return nil, false, nil
	}
	idx, idxErr := m.yearIndex(ctx, month.Year())
	if idxErr == nil {
		for _, f := range idx.Files {
			if f.Name == name {
				u := strings.TrimSpace(f.URL)
				if u == "" {
					u = m.defaultURL(month)
				} else if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
					u = strings.TrimRight(m.BaseURL, "/") + "/" + strings.TrimLeft(u, "/")
				}
				return &merSource{URL: u, Size: f.Size}, true, nil
			}
		}
		if len(idx.Files) > 0 {
			return nil, false, nil
		}
	}
	u := m.defaultURL(month)
	ok, headErr := m.head(ctx, u)
	if ok {
		return &merSource{URL: u}, true, nil
	}
	if idxErr != nil {
		return nil, false, idxErr
	}
	if headErr != nil {
		return nil, false, headErr
	}
	return nil, false, nil
}

func (m *MERImporter) head(ctx context.Context, url string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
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
	return false, fmt.Errorf("HEAD %s: %s", url, resp.Status)
}

// Run imports the newest report (all datasets) and then backfills the
// month-only regional datasets from older reports that are not stored yet.
func (m *MERImporter) Run(ctx context.Context, rep JobReporter) error {
	if err := m.importLocal(ctx, rep); err != nil {
		return err
	}
	if m.BaseURL == "" {
		return nil
	}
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
	src, ok, err := m.source(ctx, month)
	if err != nil {
		return false, err
	}
	return ok && src != nil, nil
}

// download fetches a report into a temporary file.
func (m *MERImporter) download(ctx context.Context, month time.Time) (string, error) {
	src, ok, err := m.source(ctx, month)
	if err != nil {
		return "", err
	}
	if !ok || src == nil {
		return "", fmt.Errorf("MER %s is not published", month.Format("2006-01"))
	}
	if src.Size > merMaxBytes {
		return "", fmt.Errorf("report %s is %d MB, over the %d MB limit", src.URL, src.Size>>20, merMaxBytes>>20)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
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
		return "", fmt.Errorf("GET %s: %s", src.URL, resp.Status)
	}
	if resp.ContentLength > merMaxBytes {
		return "", fmt.Errorf("report %s is %d MB, over the %d MB limit", src.URL, resp.ContentLength>>20, merMaxBytes>>20)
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

// merLegacyFileNames maps renamed CSVs from older reports (e.g. early 2026
// used numbered prefixes) onto the canonical names in merSpecs. Without this
// the importer logs "missing from report" and skips real data.
var merLegacyFileNames = map[string]string{
	"0_mining_production_destruction.csv": "mining_production_destruction.csv",
	"1_key_economic_figures_by_region.csv": "key_economic_figures_by_region.csv",
}

func canonicalMERFileName(name string) string {
	if canonical, ok := merLegacyFileNames[name]; ok {
		return canonical
	}
	return name
}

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
	files := map[string]merFile{}
	for _, f := range zr.File {
		rawName := f.Name[strings.LastIndex(f.Name, "/")+1:]
		if strings.HasSuffix(rawName, ".csv") {
			name := canonicalMERFileName(rawName)
			if _, exists := files[name]; !exists || rawName == name {
				files[name] = f
			}
		}
	}
	return m.importFiles(ctx, rep, month, files, full)
}

// merFile is one CSV of a report, inside a zip or in an extracted folder.
type merFile interface {
	Open() (io.ReadCloser, error)
}

type diskFile string

func (f diskFile) Open() (io.ReadCloser, error) { return os.Open(string(f)) }

// localMonths finds extracted reports: folders named YYYYMM (or
// EVEOnline_MER_YYYYMM) under Dir holding the CSVs directly or in data/.
func (m *MERImporter) localMonths() (map[time.Time]map[string]merFile, error) {
	out := map[time.Time]map[string]merFile{}
	if m.Dir == "" {
		return out, nil
	}
	entries, err := os.ReadDir(m.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		month, err := time.Parse("200601", strings.TrimPrefix(e.Name(), "EVEOnline_MER_"))
		if err != nil {
			continue
		}
		files := map[string]merFile{}
		for _, sub := range []string{"", "data"} {
			dir := filepath.Join(m.Dir, e.Name(), sub)
			list, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, f := range list {
				if !f.IsDir() && strings.HasSuffix(f.Name(), ".csv") {
					name := canonicalMERFileName(f.Name())
					if _, exists := files[name]; !exists || f.Name() == name {
						files[name] = diskFile(filepath.Join(dir, f.Name()))
					}
				}
			}
		}
		if len(files) > 0 {
			out[month] = files
		}
	}
	return out, nil
}

// fingerprint changes whenever a report's files are replaced or edited.
func fingerprint(files map[string]merFile) string {
	var b strings.Builder
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if p, ok := files[n].(diskFile); ok {
			if st, err := os.Stat(string(p)); err == nil {
				fmt.Fprintf(&b, "%s:%d:%d;", n, st.Size(), st.ModTime().Unix())
			}
		}
	}
	return b.String()
}

// importLocal imports extracted reports that are new or changed on disk, oldest
// first. The newest report also refreshes the multi-year history files.
func (m *MERImporter) importLocal(ctx context.Context, rep JobReporter) error {
	local, err := m.localMonths()
	if err != nil {
		return err
	}
	months := make([]time.Time, 0, len(local))
	for mo := range local {
		months = append(months, mo)
	}
	sort.Slice(months, func(i, j int) bool { return months[i].Before(months[j]) })
	latest, _ := m.DB.GetKV(ctx, "mer_latest")
	for _, mo := range months {
		key := mo.Format("200601")
		fp := fingerprint(local[mo])
		if prev, _ := m.DB.GetKV(ctx, "mer_local:"+key); prev == fp {
			continue
		}
		rep.Progress("importing local MER " + mo.Format("2006-01"))
		if err := m.importFiles(ctx, rep, mo, local[mo], key >= latest); err != nil {
			return fmt.Errorf("local MER %s: %w", key, err)
		}
		if key > latest {
			latest = key
		}
		if err := m.DB.SetKV(ctx, "mer_local:"+key, fp); err != nil {
			return err
		}
	}
	return nil
}

// importFiles imports one report's CSVs. full also imports the multi-year
// history files (only needed from the newest report, which contains all of it).
func (m *MERImporter) importFiles(ctx context.Context, rep JobReporter, month time.Time, files map[string]merFile, full bool) error {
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
	if full {
		if f, ok := files["static_solarsystems.csv"]; ok {
			rep.Progress("importing static solar systems " + month.Format("2006-01"))
			if err := m.DB.LoadSolarSystemsFromOpen(ctx, f.Open); err != nil {
				rep.Error("MER static_solarsystems.csv", err)
			}
		}
	}
	if f, ok := files["kill_dump.csv"]; ok {
		rep.Progress("aggregating MER kill dump " + month.Format("2006-01"))
		n, err := m.importKills(ctx, f, files["static_solarsystems.csv"], month)
		if err != nil {
			rep.Error("MER kill_dump.csv", err)
		}
		rep.AddItems(n)
	}
	if full {
		if cur, _ := m.DB.GetKV(ctx, "mer_latest"); month.Format("200601") > cur {
			if err := m.DB.SetKV(ctx, "mer_latest", month.Format("200601")); err != nil {
				return err
			}
		}
	}
	return m.DB.SetKV(ctx, "mer_loaded:"+month.Format("200601"), time.Now().UTC().Format(time.RFC3339))
}

// csvRows iterates a CSV inside the zip, passing a column lookup per row.
func csvRows(f merFile, fn func(col func(string) string) error) error {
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

func (m *MERImporter) importCSV(ctx context.Context, f merFile, spec csvSpec, monthDay string) (int, error) {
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
	from, to := "9999", ""
	for k := range vals {
		from, to = min(from, k.day), max(to, k.day)
	}
	return m.storeRange(ctx, dataset, from, to, vals)
}

// storeRange replaces dataset rows from..to (inclusive) with vals.
func (m *MERImporter) storeRange(ctx context.Context, dataset, from, to string, vals map[merKey]float64) error {
	rows := make([]service.MERRow, 0, len(vals))
	for k, v := range vals {
		rows = append(rows, service.MERRow{Day: k.day, Key: k.k, Metric: k.metric, Value: v})
	}
	return m.DB.ReplaceMERDataset(ctx, dataset, from, to, rows)
}

// importKills condenses the kill dump (~700k rows a month) into daily kills
// by security band, monthly kills by region, the most destroyed hulls and the
// month's biggest battles.
func (m *MERImporter) importKills(ctx context.Context, f, systems merFile, month time.Time) (int, error) {
	type sys struct{ name, band, region string }
	sysInfo := map[string]sys{}
	if systems != nil {
		_ = csvRows(systems, func(col func(string) string) error {
			sysInfo[col("solarsystem_id")] = sys{col("solarsystem_name"), col("solarsystem_metagroup"), col("region_name")}
			return nil
		})
	}
	monthDay := month.Format("2006-01") + "-01"
	daily := map[merKey]float64{}
	region := map[merKey]float64{}
	type agg struct{ kills, lost, destroyed float64 }
	ships := map[string]*agg{}
	// A battle is every kill in one solar system within one clock hour.
	type fight struct {
		day, hour, system string
	}
	fights := map[fight]*agg{}
	err := csvRows(f, func(col func(string) string) error {
		dt := col("kill_datetime")
		if len(dt) < 13 {
			return nil
		}
		day := dt[:10]
		lost, _ := strconv.ParseFloat(col("ccp_isk_lost"), 64)
		destroyed, _ := strconv.ParseFloat(col("ccp_isk_destroyed"), 64)
		sid := col("kill_solarsystem_id")
		si, ok := sysInfo[sid]
		if !ok || si.band == "" {
			si = sys{sid, "Other", "Other"}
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
			s = &agg{}
			ships[t] = s
		}
		s.kills++
		s.lost += lost
		fk := fight{day, dt[11:13], si.name + " | " + si.region + " | " + si.band}
		b := fights[fk]
		if b == nil {
			b = &agg{}
			fights[fk] = b
		}
		b.kills++
		b.lost += lost
		b.destroyed += destroyed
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
	// Keep the 50 costliest fights with at least 25 kills.
	keys := make([]fight, 0, len(fights))
	for k, b := range fights {
		if b.kills >= 25 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return fights[keys[i]].lost > fights[keys[j]].lost })
	battles := map[merKey]float64{}
	for _, k := range keys[:min(50, len(keys))] {
		b := fights[k]
		key := k.hour + ":00 | " + k.system
		battles[merKey{k.day, key, "kills"}] = b.kills
		battles[merKey{k.day, key, "isk_lost"}] = b.lost
		battles[merKey{k.day, key, "isk_destroyed"}] = b.destroyed
	}
	// Replace the whole month so rows from an earlier import never linger.
	monthEnd := month.AddDate(0, 1, -1).Format("2006-01-02")
	for ds, vals := range map[string]map[merKey]float64{"kills_daily": daily, "kills_region": region, "kills_ship": top, "battles": battles} {
		if err := m.storeRange(ctx, ds, monthDay, monthEnd, vals); err != nil {
			return 0, err
		}
	}
	return len(daily) + len(region) + len(top) + len(battles), nil
}
