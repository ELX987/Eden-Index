package ingestion

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"eden-index/internal/service"
)

const (
	defaultZkillArchiveBase      = "https://r2z2.zkillboard.com"
	defaultZkillArchiveUserAgent = "EdenIndex/1.0"
	zkillArchiveDayLayout        = "20060102"

	zkillArchiveMaxDaysDefault   = 2
	zkillArchiveMaxDaysCap       = 30
	zkillArchiveMaxArchiveBytes  = int64(512 << 20)
	zkillArchiveMaxTotalsBytes   = int64(8 << 20)
	zkillArchiveMaxIndexBytes    = int64(64 << 20)
	zkillArchiveMaxKillmailsDay  = 200000
	zkillArchiveMaxCatchupDays   = 366 * 5
	zkillArchiveMaxNameIDs       = 150000
	zkillArchiveNameChunkSize    = 1000
	zkillArchiveMaxWarnings      = 50
	zkillArchiveHTTPAttempts     = 3
	zkillArchiveRetryAfterCap    = 60 * time.Second
	zkillArchiveDefaultMaxImport = 2000
	zkillArchiveSource           = "zkill-archive"

	zkillArchiveKVLastDay     = "zkill_archive_last_day"
	zkillArchiveKVStart       = "zkill_archive_start"
	zkillArchiveKVDayPrefix   = "zkill_archive_day:"
	zkillArchiveKVErrorPrefix = "zkill_archive_error:"
)

var zkillArchiveDayPattern = regexp.MustCompile(`^\d{8}$`)

// ZkillArchiveOptions configures the daily zKillboard R2Z2 archive importer.
type ZkillArchiveOptions struct {
	BaseURL         string       // default https://r2z2.zkillboard.com
	Dir             string       // cache directory; empty => os.TempDir()/eden-zkill-archives
	StartDay        string       // YYYYMMDD; empty => yesterday UTC (daily going forward)
	MaxDaysPerRun   int          // default 2, clamped 1..30
	MaxArchiveBytes int64        // safety cap for a raw archive (default 512<<20)
	UserAgent       string       // descriptive User-Agent; default EdenIndex/1.0
	HTTPClient      *http.Client // optional HTTP client
	Now             func() time.Time
}

// ZkillArchiveImporter pulls zKillboard's daily full killmail archive from R2Z2.
type ZkillArchiveImporter struct {
	DB     *service.Database
	Combat *service.Combat
	ESI    *ESIClient
	Opt    ZkillArchiveOptions
}

// ArchiveDayResult is the persisted and returned result for one archive day.
type ArchiveDayResult struct {
	Day           string   `json:"day"`
	Status        string   `json:"status"` // completed|skipped|failed|empty
	KillmailCount int      `json:"killmail_count"`
	BattleCount   int      `json:"battle_count"`
	InvalidCount  int      `json:"invalid_count"`
	NewKillmails  int      `json:"new_killmails"`
	MergedInto    []int    `json:"merged_into,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
	RawURL        string   `json:"raw_url,omitempty"`
	Error         string   `json:"error,omitempty"`
	CompletedAt   string   `json:"completed_at,omitempty"`
}

// NewZkillArchiveImporter builds an archive importer with documented defaults.
func NewZkillArchiveImporter(db *service.Database, combat *service.Combat, esi *ESIClient, opt ZkillArchiveOptions) *ZkillArchiveImporter {
	if strings.TrimSpace(opt.BaseURL) == "" {
		opt.BaseURL = defaultZkillArchiveBase
	} else {
		opt.BaseURL = strings.TrimRight(strings.TrimSpace(opt.BaseURL), "/")
	}
	if strings.TrimSpace(opt.Dir) == "" {
		opt.Dir = filepath.Join(os.TempDir(), "eden-zkill-archives")
	}
	if opt.MaxDaysPerRun <= 0 {
		opt.MaxDaysPerRun = zkillArchiveMaxDaysDefault
	}
	if opt.MaxDaysPerRun > zkillArchiveMaxDaysCap {
		opt.MaxDaysPerRun = zkillArchiveMaxDaysCap
	}
	if opt.MaxArchiveBytes <= 0 {
		opt.MaxArchiveBytes = zkillArchiveMaxArchiveBytes
	}
	if strings.TrimSpace(opt.UserAgent) == "" {
		opt.UserAgent = defaultZkillArchiveUserAgent
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	return &ZkillArchiveImporter{DB: db, Combat: combat, ESI: esi, Opt: opt}
}

type zkillArchiveNoopReporter struct{}

func (zkillArchiveNoopReporter) Progress(string)     {}
func (zkillArchiveNoopReporter) Error(string, error) {}
func (zkillArchiveNoopReporter) AddItems(int)        {}

type zkillArchiveWarnings struct {
	items []string
}

func (w *zkillArchiveWarnings) add(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" || len(w.items) >= zkillArchiveMaxWarnings {
		return
	}
	for _, existing := range w.items {
		if existing == msg {
			return
		}
	}
	w.items = append(w.items, msg)
}

func (w *zkillArchiveWarnings) list() []string {
	if len(w.items) == 0 {
		return nil
	}
	out := make([]string, len(w.items))
	copy(out, w.items)
	return out
}

func (z *ZkillArchiveImporter) baseURL() string {
	if z != nil && strings.TrimSpace(z.Opt.BaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(z.Opt.BaseURL), "/")
	}
	return defaultZkillArchiveBase
}

func (z *ZkillArchiveImporter) dir() string {
	if z != nil && strings.TrimSpace(z.Opt.Dir) != "" {
		return z.Opt.Dir
	}
	return filepath.Join(os.TempDir(), "eden-zkill-archives")
}

func (z *ZkillArchiveImporter) maxDaysPerRun() int {
	n := zkillArchiveMaxDaysDefault
	if z != nil && z.Opt.MaxDaysPerRun > 0 {
		n = z.Opt.MaxDaysPerRun
	}
	if n < 1 {
		n = 1
	}
	if n > zkillArchiveMaxDaysCap {
		n = zkillArchiveMaxDaysCap
	}
	return n
}

func (z *ZkillArchiveImporter) maxArchiveBytes() int64 {
	if z != nil && z.Opt.MaxArchiveBytes > 0 {
		return z.Opt.MaxArchiveBytes
	}
	return zkillArchiveMaxArchiveBytes
}

func (z *ZkillArchiveImporter) userAgent() string {
	if z != nil && strings.TrimSpace(z.Opt.UserAgent) != "" {
		return strings.TrimSpace(z.Opt.UserAgent)
	}
	return defaultZkillArchiveUserAgent
}

func (z *ZkillArchiveImporter) httpClient() *http.Client {
	if z != nil && z.Opt.HTTPClient != nil {
		return z.Opt.HTTPClient
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

func (z *ZkillArchiveImporter) now() time.Time {
	if z != nil && z.Opt.Now != nil {
		return z.Opt.Now().UTC()
	}
	return time.Now().UTC()
}

func (z *ZkillArchiveImporter) database() *service.Database {
	if z == nil {
		return nil
	}
	if z.DB != nil {
		return z.DB
	}
	if z.Combat != nil {
		return z.Combat.DB
	}
	return nil
}

func (z *ZkillArchiveImporter) validateBaseURL() error {
	raw := z.baseURL()
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("zkill archive importer: invalid BaseURL %q", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("zkill archive importer: unsupported BaseURL scheme %q", u.Scheme)
	}
	return nil
}

func (z *ZkillArchiveImporter) validateForImport() error {
	if z == nil {
		return errors.New("zkill archive importer is nil")
	}
	if z.database() == nil {
		return errors.New("zkill archive importer: database is not configured")
	}
	if z.Combat == nil {
		return errors.New("zkill archive importer: combat service is not configured")
	}
	return z.validateBaseURL()
}

func zkillArchiveDayKey(day string) string   { return zkillArchiveKVDayPrefix + day }
func zkillArchiveErrorKey(day string) string { return zkillArchiveKVErrorPrefix + day }

func zkillArchiveParseDay(day string) (time.Time, error) {
	day = strings.TrimSpace(day)
	if !zkillArchiveDayPattern.MatchString(day) {
		return time.Time{}, fmt.Errorf("day %q must be YYYYMMDD", day)
	}
	t, err := time.Parse(zkillArchiveDayLayout, day)
	if err != nil || t.Format(zkillArchiveDayLayout) != day {
		return time.Time{}, fmt.Errorf("day %q is not a valid UTC date", day)
	}
	return t.UTC(), nil
}

func zkillArchiveAgeDays(day, today string) int {
	d, err1 := zkillArchiveParseDay(day)
	t, err2 := zkillArchiveParseDay(today)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(t.Sub(d) / (24 * time.Hour))
}

func zkillArchiveTrimJSON(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	return bytes.TrimSpace(data)
}

func zkillArchiveStartsWithObject(data []byte) bool {
	data = zkillArchiveTrimJSON(data)
	return len(data) > 0 && data[0] == '{'
}

func zkillArchiveFileStartsWithObject(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return false, err
	}
	return zkillArchiveStartsWithObject(buf[:n]), nil
}

func zkillArchiveCachedFileValid(path string, maxBytes int64) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > maxBytes {
		return false
	}
	ok, err := zkillArchiveFileStartsWithObject(path)
	return err == nil && ok
}

func zkillArchiveWriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".zkill-archive-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func zkillArchiveErrorBody(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, 512))
	return sanitizeErrorMessage(errors.New(strings.TrimSpace(string(b))))
}

func zkillArchiveSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (z *ZkillArchiveImporter) retryWait(h http.Header, attempt, status int) time.Duration {
	if status == http.StatusTooManyRequests {
		if raw := strings.TrimSpace(h.Get("Retry-After")); raw != "" {
			if secs, err := strconv.Atoi(raw); err == nil {
				if secs < 0 {
					secs = 0
				}
				d := time.Duration(secs) * time.Second
				if d > zkillArchiveRetryAfterCap {
					d = zkillArchiveRetryAfterCap
				}
				return d
			}
			if t, err := http.ParseTime(raw); err == nil {
				d := t.Sub(z.now())
				if d < 0 {
					d = 0
				}
				if d > zkillArchiveRetryAfterCap {
					d = zkillArchiveRetryAfterCap
				}
				return d
			}
		}
		return time.Second
	}
	return time.Duration(attempt) * time.Second
}

func (z *ZkillArchiveImporter) httpGet(ctx context.Context, targetURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", z.userAgent())
	req.Header.Set("Accept", "application/json")
	return z.httpClient().Do(req)
}

func (z *ZkillArchiveImporter) fetchBytes(ctx context.Context, targetURL string, maxBytes int64) ([]byte, error) {
	var lastErr error
	for attempt := 1; attempt <= zkillArchiveHTTPAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resp, err := z.httpGet(ctx, targetURL)
		if err != nil {
			lastErr = err
			if attempt < zkillArchiveHTTPAttempts && ctx.Err() == nil {
				if serr := zkillArchiveSleep(ctx, time.Duration(attempt)*time.Second); serr != nil {
					return nil, serr
				}
				continue
			}
			return nil, fmt.Errorf("fetch %s: %w", targetURL, err)
		}
		status := resp.StatusCode
		switch {
		case status == http.StatusOK:
			data, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
			resp.Body.Close()
			if rerr != nil {
				lastErr = rerr
				if attempt < zkillArchiveHTTPAttempts && ctx.Err() == nil {
					if serr := zkillArchiveSleep(ctx, time.Duration(attempt)*time.Second); serr != nil {
						return nil, serr
					}
					continue
				}
				return nil, fmt.Errorf("read %s: %w", targetURL, rerr)
			}
			if int64(len(data)) > maxBytes {
				return nil, fmt.Errorf("%s exceeds maximum size of %d bytes", targetURL, maxBytes)
			}
			return data, nil
		case status == http.StatusNotFound:
			msg := zkillArchiveErrorBody(resp.Body)
			resp.Body.Close()
			if msg != "" {
				return nil, fmt.Errorf("not found (404): %s: %s", targetURL, msg)
			}
			return nil, fmt.Errorf("not found (404): %s", targetURL)
		case status == http.StatusTooManyRequests || status >= 500:
			msg := zkillArchiveErrorBody(resp.Body)
			wait := z.retryWait(resp.Header, attempt, status)
			resp.Body.Close()
			if msg != "" {
				lastErr = fmt.Errorf("%s returned %d: %s", targetURL, status, msg)
			} else {
				lastErr = fmt.Errorf("%s returned %d", targetURL, status)
			}
			if attempt < zkillArchiveHTTPAttempts && ctx.Err() == nil {
				if serr := zkillArchiveSleep(ctx, wait); serr != nil {
					return nil, serr
				}
				continue
			}
			return nil, lastErr
		default:
			msg := zkillArchiveErrorBody(resp.Body)
			resp.Body.Close()
			if msg != "" {
				return nil, fmt.Errorf("%s returned %d: %s", targetURL, status, msg)
			}
			return nil, fmt.Errorf("%s returned %d", targetURL, status)
		}
	}
	return nil, lastErr
}

func (z *ZkillArchiveImporter) downloadRaw(ctx context.Context, rawURL, targetPath string, maxBytes int64) error {
	dir := filepath.Dir(targetPath)
	var lastErr error
	for attempt := 1; attempt <= zkillArchiveHTTPAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		resp, err := z.httpGet(ctx, rawURL)
		if err != nil {
			lastErr = err
			if attempt < zkillArchiveHTTPAttempts && ctx.Err() == nil {
				if serr := zkillArchiveSleep(ctx, time.Duration(attempt)*time.Second); serr != nil {
					return serr
				}
				continue
			}
			return fmt.Errorf("fetch %s: %w", rawURL, err)
		}
		status := resp.StatusCode
		if status != http.StatusOK {
			msg := zkillArchiveErrorBody(resp.Body)
			wait := z.retryWait(resp.Header, attempt, status)
			resp.Body.Close()
			switch {
			case status == http.StatusNotFound:
				return fmt.Errorf("archive not available (404): %s", rawURL)
			case status == http.StatusTooManyRequests || status >= 500:
				if msg != "" {
					lastErr = fmt.Errorf("%s returned %d: %s", rawURL, status, msg)
				} else {
					lastErr = fmt.Errorf("%s returned %d", rawURL, status)
				}
				if attempt < zkillArchiveHTTPAttempts && ctx.Err() == nil {
					if serr := zkillArchiveSleep(ctx, wait); serr != nil {
						return serr
					}
					continue
				}
				return lastErr
			default:
				if msg != "" {
					return fmt.Errorf("%s returned %d: %s", rawURL, status, msg)
				}
				return fmt.Errorf("%s returned %d", rawURL, status)
			}
		}

		tmp, err := os.CreateTemp(dir, "raw-"+filepath.Base(targetPath)+"-*.tmp")
		if err != nil {
			resp.Body.Close()
			return err
		}
		tmpName := tmp.Name()
		cleanup := func() {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
		n, copyErr := io.Copy(tmp, io.LimitReader(resp.Body, maxBytes+1))
		resp.Body.Close()
		if copyErr != nil {
			cleanup()
			lastErr = copyErr
			if attempt < zkillArchiveHTTPAttempts && ctx.Err() == nil {
				if serr := zkillArchiveSleep(ctx, time.Duration(attempt)*time.Second); serr != nil {
					return serr
				}
				continue
			}
			return fmt.Errorf("download %s: %w", rawURL, copyErr)
		}
		if n > maxBytes {
			cleanup()
			return fmt.Errorf("archive %s exceeds maximum size of %d bytes", rawURL, maxBytes)
		}
		if n == 0 {
			cleanup()
			return fmt.Errorf("archive %s is empty", rawURL)
		}
		ok, serr := zkillArchiveFileStartsWithObject(tmpName)
		if serr != nil {
			cleanup()
			return fmt.Errorf("verify archive: %w", serr)
		}
		if !ok {
			cleanup()
			return fmt.Errorf("archive %s is not a JSON object", rawURL)
		}
		if err := tmp.Sync(); err != nil {
			cleanup()
			return fmt.Errorf("sync archive: %w", err)
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("close archive: %w", err)
		}
		if err := os.Rename(tmpName, targetPath); err != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("store archive %s: %w", targetPath, err)
		}
		return nil
	}
	return lastErr
}

func (z *ZkillArchiveImporter) fetchTotals(ctx context.Context) (map[string]int, error) {
	u := z.baseURL() + "/history/totals.json"
	data, err := z.fetchBytes(ctx, u, zkillArchiveMaxTotalsBytes)
	if err != nil {
		return nil, err
	}
	trimmed := zkillArchiveTrimJSON(data)
	var totals map[string]int
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &totals); err != nil {
			return nil, fmt.Errorf("decode totals: %w", err)
		}
	}
	if totals == nil {
		totals = map[string]int{}
	}
	return totals, nil
}

func zkillArchiveParseIndex(data []byte) (map[int64]string, error) {
	trimmed := zkillArchiveTrimJSON(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("index is not a JSON object")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(raw))
	for k, v := range raw {
		id, err := strconv.ParseInt(strings.TrimSpace(k), 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			if h := strings.TrimSpace(s); h != "" {
				out[id] = h
			}
			continue
		}
		var obj struct {
			Hash         string `json:"hash"`
			KillmailHash string `json:"killmail_hash"`
		}
		if err := json.Unmarshal(v, &obj); err == nil {
			h := strings.TrimSpace(obj.Hash)
			if h == "" {
				h = strings.TrimSpace(obj.KillmailHash)
			}
			if h != "" {
				out[id] = h
			}
		}
	}
	return out, nil
}

func (z *ZkillArchiveImporter) loadArchiveIndex(ctx context.Context, day string, expected int, warnings *zkillArchiveWarnings, progress func(string)) map[int64]string {
	path := filepath.Join(z.dir(), "index-"+day+".json")
	var data []byte
	if zkillArchiveCachedFileValid(path, zkillArchiveMaxIndexBytes) {
		b, err := os.ReadFile(path)
		if err == nil {
			data = b
		} else {
			warnings.add("read cached index: " + sanitizeErrorMessage(err))
		}
	}
	if data == nil {
		indexURL := z.baseURL() + "/history/" + day + ".json"
		progress(fmt.Sprintf("zkill archive %s: fetching index", day))
		b, err := z.fetchBytes(ctx, indexURL, zkillArchiveMaxIndexBytes)
		if err != nil {
			if ctx.Err() == nil {
				warnings.add("index unavailable; continuing without hashes: " + sanitizeErrorMessage(err))
			}
			return map[int64]string{}
		}
		data = b
		if err := zkillArchiveWriteFileAtomic(path, data); err != nil {
			warnings.add("cache index: " + sanitizeErrorMessage(err))
		}
	}
	hashes, err := zkillArchiveParseIndex(data)
	if err != nil {
		warnings.add("parse index: " + sanitizeErrorMessage(err))
		return map[int64]string{}
	}
	if expected > 0 && len(hashes) > 0 {
		diff := len(hashes) - expected
		if diff < 0 {
			diff = -diff
		}
		tolerance := expected / 10
		if tolerance < 10 {
			tolerance = 10
		}
		if diff > tolerance {
			warnings.add(fmt.Sprintf("index has %d hashes but totals reports %d killmails for %s", len(hashes), expected, day))
		}
	}
	return hashes
}

func (z *ZkillArchiveImporter) ensureRawArchive(ctx context.Context, day string, progress func(string)) (string, string, error) {
	rawURL := z.baseURL() + "/history/raw/" + day + ".json"
	path := filepath.Join(z.dir(), "raw-"+day+".json")
	if zkillArchiveCachedFileValid(path, z.maxArchiveBytes()) {
		progress(fmt.Sprintf("zkill archive %s: using cached archive", day))
		return path, rawURL, nil
	}
	progress(fmt.Sprintf("zkill archive %s: downloading archive", day))
	if err := z.downloadRaw(ctx, rawURL, path, z.maxArchiveBytes()); err != nil {
		return "", rawURL, err
	}
	return path, rawURL, nil
}

func zkillArchiveParseTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("missing killmail_time")
	}
	for _, layout := range []string{time.RFC3339, time.RFC3339Nano} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid killmail_time %q", truncateRunes(raw, 40))
}

func (z *ZkillArchiveImporter) parseRawArchive(ctx context.Context, path, day string, hashes map[int64]string, warn func(string)) ([]service.KillmailInput, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(f, 64<<10))
	tok, err := dec.Token()
	if err != nil {
		return nil, 0, fmt.Errorf("parse archive %s: %w", day, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, 0, fmt.Errorf("archive %s root is not a JSON object", day)
	}
	kms := make([]service.KillmailInput, 0, 1024)
	seen := make(map[int64]bool, 1024)
	invalid := 0
	entries := 0
	for dec.More() {
		if entries%5000 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, invalid, err
			}
		}
		ktok, err := dec.Token()
		if err != nil {
			return nil, invalid, fmt.Errorf("parse archive %s key: %w", day, err)
		}
		key, ok := ktok.(string)
		if !ok {
			return nil, invalid, fmt.Errorf("archive %s key is not a string", day)
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, invalid, fmt.Errorf("parse archive %s entry %q: %w", day, truncateRunes(key, 40), err)
		}
		entries++
		if entries > zkillArchiveMaxKillmailsDay {
			return nil, invalid, fmt.Errorf("archive %s exceeds maximum of %d killmails", day, zkillArchiveMaxKillmailsDay)
		}
		keyID, kerr := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
		if kerr != nil || keyID <= 0 {
			invalid++
			warn(fmt.Sprintf("killmail key %q is not a positive id", truncateRunes(key, 40)))
			continue
		}
		var km ESIKillmail
		if err := json.Unmarshal(raw, &km); err != nil {
			invalid++
			warn(fmt.Sprintf("killmail %d: malformed entry: %s", keyID, sanitizeErrorMessage(err)))
			continue
		}
		id := km.KillmailID
		if id == 0 {
			id = keyID
		} else if id != keyID {
			invalid++
			warn(fmt.Sprintf("killmail %d: killmail_id mismatch with key %d", keyID, id))
			continue
		}
		if id <= 0 {
			invalid++
			warn(fmt.Sprintf("killmail %d: invalid killmail_id", keyID))
			continue
		}
		if seen[id] {
			invalid++
			warn(fmt.Sprintf("killmail %d: duplicate entry ignored", id))
			continue
		}
		occurred, err := zkillArchiveParseTime(km.KillmailTime)
		if err != nil {
			invalid++
			warn(fmt.Sprintf("killmail %d: %s", id, sanitizeErrorMessage(err)))
			continue
		}
		if km.SolarSystemID <= 0 {
			invalid++
			warn(fmt.Sprintf("killmail %d: missing solar_system_id", id))
			continue
		}
		if km.Victim.ShipTypeID <= 0 {
			invalid++
			warn(fmt.Sprintf("killmail %d: missing victim ship_type_id", id))
			continue
		}
		hash := strings.TrimSpace(hashes[id])
		if hash == "" {
			hash = strings.TrimSpace(km.KillmailHash)
		}
		if hash == "" {
			hash = strings.TrimSpace(km.Hash)
		}
		attackers := make([]service.AttackerInput, 0, len(km.Attackers))
		for _, a := range km.Attackers {
			attackers = append(attackers, service.AttackerInput{
				CharacterID:    a.CharacterID,
				CorporationID:  a.CorporationID,
				AllianceID:     a.AllianceID,
				ShipTypeID:     a.ShipTypeID,
				WeaponTypeID:   a.WeaponTypeID,
				DamageDone:     a.DamageDone,
				FinalBlow:      a.FinalBlow,
				SecurityStatus: a.SecurityStatus,
			})
		}
		items := make([]service.ItemInput, 0, len(km.Victim.Items))
		for _, it := range km.Victim.Items {
			if it.ItemTypeID <= 0 {
				continue
			}
			d, drop := it.QuantityDestroyed, it.QuantityDropped
			if d < 0 {
				d = 0
			}
			if drop < 0 {
				drop = 0
			}
			items = append(items, service.ItemInput{
				ItemTypeID:        it.ItemTypeID,
				QuantityDestroyed: d,
				QuantityDropped:   drop,
				Flag:              it.Flag,
				Singleton:         it.Singleton != 0,
			})
		}
		seen[id] = true
		kms = append(kms, service.KillmailInput{
			KillmailID:          id,
			Hash:                hash,
			OccurredAt:          occurred,
			SystemID:            km.SolarSystemID,
			VictimCharacterID:   km.Victim.CharacterID,
			VictimCorporationID: km.Victim.CorporationID,
			VictimAllianceID:    km.Victim.AllianceID,
			VictimShipTypeID:    km.Victim.ShipTypeID,
			Attackers:           attackers,
			Items:               items,
			Source:              zkillArchiveSource,
		})
	}
	tok, err = dec.Token()
	if err != nil {
		return nil, invalid, fmt.Errorf("parse archive %s end: %w", day, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '}' {
		return nil, invalid, fmt.Errorf("archive %s missing closing object", day)
	}
	if tok, err := dec.Token(); err != io.EOF {
		if err != nil {
			return nil, invalid, fmt.Errorf("parse archive %s trailing data: %w", day, err)
		}
		return nil, invalid, fmt.Errorf("archive %s has unexpected trailing token %v", day, tok)
	}
	return kms, invalid, nil
}

func zkillArchiveCollectNameIDs(kms []service.KillmailInput) ([]int64, int) {
	seen := map[int64]bool{}
	ids := make([]int64, 0, 1024)
	total := 0
	add := func(id int64) {
		if id <= 0 || seen[id] {
			return
		}
		seen[id] = true
		total++
		if len(ids) < zkillArchiveMaxNameIDs {
			ids = append(ids, id)
		}
	}
	for _, km := range kms {
		add(km.VictimCharacterID)
		add(km.VictimCorporationID)
		add(km.VictimAllianceID)
		for _, a := range km.Attackers {
			add(a.CharacterID)
			add(a.CorporationID)
			add(a.AllianceID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, total
}

func (z *ZkillArchiveImporter) resolveArchiveNames(ctx context.Context, kms []service.KillmailInput, warn func(string), progress func(string)) (map[int]string, error) {
	ids, total := zkillArchiveCollectNameIDs(kms)
	if len(ids) == 0 {
		return nil, nil
	}
	names := map[int]string{}
	if total > len(ids) {
		warn(fmt.Sprintf("entity name resolution limited to the first %d ids (saw %d unique)", len(ids), total))
	}
	db := z.database()
	if db != nil {
		existing, err := db.Names(ctx, ids)
		if err != nil {
			warn("load stored names: " + sanitizeErrorMessage(err))
		} else {
			for id, n := range existing {
				if id <= 0 || int64(int(id)) != id {
					continue
				}
				if s := strings.TrimSpace(n.Name); s != "" {
					names[int(id)] = s
				}
			}
		}
	}
	missing := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, ok := names[int(id)]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return names, nil
	}
	if z.ESI == nil {
		warn(fmt.Sprintf("ESI client is not configured; %d entity name(s) could not be resolved", len(missing)))
		return names, nil
	}
	for start := 0; start < len(missing); start += zkillArchiveNameChunkSize {
		if err := ctx.Err(); err != nil {
			return names, err
		}
		end := min(start+zkillArchiveNameChunkSize, len(missing))
		gotNames, resolved, err := z.ESI.ResolveNames(ctx, missing[start:end], zkillArchiveNameChunkSize)
		if err != nil {
			warn("name resolution: " + sanitizeErrorMessage(err))
		}
		for id, name := range gotNames {
			if id <= 0 {
				continue
			}
			if s := strings.TrimSpace(name); s != "" {
				names[id] = s
			}
		}
		if len(resolved) > 0 && db != nil {
			eveNames := make([]service.EveName, 0, len(resolved))
			for _, n := range resolved {
				name := strings.TrimSpace(n.Name)
				if n.ID <= 0 || name == "" {
					continue
				}
				eveNames = append(eveNames, service.EveName{
					ID:       int64(n.ID),
					Name:     name,
					Category: strings.TrimSpace(n.Category),
				})
			}
			if len(eveNames) > 0 {
				if err := db.UpsertNames(ctx, eveNames); err != nil {
					warn("persist names: " + sanitizeErrorMessage(err))
				}
			}
		}
		if progress != nil && (start/zkillArchiveNameChunkSize+1)%25 == 0 {
			progress(fmt.Sprintf("zkill archive: resolved names for %d/%d entity ids", end, len(missing)))
		}
	}
	if err := ctx.Err(); err != nil {
		return names, err
	}
	return names, nil
}

func (z *ZkillArchiveImporter) resolveStart(ctx context.Context, yesterday string, persist bool) (string, error) {
	db := z.database()
	if raw := strings.TrimSpace(z.Opt.StartDay); raw != "" {
		if _, err := zkillArchiveParseDay(raw); err != nil {
			return "", fmt.Errorf("invalid StartDay: %w", err)
		}
		if persist {
			if err := db.SetKV(ctx, zkillArchiveKVStart, raw); err != nil {
				return "", err
			}
		}
		return raw, nil
	}
	v, err := db.GetKV(ctx, zkillArchiveKVStart)
	if err != nil {
		return "", err
	}
	v = strings.TrimSpace(v)
	if v != "" {
		if _, err := zkillArchiveParseDay(v); err != nil {
			return "", fmt.Errorf("invalid %s value %q: %w", zkillArchiveKVStart, v, err)
		}
		return v, nil
	}
	if persist {
		if err := db.SetKV(ctx, zkillArchiveKVStart, yesterday); err != nil {
			return "", err
		}
	}
	return yesterday, nil
}

func (z *ZkillArchiveImporter) missingDays(ctx context.Context, startDay, endDay string) ([]string, error) {
	startD, err := zkillArchiveParseDay(startDay)
	if err != nil {
		return nil, err
	}
	endD, err := zkillArchiveParseDay(endDay)
	if err != nil {
		return nil, err
	}
	if startD.After(endD) {
		return nil, nil
	}
	span := int(endD.Sub(startD) / (24 * time.Hour))
	if span > zkillArchiveMaxCatchupDays {
		return nil, fmt.Errorf("zkill archive catch-up span from %s to %s exceeds maximum of %d days", startDay, endDay, zkillArchiveMaxCatchupDays)
	}
	db := z.database()
	missing := make([]string, 0, span+1)
	for i := 0; i <= span; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		day := startD.AddDate(0, 0, i).Format(zkillArchiveDayLayout)
		marker, err := db.GetKV(ctx, zkillArchiveDayKey(day))
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(marker) == "" {
			missing = append(missing, day)
		}
	}
	return missing, nil
}

func (z *ZkillArchiveImporter) recordError(ctx context.Context, day string, cause error) {
	db := z.database()
	if db == nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"day":   day,
		"error": sanitizeErrorMessage(cause),
		"at":    z.now().UTC().Format(time.RFC3339),
	})
	_ = db.SetKV(ctx, zkillArchiveErrorKey(day), string(payload))
}

// Run is the scheduled job entry point. It catches up at most MaxDaysPerRun
// missing days from StartDay (or yesterday UTC) through yesterday UTC.
func (z *ZkillArchiveImporter) Run(ctx context.Context, rep JobReporter) error {
	if rep == nil {
		rep = zkillArchiveNoopReporter{}
	}
	if err := z.validateForImport(); err != nil {
		return err
	}
	now := z.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	todayDay := today.Format(zkillArchiveDayLayout)
	yesterdayDay := today.AddDate(0, 0, -1).Format(zkillArchiveDayLayout)
	start, err := z.resolveStart(ctx, yesterdayDay, true)
	if err != nil {
		return err
	}
	missing, err := z.missingDays(ctx, start, yesterdayDay)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	totals, err := z.fetchTotals(ctx)
	if err != nil {
		return fmt.Errorf("zkill archive totals: %w", err)
	}
	maxDays := z.maxDaysPerRun()
	processed := 0
	for _, day := range missing {
		if processed >= maxDays {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if day >= todayDay {
			break
		}
		expected, present := totals[day]
		if !present || expected <= 0 {
			age := zkillArchiveAgeDays(day, todayDay)
			if (present && expected <= 0) || (!present && age > 7) {
				msg := fmt.Sprintf("no killmails reported in totals for %s", day)
				res := ArchiveDayResult{
					Day:         day,
					Status:      "empty",
					Warnings:    []string{msg},
					CompletedAt: z.now().UTC().Format(time.RFC3339),
				}
				payload, _ := json.Marshal(res)
				if err := z.database().SetKV(ctx, zkillArchiveDayKey(day), string(payload)); err != nil {
					return err
				}
				rep.Progress(fmt.Sprintf("zkill archive %s: empty; marked skipped", day))
				continue
			}
			if age > 2 {
				rep.Error("zkill archive "+day, errors.New("archive day missing from totals; leaving pending"))
			}
			rep.Progress(fmt.Sprintf("zkill archive %s: not available in totals (%d day(s) old); leaving pending", day, age))
			break
		}
		res, err := z.processDay(ctx, day, expected, true, func(msg string) { rep.Progress(msg) })
		if err != nil {
			return fmt.Errorf("zkill archive %s: %w", day, err)
		}
		if res == nil || res.Status == "skipped" {
			continue
		}
		rep.AddItems(res.KillmailCount)
		rep.Progress(fmt.Sprintf("zkill archive %s: %s (%d killmails, %d new, %d battles, %d invalid)",
			day, res.Status, res.KillmailCount, res.NewKillmails, res.BattleCount, res.InvalidCount))
		processed++
	}
	return nil
}

// ProcessDay imports one explicit UTC archive day, fetching totals first.
func (z *ZkillArchiveImporter) ProcessDay(ctx context.Context, day string) (*ArchiveDayResult, error) {
	return z.processDay(ctx, day, 0, false, nil)
}

// ProcessDayWithTotals imports one UTC archive day using an expected killmail
// count from totals.json. When totalsFetched is false, totals.json is fetched
// and expected is replaced by the day's total.
func (z *ZkillArchiveImporter) ProcessDayWithTotals(ctx context.Context, day string, expected int, totalsFetched bool) (*ArchiveDayResult, error) {
	return z.processDay(ctx, day, expected, totalsFetched, nil)
}

// Status reports the latest completed day and pending days from start through
// yesterday UTC.
func (z *ZkillArchiveImporter) Status(ctx context.Context) (string, []string, error) {
	db := z.database()
	if db == nil {
		return "", nil, errors.New("zkill archive importer: database is not configured")
	}
	last, err := db.GetKV(ctx, zkillArchiveKVLastDay)
	if err != nil {
		return "", nil, err
	}
	last = strings.TrimSpace(last)
	now := z.now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	yesterday := today.AddDate(0, 0, -1).Format(zkillArchiveDayLayout)
	start, err := z.resolveStart(ctx, yesterday, false)
	if err != nil {
		return last, nil, err
	}
	pending, err := z.missingDays(ctx, start, yesterday)
	if err != nil {
		return last, nil, err
	}
	return last, pending, nil
}

func (z *ZkillArchiveImporter) processDay(ctx context.Context, day string, expected int, totalsFetched bool, progress func(string)) (result *ArchiveDayResult, retErr error) {
	if _, err := zkillArchiveParseDay(day); err != nil {
		return nil, err
	}
	if err := z.validateForImport(); err != nil {
		return nil, err
	}
	defer func() {
		if retErr != nil && ctx.Err() == nil {
			z.recordError(ctx, day, retErr)
		}
	}()
	if progress == nil {
		progress = func(string) {}
	}
	db := z.database()
	marker, err := db.GetKV(ctx, zkillArchiveDayKey(day))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(marker) != "" {
		var cached ArchiveDayResult
		if err := json.Unmarshal([]byte(marker), &cached); err == nil {
			cached.Day = day
			cached.Status = "skipped"
			return &cached, nil
		}
		return &ArchiveDayResult{Day: day, Status: "skipped"}, nil
	}
	if !totalsFetched {
		totals, err := z.fetchTotals(ctx)
		if err != nil {
			return nil, fmt.Errorf("zkill archive totals: %w", err)
		}
		if c, ok := totals[day]; ok {
			expected = c
		} else {
			expected = 0
		}
	}
	if expected <= 0 {
		return &ArchiveDayResult{
			Day:         day,
			Status:      "empty",
			Warnings:    []string{"no killmails reported in totals for day"},
			CompletedAt: z.now().UTC().Format(time.RFC3339),
		}, nil
	}
	if err := os.MkdirAll(z.dir(), 0o755); err != nil {
		return nil, fmt.Errorf("create archive cache directory: %w", err)
	}
	warnings := &zkillArchiveWarnings{}
	warn := warnings.add
	progress(fmt.Sprintf("zkill archive %s: starting (%d expected killmails)", day, expected))
	hashes := z.loadArchiveIndex(ctx, day, expected, warnings, progress)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rawPath, rawURL, err := z.ensureRawArchive(ctx, day, progress)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	progress(fmt.Sprintf("zkill archive %s: parsing raw archive", day))
	kms, invalid, err := z.parseRawArchive(ctx, rawPath, day, hashes, warn)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(kms) == 0 {
		if invalid > 0 {
			return nil, fmt.Errorf("archive contained no valid killmails (%d invalid entries)", invalid)
		}
		return nil, fmt.Errorf("archive contained no killmails")
	}
	if invalid > 0 {
		noun := "entries"
		if invalid == 1 {
			noun = "entry"
		}
		warn(fmt.Sprintf("%d malformed killmail %s skipped", invalid, noun))
	}
	progress(fmt.Sprintf("zkill archive %s: parsed %d killmails (%d invalid)", day, len(kms), invalid))

	progress(fmt.Sprintf("zkill archive %s: resolving entity names", day))
	names, err := z.resolveArchiveNames(ctx, kms, warn, progress)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	bySystem := map[int][]service.KillmailInput{}
	for _, km := range kms {
		bySystem[km.SystemID] = append(bySystem[km.SystemID], km)
	}
	sysIDs := make([]int, 0, len(bySystem))
	for id := range bySystem {
		sysIDs = append(sysIDs, id)
	}
	sort.Ints(sysIDs)

	res := &ArchiveDayResult{
		Day:          day,
		Status:       "completed",
		InvalidCount: invalid,
		RawURL:       rawURL,
	}
	mergedSeen := map[int]bool{}
	importedKms := 0
	lastReportKms := 0
	for idx, sysID := range sysIDs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		group := bySystem[sysID]
		combat := z.Combat
		kmCap := combat.MaxKillmailsPerJob
		if kmCap <= 0 {
			kmCap = zkillArchiveDefaultMaxImport
		}
		if len(group) > kmCap {
			cp := *combat
			cp.MaxKillmailsPerJob = len(group)
			combat = &cp
		}
		impRes, err := combat.ImportKillmailsNoRollup(ctx, service.ImportRequest{
			Source:             zkillArchiveSource,
			SourceID:           day,
			SourceURL:          rawURL,
			Title:              "",
			Scope:              "system",
			GroupingMethod:     "archive-auto",
			GroupingConfidence: 70,
			ExplicitBattle:     false,
			Killmails:          group,
			Names:              names,
			Provenance: map[string]any{
				"archive_day":  day,
				"archive_url":  rawURL,
				"totals_count": expected,
				"index_hashes": len(hashes),
			},
			RawRef: zkillArchiveSource + ":" + day,
		})
		if err != nil {
			return nil, fmt.Errorf("import system %d: %w", sysID, err)
		}
		res.KillmailCount += impRes.KillmailCount
		res.NewKillmails += impRes.NewKillmails
		res.BattleCount += len(impRes.Battles)
		for _, id := range impRes.MergedInto {
			if id > 0 && !mergedSeen[id] {
				mergedSeen[id] = true
				res.MergedInto = append(res.MergedInto, id)
			}
		}
		for _, w := range impRes.Warnings {
			warn(w)
		}
		importedKms += len(group)
		if idx == 0 || (idx+1)%25 == 0 || importedKms-lastReportKms >= 1000 {
			progress(fmt.Sprintf("zkill archive %s: %d/%d systems, %d killmails, %d battles",
				day, idx+1, len(sysIDs), importedKms, res.BattleCount))
			lastReportKms = importedKms
		}
	}

	if err := z.Combat.RunBaselineRefresh(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		w := "baseline refresh: " + sanitizeErrorMessage(err)
		warn(w)
		progress("zkill archive " + day + ": " + w)
	}
	if roll, err := z.Combat.RunRollup(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		w := "rollup: " + sanitizeErrorMessage(err)
		warn(w)
		progress("zkill archive " + day + ": " + w)
	} else {
		progress(fmt.Sprintf("zkill archive %s: rollup %d rows", day, roll.Rows))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	last, err := db.GetKV(ctx, zkillArchiveKVLastDay)
	if err != nil {
		warn("read last completed day: " + sanitizeErrorMessage(err))
	} else if l := strings.TrimSpace(last); l == "" || day > l {
		if err := db.SetKV(ctx, zkillArchiveKVLastDay, day); err != nil {
			warn("update last completed day: " + sanitizeErrorMessage(err))
		}
	}
	res.Warnings = warnings.list()
	res.CompletedAt = z.now().UTC().Format(time.RFC3339)
	payload, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	if err := db.SetKV(ctx, zkillArchiveDayKey(day), string(payload)); err != nil {
		return nil, fmt.Errorf("record archive day: %w", err)
	}
	_ = db.SetKV(ctx, zkillArchiveErrorKey(day), "")
	progress(fmt.Sprintf("zkill archive %s: completed (%d killmails, %d battles)", day, res.KillmailCount, res.BattleCount))
	return res, nil
}
